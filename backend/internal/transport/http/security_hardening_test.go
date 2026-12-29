package http_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
)

func TestBranchConversationOver200Messages(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	agent, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "长对话分支专家",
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

	const total = 260
	base := time.Now().Add(-time.Hour)
	for i := 0; i < total; i++ {
		if err := env.msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("msg_branch_%03d", i),
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeUser,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":"message %d"}]`, i),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("create message %d: %v", i, err)
		}
	}

	targetID := fmt.Sprintf("msg_branch_%03d", 239) // 240th message, beyond the old 200-message window
	branched, err := env.chatSvc.BranchConversation(ctx, conv.ID, service.BranchConversationInput{MessageID: targetID})
	if err != nil {
		t.Fatalf("branch conversation: %v", err)
	}
	count, err := env.msgRepo.CountByConversation(ctx, branched.ID)
	if err != nil {
		t.Fatalf("count branched messages: %v", err)
	}
	if count != 240 {
		t.Fatalf("expected 240 branched messages up to target, got %d", count)
	}
}

func TestHostedA2AAuthAndSettingsEncryption(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "hardening.db"), false)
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
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()

	secretBox, err := security.NewSecretBox(tmpDir)
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://127.0.0.1:1" }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	llmProvider.SetSecretBox(secretBox)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider)

	const token = "local-auth-token-for-hardening-test"
	agentSvc.SetLocalAuthToken(token)
	hostedSrv.SetAuthToken(token)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		SecretBox:   secretBox,
		AuthToken:   token,
		Debug:       true,
	})
	hostedSrv.RegisterRoutes(router)
	srv := httptest.NewServer(router)
	defer srv.Close()

	ctx := context.Background()
	agent, err := agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "托管安全专家",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "test",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	// 1. Hosted JSON-RPC execution without token must be rejected with 401.
	body := `{"jsonrpc":"2.0","id":"1","method":"tasks/get","params":{"id":"nonexistent"}}`
	resp, err := http.Post(srv.URL+"/a2a/agents/"+agent.ID, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post hosted endpoint: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated hosted A2A call, got %d", resp.StatusCode)
	}

	// 2. With Bearer token it passes auth middleware (not 401).
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/a2a/agents/"+agent.ID, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post hosted endpoint with auth: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("expected authenticated hosted A2A call to pass auth, got 401")
	}

	// 3. Agent Card discovery remains publicly readable.
	cardResp, err := http.Get(srv.URL + "/a2a/agents/" + agent.ID + "/.well-known/agent.json")
	if err != nil {
		t.Fatalf("get agent card: %v", err)
	}
	_ = cardResp.Body.Close()
	if cardResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for agent card discovery, got %d", cardResp.StatusCode)
	}

	// 4. Query-string token is only accepted on /api/v1/ws, not arbitrary API endpoints.
	qResp, err := http.Get(srv.URL + "/api/v1/settings?token=" + token)
	if err != nil {
		t.Fatalf("get settings with query token: %v", err)
	}
	_ = qResp.Body.Close()
	if qResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for query token on non-ws endpoint, got %d", qResp.StatusCode)
	}

	// 5. Global llm_api_key is encrypted at rest and decrypted transparently by the provider.
	putReq, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/settings",
		strings.NewReader(`{"llm_api_key":"sk-super-secret-123"}`))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("Authorization", "Bearer "+token)
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("put settings: %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 updating settings, got %d", putResp.StatusCode)
	}
	all, err := settingRepo.GetAll(ctx)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	stored := all["llm_api_key"]
	if stored == "sk-super-secret-123" || !strings.HasPrefix(stored, "enc:v1:") {
		t.Fatalf("expected encrypted llm_api_key at rest, got %q", stored)
	}
	_, _, apiKey, _ := llmProvider.ResolveConfig(ctx, domain.LLMConfig{})
	if apiKey != "sk-super-secret-123" {
		t.Fatalf("expected provider to decrypt global api key, got %q", apiKey)
	}
}

func TestLegacyPlaintextAPIKeyStillReadable(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "legacy.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}
	settingRepo := repository.NewSettingRepo(db)
	if err := settingRepo.SetMany(context.Background(), map[string]string{
		"llm_provider": "deepseek",
		"llm_api_key":  "sk-legacy-plaintext",
	}); err != nil {
		t.Fatalf("SetMany: %v", err)
	}
	secretBox, _ := security.NewSecretBox(tmpDir)
	provider := llm.NewEinoProvider(settingRepo)
	provider.SetSecretBox(secretBox)
	_, _, apiKey, _ := provider.ResolveConfig(context.Background(), domain.LLMConfig{})
	if apiKey != "sk-legacy-plaintext" {
		t.Fatalf("expected legacy plaintext key to remain readable, got %q", apiKey)
	}
}
