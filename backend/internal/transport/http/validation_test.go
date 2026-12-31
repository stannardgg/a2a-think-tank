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
	memorySvc.SetSettingRepo(settingRepo)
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

	// 100k chars is within the raised 200k rune limit and must be accepted.
	bigBody := `{"text":"` + strings.Repeat("a", 100000) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/conversations/"+conv.ID+"/messages", strings.NewReader(bigBody))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "192.0.2.1:1234"
	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, req)
	if w.Code == http.StatusBadRequest {
		t.Fatalf("expected 100k-char message to be accepted under 200k limit, got 400: %s", w.Body.String())
	}

	// MaxMessageTextRunes + 1 must be rejected with 400
	w = doReq(env.router, http.MethodPost, "/api/v1/conversations/"+conv.ID+"/messages", map[string]any{
		"text": strings.Repeat("中", domain.MaxMessageTextRunes+1),
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for %d-rune message, got %d: %s", domain.MaxMessageTextRunes+1, w.Code, w.Body.String())
	}
}

func TestCORSAndLocalAuthHardening(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "sec.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()
	const token = "super-secret-local-token-123456"

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		SettingRepo: settingRepo,
		AuthToken:   token,
	})

	// 1. Health endpoint remains accessible without auth token
	w := doReq(router, http.MethodGet, "/api/v1/health", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for /health without token, got %d", w.Code)
	}

	// 2. Protected API rejects missing or wrong token with 401
	w = doReq(router, http.MethodGet, "/api/v1/settings", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d: %s", w.Code, w.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", w.Code)
	}

	// 3. Valid Bearer token succeeds
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid Bearer token, got %d: %s", w.Code, w.Body.String())
	}

	// 4. External Origin is blocked with 403 and no wildcard ACAO header is returned
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for external Origin, got %d", w.Code)
	}
	if acao := w.Header().Get("Access-Control-Allow-Origin"); acao != "" {
		t.Fatalf("expected empty ACAO for blocked Origin, got %q", acao)
	}

	// 5. Loopback Origin is allowed and echoed (never "*")
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback Origin, got %d", w.Code)
	}
	if acao := w.Header().Get("Access-Control-Allow-Origin"); acao != "http://127.0.0.1:5173" {
		t.Fatalf("expected echoed loopback ACAO, got %q", acao)
	}
}

