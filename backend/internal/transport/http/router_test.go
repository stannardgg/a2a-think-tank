package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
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
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2asrv"
	"github.com/a2aproject/a2a-go/a2asrv/eventqueue"
	"github.com/gorilla/websocket"
)

func TestPhase1And2EndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "test.db")
	db, err := repository.OpenSQLite(dbPath, false)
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

	var serverURL string
	secretBox, _ := security.NewSecretBox(tmpDir)
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	memorySvc.SummaryThreshold = 4
	memorySvc.KeepRecentWindow = 2

	hostedSrv := hosted.NewServer(agentSvc, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		Debug:       false,
		Version:     "test-phase2",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	// 1. Configure mock provider
	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{
		"llm_provider": "mock",
	}, http.StatusOK)

	// 2. Create 1 multimodal agent & 1 text-only agent
	visionAgent := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":          "hosted",
		"name":          "视觉架构师",
		"description":   "支持架构图评审",
		"system_prompt": "你是一位资深架构师。",
		"input_modes":   []string{"text/plain", "image/*"},
	}, http.StatusCreated)

	textOnlyAgent := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":          "hosted",
		"name":          "纯文本顾问",
		"description":   "仅支持文本",
		"system_prompt": "你是一位文本顾问。",
		"input_modes":   []string{"text/plain"},
	}, http.StatusCreated)

	// Verify A2A Agent Card includes image/* for visionAgent
	cardResp, err := http.Get(srv.URL + "/a2a/agents/" + visionAgent.ID + "/.well-known/agent.json")
	if err != nil || cardResp.StatusCode != http.StatusOK {
		t.Fatalf("GET agent card failed: %v", err)
	}
	var card a2a.AgentCard
	_ = json.NewDecoder(cardResp.Body).Decode(&card)
	_ = cardResp.Body.Close()
	if len(card.DefaultInputModes) < 2 {
		t.Fatalf("expected multimodal inputModes in AgentCard, got %v", card.DefaultInputModes)
	}

	// 3. Upload a fake PNG image attachment
	fakePNG := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x01, 0x02}
	att := uploadFile(t, srv.URL+"/api/v1/attachments", "arch.png", fakePNG)
	if att.ID == "" || att.MimeType != "image/png" {
		t.Fatalf("unexpected attachment: %+v", att)
	}

	// Verify content download
	dlResp, err := http.Get(srv.URL + "/api/v1/attachments/" + att.ID + "/content")
	if err != nil || dlResp.StatusCode != http.StatusOK {
		t.Fatalf("download attachment failed: %v", err)
	}
	gotBytes, _ := io.ReadAll(dlResp.Body)
	_ = dlResp.Body.Close()
	if !bytes.Equal(gotBytes, fakePNG) {
		t.Fatalf("downloaded attachment bytes mismatch")
	}

	// 4. Sending image to text-only agent MUST be rejected (400)
	textConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": textOnlyAgent.ID,
	}, http.StatusOK)
	postRawExpectStatus(t, srv.URL+"/api/v1/conversations/"+textConv.ID+"/messages", map[string]any{
		"text":           "帮我看图",
		"attachment_ids": []string{att.ID},
	}, http.StatusBadRequest)

	// 5. Send image + memory trigger to visionAgent -> verify multimodal + long-term memory extraction
	visionConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": visionAgent.ID,
	}, http.StatusOK)

	reply1 := sendAndWaitStream(t, srv.URL, visionConv.ID, "记住：我的后端技术栈偏好 Go + SQLite，请评审这张架构图", []string{att.ID})
	if !strings.Contains(reply1, "arch.png") {
		t.Fatalf("expected multimodal reply to mention arch.png, got: %q", reply1)
	}

	// Wait briefly for async background memory extraction
	time.Sleep(150 * time.Millisecond)

	// 6. Verify long-term memory was extracted and is recalled in a DIFFERENT conversation (textConv)
	memListResp, err := http.Get(srv.URL + "/api/v1/memories?q=SQLite")
	if err != nil || memListResp.StatusCode != http.StatusOK {
		t.Fatalf("list memories failed: %v", err)
	}
	var memList struct {
		Items []domain.Memory `json:"items"`
	}
	_ = json.NewDecoder(memListResp.Body).Decode(&memList)
	_ = memListResp.Body.Close()
	if len(memList.Items) == 0 {
		t.Fatalf("expected auto-extracted long-term memory containing SQLite")
	}

	replyOtherConv := sendAndWaitStream(t, srv.URL, textConv.ID, "我的后端技术栈偏好是什么？", nil)
	if !strings.Contains(replyOtherConv, "已召回长期记忆上下文") {
		t.Fatalf("expected cross-session long-term memory recall, got: %q", replyOtherConv)
	}

	// 7. Trigger short-term rolling summary in visionConv (threshold=4 messages -> 2 turns)
	_ = sendAndWaitStream(t, srv.URL, visionConv.ID, "第二轮讨论：需要高并发 WebSocket", nil)
	time.Sleep(150 * time.Millisecond)

	reply3 := sendAndWaitStream(t, srv.URL, visionConv.ID, "第三轮讨论：总结一下早期结论", nil)
	if !strings.Contains(reply3, "已加载短期滚动摘要") {
		t.Fatalf("expected short-term rolling summary injection on turn 3, got: %q", reply3)
	}

	// 8. Manual Memory CRUD: Delete extracted memory and confirm empty
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/memories/"+memList.Items[0].ID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete memory failed: err=%v", err)
	}
}

