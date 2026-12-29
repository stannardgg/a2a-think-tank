package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
	"github.com/gin-gonic/gin"
)

type validationTestEnv struct {
	router   *gin.Engine
	convRepo *repository.ConversationRepo
	msgRepo  *repository.MessageRepo
	agentSvc *service.AgentService
	chatSvc  *service.ChatService
}

func setupValidationEnv(t *testing.T) *validationTestEnv {
	t.Helper()
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "validation.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	execRepo := repository.NewToolExecutionRepo(db)
	qaRunRepo := repository.NewQARunRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()

	secretBox, _ := security.NewSecretBox(tmpDir)
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://127.0.0.1:1" }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)
	harnessRunner := harness.NewRunner(harness.NewRegistry(), harness.NewApprovalManager(), execRepo, llmProvider, nil)
	qaGov := service.NewQAGovernanceService(settingRepo, qaRunRepo, execRepo, agentSvc, a2aClient, hub, tmpDir)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:            db,
		Hub:           hub,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		HarnessRunner: harnessRunner,
		QAGovernance:  qaGov,
		SettingRepo:   settingRepo,
	})

	return &validationTestEnv{
		router:   router,
		convRepo: convRepo,
		msgRepo:  msgRepo,
		agentSvc: agentSvc,
		chatSvc:  chatSvc,
	}
}

func doReq(router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestPaginationContractAndLimits(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	agent, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "分页测试专家",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "test",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conv, err := env.chatSvc.GetOrCreateDirectConversation(ctx, agent.ID)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	// Seed 6 messages in the conversation
	base := time.Now().Add(-10 * time.Minute)
	for i := 0; i < 6; i++ {
		if err := env.msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("msg_seed_%d", i),
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeUser,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":"m%d"}]`, i),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("seed message %d: %v", i, err)
		}
	}

	// 1. Valid pagination on /messages
	w := doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?limit=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for limit=1, got %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []domain.Message `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].ID != "msg_seed_0" {
		t.Fatalf("expected 1 message (msg_seed_0), got %d", len(listResp.Items))
	}

	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?limit=2&offset=2", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for limit=2&offset=2, got %d: %s", w.Code, w.Body.String())
	}
	listResp.Items = nil
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Items) != 2 || listResp.Items[0].ID != "msg_seed_2" {
		t.Fatalf("expected 2 messages starting at msg_seed_2, got %+v", listResp.Items)
	}

	// 2. Invalid pagination values must return 400 uniformly across /messages, /runs, /memories, /harness/executions, /qa/runs
	invalidLimitQueries := []string{
		"limit=abc",
		"limit=-5",
		"limit=0",
		"limit=",
		"limit=201",
		"limit=999999999",
	}
	limitEndpoints := []string{
		"/api/v1/conversations/" + conv.ID + "/messages",
		"/api/v1/conversations/" + conv.ID + "/runs",
		"/api/v1/memories",
		"/api/v1/harness/executions",
		"/api/v1/qa/runs",
	}
	for _, ep := range limitEndpoints {
		for _, q := range invalidLimitQueries {
			w := doReq(env.router, http.MethodGet, ep+"?"+q, nil)
			if w.Code != http.StatusBadRequest {
				t.Errorf("GET %s?%s: expected 400, got %d (%s)", ep, q, w.Code, w.Body.String())
			}
		}
		// Boundary max limit (200) must succeed
		w := doReq(env.router, http.MethodGet, ep+"?limit=200", nil)
		if w.Code != http.StatusOK {
			t.Errorf("GET %s?limit=200: expected 200, got %d (%s)", ep, w.Code, w.Body.String())
		}
	}

	// 3. Invalid offset values on /messages must return 400
	for _, q := range []string{"offset=-1", "offset=abc", "offset="} {
		w := doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?"+q, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("GET /messages?%s: expected 400, got %d (%s)", q, w.Code, w.Body.String())
		}
	}
}

func TestGhostResourceReturns404(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	ghostID := "conv_does_not_exist"
	checks := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/conversations/" + ghostID + "/messages", nil},
		{http.MethodGet, "/api/v1/conversations/" + ghostID + "/runs", nil},
		{http.MethodGet, "/api/v1/conversations/" + ghostID + "/harness-mode", nil},
		{http.MethodPut, "/api/v1/conversations/" + ghostID + "/harness-mode", map[string]any{"session_auto_approve": true}},
		{http.MethodPost, "/api/v1/conversations/" + ghostID + "/cancel-all", nil},
		{http.MethodPost, "/api/v1/conversations/" + ghostID + "/messages", map[string]any{"text": "hi"}},
		{http.MethodDelete, "/api/v1/conversations/" + ghostID, nil},
	}
	for _, tc := range checks {
		w := doReq(env.router, tc.method, tc.path, tc.body)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s %s: expected 404 for nonexistent conversation, got %d (%s)", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Existing empty conversation returns 200 {"items":[]}, and after deletion returns 404
	agent, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "空会话测试专家",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "test",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conv, err := env.chatSvc.GetOrCreateDirectConversation(ctx, agent.ID)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	w := doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for existing empty conversation, got %d: %s", w.Code, w.Body.String())
	}

	w = doReq(env.router, http.MethodDelete, "/api/v1/conversations/"+conv.ID, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 when deleting existing conversation, got %d: %s", w.Code, w.Body.String())
	}

	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after conversation deleted, got %d: %s", w.Code, w.Body.String())
	}
}

func TestMessageTextLengthLimit(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	agent, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "长度校验专家",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "test",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conv, err := env.chatSvc.GetOrCreateDirectConversation(ctx, agent.ID)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	// 100k chars must be rejected with 400
	w := doReq(env.router, http.MethodPost, "/api/v1/conversations/"+conv.ID+"/messages", map[string]any{
		"text": strings.Repeat("a", 100000),
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for 100k-char message, got %d: %s", w.Code, w.Body.String())
	}

	// MaxMessageTextRunes + 1 must be rejected with 400
	w = doReq(env.router, http.MethodPost, "/api/v1/conversations/"+conv.ID+"/messages", map[string]any{
		"text": strings.Repeat("中", domain.MaxMessageTextRunes+1),
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for %d-rune message, got %d: %s", domain.MaxMessageTextRunes+1, w.Code, w.Body.String())
	}
}
