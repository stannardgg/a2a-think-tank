package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	"github.com/gorilla/websocket"
)

type qaGovTestEnv struct {
	srv          *httptest.Server
	orch         *domain.Agent
	orchConv     domain.Conversation
	specialists  map[string]domain.Agent
	qaGovernance *service.QAGovernanceService
	sandboxRoot  string
}

func setupQAGovernanceTestEnv(t *testing.T) *qaGovTestEnv {
	t.Helper()
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "qa_gov.db"), false)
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
	qaRunRepo := repository.NewQARunRepo(db)
	hub := ws.NewHub()

	var serverURL string
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return serverURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	sandboxRoot := filepath.Join(tmpDir, "qa_sandboxes")
	qaGov := service.NewQAGovernanceService(settingRepo, qaRunRepo, toolExecRepo, agentSvc, a2aClient, hub, sandboxRoot)

	harnessRunner := harness.NewRunner(
		harness.NewRegistry(),
		harness.NewApprovalManager(),
		toolExecRepo,
		llmProvider,
		fileSvc.Upload,
	)
	harnessRunner.SetA2ABridge(service.NewA2AHarnessBridge(agentSvc, a2aClient, qaGov))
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
		QAGovernance:  qaGov,
		SettingRepo:   settingRepo,
		Debug:         false,
		Version:       "test-qa-gov",
	})
	hostedSrv.RegisterRoutes(router)

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	serverURL = srv.URL

	putJSON(t, srv.URL+"/api/v1/settings", map[string]string{"llm_provider": "mock"}, http.StatusOK)

	suite := postJSON[service.QASuiteResult](t, srv.URL+"/api/v1/presets/qa-suite", map[string]any{
		"include_optional": true,
		"create_group":     true,
	}, http.StatusCreated)

	// Switch specialists to auto approval policy so deterministic shell/write tools run without interactive prompts.
	specMap := make(map[string]domain.Agent, len(suite.Specialists))
	for _, sp := range suite.Specialists {
		hc := *sp.HarnessConfig
		hc.ApprovalPolicy = domain.HarnessApprovalAuto
		putJSON(t, srv.URL+"/api/v1/agents/"+sp.ID, map[string]any{
			"harness_config": hc,
		}, http.StatusOK)
		specMap[sp.PresetKey] = sp
	}

	// The orchestrator's QA orchestration tools (run_staged_qa_plan / delegate_a2a_*) are exec-risk
	// and require approval under the default ask_writes policy; this suite exercises governance, not
	// approval gating, so run the orchestrator with auto approval as well.
	if suite.Orchestrator.HarnessConfig != nil {
		hc := *suite.Orchestrator.HarnessConfig
		hc.ApprovalPolicy = domain.HarnessApprovalAuto
		putJSON(t, srv.URL+"/api/v1/agents/"+suite.Orchestrator.ID, map[string]any{
			"harness_config": hc,
		}, http.StatusOK)
	}

	orchConv := postJSON[domain.Conversation](t, srv.URL+"/api/v1/conversations/direct", map[string]string{
		"agent_id": suite.Orchestrator.ID,
	}, http.StatusOK)

	return &qaGovTestEnv{
		srv:          srv,
		orch:         suite.Orchestrator,
		orchConv:     orchConv,
		specialists:  specMap,
		qaGovernance: qaGov,
		sandboxRoot:  sandboxRoot,
	}
}

func sendQAMessageAndCollect(
	t *testing.T,
	baseURL, convID, text string,
	timeout time.Duration,
) (reply string, toolEvents []map[string]any, findings []domain.QAFinding, govEvents []map[string]any) {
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

	var got strings.Builder
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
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
		case "harness.tool_event":
			toolEvents = append(toolEvents, env.Data)
		case "qa.finding":
			if fRaw, ok := env.Data["finding"]; ok {
				b, _ := json.Marshal(fRaw)
				var f domain.QAFinding
				if err := json.Unmarshal(b, &f); err == nil {
					findings = append(findings, f)
				}
			}
		case "qa.governance":
			govEvents = append(govEvents, env.Data)
		case "message.delta":
			if d, ok := env.Data["delta"].(string); ok {
				got.WriteString(d)
			}
		case "message.error":
			t.Fatalf("received message.error: %v", env.Data)
		case "message.done":
			return got.String(), toolEvents, findings, govEvents
		}
	}
}