func TestPhase3GroupChat(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "group.db"), false)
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

	var serverURL string
	secretBox, _ := security.NewSecretBox(tmpDir)
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		Debug:       false,
		Version:     "test-phase3",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{"llm_provider": "mock"}, http.StatusOK)

	// 1. Create 3 hosted agents + 1 broken remote agent
	a1 := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type": "hosted", "name": "架构师", "system_prompt": "你是架构师",
	}, http.StatusCreated)
	a2 := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type": "hosted", "name": "产品经理", "system_prompt": "你是产品经理",
	}, http.StatusCreated)
	a3 := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type": "hosted", "name": "安全审计", "system_prompt": "你是安全专家",
	}, http.StatusCreated)
	broken := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type": "remote", "name": "离线专家", "endpoint_url": "http://127.0.0.1:1/dead",
	}, http.StatusCreated)

	// 2. Create broadcast group with 3 healthy agents
	group := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations", map[string]any{
		"title":      "核心评审委员会",
		"group_mode": "broadcast",
		"member_ids": []string{a1.ID, a2.ID, a3.ID},
	}, http.StatusCreated)
	if len(group.Members) != 3 {
		t.Fatalf("expected 3 group members, got %d", len(group.Members))
	}

	// 3. Round 1 broadcast: all 3 stream concurrently into distinct message IDs
	replies1, errs1 := sendGroupAndWaitRound(t, srv.URL, group.ID, "请评估引入 Redis 缓存的利弊")
	if len(errs1) != 0 {
		t.Fatalf("unexpected errors in round 1: %v", errs1)
	}
	if len(replies1) != 3 {
		t.Fatalf("expected 3 concurrent replies, got %d", len(replies1))
	}
	for msgID, txt := range replies1 {
		if !strings.Contains(txt, "Redis") {
			t.Fatalf("reply %s missing expected text: %q", msgID, txt)
		}
	}

	// 4. Round 2 broadcast: verify shared group history context is injected
	replies2, errs2 := sendGroupAndWaitRound(t, srv.URL, group.ID, "你同意刚才架构师的观点吗？")
	if len(errs2) != 0 || len(replies2) != 3 {
		t.Fatalf("round 2 unexpected: replies=%d errs=%v", len(replies2), errs2)
	}
	for msgID, txt := range replies2 {
		if !strings.Contains(txt, "已同步群聊共享上下文") {
			t.Fatalf("reply %s expected shared group context marker, got: %q", msgID, txt)
		}
	}

	// 5. Failure isolation: add broken remote agent to group; 3 healthy agents must still succeed
	patchJSON(t, srv.URL+"/api/v1/conversations/"+group.ID, map[string]any{
		"member_ids": []string{a1.ID, a2.ID, a3.ID, broken.ID},
	}, http.StatusOK)

	replies3, errs3 := sendGroupAndWaitRound(t, srv.URL, group.ID, "故障隔离测试")
	if len(errs3) != 1 {
		t.Fatalf("expected exactly 1 failed agent, got %d (%v)", len(errs3), errs3)
	}
	if len(replies3) != 3 {
		t.Fatalf("expected 3 healthy agents to succeed despite 1 failure, got %d", len(replies3))
	}

	// 6. Switch to @mention mode
	patchJSON(t, srv.URL+"/api/v1/conversations/"+group.ID, map[string]any{
		"group_mode": "mention",
		"member_ids": []string{a1.ID, a2.ID, a3.ID},
	}, http.StatusOK)

	// Sending without @ should return 400
	postRawExpectStatus(t, srv.URL+"/api/v1/conversations/"+group.ID+"/messages", map[string]any{
		"text": "没有人被点名",
	}, http.StatusBadRequest)

	// Sending with @产品经理 should trigger ONLY 1 agent
	replies4, errs4 := sendGroupAndWaitRound(t, srv.URL, group.ID, "@产品经理 请拆解一下需求优先级")
	if len(errs4) != 0 || len(replies4) != 1 {
		t.Fatalf("expected exactly 1 reply in @mention mode, got replies=%d errs=%v", len(replies4), errs4)
	}
}

