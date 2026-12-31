package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/a2a/hosted"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

type timeoutThenResumeLLM struct {
	mu                 sync.Mutex
	calls              int
	receivedSysPrompts []string
}

func (l *timeoutThenResumeLLM) StreamChat(ctx context.Context, cfg domain.LLMConfig, systemPrompt string, messages []domain.LLMMessage) (<-chan domain.LLMChunk, error) {
	l.mu.Lock()
	l.calls++
	call := l.calls
	l.receivedSysPrompts = append(l.receivedSysPrompts, systemPrompt)
	l.mu.Unlock()

	ch := make(chan domain.LLMChunk, 8)
	go func() {
		defer close(ch)
		if call == 1 {
			ch <- domain.LLMChunk{Delta: "第一章：已完成核心架构拆分与数据库选型。"}
			// Stall until soft deadline fires.
			<-ctx.Done()
			ch <- domain.LLMChunk{Err: ctx.Err()}
			return
		}
		ch <- domain.LLMChunk{Delta: "第二章：已从断点无缝续接，补充高可用与灾备设计。"}
		ch <- domain.LLMChunk{Done: true}
	}()
	return ch, nil
}

func TestHostedAgentSoftTimeoutFallbackAndContinueResumeE2E(t *testing.T) {
	dir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(dir, "e2e_timeout.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = repository.CloseSQLite(db) })

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(dir, "att"))
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	cpRepo := repository.NewTaskCheckpointRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	secretBox, err := security.NewSecretBox(dir)
	if err != nil {
		t.Fatalf("secret box: %v", err)
	}

	var handler http.Handler
	inProcClient := a2acli.NewWithHTTPClient(&http.Client{
		Timeout: 0,
		Transport: &inProcessStreamingTransport{
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handler.ServeHTTP(w, r)
			}),
		},
	})

	fakeLLM := &timeoutThenResumeLLM{}
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://inprocess.local" }, inProcClient, secretBox)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	hostedSrv := hosted.NewServer(agentSvc, fakeLLM)
	pub := newRecordingPub()
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, nil, inProcClient, pub)
	chatSvc.SetCheckpointRepo(cpRepo)
	chatSvc.SetSettingRepo(settingRepo)
	hostedSrv.SetHistoryLoader(chatSvc.BuildConversationContextWithBudget)
	t.Cleanup(func() { chatSvc.Shutdown(context.Background()) })

	router := NewRouter(Dependencies{
		DB:          db,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		SettingRepo: settingRepo,
		SecretBox:   secretBox,
		Version:     "test",
	})
	hostedSrv.RegisterRoutes(router)
	handler = router

	// 1. Verify GET /api/v1/settings reports default 2-hour agent wait timeout (7200s).
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /settings expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var settingsResp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &settingsResp); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	if int(settingsResp["agent_wait_timeout_sec"].(float64)) != domain.DefaultAgentWaitTimeoutSec {
		t.Fatalf("expected default agent_wait_timeout_sec=7200, got %v", settingsResp["agent_wait_timeout_sec"])
	}

	// Override short timeout for deterministic E2E test execution.
	chatSvc.SetAgentTimeoutPolicy(140*time.Millisecond, 2*time.Second)

	ag, err := agentSvc.Create(context.Background(), service.CreateAgentInput{
		Type:         domain.AgentTypeHosted,
		Name:         "系统架构师",
		SystemPrompt: "你是资深架构师",
	})
	if err != nil {
		t.Fatalf("create hosted agent: %v", err)
	}
	conv, err := chatSvc.GetOrCreateDirectConversation(context.Background(), ag.ID)
	if err != nil {
		t.Fatalf("create direct conv: %v", err)
	}

	// 2. Send initial prompt via HTTP -> triggers hosted soft timeout fallback & saves checkpoint.
	sendJSON := func(text string) service.SendMessageResult {
		body, _ := json.Marshal(map[string]any{"text": text})
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/conversations/"+conv.ID+"/messages", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, r)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST messages expected 202, got %d: %s", rec.Code, rec.Body.String())
		}
		var out service.SendMessageResult
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal send result: %v", err)
		}
		return out
	}

	waitMsg := func(msgID string) domain.Message {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			m, err := msgRepo.GetByID(context.Background(), msgID)
			if err == nil && m.Status != domain.MessageStatusStreaming && m.Status != domain.MessageStatusPending {
				return *m
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for msg %s", msgID)
		return domain.Message{}
	}

	res1 := sendJSON("请撰写两章完整的分布式架构设计文档")
	msg1 := waitMsg(res1.AgentMessages[0].Message.ID)
	if msg1.Status != domain.MessageStatusTimedOut {
		t.Fatalf("expected hosted agent timeout status=timed_out, got %s (err=%q)", msg1.Status, msg1.ErrorMessage)
	}
	text1 := domain.ExtractPartsSearchText(msg1.PartsJSON)
	for _, want := range []string{"第一章：已完成核心架构拆分", "进度断点已自动保存", "继续"} {
		if !strings.Contains(text1, want) {
			t.Fatalf("expected fallback output to contain %q, got:\n%s", want, text1)
		}
	}

	// 3. Verify GET /api/v1/conversations/:id/checkpoints exposes the active checkpoint.
	cpRec := httptest.NewRecorder()
	router.ServeHTTP(cpRec, httptest.NewRequest(http.MethodGet, "/api/v1/conversations/"+conv.ID+"/checkpoints", nil))
	if cpRec.Code != http.StatusOK {
		t.Fatalf("GET checkpoints expected 200, got %d", cpRec.Code)
	}
	var cpList struct {
		Items []domain.TaskCheckpoint `json:"items"`
	}
	if err := json.Unmarshal(cpRec.Body.Bytes(), &cpList); err != nil {
		t.Fatalf("unmarshal checkpoints: %v", err)
	}
	if len(cpList.Items) != 1 || cpList.Items[0].OriginalPrompt != "请撰写两章完整的分布式架构设计文档" {
		t.Fatalf("unexpected active checkpoints: %+v", cpList.Items)
	}

	// 4. Send "继续" via HTTP -> resumes hosted agent from checkpoint & completes!
	res2 := sendJSON("继续")
	msg2 := waitMsg(res2.AgentMessages[0].Message.ID)
	if msg2.Status != domain.MessageStatusCompleted {
		t.Fatalf("expected resumed turn status=completed, got %s (err=%q)", msg2.Status, msg2.ErrorMessage)
	}
	text2 := domain.ExtractPartsSearchText(msg2.PartsJSON)
	if !strings.Contains(text2, "第二章：已从断点无缝续接") {
		t.Fatalf("unexpected resumed output: %q", text2)
	}

	fakeLLM.mu.Lock()
	if len(fakeLLM.receivedSysPrompts) != 2 {
		fakeLLM.mu.Unlock()
		t.Fatalf("expected 2 LLM calls, got %d", len(fakeLLM.receivedSysPrompts))
	}
	resumedSys := fakeLLM.receivedSysPrompts[1]
	fakeLLM.mu.Unlock()

	for _, want := range []string{"断点恢复模式", "请撰写两章完整的分布式架构设计文档", "第一章：已完成核心架构拆分"} {
		if !strings.Contains(resumedSys, want) {
			t.Fatalf("expected hosted resumed system prompt to contain %q, got:\n%s", want, resumedSys)
		}
	}

	// 5. Verify checkpoint list is now empty after completion.
	cpRec2 := httptest.NewRecorder()
	router.ServeHTTP(cpRec2, httptest.NewRequest(http.MethodGet, "/api/v1/conversations/"+conv.ID+"/checkpoints", nil))
	var cpList2 struct {
		Items []domain.TaskCheckpoint `json:"items"`
	}
	_ = json.Unmarshal(cpRec2.Body.Bytes(), &cpList2)
	if len(cpList2.Items) != 0 {
		t.Fatalf("expected 0 active checkpoints after resume completion, got %d", len(cpList2.Items))
	}
}
