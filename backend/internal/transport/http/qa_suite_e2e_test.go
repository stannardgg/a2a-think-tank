package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/a2a/hosted"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
	"github.com/a2aproject/a2a-go/a2a"
)

func TestQASuiteOrchestratorSpecialistsAndConformanceEndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "qa_suite.db"), false)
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
	toolExecRepo := repository.NewToolExecutionRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	harnessRunner := harness.NewRunner(
		harness.NewRegistry(),
		harness.NewApprovalManager(),
		toolExecRepo,
		llmProvider,
		fileSvc.Upload,
	)
	harnessRunner.SetA2ABridge(service.NewA2AHarnessBridge(agentSvc, a2aClient))
	hostedSrv := hosted.NewServer(agentSvc, llmProvider, harnessRunner)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:            db,
		Hub:           hub,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		HarnessRunner: harnessRunner,
		SettingRepo:   settingRepo,
		Debug:         false,
		Version:       "test-qa-suite",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	defer srv.Close()
	serverURL = srv.URL

	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{"llm_provider": "mock"}, http.StatusOK)

	// 1. Verify GET /api/v1/presets/qa-suite exposes 1 orchestrator + 6 specialists with expected skills
	catalogResp, err := http.Get(srv.URL + "/api/v1/presets/qa-suite")
	if err != nil || catalogResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /presets/qa-suite failed: %v", err)
	}
	var catalog struct {
		Items []service.QAPresetDescriptor `json:"items"`
	}
	_ = json.NewDecoder(catalogResp.Body).Decode(&catalog)
	_ = catalogResp.Body.Close()
	if len(catalog.Items) != 7 {
		t.Fatalf("expected 7 built-in QA presets (1 orchestrator + 6 specialists), got %d", len(catalog.Items))
	}

	// 2. Startup seeding creates all 7 agents + QA group once and is idempotent
	if err := service.SeedDefaultQASuiteOnStartup(context.Background(), settingRepo, agentSvc, chatSvc); err != nil {
		t.Fatalf("SeedDefaultQASuiteOnStartup failed: %v", err)
	}

	// Calling POST /api/v1/presets/qa-suite again must be idempotent (0 newly created, 7 existing)
	suiteRes := postJSON[service.QASuiteResult](t, srv.URL+"/api/v1/presets/qa-suite", map[string]any{
		"include_optional": true,
		"create_group":     true,
	}, http.StatusCreated)
	if suiteRes.Orchestrator == nil || suiteRes.Orchestrator.Role != domain.AgentRoleOrchestrator {
		t.Fatalf("expected orchestrator agent, got %+v", suiteRes.Orchestrator)
	}
	if len(suiteRes.Specialists) != 6 {
		t.Fatalf("expected 6 specialists, got %d", len(suiteRes.Specialists))
	}
	if len(suiteRes.CreatedIDs) != 0 || len(suiteRes.ExistingIDs) != 7 {
		t.Fatalf("expected idempotent reuse (created=0 existing=7), got created=%d existing=%d", len(suiteRes.CreatedIDs), len(suiteRes.ExistingIDs))
	}
	if suiteRes.Group == nil || suiteRes.Group.GroupMode != domain.GroupModeModerator || suiteRes.Group.ModeratorAgentID == nil || *suiteRes.Group.ModeratorAgentID != suiteRes.Orchestrator.ID {
		t.Fatalf("expected default QA group in moderator mode with orchestrator as moderator, got %+v", suiteRes.Group)
	}

	// Delegation / staged-QA orchestration tools carry exec risk and require approval under the
	// default ask_writes policy. This end-to-end suite has no interactive approver, so switch the
	// orchestrator and all specialists to auto approval before exercising real A2A delegation.
	for _, a := range append([]domain.Agent{*suiteRes.Orchestrator}, suiteRes.Specialists...) {
		hc := domain.DefaultHarnessConfig()
		if a.HarnessConfig != nil {
			hc = *a.HarnessConfig
		}
		hc.ApprovalPolicy = domain.HarnessApprovalAuto
		putJSON(t, srv.URL+"/api/v1/agents/"+a.ID, map[string]any{
			"harness_config": hc,
		}, http.StatusOK)
	}

	// 3. Verify every specialist publishes its exact declared Skills in /.well-known/agent.json
	expectedSkills := map[string][]string{
		service.PresetKeyQAFunctionalContract: {"api_contract_test", "business_flow_test"},
		service.PresetKeyQAUIInteraction:      {"e2e_visual_check", "exploratory_crawl"},
		service.PresetKeyQASecurityCompliance: {"auth_bypass_check", "owasp_top10_scan"},
		service.PresetKeyQAPerformance:        {"load_test", "chaos_latency_inject"},
		service.PresetKeyQACodeRegression:     {"diff_impact_test"},
		service.PresetKeyQAA2AConformance:     {"a2a_conformance_check"},
	}

	specialistByKey := map[string]domain.Agent{}
	for _, sp := range suiteRes.Specialists {
		specialistByKey[sp.PresetKey] = sp
		cardResp, err := http.Get(srv.URL + "/a2a/agents/" + sp.ID + "/.well-known/agent.json")
		if err != nil || cardResp.StatusCode != http.StatusOK {
			t.Fatalf("GET agent card for %s failed: %v", sp.Name, err)
		}
		var card a2a.AgentCard
		_ = json.NewDecoder(cardResp.Body).Decode(&card)
		_ = cardResp.Body.Close()

		gotSkillIDs := map[string]bool{}
		for _, sk := range card.Skills {
			gotSkillIDs[sk.ID] = true
		}
		for _, want := range expectedSkills[sp.PresetKey] {
			if !gotSkillIDs[want] {
				t.Fatalf("specialist %s AgentCard missing declared skill %q; got %+v", sp.Name, want, card.Skills)
			}
		}
	}

	// 4. Direct chat with 测试总控 Agent: test list_a2a_agents + delegate_a2a_tasks_parallel over real A2A
	orchConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": suiteRes.Orchestrator.ID,
	}, http.StatusOK)

	replyList, _ := sendHarnessMessage(t, srv.URL, orchConv.ID, `[HARNESS_CALL:list_a2a_agents:{}]`, nil)
	if !strings.Contains(replyList, "api_contract_test") && !strings.Contains(replyList, "功能与契约") {
		t.Fatalf("expected list_a2a_agents output to contain QA specialists/skills, got %q", replyList)
	}

	parallelArgs, _ := json.Marshal(map[string]any{
		"tasks": []map[string]any{
			{"agent": "功能与契约 Agent", "skill": "api_contract_test", "task": "校验 /orders 接口契约"},
			{"agent": "安全与合规 Agent", "skill": "auth_bypass_check", "task": "检测 /orders 越权 IDOR"},
		},
	})
	replyPar, eventsPar := sendHarnessMessage(t, srv.URL, orchConv.ID, `[HARNESS_CALL:delegate_a2a_tasks_parallel:`+string(parallelArgs)+`]`, nil)
	var parOutput string
	var sawSubAgentEvent bool
	for _, ev := range eventsPar {
		if name, _ := ev["tool_name"].(string); name == "delegate_a2a_tasks_parallel" {
			if out, _ := ev["output"].(string); out != "" {
				parOutput = out
			}
		}
		if dn, _ := ev["display_name"].(string); strings.HasPrefix(dn, "[") {
			sawSubAgentEvent = true
		}
	}
	if !strings.Contains(parOutput, `"succeeded": 2`) || !strings.Contains(replyPar, "功能与契约 Agent") {
		t.Fatalf("expected 2 succeeded parallel A2A delegations, got reply=%q output=%q events=%v", replyPar, parOutput, eventsPar)
	}
	if !sawSubAgentEvent {
		t.Fatalf("expected forwarded sub-agent harness events in parent stream, got %v", eventsPar)
	}

	// 5. Direct chat with A2A 合规 Agent: run real a2a_conformance_check against a live hosted A2A agent
	a2aSpec := specialistByKey[service.PresetKeyQAA2AConformance]
	funcSpec := specialistByKey[service.PresetKeyQAFunctionalContract]
	a2aConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": a2aSpec.ID,
	}, http.StatusOK)

	confArgs, _ := json.Marshal(map[string]any{
		"agent": funcSpec.ID,
	})
	_, eventsConf := sendHarnessMessage(t, srv.URL, a2aConv.ID, `[HARNESS_CALL:a2a_conformance_check:`+string(confArgs)+`]`, nil)
	var confOutput string
	for _, ev := range eventsConf {
		if name, _ := ev["tool_name"].(string); name == "a2a_conformance_check" {
			if out, _ := ev["output"].(string); out != "" {
				confOutput = out
			}
		}
	}
	if !strings.Contains(confOutput, `"overall_pass": true`) || !strings.Contains(confOutput, `"sse_disconnect"`) {
		t.Fatalf("expected a2a_conformance_check overall_pass=true with sse_disconnect check, got output=%q events=%v", confOutput, eventsConf)
	}

	// 6. Moderator group chat on 「全栈软件测试智囊团」:
	//    Sending a security/IDOR query routes to 安全与合规 Agent AND triggers final synthesis from 测试总控 Agent!
	groupReplies, groupErrs := sendGroupAndWaitRound(t, srv.URL, suiteRes.Group.ID, "请对订单接口做 auth_bypass_check 越权 IDOR 和 OWASP Top10 安全扫描")
	if len(groupErrs) != 0 {
		t.Fatalf("unexpected group errors: %v", groupErrs)
	}
	if len(groupReplies) < 2 {
		t.Fatalf("expected at least 1 routed specialist + 1 orchestrator synthesis reply (>=2), got %d: %v", len(groupReplies), groupReplies)
	}
	sawSynthesisContext := false
	for _, txt := range groupReplies {
		if strings.Contains(txt, "已同步群聊共享上下文") {
			sawSynthesisContext = true
		}
	}
	if !sawSynthesisContext {
		t.Fatalf("expected orchestrator final synthesis bubble to receive shared group history, got %v", groupReplies)
	}

	// 7. Deleting an agent must NOT be undone by subsequent startup seed checks
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/agents/"+a2aSpec.ID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete optional agent failed: %v", err)
	}
	if err := service.SeedDefaultQASuiteOnStartup(context.Background(), settingRepo, agentSvc, chatSvc); err != nil {
		t.Fatalf("second SeedDefaultQASuiteOnStartup failed: %v", err)
	}
	agentsAfter, _ := agentSvc.List(context.Background(), nil, nil)
	if len(agentsAfter) != 6 {
		t.Fatalf("expected deleted agent to stay deleted after restart seed check, got %d agents", len(agentsAfter))
	}
}