type externalDemoExecutor struct{}

func (e *externalDemoExecutor) Execute(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	_ = queue.Write(ctx, a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateSubmitted, nil))
	_ = queue.Write(ctx, a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateWorking, nil))
	ev := a2a.NewArtifactEvent(reqCtx, a2a.TextPart{Text: "[外部远程法务A2A] 已收到合同与合规审查请求，建议补充免责条款。"})
	_ = queue.Write(ctx, ev)
	done := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCompleted, nil)
	done.Final = true
	return queue.Write(ctx, done)
}

func (e *externalDemoExecutor) Cancel(ctx context.Context, reqCtx *a2asrv.RequestContext, queue eventqueue.Queue) error {
	ev := a2a.NewStatusUpdateEvent(reqCtx, a2a.TaskStateCanceled, nil)
	ev.Final = true
	return queue.Write(ctx, ev)
}

func TestPhase4RemoteAndAdvancedGroups(t *testing.T) {
	// 1. Spin up an independent external A2A server protected by Bearer token auth
	const requiredAuth = "Bearer ext-secret-token"
	var extURL string
	extHandler := a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(&externalDemoExecutor{}))
	extSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != requiredAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/.well-known/agent.json" {
			card := &a2a.AgentCard{
				Name:               "外部法务专家",
				Description:        "专注合同审查、知识产权与数据合规",
				URL:                extURL,
				Version:            "1.0.0",
				ProtocolVersion:    "0.3.0",
				PreferredTransport: a2a.TransportProtocolJSONRPC,
				Capabilities:       a2a.AgentCapabilities{Streaming: true},
				DefaultInputModes:  []string{"text/plain"},
				DefaultOutputModes: []string{"text/plain"},
			}
			a2asrv.NewStaticAgentCardHandler(card).ServeHTTP(w, r)
			return
		}
		extHandler.ServeHTTP(w, r)
	}))
	defer extSrv.Close()
	extURL = extSrv.URL

	// 2. Spin up our ThinkTank platform
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "phase4.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	secretBox, _ := security.NewSecretBox(tmpDir)
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		Debug:       false,
		Version:     "test-phase4",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{"llm_provider": "mock"}, http.StatusOK)

	// 3. Discover external remote Agent Card via API
	discovered := postJSON[service.DiscoverResult](t, srv.URL+"/api/v1/agents/discover", map[string]string{
		"endpoint_url": extURL,
		"auth_header":  requiredAuth,
	}, http.StatusOK)
	if discovered.Name != "外部法务专家" || !discovered.Streaming {
		t.Fatalf("unexpected discovered card: %+v", discovered)
	}

	// 4. Register 1 local hosted agent + 1 external remote agent (with encrypted auth)
	localArch := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":          "hosted",
		"name":          "本地架构师",
		"description":   "专注分布式系统、数据库与性能架构",
		"system_prompt": "你是本地架构师",
	}, http.StatusCreated)

	remoteLegal := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":         "remote",
		"name":         discovered.Name,
		"description":  discovered.Description,
		"endpoint_url": extURL,
		"auth_header":  requiredAuth,
	}, http.StatusCreated)

	// Refresh remote card endpoint
	refreshed := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents/"+remoteLegal.ID+"/refresh-card", map[string]any{}, http.StatusOK)
	if refreshed.Status != domain.AgentStatusActive {
		t.Fatalf("expected active remote agent after refresh, got %s", refreshed.Status)
	}

	// 5. Hybrid group chat (1 hosted + 1 external authenticated remote) in broadcast mode
	group := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations", map[string]any{
		"title":      "跨系统混合智囊团",
		"group_mode": "broadcast",
		"member_ids": []string{localArch.ID, remoteLegal.ID},
	}, http.StatusCreated)

	replies1, errs1 := sendGroupAndWaitRound(t, srv.URL, group.ID, "请评估产品上线前的架构与合同合规风险")
	if len(errs1) != 0 || len(replies1) != 2 {
		t.Fatalf("hybrid broadcast failed: replies=%d errs=%v", len(replies1), errs1)
	}
	foundRemote := false
	for _, txt := range replies1 {
		if strings.Contains(txt, "外部远程法务A2A") {
			foundRemote = true
		}
	}
	if !foundRemote {
		t.Fatalf("expected external remote A2A reply in hybrid group, got %v", replies1)
	}

	// 6. Moderator mode: legal/contract question should auto-route to 外部法务专家
	patchJSON(t, srv.URL+"/api/v1/conversations/"+group.ID, map[string]any{
		"group_mode": "moderator",
	}, http.StatusOK)

	repliesMod, errsMod := sendGroupAndWaitRound(t, srv.URL, group.ID, "请帮我做一份合同审查和知识产权合规分析")
	if len(errsMod) != 0 || len(repliesMod) != 1 {
		t.Fatalf("moderator mode expected 1 routed specialist, got replies=%d errs=%v", len(repliesMod), errsMod)
	}
	for _, txt := range repliesMod {
		if !strings.Contains(txt, "外部远程法务A2A") {
			t.Fatalf("expected moderator to route legal query to 外部法务专家, got %q", txt)
		}
	}

	// 7. Round-Robin mode with max_rounds=2 -> 2 members * 2 rounds = 4 sequential responses
	patchJSON(t, srv.URL+"/api/v1/conversations/"+group.ID, map[string]any{
		"group_mode": "round_robin",
		"max_rounds": 2,
	}, http.StatusOK)

	repliesRR, errsRR := sendGroupAndWaitRound(t, srv.URL, group.ID, "请两位专家进行两轮轮流辩论")
	if len(errsRR) != 0 || len(repliesRR) != 4 {
		t.Fatalf("round_robin (2 members x 2 rounds) expected 4 replies, got replies=%d errs=%v", len(repliesRR), errsRR)
	}

	// 8. Observability: verify TaskRuns recorded for this conversation
	runsResp, err := http.Get(srv.URL + "/api/v1/conversations/" + group.ID + "/runs")
	if err != nil || runsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET runs failed: %v", err)
	}
	var runsList struct {
		Items []domain.TaskRun `json:"items"`
	}
	_ = json.NewDecoder(runsResp.Body).Decode(&runsList)
	_ = runsResp.Body.Close()
	if len(runsList.Items) < 7 {
		t.Fatalf("expected at least 7 recorded task runs, got %d", len(runsList.Items))
	}
}