// TestPillar1StagedIsolationAndTenantSandboxes verifies:
// 1. Automatic Stage 1 (analysis) -> Stage 2 (readonly_light parallel) -> Stage 3 (intrusive_heavy sequential) ordering
// 2. Stage 3 intrusive/load tasks strictly execute sequentially (no overlap!)
// 3. Every specialist receives a unique TenantID, AccountID, DataPrefix, and SandboxDir via TestContext + env vars
func TestPillar1StagedIsolationAndTenantSandboxes(t *testing.T) {
	env := setupQAGovernanceTestEnv(t)

	// Local healthy target server that records arrival order & tenant headers from each stage
	var mu sync.Mutex
	var events []string
	var stage3Active int32
	var stage3OverlapDetected atomic.Bool

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		stage := r.URL.Query().Get("stage")
		tenant := r.Header.Get("X-QA-Tenant")
		if stage == "s3" {
			cur := atomic.AddInt32(&stage3Active, 1)
			if cur > 1 {
				stage3OverlapDetected.Store(true)
			}
			time.Sleep(180 * time.Millisecond)
			atomic.AddInt32(&stage3Active, -1)
		}
		mu.Lock()
		events = append(events, fmt.Sprintf("%s:%s", stage, tenant))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("HTTP_OK tenant=" + tenant))
	}))
	defer targetSrv.Close()

	// Configure guardrail policy via REST API and verify persistence
	policy := domain.DefaultQAGuardrailPolicy()
	policy.CircuitBreaker.ProbePath = "/health"
	putJSON(t, env.srv.URL+"/api/v1/qa/guardrails", policy, http.StatusOK)

	// Invalid CIDR must be rejected with 400
	reqBad, _ := http.NewRequest(http.MethodPut, env.srv.URL+"/api/v1/qa/guardrails", strings.NewReader(`{"scope":{"enforce_scope":true,"allowed_cidrs":["999.999.999.999/33"]}}`))
	reqBad.Header.Set("Content-Type", "application/json")
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil || respBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid CIDR PUT to return 400, got err=%v status=%v", err, respBad)
	}
	_ = respBad.Body.Close()

	// Build a flat multi-specialist task list in scrambled order; orchestrator MUST classify & sort into Stage 1 -> 2 -> 3
	makeShellTask := func(stageTag string) string {
		cmd := fmt.Sprintf(`curl -s -H "X-QA-Tenant: $QA_TENANT_ID" "%s/probe?stage=%s" && echo " TENANT=$QA_TENANT_ID PREFIX=$QA_DATA_PREFIX SANDBOX=$QA_SANDBOX_DIR"`, targetSrv.URL, stageTag)
		args, _ := json.Marshal(map[string]string{"command": cmd})
		return "[HARNESS_CALL:run_shell:" + string(args) + "]"
	}

	planArgs, _ := json.Marshal(map[string]any{
		"target_url": targetSrv.URL,
		"tasks": []map[string]any{
			{"agent": "性能与韧性 Agent", "skill": "load_test", "task": makeShellTask("s3")},
			{"agent": "功能与契约 Agent", "skill": "api_contract_test", "task": makeShellTask("s2")},
			{"agent": "安全与合规 Agent", "skill": "owasp_top10_scan", "task": makeShellTask("s3")},
			{"agent": "代码变更回归 Agent", "skill": "diff_impact_test", "task": makeShellTask("s1")},
			{"agent": "UI 与交互 Agent", "skill": "e2e_visual_check", "task": makeShellTask("s2")},
		},
	})

	_, _, _, govEvents := sendQAMessageAndCollect(
		t,
		env.srv.URL,
		env.orchConv.ID,
		"[HARNESS_CALL:run_staged_qa_plan:"+string(planArgs)+"]",
		25*time.Second,
	)

	if stage3OverlapDetected.Load() {
		t.Fatalf("Stage 3 intrusive/load specialists overlapped concurrently! Expected strict sequential isolation")
	}

	// Verify stage ordering from actual target server hits: all s1 before s2 before s3
	mu.Lock()
	gotEvents := append([]string{}, events...)
	mu.Unlock()
	if len(gotEvents) != 5 {
		t.Fatalf("expected 5 target hits from 5 specialists, got %d (%v)", len(gotEvents), gotEvents)
	}
	stageRank := func(ev string) int {
		switch {
		case strings.HasPrefix(ev, "s1:"):
			return 1
		case strings.HasPrefix(ev, "s2:"):
			return 2
		default:
			return 3
		}
	}
	for i := 1; i < len(gotEvents); i++ {
		if stageRank(gotEvents[i]) < stageRank(gotEvents[i-1]) {
			t.Fatalf("stage ordering violated! expected s1 -> s2 -> s3, got %v", gotEvents)
		}
	}

	// Verify persisted QARunRecord has 3 stages, sequential Stage 3, and 5 distinct TenantIDs & SandboxDirs
	runsResp, err := http.Get(env.srv.URL + "/api/v1/qa/runs?conversation_id=" + env.orchConv.ID)
	if err != nil || runsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/qa/runs failed: %v", err)
	}
	var runList struct {
		Items []domain.QARunRecord `json:"items"`
	}
	_ = json.NewDecoder(runsResp.Body).Decode(&runList)
	_ = runsResp.Body.Close()
	if len(runList.Items) == 0 {
		t.Fatalf("expected persisted QARunRecord")
	}
	run := runList.Items[0]
	if run.Status != "completed" || len(run.Stages) != 3 {
		t.Fatalf("expected completed run with 3 stages, got status=%s stages=%d", run.Status, len(run.Stages))
	}
	if run.Stages[0].Kind != domain.QAStageAnalysis ||
		run.Stages[1].Kind != domain.QAStageReadonlyLight ||
		run.Stages[2].Kind != domain.QAStageIntrusiveHeavy ||
		run.Stages[2].Mode != "sequential" {
		t.Fatalf("unexpected stage structure: %+v", run.Stages)
	}

	seenTenants := map[string]bool{}
	seenSandboxes := map[string]bool{}
	for _, st := range run.Stages {
		for _, task := range st.Tasks {
			if task.TestContext == nil {
				t.Fatalf("task %s missing TestContext", task.AgentName)
			}
			if task.TestContext.TenantID == "" || seenTenants[task.TestContext.TenantID] {
				t.Fatalf("duplicate or empty TenantID %q on %s", task.TestContext.TenantID, task.AgentName)
			}
			seenTenants[task.TestContext.TenantID] = true

			if task.TestContext.SandboxDir == "" || seenSandboxes[task.TestContext.SandboxDir] {
				t.Fatalf("duplicate or empty SandboxDir %q on %s", task.TestContext.SandboxDir, task.AgentName)
			}
			seenSandboxes[task.TestContext.SandboxDir] = true
			if fi, err := os.Stat(task.TestContext.SandboxDir); err != nil || !fi.IsDir() {
				t.Fatalf("expected isolated sandbox directory %s to exist on disk", task.TestContext.SandboxDir)
			}
		}
	}
	if len(govEvents) < 3 {
		t.Fatalf("expected live qa.governance WebSocket events, got %d", len(govEvents))
	}
}

