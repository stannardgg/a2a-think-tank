package hosted

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2asrv"
)

func TestLoadHistoryUsesShortTTLCachePerTurnKey(t *testing.T) {
	var calls int32
	srv := &Server{
		historyCache:    make(map[string]hostedHistoryCacheEntry),
		historyCacheTTL: 200 * time.Millisecond,
	}
	srv.SetHistoryLoader(func(ctx context.Context, conversationID, excludeMessageID string, maxMessages, maxContextTokens int) ([]domain.LLMMessage, error) {
		atomic.AddInt32(&calls, 1)
		return []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: excludeMessageID}}},
		}, nil
	})

	ctx := context.Background()
	first := srv.loadHistory(ctx, "agent:ctx:turn1", "conv", "turn1")
	second := srv.loadHistory(ctx, "agent:ctx:turn1", "conv", "turn1")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("unexpected history: %+v %+v", first, second)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected repeated load within TTL to hit cache, loader calls=%d", got)
	}

	// A new turn uses a distinct key and must read fresh persisted history.
	third := srv.loadHistory(ctx, "agent:ctx:turn2", "conv", "turn2")
	if len(third) != 1 || third[0].Parts[0].Text != "turn2" {
		t.Fatalf("expected fresh history for new turn, got %+v", third)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected loader to be called again for new turn, calls=%d", got)
	}

	// After TTL expiry the same key reloads from the source of truth.
	time.Sleep(250 * time.Millisecond)
	_ = srv.loadHistory(ctx, "agent:ctx:turn1", "conv", "turn1")
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("expected loader call after TTL expiry, calls=%d", got)
	}
}

func TestLoadHistorySanitizesInlineFileBytes(t *testing.T) {
	srv := &Server{
		historyCache:    make(map[string]hostedHistoryCacheEntry),
		historyCacheTTL: time.Minute,
	}
	srv.SetHistoryLoader(func(ctx context.Context, conversationID, excludeMessageID string, maxMessages, maxContextTokens int) ([]domain.LLMMessage, error) {
		return []domain.LLMMessage{{
			Role: "user",
			Parts: []domain.Part{{
				Kind: "file",
				File: &domain.FilePart{Name: "a.png", MimeType: "image/png", Bytes: "QUJD"},
			}},
		}}, nil
	})
	got := srv.loadHistory(context.Background(), "k", "conv", "")
	if len(got) != 1 || got[0].Parts[0].File == nil {
		t.Fatalf("unexpected history: %+v", got)
	}
	if got[0].Parts[0].File.Bytes != "" {
		t.Fatalf("expected inline bytes stripped, got %q", got[0].Parts[0].File.Bytes)
	}
	if got[0].Parts[0].File.Name != "a.png" {
		t.Fatalf("expected metadata preserved, got %+v", got[0].Parts[0].File)
	}
}

type captureLLMProvider struct {
	capturedSystemPrompt string
}

func (p *captureLLMProvider) StreamChat(_ context.Context, _ domain.LLMConfig, systemPrompt string, _ []domain.LLMMessage) (<-chan domain.LLMChunk, error) {
	p.capturedSystemPrompt = systemPrompt
	ch := make(chan domain.LLMChunk, 1)
	ch <- domain.LLMChunk{Delta: "ok", Done: true}
	close(ch)
	return ch, nil
}

type noopQueue struct{}

func (noopQueue) Write(_ context.Context, _ a2a.Event) error { return nil }
func (noopQueue) WriteVersioned(_ context.Context, _ a2a.Event, _ a2a.TaskVersion) error {
	return nil
}
func (noopQueue) Read(_ context.Context) (a2a.Event, a2a.TaskVersion, error) {
	return nil, 0, nil
}
func (noopQueue) Close() error { return nil }

func TestPlainChatInjectsInlineGlobalSkills(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "thinktank.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = repository.CloseSQLite(db) }()

	skillsDir := filepath.Join(tmpDir, "skills")
	skillFile := filepath.Join(skillsDir, "tdd", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillFile), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(skillFile, []byte("---\nname: tdd\ndescription: Red green refactor\n---\n# TDD Guide\nAlways write a failing test first.\n"), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}

	agentRepo := repository.NewAgentRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://127.0.0.1:8080" }, nil, nil)
	globalSkillSvc := service.NewGlobalSkillService(skillsDir, settingRepo)

	agent, err := agentSvc.Create(context.Background(), service.CreateAgentInput{
		Type:         domain.AgentTypeHosted,
		Name:         "纯对话专家",
		SystemPrompt: "你是资深代码评审专家。",
		GlobalSkills: []string{"tdd"},
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	captureLLM := &captureLLMProvider{}
	srv := NewServer(agentSvc, captureLLM)
	srv.SetSkillProvider(globalSkillSvc)

	exec := &hostedExecutor{agentID: agent.ID, server: srv}
	reqCtx := &a2asrv.RequestContext{
		TaskID:    "task_plain_1",
		ContextID: "ctx_plain_1",
		Message:   a2a.NewMessage(a2a.MessageRoleUser, a2a.TextPart{Text: "请帮我写测试"}),
	}
	if err := exec.Execute(context.Background(), reqCtx, noopQueue{}); err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !strings.Contains(captureLLM.capturedSystemPrompt, "你是资深代码评审专家。") {
		t.Fatalf("missing base system prompt: %s", captureLLM.capturedSystemPrompt)
	}
	if !strings.Contains(captureLLM.capturedSystemPrompt, "Always write a failing test first.") {
		t.Fatalf("expected inline SKILL.md body in plain-chat systemPrompt, got: %s", captureLLM.capturedSystemPrompt)
	}
}