func newFakeOpenAIServer(t *testing.T, expectedKey, expectedModel, replyText string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+expectedKey {
			http.Error(w, "invalid api key: "+r.Header.Get("Authorization"), http.StatusUnauthorized)
			return
		}
		var reqBody struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		if reqBody.Model != expectedModel {
			http.Error(w, "unexpected model: "+reqBody.Model, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		chunk := map[string]any{
			"id":      "chatcmpl-test",
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   expectedModel,
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"role":    "assistant",
						"content": replyText,
					},
					"finish_reason": nil,
				},
			},
		}
		b, _ := json.Marshal(chunk)
		_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
}

func TestPerAgentDecoupledLLMConfig(t *testing.T) {
	llmSrvA := newFakeOpenAIServer(t, "sk-agent-a-secret", "model-alpha", "来自独立API-A的回答")
	defer llmSrvA.Close()

	llmSrvB := newFakeOpenAIServer(t, "sk-agent-b-secret", "model-beta", "来自独立API-B的回答")
	defer llmSrvB.Close()

	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "decoupled.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	secretBox, _ := security.NewSecretBox(tmpDir)
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		Debug:       false,
		Version:     "test-decoupled",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	// Global settings use mock; per-agent configs must be completely decoupled from it.
	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{
		"llm_provider": "mock",
	}, http.StatusOK)

	agentA := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":           "hosted",
		"name":           "专家A",
		"system_prompt":  "你是专家A",
		"model_provider": "custom",
		"model_base_url": llmSrvA.URL,
		"model_api_key":  "sk-agent-a-secret",
		"model_name":     "model-alpha",
	}, http.StatusCreated)

	agentB := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":           "hosted",
		"name":           "专家B",
		"system_prompt":  "你是专家B",
		"model_provider": "openai",
		"model_base_url": llmSrvB.URL,
		"model_api_key":  "sk-agent-b-secret",
		"model_name":     "model-beta",
	}, http.StatusCreated)

	agentC := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":          "hosted",
		"name":          "默认专家C",
		"system_prompt": "你是专家C",
	}, http.StatusCreated)

	if !agentA.HasModelAPIKey || !agentB.HasModelAPIKey || agentC.HasModelAPIKey {
		t.Fatalf("unexpected has_model_api_key flags: A=%v B=%v C=%v", agentA.HasModelAPIKey, agentB.HasModelAPIKey, agentC.HasModelAPIKey)
	}

	// Verify API keys are NEVER leaked in GET /api/v1/agents
	listResp, err := http.Get(srv.URL + "/api/v1/agents")
	if err != nil || listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/agents failed: %v", err)
	}
	rawListBody, _ := io.ReadAll(listResp.Body)
	_ = listResp.Body.Close()
	if strings.Contains(string(rawListBody), "sk-agent-a-secret") || strings.Contains(string(rawListBody), "sk-agent-b-secret") {
		t.Fatalf("plaintext model API key leaked in agents list response!")
	}

	// Direct chat with A -> hits llmSrvA
	convA := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{"agent_id": agentA.ID}, http.StatusOK)
	replyA := sendAndWaitStream(t, srv.URL, convA.ID, "你好A", nil)
	if !strings.Contains(replyA, "来自独立API-A的回答") {
		t.Fatalf("expected reply from API A, got: %q", replyA)
	}

	// Direct chat with B -> hits llmSrvB
	convB := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{"agent_id": agentB.ID}, http.StatusOK)
	replyB := sendAndWaitStream(t, srv.URL, convB.ID, "你好B", nil)
	if !strings.Contains(replyB, "来自独立API-B的回答") {
		t.Fatalf("expected reply from API B, got: %q", replyB)
	}

	// Direct chat with C -> falls back to global mock
	convC := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{"agent_id": agentC.ID}, http.StatusOK)
	replyC := sendAndWaitStream(t, srv.URL, convC.ID, "你好C", nil)
	if !strings.Contains(replyC, "[Mock 响应]") {
		t.Fatalf("expected fallback mock reply for C, got: %q", replyC)
	}

	// Clear Agent A's custom config -> falls back to global mock
	putJSON(t, srv.URL+"/api/v1/agents/"+agentA.ID, map[string]any{
		"model_provider":      "",
		"model_base_url":      "",
		"model_name":          "",
		"clear_model_api_key": true,
	}, http.StatusOK)

	getAResp, err := http.Get(srv.URL + "/api/v1/agents/" + agentA.ID)
	if err != nil || getAResp.StatusCode != http.StatusOK {
		t.Fatalf("GET agent A failed: %v", err)
	}
	var updatedA domain.Agent
	_ = json.NewDecoder(getAResp.Body).Decode(&updatedA)
	_ = getAResp.Body.Close()
	if updatedA.HasModelAPIKey {
		t.Fatalf("expected HasModelAPIKey=false after clearing")
	}

	replyAFallback := sendAndWaitStream(t, srv.URL, convA.ID, "恢复默认测试", nil)
	if !strings.Contains(replyAFallback, "[Mock 响应]") {
		t.Fatalf("expected agent A to fall back to global mock after clearing, got: %q", replyAFallback)
	}
}