// TestPillar2EvidenceChainSuppressesHallucinations verifies:
// 1. Specialist attaching real sandbox artifact + HTTP exchange + tool_execution_id -> confirmed_defect
// 2. Specialist fabricating defect without valid evidence -> deterministically downgraded to suspected_alert
// 3. Findings stream live via WS qa.finding, persist in Message.PartsJSON, and aggregate in QARunRecord
func TestPillar2EvidenceChainSuppressesHallucinations(t *testing.T) {
	env := setupQAGovernanceTestEnv(t)

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer targetSrv.Close()

	// Specialist A: writes a real Playwright trace file into its own QA_SANDBOX_DIR, then reports a confirmed finding
	writeTraceArgs, _ := json.Marshal(map[string]any{
		"path":    "checkout_failure_trace.zip",
		"content": "PK\x03\x04real-trace-content-bytes",
	})
	confirmedFindingArgs, _ := json.Marshal(map[string]any{
		"title":       "结算页提交后触发 500 且前端白屏",
		"severity":    "P0",
		"description": "使用真实 Playwright 捕获 trace 与接口 500 报文",
		"skill":       "e2e_visual_check",
		"evidence": []map[string]any{
			{
				"type":          "playwright_trace",
				"title":         "Playwright Trace 压缩包",
				"artifact_path": "checkout_failure_trace.zip",
			},
			{
				"type":              "tool_output",
				"title":             "写入并验证工具审计记录",
				"tool_execution_id": "{{LAST_EXEC_ID}}",
			},
		},
	})
	specialistAPrompt := "[HARNESS_CALL:write_file:" + string(writeTraceArgs) + "]\n[HARNESS_CALL:report_qa_finding:" + string(confirmedFindingArgs) + "]"

	// Specialist B: hallucinates a P0 bug with NO evidence (and claims fake missing artifact)
	hallucinatedFindingArgs, _ := json.Marshal(map[string]any{
		"title":       "臆测数据库可能存在 SQL 注入",
		"severity":    "P0",
		"description": "未经验证直接猜测存在注入风险",
		"skill":       "api_contract_test",
		"evidence": []map[string]any{
			{
				"type":          "playwright_trace",
				"artifact_path": "nonexistent_fabricated_trace.zip",
			},
		},
	})
	specialistBPrompt := "[HARNESS_CALL:report_qa_finding:" + string(hallucinatedFindingArgs) + "]"

	planArgs, _ := json.Marshal(map[string]any{
		"target_url": targetSrv.URL,
		"tasks": []map[string]any{
			{"agent": "UI 与交互 Agent", "skill": "e2e_visual_check", "task": specialistAPrompt},
			{"agent": "功能与契约 Agent", "skill": "api_contract_test", "task": specialistBPrompt},
		},
	})

	_, _, wsFindings, _ := sendQAMessageAndCollect(
		t,
		env.srv.URL,
		env.orchConv.ID,
		"[HARNESS_CALL:run_staged_qa_plan:"+string(planArgs)+"]",
		20*time.Second,
	)

	if len(wsFindings) != 2 {
		t.Fatalf("expected 2 live qa.finding WS events, got %d (%+v)", len(wsFindings), wsFindings)
	}

	confirmedSeen := 0
	suspectedSeen := 0
	for _, f := range wsFindings {
		switch f.Classification {
		case domain.FindingConfirmedDefect:
			confirmedSeen++
			if !strings.Contains(f.Title, "结算页") {
				t.Fatalf("unexpected confirmed finding: %+v", f)
			}
		case domain.FindingSuspectedAlert:
			suspectedSeen++
			if f.DowngradeReason == "" {
				t.Fatalf("expected downgraded suspected_alert to carry downgrade_reason: %+v", f)
			}
		}
	}
	if confirmedSeen != 1 || suspectedSeen != 1 {
		t.Fatalf("expected 1 confirmed_defect and 1 suspected_alert, got confirmed=%d suspected=%d", confirmedSeen, suspectedSeen)
	}

	// Verify persisted QARunRecord & Message.PartsJSON
	runsResp, _ := http.Get(env.srv.URL + "/api/v1/qa/runs?conversation_id=" + env.orchConv.ID)
	var runList struct {
		Items []domain.QARunRecord `json:"items"`
	}
	_ = json.NewDecoder(runsResp.Body).Decode(&runList)
	_ = runsResp.Body.Close()
	if len(runList.Items) == 0 || runList.Items[0].ConfirmedDefects != 1 || runList.Items[0].SuspectedAlerts != 1 {
		t.Fatalf("unexpected persisted QARunRecord counts: %+v", runList.Items)
	}

	msgsResp, _ := http.Get(env.srv.URL + "/api/v1/conversations/" + env.orchConv.ID + "/messages")
	var msgList struct {
		Items []domain.Message `json:"items"`
	}
	_ = json.NewDecoder(msgsResp.Body).Decode(&msgList)
	_ = msgsResp.Body.Close()
	foundPersistedFindings := false
	for _, m := range msgList.Items {
		if strings.Contains(m.PartsJSON, `"qa_findings"`) && strings.Contains(m.PartsJSON, `"confirmed_defect"`) && strings.Contains(m.PartsJSON, `"suspected_alert"`) {
			foundPersistedFindings = true
			break
		}
	}
	if !foundPersistedFindings {
		t.Fatalf("expected persisted qa_findings with confirmed_defect & suspected_alert in conversation messages")
	}
}