func TestBranchConversationFromMessage(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	agentA, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "架构专家A",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "A",
	})
	if err != nil {
		t.Fatalf("create agentA: %v", err)
	}
	agentB, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "安全专家B",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "B",
	})
	if err != nil {
		t.Fatalf("create agentB: %v", err)
	}

	group, err := env.chatSvc.CreateGroupConversation(ctx, service.CreateGroupInput{
		Title:     "评审群",
		GroupMode: domain.GroupModeBroadcast,
		MemberIDs: []string{agentA.ID, agentB.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	base := time.Now().Add(-5 * time.Minute)
	m1 := &domain.Message{
		ID:             "msg_grp_1",
		ConversationID: group.ID,
		SenderType:     domain.SenderTypeUser,
		PartsJSON:      `[{"kind":"text","text":"请评估这个方案"}]`,
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      base,
	}
	m2 := &domain.Message{
		ID:             "msg_grp_2",
		ConversationID: group.ID,
		SenderType:     domain.SenderTypeAgent,
		SenderAgentID:  &agentB.ID,
		PartsJSON:      `[{"kind":"text","text":"安全方面建议增加鉴权"}]`,
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      base.Add(time.Second),
	}
	m3 := &domain.Message{
		ID:             "msg_grp_3",
		ConversationID: group.ID,
		SenderType:     domain.SenderTypeAgent,
		SenderAgentID:  &agentA.ID,
		PartsJSON:      `[{"kind":"text","text":"后续补充消息"}]`,
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      base.Add(2 * time.Second),
	}
	for _, m := range []*domain.Message{m1, m2, m3} {
		if err := env.msgRepo.Create(ctx, m); err != nil {
			t.Fatalf("seed msg %s: %v", m.ID, err)
		}
	}

	// Branch from agentB's message in group chat -> creates a direct (private) conversation with agentB containing m1 & m2 only.
	w := doReq(env.router, http.MethodPost, "/api/v1/conversations/"+group.ID+"/branch", map[string]any{
		"message_id": m2.ID,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for branch, got %d: %s", w.Code, w.Body.String())
	}
	var branched domain.Conversation
	if err := json.Unmarshal(w.Body.Bytes(), &branched); err != nil {
		t.Fatalf("unmarshal branched conv: %v", err)
	}
	if branched.Type != domain.ConversationTypeDirect {
		t.Fatalf("expected direct conversation type, got %q", branched.Type)
	}
	if len(branched.Members) != 1 || branched.Members[0].AgentID != agentB.ID {
		t.Fatalf("expected single member agentB (%s), got %+v", agentB.ID, branched.Members)
	}

	// Verify branched conversation has exactly 2 messages (m1 and m2, NOT m3).
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+branched.ID+"/messages", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for branched messages, got %d", w.Code)
	}
	var msgList struct {
		Items []domain.Message `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &msgList)
	if len(msgList.Items) != 2 {
		t.Fatalf("expected 2 copied messages in branch, got %d", len(msgList.Items))
	}

	// Nonexistent conversation or message returns 404
	w = doReq(env.router, http.MethodPost, "/api/v1/conversations/conv_missing/branch", map[string]any{"message_id": m2.ID})
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing conv, got %d", w.Code)
	}
	w = doReq(env.router, http.MethodPost, "/api/v1/conversations/"+group.ID+"/branch", map[string]any{"message_id": "msg_missing"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing msg, got %d", w.Code)
	}
}

func TestSettingsContextBudgetDefaultsAndClamping(t *testing.T) {
	env := setupValidationEnv(t)

	getSettings := func() map[string]any {
		w := doReq(env.router, http.MethodGet, "/api/v1/settings", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /settings expected 200, got %d: %s", w.Code, w.Body.String())
		}
		var resp map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode settings: %v", err)
		}
		return resp
	}
	asInt := func(m map[string]any, key string) int {
		v, ok := m[key].(float64)
		if !ok {
			t.Fatalf("missing numeric key %s in %+v", key, m)
		}
		return int(v)
	}

	// Defaults must expose the 300K baseline.
	def := getSettings()
	if asInt(def, "context_max_tokens") != 300000 {
		t.Fatalf("expected default context_max_tokens=300000, got %v", def["context_max_tokens"])
	}
	if asInt(def, "context_summary_threshold") != 160 || asInt(def, "context_char_threshold") != 500000 || asInt(def, "context_keep_recent_window") != 40 {
		t.Fatalf("unexpected default context policy: %+v", def)
	}

	// Upper out-of-range values are clamped.
	w := doReq(env.router, http.MethodPut, "/api/v1/settings", map[string]string{
		"context_max_tokens":         "999999999",
		"context_summary_threshold":  "5000",
		"context_char_threshold":     "999999999",
		"context_keep_recent_window": "9999",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /settings expected 200, got %d: %s", w.Code, w.Body.String())
	}
	hi := getSettings()
	if asInt(hi, "context_max_tokens") != domain.MaxContextMaxTokens || asInt(hi, "context_summary_threshold") != 1000 ||
		asInt(hi, "context_char_threshold") != domain.MaxContextMaxTokens || asInt(hi, "context_keep_recent_window") != 400 {
		t.Fatalf("expected upper clamping, got %+v", hi)
	}

	// Lower out-of-range values are clamped.
	w = doReq(env.router, http.MethodPut, "/api/v1/settings", map[string]string{
		"context_max_tokens":         "1000",
		"context_summary_threshold":  "1",
		"context_char_threshold":     "0",
		"context_keep_recent_window": "1",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /settings lower bounds expected 200, got %d: %s", w.Code, w.Body.String())
	}
	lo := getSettings()
	if asInt(lo, "context_max_tokens") != domain.MinContextMaxTokens || asInt(lo, "context_summary_threshold") != 4 ||
		asInt(lo, "context_char_threshold") != 2000 || asInt(lo, "context_keep_recent_window") != 2 {
		t.Fatalf("expected lower clamping, got %+v", lo)
	}

	// Non-integer context values are rejected.
	w = doReq(env.router, http.MethodPut, "/api/v1/settings", map[string]string{"context_max_tokens": "abc"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-integer context_max_tokens, got %d", w.Code)
	}
}