func TestGeminiProviderEndToEnd(t *testing.T) {
	const nativeKey = "AIza-e2e-native"
	const compatKey = "AIza-e2e-openai-compat"

	nativeGeminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != nativeKey {
			http.Error(w, `{"error":{"code":401,"message":"invalid key","status":"UNAUTHENTICATED"}}`, http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/v1beta/models/gemini-4-hydrogen:streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"来自原生 Gemini 的流式回复\"}]}}]}\n\n"))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/v1beta/models/gemini-4-hydrogen:generateContent") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"[]"}]}}]}`))
			return
		}
		http.Error(w, "not found: "+r.URL.Path, http.StatusNotFound)
	}))
	defer nativeGeminiSrv.Close()

	compatGeminiSrv := newFakeOpenAIServer(t, compatKey, "gemini-4-neon", "来自 Gemini OpenAI 兼容层的回复")
	defer compatGeminiSrv.Close()

	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "gemini.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	secretBox, _ := security.NewSecretBox(tmpDir)
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	hostedSrv := hosted.NewServer(agentSvc, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		Debug:       false,
		Version:     "test-gemini",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	// 1. Configure global provider to native Gemini
	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{
		"llm_provider": "gemini",
		"llm_base_url": nativeGeminiSrv.URL + "/v1beta",
		"llm_model":    "gemini-4-hydrogen",
		"llm_api_key":  nativeKey,
	}, http.StatusOK)

	// 2. Agent inheriting global native Gemini
	globalGeminiAgent := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":          "hosted",
		"name":          "Gemini 原生顾问",
		"system_prompt": "你是 Gemini 专家",
	}, http.StatusCreated)

	// 3. Agent with independent Gemini OpenAI-compatible config
	compatGeminiAgent := postJSON[domain.Agent](t, srv.URL+"/api/v1/agents", map[string]any{
		"type":           "hosted",
		"name":           "Gemini 兼容顾问",
		"system_prompt":  "你是兼容层专家",
		"model_provider": "gemini-openai",
		"model_base_url": compatGeminiSrv.URL + "/v1beta/openai",
		"model_api_key":  compatKey,
		"model_name":     "gemini-4-neon",
	}, http.StatusCreated)

	convNative := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{"agent_id": globalGeminiAgent.ID}, http.StatusOK)
	replyNative := sendAndWaitStream(t, srv.URL, convNative.ID, "你好 Gemini", nil)
	if !strings.Contains(replyNative, "来自原生 Gemini 的流式回复") {
		t.Fatalf("expected native gemini reply, got: %q", replyNative)
	}

	convCompat := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{"agent_id": compatGeminiAgent.ID}, http.StatusOK)
	replyCompat := sendAndWaitStream(t, srv.URL, convCompat.ID, "你好兼容层", nil)
	if !strings.Contains(replyCompat, "来自 Gemini OpenAI 兼容层的回复") {
		t.Fatalf("expected gemini-openai reply, got: %q", replyCompat)
	}
}