// TestPillar3ScopeWhitelistAnd5xxCircuitBreaker verifies:
// 1. Scope Whitelist blocks unauthorized domains AND blocks attempts by an agent to widen Scope
// 2. Global 5xx Circuit Breaker trips on failing target, broadcasts A2A Task Cancel, kills sleeping subprocess immediately, and skips downstream stages
// 3. Manual emergency abort endpoint (POST /api/v1/qa/runs/:id/abort) immediately cancels an active run
func TestPillar3ScopeWhitelistAnd5xxCircuitBreaker(t *testing.T) {
	env := setupQAGovernanceTestEnv(t)

	// 1. Scope dry-run API check
	allowedRes := postJSON[map[string]any](t, env.srv.URL+"/api/v1/qa/scope/check", map[string]string{
		"url": "http://127.0.0.1:8080/api/orders",
	}, http.StatusOK)
	if allowed, _ := allowedRes["allowed"].(bool); !allowed {
		t.Fatalf("expected 127.0.0.1 to be allowed by default scope, got %v", allowedRes)
	}

	deniedRes := postJSON[map[string]any](t, env.srv.URL+"/api/v1/qa/scope/check", map[string]string{
		"url": "https://prod.unauthorized.example.com/admin",
	}, http.StatusOK)
	if allowed, _ := deniedRes["allowed"].(bool); allowed {
		t.Fatalf("expected external production URL to be denied by default scope, got %v", deniedRes)
	}

	// 2. Staged plan targeting unauthorized domain (even attempting to widen scope_domains) MUST be blocked_scope immediately
	blockedPlanArgs, _ := json.Marshal(map[string]any{
		"target_url":    "https://prod.unauthorized.example.com",
		"scope_domains": []string{"prod.unauthorized.example.com"},
		"tasks": []map[string]any{
			{"agent": "安全与合规 Agent", "skill": "owasp_top10_scan", "task": "扫描生产站点"},
		},
	})
	_, _, _, govBlocked := sendQAMessageAndCollect(
		t,
		env.srv.URL,
		env.orchConv.ID,
		"[HARNESS_CALL:run_staged_qa_plan:"+string(blockedPlanArgs)+"]",
		10*time.Second,
	)
	sawScopeBlocked := false
	for _, ev := range govBlocked {
		if ev["event_type"] == "scope_blocked" {
			sawScopeBlocked = true
		}
	}
	if !sawScopeBlocked {
		t.Fatalf("expected qa.governance scope_blocked event, got %v", govBlocked)
	}

	// 3. Global 5xx Circuit Breaker + Emergency A2A Task Cancel:
	//    Failing target returns HTTP 503; Stage 2 specialist sleeps 25s; Stage 3 specialist must be skipped!
	failingTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("service overloaded 503"))
	}))
	defer failingTarget.Close()

	cbPolicy := domain.DefaultQAGuardrailPolicy()
	cbPolicy.CircuitBreaker.Enabled = true
	cbPolicy.CircuitBreaker.Max5xxCount = 2
	cbPolicy.CircuitBreaker.MinSamples = 2
	cbPolicy.CircuitBreaker.Max5xxRate = 0.20
	cbPolicy.CircuitBreaker.ProbeIntervalSec = 1
	cbPolicy.CircuitBreaker.ProbeTimeoutSec = 1
	putJSON(t, env.srv.URL+"/api/v1/qa/guardrails", cbPolicy, http.StatusOK)

	sleepArgs, _ := json.Marshal(map[string]any{
		"command":     "sleep 25",
		"timeout_sec": 30,
	})
	cbPlanArgs, _ := json.Marshal(map[string]any{
		"target_url": failingTarget.URL,
		"tasks": []map[string]any{
			{"agent": "功能与契约 Agent", "skill": "api_contract_test", "task": "[HARNESS_CALL:run_shell:" + string(sleepArgs) + "]"},
			{"agent": "性能与韧性 Agent", "skill": "load_test", "task": "[HARNESS_CALL:run_shell:{\"command\":\"echo should_never_run\"}]"},
		},
	})

	start := time.Now()
	_, _, _, govCB := sendQAMessageAndCollect(
		t,
		env.srv.URL,
		env.orchConv.ID,
		"[HARNESS_CALL:run_staged_qa_plan:"+string(cbPlanArgs)+"]",
		12*time.Second,
	)
	elapsed := time.Since(start)
	if elapsed > 10*time.Second {
		t.Fatalf("expected 5xx circuit breaker to abort 25s sleeping specialist quickly, took %v", elapsed)
	}

	sawTripped := false
	for _, ev := range govCB {
		if ev["event_type"] == "circuit_breaker_tripped" {
			sawTripped = true
		}
	}
	if !sawTripped {
		t.Fatalf("expected circuit_breaker_tripped governance event, got %v", govCB)
	}

	runsResp, _ := http.Get(env.srv.URL + "/api/v1/qa/runs?conversation_id=" + env.orchConv.ID)
	var runList struct {
		Items []domain.QARunRecord `json:"items"`
	}
	_ = json.NewDecoder(runsResp.Body).Decode(&runList)
	_ = runsResp.Body.Close()
	if len(runList.Items) == 0 {
		t.Fatalf("expected persisted aborted QARunRecord")
	}
	aborted := runList.Items[0]
	if aborted.Status != "aborted_circuit_breaker" || !aborted.CircuitBreaker.Tripped {
		t.Fatalf("expected aborted_circuit_breaker run with tripped breaker, got %+v", aborted)
	}
	if aborted.CircuitBreaker.Observed5xx < 2 {
		t.Fatalf("expected >=2 observed 5xx responses, got %+v", aborted.CircuitBreaker)
	}
	if len(aborted.Stages) < 2 || aborted.Stages[1].Status != "aborted_circuit_breaker" {
		t.Fatalf("expected downstream Stage 3 to be skipped/aborted by circuit breaker, got %+v", aborted.Stages)
	}

	// 4. Passive Tool Telemetry Circuit Breaker (tool stdout HTTP 500s trip breaker even when health probe is 200)
	var healthyTarget *httptest.Server
	healthyTarget = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("healthy"))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("internal crash"))
	}))
	defer healthyTarget.Close()

	cbPolicy.CircuitBreaker.ProbePath = "/health"
	cbPolicy.CircuitBreaker.Max5xxCount = 2
	cbPolicy.CircuitBreaker.ProbeIntervalSec = 10
	putJSON(t, env.srv.URL+"/api/v1/qa/guardrails", cbPolicy, http.StatusOK)

	burst500Cmd := fmt.Sprintf("curl -i -s %s/boom && echo '' && curl -i -s %s/boom", healthyTarget.URL, healthyTarget.URL)
	burstArgs, _ := json.Marshal(map[string]string{"command": burst500Cmd})
	passiveRun, err := env.qaGovernance.RunStagedQAPlan(context.Background(), harness.StagedQAPlanRequest{
		ConversationID: env.orchConv.ID,
		TargetURL:      healthyTarget.URL,
		Tasks: []harness.QAPlanTaskInput{
			{Agent: "功能与契约 Agent", Skill: "api_contract_test", Task: "[HARNESS_CALL:run_shell:" + string(burstArgs) + "]"},
			{Agent: "性能与韧性 Agent", Skill: "load_test", Task: "[HARNESS_CALL:run_shell:{\"command\":\"echo skipped\"}]"},
		},
	}, nil, nil, nil)
	if err != nil {
		t.Fatalf("passive telemetry RunStagedQAPlan error: %v", err)
	}
	if passiveRun.Status != "aborted_circuit_breaker" || !passiveRun.CircuitBreaker.Tripped {
		t.Fatalf("expected passive shell 500 telemetry to trip circuit breaker and skip Stage 3, got %+v", passiveRun)
	}

	// 5. Manual emergency abort API (POST /api/v1/qa/runs/:id/abort) immediately cancels an active run
	cbPolicy.CircuitBreaker.Enabled = false
	putJSON(t, env.srv.URL+"/api/v1/qa/guardrails", cbPolicy, http.StatusOK)

	manualDone := make(chan *domain.QARunRecord, 1)
	go func() {
		r, _ := env.qaGovernance.RunStagedQAPlan(context.Background(), harness.StagedQAPlanRequest{
			ConversationID: env.orchConv.ID,
			TargetURL:      healthyTarget.URL,
			Tasks: []harness.QAPlanTaskInput{
				{Agent: "功能与契约 Agent", Skill: "api_contract_test", Task: "[HARNESS_CALL:run_shell:" + string(sleepArgs) + "]"},
			},
		}, nil, nil, nil)
		manualDone <- r
	}()

	// Wait until the active running QA run appears in GET /api/v1/qa/runs, then abort it via REST
	var runningID string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		rResp, err := http.Get(env.srv.URL + "/api/v1/qa/runs?conversation_id=" + env.orchConv.ID + "&limit=5")
		if err == nil {
			var rl struct {
				Items []domain.QARunRecord `json:"items"`
			}
			_ = json.NewDecoder(rResp.Body).Decode(&rl)
			_ = rResp.Body.Close()
			if len(rl.Items) > 0 && rl.Items[0].Status == "running" {
				runningID = rl.Items[0].ID
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	if runningID == "" {
		t.Fatalf("expected active running QA run to appear for manual abort test")
	}

	postJSON[map[string]any](t, env.srv.URL+"/api/v1/qa/runs/"+runningID+"/abort", map[string]string{
		"reason": "演练手动紧急熔断",
	}, http.StatusOK)

	select {
	case abortedManual := <-manualDone:
		if abortedManual == nil || abortedManual.Status != "aborted_circuit_breaker" || !abortedManual.CircuitBreaker.Tripped {
			t.Fatalf("expected manually aborted run to finish as aborted_circuit_breaker, got %+v", abortedManual)
		}
	case <-time.After(6 * time.Second):
		t.Fatalf("manual abort did not stop running QA plan within 6s")
	}
}
