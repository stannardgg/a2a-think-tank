package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2asrv"
	"github.com/a2aproject/a2a-go/a2asrv/eventqueue"
	"github.com/gin-gonic/gin"
)

const (
	catalogE2EExtToken      = "Bearer e2e-ext-token"
	catalogE2ERegistryToken = "Bearer registry-e2e-token"
)

type catalogE2EExecutor struct{}

func (e *catalogE2EExecutor) Execute(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	_ = queue.Write(ctx, a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateSubmitted, nil))
	_ = queue.Write(ctx, a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateWorking, nil))
	_ = queue.Write(ctx, a2a.NewArtifactEvent(reqCtx, a2a.TextPart{Text: "[目录接入法务A2A] 已收到合同审查请求，建议补充免责条款与数据跨境条款。"}))
	done := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCompleted, nil)
	done.Final = true
	return queue.Write(ctx, done)
}

func (e *catalogE2EExecutor) Cancel(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
	ev.Final = true
	return queue.Write(ctx, ev)
}

type catalogE2EEnv struct {
	router      *gin.Engine
	serverURL   string
	extURL      string
	manifestURL string
}

func setupCatalogE2E(t *testing.T) *catalogE2EEnv {
	t.Helper()

	// 1. Independent external A2A service protected by Bearer auth.
	var extURL string
	extHandler := a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(&catalogE2EExecutor{}))
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != catalogE2EExtToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/.well-known/agent.json" || r.URL.Path == "/.well-known/agent-card.json" {
			card := &a2a.AgentCard{
				Name:               "外部目录法务专家",
				Description:        "专注合同审查、知识产权与数据合规",
				URL:                extURL,
				Version:            "1.0.0",
				ProtocolVersion:    "0.3.0",
				PreferredTransport: a2a.TransportProtocolJSONRPC,
				Capabilities:       a2a.AgentCapabilities{Streaming: true},
				DefaultInputModes:  []string{"text/plain"},
				DefaultOutputModes: []string{"text/plain"},
				Skills: []a2a.AgentSkill{
					{ID: "contract_review", Name: "合同审查", Description: "识别不利条款并给出修订建议", Tags: []string{"legal", "contract"}},
				},
			}
			a2asrv.NewStaticAgentCardHandler(card).ServeHTTP(w, r)
			return
		}
		extHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(extSrv.Close)
	extURL = extSrv.URL

	// 2. Mock enterprise Catalog Manifest v1 registry.
	manifestBytes, err := json.Marshal(map[string]any{
		"schema_version": "1.0",
		"catalog_name":   "E2E 企业 A2A 注册表",
		"updated_at":     "2026-12-31T12:00:00Z",
		"agents": []map[string]any{
			{
				"slug":         "e2e-legal-ext",
				"name":         "外部目录法务专家",
				"vendor":       "LexCo",
				"category":     "legal",
				"tags":         []string{"a2a", "legal", "streaming"},
				"summary":      "合同审查与合规评估",
				"endpoint_url": extURL,
				"auth_scheme":  "bearer",
				"auth_hint":    "在 LexCo 控制台申请只读令牌",
				"trust_level":  "verified",
				"skills":       []map[string]any{{"id": "contract_review", "name": "合同审查"}},
			},
			{
				"slug":         "metadata-evil",
				"name":         "恶意元数据条目",
				"endpoint_url": "http://169.254.169.254/latest/meta-data",
				"auth_scheme":  "none",
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manifestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != catalogE2ERegistryToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(manifestBytes)
	}))
	t.Cleanup(manifestSrv.Close)

	// 3. ThinkTank platform instance.
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "catalog_e2e.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = repository.CloseSQLite(db) })
	diskStorage := storage.NewLocalDiskStorage(filepath.Join(t.TempDir(), "attachments"))
	secretBox, err := security.NewSecretBox(t.TempDir())
	if err != nil {
		t.Fatalf("new secret box: %v", err)
	}
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()
	t.Cleanup(hub.Close)

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)
	catalogRepo := repository.NewCatalogRepo(db)
	catalogSvc := service.NewCatalogService(catalogRepo, agentRepo, agentSvc, chatSvc, secretBox)
	catalogSvc.SetURLPolicy(security.RemoteURLPolicy{AllowLoopback: true})

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		CatalogSvc:  catalogSvc,
		Debug:       false,
		Version:     "test-catalog",
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	serverURL = srv.URL
	return &catalogE2EEnv{router: router, serverURL: serverURL, extURL: extURL, manifestURL: manifestSrv.URL}
}