func sendGroupAndWaitRound(t *testing.T, baseURL, convID, text string) (map[string]string, map[string]string) {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/api/v1/ws?conversation_id=" + convID
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.Close()

	_ = postJSON[service.SendMessageResult](t, baseURL+"/api/v1/conversations/"+convID+"/messages", map[string]any{
		"text": text,
	}, http.StatusAccepted)

	builders := map[string]*strings.Builder{}
	doneReplies := map[string]string{}
	errReplies := map[string]string{}

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws read failed: %v", err)
		}
		var env struct {
			Event     string         `json:"event"`
			MessageID string         `json:"message_id"`
			Data      map[string]any `json:"data"`
		}
		_ = json.Unmarshal(raw, &env)
		switch env.Event {
		case "message.delta":
			if d, ok := env.Data["delta"].(string); ok {
				if builders[env.MessageID] == nil {
					builders[env.MessageID] = &strings.Builder{}
				}
				builders[env.MessageID].WriteString(d)
			}
		case "message.done":
			if b := builders[env.MessageID]; b != nil {
				doneReplies[env.MessageID] = b.String()
			} else {
				doneReplies[env.MessageID] = ""
			}
		case "message.error":
			msg, _ := env.Data["error"].(string)
			errReplies[env.MessageID] = msg
		case "round.done":
			return doneReplies, errReplies
		}
	}
}

