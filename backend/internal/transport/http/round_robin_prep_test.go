package http

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
)

// roundRobinPrepObserverLLM records every hosted LLM invocation during a round-robin turn,
// holds Speaker A open until Speaker B's background implicit pre-processing finishes, and
// captures the exact systemPrompt received by Speaker B's formal turn.
type roundRobinPrepObserverLLM struct {
	mu                 sync.Mutex
	speakerAStarted    chan struct{}
	speakerARelease    chan struct{}
	speakerBPrepDone   chan struct{}
	speakerAStartOnce  sync.Once
	speakerBPrepOnce   sync.Once
	speakerBPrepRan    bool
	speakerBFormalSys  string
	speakerAFormalText string
	speakerBPrepText   string
}

func newRoundRobinPrepObserverLLM() *roundRobinPrepObserverLLM {
	return &roundRobinPrepObserverLLM{
		speakerAStarted:    make(chan struct{}),
		speakerARelease:    make(chan struct{}),
		speakerBPrepDone:   make(chan struct{}),
		speakerAFormalText: "专家A观点：推荐先做本地内存缓存与索引分离。",
		speakerBPrepText:   "专家B预研结论：SQLite WAL 读写分离配合只读索引可降低 60% 尾延迟。",
	}
}

func (l *roundRobinPrepObserverLLM) StreamChat(
	ctx context.Context,
	cfg domain.LLMConfig,
	systemPrompt string,
	messages []domain.LLMMessage,
) (<-chan domain.LLMChunk, error) {
	ch := make(chan domain.LLMChunk, 4)

	isSpeakerA := strings.Contains(systemPrompt, "你是专家A")
	isSpeakerB := strings.Contains(systemPrompt, "你是专家B")
	isImplicitPrep := strings.Contains(systemPrompt, "[后台隐式预研阶段")

	go func() {
		defer close(ch)
		switch {
		case isSpeakerA && !isImplicitPrep:
			l.speakerAStartOnce.Do(func() { close(l.speakerAStarted) })
			select {
			case <-l.speakerARelease:
			case <-ctx.Done():
				ch <- domain.LLMChunk{Err: ctx.Err(), Done: true}
				return
			}
			ch <- domain.LLMChunk{Delta: l.speakerAFormalText}
			ch <- domain.LLMChunk{Done: true}

		case isSpeakerB && isImplicitPrep:
			ch <- domain.LLMChunk{Delta: l.speakerBPrepText}
			ch <- domain.LLMChunk{Done: true}
			l.mu.Lock()
			l.speakerBPrepRan = true
			l.mu.Unlock()
			l.speakerBPrepOnce.Do(func() { close(l.speakerBPrepDone) })

		case isSpeakerB && !isImplicitPrep:
			l.mu.Lock()
			l.speakerBFormalSys = systemPrompt
			l.mu.Unlock()
			ch <- domain.LLMChunk{Delta: "专家B正式回应：认同专家A的索引分离，同时结合我提前核查的 WAL 尾延迟数据补充建议。"}
			ch <- domain.LLMChunk{Done: true}

		default:
			ch <- domain.LLMChunk{Delta: "默认响应"}
			ch <- domain.LLMChunk{Done: true}
		}
	}()
	return ch, nil
}

