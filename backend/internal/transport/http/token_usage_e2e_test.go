package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/a2a/hosted"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

func TestTokenUsageEndToEndChatStreamingAndDailyOverview(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "e2e_usage.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}

	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	usageRepo := repository.NewTokenUsageRepo(db)

	if err := settingRepo.SetMany(context.Background(), map[string]string{
		"llm_provider": "mock",
	}); err != nil {
		t.Fatalf("SetMany: %v", err)
	}

	pub := &recordingPub{}
	usageSvc := service.NewTokenUsageService(usageRepo, runRepo, pub)
	llmProvider := llm.NewEinoProvider(settingRepo)
	llmProvider.SetUsageRecorder(usageSvc)

	secretBox, err := security.NewSecretBox(tmpDir)
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)

	var router http.Handler
	inProcClient := a2acli.NewWithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return (&inProcessStreamingTransport{handler: router}).RoundTrip(req)
		}),
	})

	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://inproc.local" }, inProcClient, secretBox)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, inProcClient, pub)
	chatSvc.SetUsageRecorder(usageSvc)

	ginRouter := NewRouter(Dependencies{
		DB:            db,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		TokenUsageSvc: usageSvc,
		SettingRepo:   settingRepo,
		Version:       "test",
	})
	hostedSrv.RegisterRoutes(ginRouter)
	router = ginRouter

	ctx := context.Background()
	agent, err := agentSvc.Create(ctx, service.CreateAgentInput{
		Type:         domain.AgentTypeHosted,
		Name:         "Token E2E 专家",
		SystemPrompt: "你是一位严谨的技术专家。",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	conv, err := chatSvc.GetOrCreateDirectConversation(ctx, agent.ID)
	if err != nil {
		t.Fatalf("GetOrCreateDirectConversation: %v", err)
	}

	if _, err := chatSvc.SendMessage(ctx, conv.ID, "请分析一下微服务高可用架构设计的核心原则。", nil, nil); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	// Wait until message.done and token.usage events are published.
	deadline := time.Now().Add(5 * time.Second)
	var sawLive, sawCommitted, sawDone bool
	for time.Now().Before(deadline) {
		pub.mu.Lock()
		for _, ev := range pub.events {
			switch ev.Event {
			case "token.usage_live":
				sawLive = true
			case "token.usage":
				sawCommitted = true
			case "message.done":
				sawDone = true
			}
		}
		pub.mu.Unlock()
		if sawCommitted && sawDone {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !sawLive || !sawCommitted || !sawDone {
		t.Fatalf("expected live/committed token events and message.done, got live=%v committed=%v done=%v", sawLive, sawCommitted, sawDone)
	}

	// Verify /api/v1/usage/overview reflects the real-time conversation + daily consumption.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/overview?days=7", nil)
	ginRouter.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("overview status=%d body=%s", w.Code, w.Body.String())
	}
	var overview domain.TokenUsageOverview
	if err := json.Unmarshal(w.Body.Bytes(), &overview); err != nil {
		t.Fatalf("unmarshal overview: %v", err)
	}
	if overview.Today.InputTokens <= 0 || overview.Today.OutputTokens <= 0 || overview.Today.TotalTokens != overview.Today.InputTokens+overview.Today.OutputTokens {
		t.Fatalf("unexpected Today stats: %+v", overview.Today)
	}
	if len(overview.Conversations) != 1 || overview.Conversations[0].ConversationID != conv.ID {
		t.Fatalf("unexpected Conversations: %+v", overview.Conversations)
	}
	c := overview.Conversations[0]
	if c.InputTokens != overview.Today.InputTokens || c.OutputTokens != overview.Today.OutputTokens || c.TotalTokens != overview.Today.TotalTokens {
		t.Fatalf("mismatch between conversation (%+v) and today (%+v)", c, overview.Today)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