func patchJSON(t *testing.T, url string, payload any, wantStatus int) {
	t.Helper()
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPatch, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("PATCH %s: want %d, got %d: %s", url, wantStatus, resp.StatusCode, string(body))
	}
}

func sendAndWaitStream(t *testing.T, baseURL, convID, text string, attIDs []string) string {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/api/v1/ws?conversation_id=" + convID
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial failed: %v", err)
	}
	defer conn.Close()

	_ = postJSON[service.SendMessageResult](t, baseURL+"/api/v1/conversations/"+convID+"/messages", map[string]any{
		"text":           text,
		"attachment_ids": attIDs,
	}, http.StatusAccepted)

	var got strings.Builder
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("ws read failed: %v", err)
		}
		var env struct {
			Event string         `json:"event"`
			Data  map[string]any `json:"data"`
		}
		_ = json.Unmarshal(raw, &env)
		switch env.Event {
		case "message.delta":
			if d, ok := env.Data["delta"].(string); ok {
				got.WriteString(d)
			}
		case "message.error":
			t.Fatalf("received message.error: %v", env.Data)
		case "message.done":
			return got.String()
		}
	}
}

func uploadFile(t *testing.T, url, fileName string, content []byte) domain.Attachment {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	_, _ = fw.Write(content)
	_ = mw.Close()

	resp, err := http.Post(url, mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("upload want 201, got %d: %s", resp.StatusCode, string(body))
	}
	var att domain.Attachment
	if err := json.NewDecoder(resp.Body).Decode(&att); err != nil {
		t.Fatalf("decode attachment: %v", err)
	}
	return att
}

func postRawExpectStatus(t *testing.T, url string, payload any, wantStatus int) {
	t.Helper()
	b, _ := json.Marshal(payload)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("POST %s: want %d, got %d", url, wantStatus, resp.StatusCode)
	}
}

func postJSON[T any](t *testing.T, url string, payload any, wantStatus int) T {
	t.Helper()
	b, _ := json.Marshal(payload)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST %s: want %d, got %d: %s", url, wantStatus, resp.StatusCode, string(body))
	}
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response from %s failed: %v", url, err)
	}
	return out
}

func putJSON(t *testing.T, url string, payload any, wantStatus int) {
	t.Helper()
	b, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT %s failed: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("PUT %s: want %d, got %d", url, wantStatus, resp.StatusCode)
	}
}