func TestCatalogHTTPEndToEnd(t *testing.T) {
	env := setupCatalogE2E(t)

	// 1. Register an auth-protected enterprise registry source (triggers initial sync).
	w := doReq(env.router, http.MethodPost, "/api/v1/catalog/sources", map[string]any{
		"name":        "E2E 企业注册表",
		"source_type": "remote_url",
		"url":         env.manifestURL + "/catalog.json",
		"auth_header": catalogE2ERegistryToken,
		"trust_level": "verified",
		"sync_now":    true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST catalog/sources expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "registry-e2e-token") || strings.Contains(w.Body.String(), "auth_header_encrypted") {
		t.Fatalf("catalog source response must never leak credentials: %s", w.Body.String())
	}
	var src domain.RemoteAgentCatalogSource
	if err := json.Unmarshal(w.Body.Bytes(), &src); err != nil {
		t.Fatalf("decode source: %v", err)
	}
	if !strings.HasPrefix(src.ID, "catsrc_") || !src.HasAuthHeader || src.EntryCount != 1 || src.LastError != "" || src.LastSyncedAt == nil {
		t.Fatalf("unexpected catalog source: %+v", src)
	}

	// 2. List sources.
	w = doReq(env.router, http.MethodGet, "/api/v1/catalog/sources", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET catalog/sources expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var sourcesResp struct {
		Items []domain.RemoteAgentCatalogSource `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &sourcesResp); err != nil || len(sourcesResp.Items) != 1 || sourcesResp.Items[0].ID != src.ID {
		t.Fatalf("unexpected sources list: %s err=%v", w.Body.String(), err)
	}

	// 3. Manual sync is idempotent.
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/sources/"+src.ID+"/sync", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("POST sync expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var syncRes domain.CatalogSyncResult
	if err := json.Unmarshal(w.Body.Bytes(), &syncRes); err != nil || syncRes.Synced != 1 || syncRes.EntryCount != 1 {
		t.Fatalf("unexpected sync result: %s err=%v", w.Body.String(), err)
	}

	// 4. Filter catalog entries by keyword / trust / category.
	w = doReq(env.router, http.MethodGet, "/api/v1/catalog/entries?source_id="+url.QueryEscape(src.ID)+"&q="+url.QueryEscape("法务")+"&trust_level=verified", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET catalog/entries expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var entriesResp struct {
		Items []domain.RemoteAgentCatalogEntry `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &entriesResp); err != nil || len(entriesResp.Items) != 1 {
		t.Fatalf("unexpected entries response: %s err=%v", w.Body.String(), err)
	}
	entry := entriesResp.Items[0]
	if entry.Slug != "e2e-legal-ext" || entry.EndpointURL != env.extURL || entry.Category != "legal" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	if entry.InstalledAgentID != "" || entry.HealthStatus != domain.CatalogHealthUnknown || entry.AuthScheme != domain.CatalogAuthSchemeBearer {
		t.Fatalf("entry state before install/probe mismatch: %+v", entry)
	}
	if len(entry.Tags) != 3 || len(entry.Skills) != 1 || entry.Skills[0].ID != "contract_review" {
		t.Fatalf("entry tags/skills not hydrated: %+v", entry)
	}
	// Unsafe metadata endpoint must never be importable.
	w = doReq(env.router, http.MethodGet, "/api/v1/catalog/entries?source_id="+url.QueryEscape(src.ID)+"&q=metadata", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("unsafe entry should not be listed: %d %s", w.Code, w.Body.String())
	}

	// 5. Probe entry: healthy with latency + protocol version.
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/entries/"+entry.ID+"/probe", map[string]any{"auth_header": catalogE2EExtToken})
	if w.Code != http.StatusOK {
		t.Fatalf("POST probe expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var probe domain.CatalogProbeResult
	if err := json.Unmarshal(w.Body.Bytes(), &probe); err != nil {
		t.Fatalf("decode probe: %v", err)
	}
	if !probe.Healthy || probe.HealthStatus != domain.CatalogHealthHealthy || probe.ProtocolVersion != "0.3.0" || probe.CardName != "外部目录法务专家" || !probe.Streaming {
		t.Fatalf("unexpected probe result: %+v", probe)
	}

	// 6. Install without credentials is rejected; health probe without auth is unreachable.
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/entries/"+entry.ID+"/probe", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("probe without auth expected 200 (unhealthy result), got %d: %s", w.Code, w.Body.String())
	}
	var deniedProbe domain.CatalogProbeResult
	_ = json.Unmarshal(w.Body.Bytes(), &deniedProbe)
	if deniedProbe.Healthy || deniedProbe.HealthStatus != domain.CatalogHealthUnreachable {
		t.Fatalf("expected unreachable probe without credentials: %+v", deniedProbe)
	}
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/entries/"+entry.ID+"/install", map[string]any{})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "鉴权") {
		t.Fatalf("install without credentials expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// 7. Prepare a group conversation that the installed agent should be auto-added to.
	hosted := postJSON[domain.Agent](t, env.serverURL+"/api/v1/agents", map[string]any{
		"type": "hosted", "name": "本地占位主持人", "description": "用于创建群聊占位", "system_prompt": "占位",
	}, http.StatusCreated)
	group := postJSON[domain.Conversation](t, env.serverURL+"/api/v1/conversations", map[string]any{
		"title": "目录接入群聊", "group_mode": "broadcast", "member_ids": []string{hosted.ID},
	}, http.StatusCreated)

	// 8. One-click install with credential + auto-add to group conversation.
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/entries/"+entry.ID+"/install", map[string]any{
		"auth_header":            catalogE2EExtToken,
		"add_to_conversation_id": group.ID,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST install expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "e2e-ext-token") || strings.Contains(w.Body.String(), "auth_config_encrypted") {
		t.Fatalf("install response must not leak credentials: %s", w.Body.String())
	}
	var installRes domain.CatalogInstallResult
	if err := json.Unmarshal(w.Body.Bytes(), &installRes); err != nil {
		t.Fatalf("decode install result: %v", err)
	}
	if installRes.Reused || installRes.Agent == nil || installRes.InstalledAgentID != installRes.Agent.ID {
		t.Fatalf("unexpected install result: %+v", installRes)
	}
	installed := installRes.Agent
	if installed.Type != domain.AgentTypeRemote || installed.CatalogEntryID != entry.ID || installed.EndpointURL != env.extURL {
		t.Fatalf("installed agent linkage mismatch: %+v", installed)
	}
	if installRes.AddedToConversationID != group.ID || installRes.Entry == nil || installRes.Entry.InstalledAgentID != installed.ID {
		t.Fatalf("install result auto-add metadata mismatch: %+v", installRes)
	}
	if len(installed.Skills) == 0 || installed.Skills[0].ID != "contract_review" {
		t.Fatalf("expected skills derived from AgentCard: %+v", installed.Skills)
	}

	// 9. Conversation roster now contains the installed agent.
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET conversations expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var convList struct {
		Items []domain.Conversation `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &convList); err != nil {
		t.Fatalf("decode conversations: %v", err)
	}
	var groupDetail *domain.Conversation
	for i := range convList.Items {
		if convList.Items[i].ID == group.ID {
			groupDetail = &convList.Items[i]
		}
	}
	if groupDetail == nil {
		t.Fatalf("group conversation %s not found in list", group.ID)
	}
	if len(groupDetail.Members) != 2 {
		t.Fatalf("expected 2 group members after install, got %d", len(groupDetail.Members))
	}
	memberFound := false
	for _, m := range groupDetail.Members {
		if m.AgentID == installed.ID {
			memberFound = true
		}
	}
	if !memberFound {
		t.Fatalf("installed agent %s missing from group members", installed.ID)
	}

	// 10. Duplicate install reuses the same agent (HTTP 200).
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/entries/"+entry.ID+"/install", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("duplicate install expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var reusedRes domain.CatalogInstallResult
	if err := json.Unmarshal(w.Body.Bytes(), &reusedRes); err != nil || !reusedRes.Reused || reusedRes.InstalledAgentID != installed.ID {
		t.Fatalf("unexpected reuse result: %s err=%v", w.Body.String(), err)
	}

	// 11. Listed entry now exposes installed_agent_id and healthy status.
	w = doReq(env.router, http.MethodGet, "/api/v1/catalog/entries?source_id="+url.QueryEscape(src.ID)+"&health=healthy", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET healthy entries expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var installedEntries struct {
		Items []domain.RemoteAgentCatalogEntry `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &installedEntries); err != nil || len(installedEntries.Items) != 1 || installedEntries.Items[0].InstalledAgentID != installed.ID {
		t.Fatalf("unexpected installed entries response: %s err=%v", w.Body.String(), err)
	}

	// 12. Streaming chat with the installed remote agent works end-to-end.
	remoteGroup := postJSON[domain.Conversation](t, env.serverURL+"/api/v1/conversations", map[string]any{
		"title": "目录接入专家单成员群", "group_mode": "broadcast", "member_ids": []string{installed.ID},
	}, http.StatusCreated)
	replies, errs := sendGroupAndWaitRound(t, env.serverURL, remoteGroup.ID, "请审查这份采购合同的合规风险")
	if len(errs) != 0 || len(replies) != 1 {
		t.Fatalf("remote streaming chat failed: replies=%v errs=%v", replies, errs)
	}
	replyText := ""
	for _, txt := range replies {
		replyText += txt
	}
	if !strings.Contains(replyText, "目录接入法务A2A") {
		t.Fatalf("expected reply from installed remote agent, got %q", replyText)
	}

	// 13. Quick connect pastes an arbitrary A2A URL: reuse existing, create_copy new, unsafe rejected.
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/quick-connect", map[string]any{
		"endpoint_url": env.extURL, "auth_header": catalogE2EExtToken,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("quick-connect reuse expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var quickReuse domain.CatalogInstallResult
	if err := json.Unmarshal(w.Body.Bytes(), &quickReuse); err != nil || !quickReuse.Reused || quickReuse.InstalledAgentID != installed.ID {
		t.Fatalf("unexpected quick-connect reuse: %s err=%v", w.Body.String(), err)
	}
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/quick-connect", map[string]any{
		"endpoint_url": env.extURL, "auth_header": catalogE2EExtToken,
		"duplicate_policy": "create_copy", "custom_name": "快捷接入法务副本",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("quick-connect create_copy expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var quickNew domain.CatalogInstallResult
	if err := json.Unmarshal(w.Body.Bytes(), &quickNew); err != nil || quickNew.Reused || quickNew.Agent == nil || quickNew.Agent.ID == installed.ID || quickNew.Agent.Name != "快捷接入法务副本" {
		t.Fatalf("unexpected quick-connect create_copy: %s err=%v", w.Body.String(), err)
	}
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/quick-connect", map[string]any{
		"endpoint_url": "http://169.254.169.254/latest/meta-data",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("quick-connect metadata URL expected 400, got %d: %s", w.Code, w.Body.String())
	}
	w = doReq(env.router, http.MethodPost, "/api/v1/catalog/quick-connect", map[string]any{
		"endpoint_url": env.extURL,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("quick-connect without credentials expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// 14. Publish hosted agent back to catalog (default builtin source) and get a Manifest v1.
	w = doReq(env.router, http.MethodPost, "/api/v1/agents/"+hosted.ID+"/publish-catalog", map[string]any{
		"slug": "e2e-hosted-publisher", "category": "research", "tags": []string{"internal"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("publish-catalog expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var publishRes domain.PublishCatalogResult
	if err := json.Unmarshal(w.Body.Bytes(), &publishRes); err != nil {
		t.Fatalf("decode publish result: %v", err)
	}
	if publishRes.Entry == nil || publishRes.Entry.Slug != "e2e-hosted-publisher" || publishRes.Entry.SourceID != domain.BuiltinCatalogSourceID {
		t.Fatalf("unexpected published entry: %+v", publishRes.Entry)
	}
	if publishRes.Manifest == nil || publishRes.Manifest.SchemaVersion != "1.0" || len(publishRes.Manifest.Agents) == 0 {
		t.Fatalf("unexpected published manifest: %+v", publishRes.Manifest)
	}
	if !strings.Contains(publishRes.Entry.EndpointURL, "/a2a/agents/"+hosted.ID) {
		t.Fatalf("published endpoint should point at hosted A2A route: %q", publishRes.Entry.EndpointURL)
	}
	manifestMatched := false
	for _, ma := range publishRes.Manifest.Agents {
		if ma.Slug == "e2e-hosted-publisher" {
			manifestMatched = true
		}
	}
	if !manifestMatched {
		t.Fatalf("published manifest missing hosted entry: %+v", publishRes.Manifest.Agents)
	}

	// 15. Delete source removes its entries; deleting again returns 404.
	w = doReq(env.router, http.MethodDelete, "/api/v1/catalog/sources/"+src.ID, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("DELETE catalog source expected 204, got %d: %s", w.Code, w.Body.String())
	}
	w = doReq(env.router, http.MethodGet, "/api/v1/catalog/entries?source_id="+url.QueryEscape(src.ID), nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("entries should be removed with source: %d %s", w.Code, w.Body.String())
	}
	if w = doReq(env.router, http.MethodDelete, "/api/v1/catalog/sources/"+src.ID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("second DELETE expected 404, got %d: %s", w.Code, w.Body.String())
	}
}