func TestRoundRobinWaitingAgentsImplicitPrepWhileUIStaysPending(t *testing.T) {
	ctx := context.Background()
	obsLLM := newRoundRobinPrepObserverLLM()
	env := setupCancelTestEnv(t, obsLLM)

	agentA, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "专家A",
		SystemPrompt: "你是专家A，负责架构视角。",
	})
	if err != nil {
		t.Fatalf("create agent A: %v", err)
	}
	agentB, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:          "专家B",
		SystemPrompt:  "你是专家B，负责性能视角。",
		HarnessConfig: &domain.HarnessConfig{Enabled: true, ToolGroups: []string{"filesystem"}},
	})
	if err != nil {
		t.Fatalf("create agent B: %v", err)
	}

	conv, err := env.chatSvc.CreateGroupConversation(ctx, service.CreateGroupInput{
		Title:     "轮流辩论隐式预研群",
		GroupMode: domain.GroupModeRoundRobin,
		MaxRounds: 1,
		MemberIDs: []string{agentA.ID, agentB.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	sendRes, err := env.chatSvc.SendMessage(ctx, conv.ID, "请讨论如何优化高并发读写延迟", nil, nil)
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(sendRes.AgentMessages) != 2 {
		t.Fatalf("expected 2 agent placeholders, got %d", len(sendRes.AgentMessages))
	}

	msgA := sendRes.AgentMessages[0].Message
	msgB := sendRes.AgentMessages[1].Message

	// 1. Speaker A starts streaming immediately; Speaker B placeholder must be pending ("等待上一成员回答中").
	if msgA.Status != domain.MessageStatusStreaming {
		t.Fatalf("expected speaker A initial status streaming, got %s", msgA.Status)
	}
	if msgB.Status != domain.MessageStatusPending {
		t.Fatalf("expected waiting speaker B initial status pending, got %s", msgB.Status)
	}

	// 2. Wait for Speaker A to be mid-turn AND Speaker B's implicit pre-processing to complete in the background!
	select {
	case <-obsLLM.speakerAStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for speaker A to start")
	}
	select {
	case <-obsLLM.speakerBPrepDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for speaker B background implicit pre-processing")
	}

	// 3. Crucial UI contract: while Speaker A is still answering, Speaker B MUST stay pending in DB
	//    and MUST NOT have emitted any visible WebSocket events (message.start / message.delta / etc.)!
	storedB, err := env.msgRepo.GetByID(ctx, msgB.ID)
	if err != nil {
		t.Fatalf("get msgB: %v", err)
	}
	if storedB.Status != domain.MessageStatusPending {
		t.Fatalf("expected speaker B to remain pending while speaker A is answering, got %s", storedB.Status)
	}
	for _, ev := range env.pub.snapshot() {
		if ev.AgentID == agentB.ID || ev.MessageID == msgB.ID {
			t.Fatalf("expected zero visible WebSocket events for waiting speaker B during implicit prep, got %+v", ev)
		}
	}

	// 4. Allow Speaker A to finish; Speaker B's formal turn should now run with BOTH Speaker A's
	//    reply AND Speaker B's own implicit pre-processing findings injected!
	close(obsLLM.speakerARelease)

	select {
	case ev := <-env.pub.roundCh:
		data, _ := ev.Data.(map[string]any)
		if canceled, _ := data["canceled"].(bool); canceled {
			t.Fatalf("expected non-canceled round.done, got %+v", data)
		}
		if canGen, ok := data["can_generate_conclusion_card"].(bool); !ok || !canGen {
			t.Fatalf("expected non-canceled round with responses to allow conclusion card generation, got %+v", data)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for round.done")
	}

	obsLLM.mu.Lock()
	prepRan := obsLLM.speakerBPrepRan
	formalSys := obsLLM.speakerBFormalSys
	obsLLM.mu.Unlock()

	if !prepRan {
		t.Fatalf("expected speaker B implicit pre-processing to have run")
	}
	if !strings.Contains(formalSys, obsLLM.speakerAFormalText) {
		t.Fatalf("expected speaker B formal prompt to include speaker A's answer, got: %s", formalSys)
	}
	if !strings.Contains(formalSys, "[后台隐式预研成果") || !strings.Contains(formalSys, obsLLM.speakerBPrepText) {
		t.Fatalf("expected speaker B formal prompt to include its implicit pre-processing findings, got: %s", formalSys)
	}

	finalB, err := env.msgRepo.GetByID(ctx, msgB.ID)
	if err != nil {
		t.Fatalf("get final msgB: %v", err)
	}
	if finalB.Status != domain.MessageStatusCompleted {
		t.Fatalf("expected speaker B final status completed, got %s", finalB.Status)
	}
}
