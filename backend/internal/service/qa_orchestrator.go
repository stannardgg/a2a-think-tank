package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/google/uuid"
)

const qaGuardrailPolicySettingKey = "qa_guardrail_policy"

// QAGovernanceService manages the three QA governance pillars:
// 1. Environment isolation (staged execution ordering + per-specialist TestContext tenant/sandbox allocation)
// 2. Hallucination suppression (deterministic evidence-chain verification: confirmed_defect vs suspected_alert)
// 3. Security boundaries & runaway prevention (Scope Whitelist + global 5xx Circuit Breaker with A2A Task Cancel)
type QAGovernanceService struct {
	settingRepo    *repository.SettingRepo
	qaRunRepo      *repository.QARunRepo
	toolExecRepo   *repository.ToolExecutionRepo
	agentSvc       *AgentService
	client         *a2acli.Client
	pub            domain.EventPublisher
	sandboxBaseDir string

	mu         sync.Mutex
	activeRuns map[string]*activeQARun
}

func NewQAGovernanceService(
	settingRepo *repository.SettingRepo,
	qaRunRepo *repository.QARunRepo,
	toolExecRepo *repository.ToolExecutionRepo,
	agentSvc *AgentService,
	client *a2acli.Client,
	pub domain.EventPublisher,
	sandboxBaseDir string,
) *QAGovernanceService {
	if strings.TrimSpace(sandboxBaseDir) == "" {
		sandboxBaseDir = filepath.Join(os.TempDir(), "thinktank_qa_sandboxes")
	}
	_ = os.MkdirAll(sandboxBaseDir, 0o755)
	return &QAGovernanceService{
		settingRepo:    settingRepo,
		qaRunRepo:      qaRunRepo,
		toolExecRepo:   toolExecRepo,
		agentSvc:       agentSvc,
		client:         client,
		pub:            pub,
		sandboxBaseDir: sandboxBaseDir,
		activeRuns:     make(map[string]*activeQARun),
	}
}

// GetGuardrailPolicy loads the persisted QAGuardrailPolicy or returns safe defaults.
func (g *QAGovernanceService) GetGuardrailPolicy(ctx context.Context) domain.QAGuardrailPolicy {
	def := domain.DefaultQAGuardrailPolicy().Normalize()
	if g == nil || g.settingRepo == nil {
		return def
	}
	all, err := g.settingRepo.GetAll(ctx)
	if err != nil {
		return def
	}
	raw := strings.TrimSpace(all[qaGuardrailPolicySettingKey])
	if raw == "" {
		return def
	}
	var parsed domain.QAGuardrailPolicy
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return def
	}
	return parsed.Normalize()
}

// UpdateGuardrailPolicy validates and persists a QAGuardrailPolicy.
func (g *QAGovernanceService) UpdateGuardrailPolicy(ctx context.Context, in domain.QAGuardrailPolicy) (domain.QAGuardrailPolicy, error) {
	norm := in.Normalize()
	for _, c := range norm.Scope.AllowedCIDRs {
		if strings.Contains(c, "/") {
			if _, _, err := net.ParseCIDR(c); err != nil {
				return norm, fmt.Errorf("无效的 CIDR 网段 %q: %w", c, err)
			}
		} else if net.ParseIP(c) == nil {
			return norm, fmt.Errorf("无效的 IP 地址 %q", c)
		}
	}
	if g.settingRepo == nil {
		return norm, nil
	}
	b, err := json.Marshal(norm)
	if err != nil {
		return norm, err
	}
	if err := g.settingRepo.SetMany(ctx, map[string]string{
		qaGuardrailPolicySettingKey: string(b),
	}); err != nil {
		return norm, err
	}
	return norm, nil
}

// ValidateScopeURL validates a single target URL against the currently configured Scope Whitelist.
func (g *QAGovernanceService) ValidateScopeURL(ctx context.Context, rawURL string) error {
	if g == nil {
		return nil
	}
	policy := g.GetGuardrailPolicy(ctx)
	return policy.Scope.ValidateURL(rawURL)
}

// ListRuns returns persisted QA runs ordered newest first.
func (g *QAGovernanceService) ListRuns(ctx context.Context, conversationID string, limit int) ([]domain.QARunRecord, error) {
	if g == nil || g.qaRunRepo == nil {
		return []domain.QARunRecord{}, nil
	}
	return g.qaRunRepo.List(ctx, conversationID, limit)
}

// GetRun retrieves a single persisted QA run by ID.
func (g *QAGovernanceService) GetRun(ctx context.Context, runID string) (*domain.QARunRecord, error) {
	if g == nil || g.qaRunRepo == nil {
		return nil, repository.ErrNotFound
	}
	return g.qaRunRepo.GetByID(ctx, runID)
}

// RecordRunHTTPStatus feeds live HTTP telemetry (e.g., from specialist shell/tool output) into an active run's 5xx circuit breaker.
func (g *QAGovernanceService) RecordRunHTTPStatus(runID string, statusCode int, source string) {
	if g == nil || strings.TrimSpace(runID) == "" {
		return
	}
	g.mu.Lock()
	active := g.activeRuns[runID]
	g.mu.Unlock()
	if active != nil {
		active.RecordHTTPStatus(statusCode, source)
	}
}

// AbortRun manually trips the circuit breaker for an active QA run, broadcasting A2A Task Cancel to all running specialists.
func (g *QAGovernanceService) AbortRun(ctx context.Context, runID string, reason string) (*domain.CircuitBreakerState, error) {
	if g == nil {
		return nil, errors.New("QA governance service not initialized")
	}
	g.mu.Lock()
	active := g.activeRuns[runID]
	g.mu.Unlock()
	if active == nil {
		return nil, fmt.Errorf("未找到运行中的 QA 任务 %s（可能已完成或已中止）", runID)
	}
	if strings.TrimSpace(reason) == "" {
		reason = "用户手动触发紧急熔断（A2A Task Cancel）"
	}
	st := active.Trip(reason)
	return &st, nil
}

type activeSubTask struct {
	agent      *domain.Agent
	authHeader string
	a2aTaskID  string
	cancel     context.CancelFunc
}

type activeQARun struct {
	runID          string
	conversationID string
	messageID      string
	callerAgentID  string
	taskRunID      string
	cfg            domain.CircuitBreakerConfig
	client         *a2acli.Client
	runCtx         context.Context
	runCancel      context.CancelFunc
	onTrip         func(state domain.CircuitBreakerState)

	mu         sync.Mutex
	state      domain.CircuitBreakerState
	activeSubs map[string]*activeSubTask
}

func newActiveQARun(
	parentCtx context.Context,
	req harness.StagedQAPlanRequest,
	runID string,
	cfg domain.CircuitBreakerConfig,
	client *a2acli.Client,
	onTrip func(state domain.CircuitBreakerState),
) *activeQARun {
	runCtx, runCancel := context.WithCancel(parentCtx)
	return &activeQARun{
		runID:          runID,
		conversationID: req.ConversationID,
		messageID:      req.MessageID,
		callerAgentID:  req.CallerAgentID,
		taskRunID:      req.TaskRunID,
		cfg:            cfg,
		client:         client,
		runCtx:         runCtx,
		runCancel:      runCancel,
		onTrip:         onTrip,
		state: domain.CircuitBreakerState{
			Enabled:     cfg.Enabled,
			Max5xxRate:  cfg.Max5xxRate,
			Max5xxCount: cfg.Max5xxCount,
		},
		activeSubs: make(map[string]*activeSubTask),
	}
}

func (a *activeQARun) RegisterSubTask(key string, agent *domain.Agent, authHeader string, cancel context.CancelFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.activeSubs[key] = &activeSubTask{
		agent:      agent,
		authHeader: authHeader,
		cancel:     cancel,
	}
	if a.state.Tripped && cancel != nil {
		cancel()
	}
}

func (a *activeQARun) SetSubTaskID(key, taskID string) {
	if taskID == "" {
		return
	}
	a.mu.Lock()
	sub := a.activeSubs[key]
	tripped := a.state.Tripped
	var agent *domain.Agent
	var authHeader string
	if sub != nil {
		sub.a2aTaskID = taskID
		agent = sub.agent
		authHeader = sub.authHeader
	}
	a.mu.Unlock()

	if tripped && agent != nil && a.client != nil {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = a.client.CancelTask(bgCtx, agent, authHeader, taskID)
		}()
	}
}

func (a *activeQARun) UnregisterSubTask(key string) {
	a.mu.Lock()
	delete(a.activeSubs, key)
	a.mu.Unlock()
}

func (a *activeQARun) IsTripped() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.Tripped
}

func (a *activeQARun) Snapshot() domain.CircuitBreakerState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

func (a *activeQARun) RecordHTTPStatus(statusCode int, source string) bool {
	a.mu.Lock()
	a.state.ObservedTotal++
	if statusCode >= 500 || statusCode == 0 {
		a.state.Observed5xx++
	}
	if a.state.ObservedTotal > 0 {
		a.state.Observed5xxRate = float64(a.state.Observed5xx) / float64(a.state.ObservedTotal)
	}
	if !a.cfg.Enabled || a.state.Tripped {
		tripped := a.state.Tripped
		a.mu.Unlock()
		return tripped
	}

	var tripReason string
	if a.state.Observed5xx >= a.cfg.Max5xxCount {
		tripReason = fmt.Sprintf(
			"被测目标 5xx 异常次数达到熔断硬上限 (%d/%d，错误率 %.1f%%，触发源: %s)，已触发全局紧急熔断并向所有专家发送 A2A Task Cancel",
			a.state.Observed5xx, a.cfg.Max5xxCount, a.state.Observed5xxRate*100, source,
		)
	} else if a.state.ObservedTotal >= a.cfg.MinSamples && a.state.Observed5xxRate > a.cfg.Max5xxRate {
		tripReason = fmt.Sprintf(
			"被测目标 5xx 错误率 %.1f%% 超过熔断阈值 %.1f%%（样本 %d/%d，触发源: %s），已触发全局紧急熔断并向所有专家发送 A2A Task Cancel",
			a.state.Observed5xxRate*100, a.cfg.Max5xxRate*100, a.state.Observed5xx, a.state.ObservedTotal, source,
		)
	}
	a.mu.Unlock()

	if tripReason != "" {
		a.Trip(tripReason)
		return true
	}
	return false
}

func (a *activeQARun) Trip(reason string) domain.CircuitBreakerState {
	a.mu.Lock()
	if a.state.Tripped {
		snap := a.state
		a.mu.Unlock()
		return snap
	}
	now := time.Now()
	a.state.Tripped = true
	a.state.TrippedAt = &now
	a.state.Reason = reason

	subs := make([]*activeSubTask, 0, len(a.activeSubs))
	for _, s := range a.activeSubs {
		cp := *s
		subs = append(subs, &cp)
	}
	a.mu.Unlock()

	// Immediately broadcast A2A tasks/cancel to every running specialist task AND cancel their contexts.
	var canceledCount int32
	var wg sync.WaitGroup
	for _, sub := range subs {
		wg.Add(1)
		go func(s *activeSubTask) {
			defer wg.Done()
			if s.a2aTaskID != "" && s.agent != nil && a.client != nil {
				cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = a.client.CancelTask(cancelCtx, s.agent, s.authHeader, s.a2aTaskID)
				cancel()
			}
			if s.cancel != nil {
				s.cancel()
			}
			atomic.AddInt32(&canceledCount, 1)
		}(sub)
	}
	wg.Wait()

	// Cancel overall run context so no subsequent stages or health probes proceed.
	a.runCancel()

	a.mu.Lock()
	a.state.CanceledTasksCount = int(canceledCount)
	snap := a.state
	a.mu.Unlock()

	if a.onTrip != nil {
		a.onTrip(snap)
	}
	return snap
}

func (a *activeQARun) StartHealthProbe(probeURL string) {
	if !a.cfg.Enabled || strings.TrimSpace(probeURL) == "" {
		return
	}
	u, err := url.Parse(strings.TrimSpace(probeURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	probeClient := &http.Client{
		Timeout: time.Duration(a.cfg.ProbeTimeoutSec) * time.Second,
	}

	probeOnce := func() {
		if a.runCtx.Err() != nil || a.IsTripped() {
			return
		}
		req, reqErr := http.NewRequestWithContext(a.runCtx, http.MethodGet, probeURL, nil)
		if reqErr != nil {
			return
		}
		resp, doErr := probeClient.Do(req)
		if doErr != nil {
			if a.runCtx.Err() != nil {
				return
			}
			a.RecordHTTPStatus(http.StatusServiceUnavailable, "health_probe_unreachable")
			return
		}
		_ = resp.Body.Close()
		a.RecordHTTPStatus(resp.StatusCode, "health_probe")
	}

	go func() {
		interval := time.Duration(a.cfg.ProbeIntervalSec) * time.Second
		if interval < time.Second {
			interval = time.Second
		}
		// Run a quick early check after 200ms so already-failing targets are detected promptly.
		initTimer := time.NewTimer(200 * time.Millisecond)
		defer initTimer.Stop()
		select {
		case <-a.runCtx.Done():
			return
		case <-initTimer.C:
			probeOnce()
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-a.runCtx.Done():
				return
			case <-ticker.C:
				probeOnce()
			}
		}
	}()
}

// RunStagedQAPlan executes a full governed multi-specialist QA plan with:
// - Scope Whitelist pre-validation & narrowing protection
// - Staged isolation (Stage 1 analysis -> Stage 2 readonly/light parallel -> Stage 3 intrusive/heavy sequential)
// - Dedicated per-specialist TestContext (tenant/account/dataPrefix/sandboxDir)
// - Deterministic evidence-chain verification (confirmed_defect vs suspected_alert)
// - Global 5xx circuit breaker with active health probing, passive tool telemetry, and A2A Task Cancel broadcast
func (g *QAGovernanceService) RunStagedQAPlan(
	ctx context.Context,
	req harness.StagedQAPlanRequest,
	onSubEvent func(ev harness.ToolEvent),
	onFinding func(f domain.QAFinding),
	onGovernanceEvent func(data map[string]any),
) (*domain.QARunRecord, error) {
	if g == nil || g.agentSvc == nil || g.client == nil {
		return nil, errors.New("QA governance service dependencies not initialized")
	}

	policy := g.GetGuardrailPolicy(ctx)
	runID := "qarun_" + uuid.NewString()[:8]
	startedAt := time.Now()

	emitGov := func(eventType string, payload map[string]any) {
		ev := map[string]any{
			"kind":       "qa_governance_event",
			"event_type": eventType,
			"run_id":     runID,
			"target_url": strings.TrimSpace(req.TargetURL),
			"timestamp":  time.Now().UnixMilli(),
		}
		for k, v := range payload {
			ev[k] = v
		}
		if onGovernanceEvent != nil {
			onGovernanceEvent(ev)
		}
		if g.pub != nil && strings.TrimSpace(req.ConversationID) != "" && (onGovernanceEvent == nil || eventType == "circuit_breaker_tripped") {
			g.pub.Publish(req.ConversationID, domain.StreamEnvelope{
				Event:          "qa.governance",
				ConversationID: req.ConversationID,
				MessageID:      req.MessageID,
				AgentID:        req.CallerAgentID,
				TaskRunID:      req.TaskRunID,
				Data:           ev,
			})
		}
	}

	// 1. Resolve & strictly enforce Scope Whitelist (agent can only narrow, NEVER widen user's Scope policy).
	effectiveScope, scopeErr := resolveEffectiveScope(policy.Scope, req.ScopeDomains, req.ScopeCIDRs)
	if scopeErr == nil {
		scopeErr = validatePlanTargetsAgainstScope(effectiveScope, req)
	}
	if scopeErr != nil {
		now := time.Now()
		blockedRun := &domain.QARunRecord{
			ID:             runID,
			ConversationID: req.ConversationID,
			TargetURL:      strings.TrimSpace(req.TargetURL),
			Status:         "blocked_scope",
			Summary:        "Scope 白名单安全边界拦截：" + scopeErr.Error(),
			Scope:          effectiveScope,
			CircuitBreaker: domain.CircuitBreakerState{
				Enabled:     policy.CircuitBreaker.Enabled,
				Max5xxRate:  policy.CircuitBreaker.Max5xxRate,
				Max5xxCount: policy.CircuitBreaker.Max5xxCount,
			},
			Stages:     []domain.QAStageSummary{},
			Findings:   []domain.QAFinding{},
			StartedAt:  startedAt,
			FinishedAt: &now,
		}
		g.persistCreate(ctx, blockedRun)
		emitGov("scope_blocked", map[string]any{
			"status": "blocked_scope",
			"reason": blockedRun.Summary,
		})
		return blockedRun, nil
	}

	// 2. Build ordered execution stages (Stage 1 Analysis -> Stage 2 Readonly/Light -> Stage 3 Intrusive/Heavy).
	plannedStages, err := g.buildStages(ctx, policy, req)
	if err != nil {
		return nil, err
	}
	if len(plannedStages) == 0 {
		return nil, errors.New("未解析到任何可执行的专家测试任务")
	}

	// 3. Configure effective 5xx Circuit Breaker (caller may tighten thresholds, never weaken global caps).
	breakerCfg := policy.CircuitBreaker
	if req.Max5xxRate != nil && *req.Max5xxRate > 0 && *req.Max5xxRate <= 1 {
		if !breakerCfg.Enabled || *req.Max5xxRate < breakerCfg.Max5xxRate {
			breakerCfg.Max5xxRate = *req.Max5xxRate
		}
	}
	if req.Max5xxCount != nil && *req.Max5xxCount >= 1 {
		if !breakerCfg.Enabled || *req.Max5xxCount < breakerCfg.Max5xxCount {
			breakerCfg.Max5xxCount = *req.Max5xxCount
		}
	}

	runRecord := &domain.QARunRecord{
		ID:             runID,
		ConversationID: req.ConversationID,
		TargetURL:      strings.TrimSpace(req.TargetURL),
		Status:         "running",
		Scope:          effectiveScope,
		CircuitBreaker: domain.CircuitBreakerState{
			Enabled:     breakerCfg.Enabled,
			Max5xxRate:  breakerCfg.Max5xxRate,
			Max5xxCount: breakerCfg.Max5xxCount,
		},
		Stages:    make([]domain.QAStageSummary, len(plannedStages)),
		Findings:  make([]domain.QAFinding, 0),
		StartedAt: startedAt,
	}
	for i, ps := range plannedStages {
		runRecord.Stages[i] = domain.QAStageSummary{
			StageIndex: i + 1,
			Name:       ps.name,
			Kind:       ps.kind,
			Mode:       ps.mode,
			Status:     "pending",
			Tasks:      make([]domain.QAStageTaskResult, len(ps.tasks)),
		}
		for j, t := range ps.tasks {
			runRecord.Stages[i].Tasks[j] = domain.QAStageTaskResult{
				AgentID:   t.agentID,
				AgentName: t.agentName,
				Skill:     t.skill,
				Status:    "pending",
			}
		}
	}
	g.persistCreate(ctx, runRecord)

	active := newActiveQARun(ctx, req, runID, breakerCfg, g.client, func(st domain.CircuitBreakerState) {
		emitGov("circuit_breaker_tripped", map[string]any{
			"status":          "aborted_circuit_breaker",
			"reason":          st.Reason,
			"circuit_breaker": st,
		})
	})

	g.mu.Lock()
	g.activeRuns[runID] = active
	g.mu.Unlock()
	defer func() {
		active.runCancel()
		g.mu.Lock()
		delete(g.activeRuns, runID)
		g.mu.Unlock()
	}()

	// Start active target health probe if configured.
	probeURL := resolveProbeURL(req.TargetURL, req.ProbeURL, breakerCfg.ProbePath)
	active.StartHealthProbe(probeURL)

	emitGov("run_started", map[string]any{
		"status":      "running",
		"stage_count": len(plannedStages),
		"probe_url":   probeURL,
	})

	var recordMu sync.Mutex
	seenFindingKeys := make(map[string]bool)
	tenantSlot := 0
	shortRunID := strings.TrimPrefix(runID, "qarun_")

	addVerifiedFinding := func(f domain.QAFinding, sandboxDir string, taskExecs []domain.ToolExecution) domain.QAFinding {
		f.RunID = runID
		verifyWorkDir := sandboxDir
		if wd := strings.TrimSpace(req.WorkingDir); wd != "" {
			verifyWorkDir = wd
		}
		if policy.RequireEvidenceChain {
			f = harness.VerifyQAFinding(f, sandboxDir, verifyWorkDir, taskExecs)
		} else if f.Classification == "" {
			f.Classification = domain.FindingConfirmedDefect
		}

		dedupeKey := strings.ToLower(strings.TrimSpace(f.AgentID + "|" + f.Title))
		recordMu.Lock()
		if f.ID != "" && seenFindingKeys["id:"+f.ID] {
			recordMu.Unlock()
			return f
		}
		if dedupeKey != "|" && seenFindingKeys["key:"+dedupeKey] {
			recordMu.Unlock()
			return f
		}
		if f.ID != "" {
			seenFindingKeys["id:"+f.ID] = true
		}
		if dedupeKey != "|" {
			seenFindingKeys["key:"+dedupeKey] = true
		}
		runRecord.Findings = append(runRecord.Findings, f)
		if f.Classification == domain.FindingConfirmedDefect {
			runRecord.ConfirmedDefects++
		} else {
			runRecord.SuspectedAlerts++
		}
		recordMu.Unlock()

		if onFinding != nil {
			onFinding(f)
		} else if g.pub != nil && strings.TrimSpace(req.ConversationID) != "" {
			g.pub.Publish(req.ConversationID, domain.StreamEnvelope{
				Event:          "qa.finding",
				ConversationID: req.ConversationID,
				MessageID:      req.MessageID,
				AgentID:        f.AgentID,
				TaskRunID:      req.TaskRunID,
				Data: map[string]any{
					"kind":    "qa_finding_artifact",
					"finding": f,
				},
			})
		}
		return f
	}

	// 4. Execute each stage strictly in order (Stage 1 -> Stage 2 -> Stage 3).
	for sIdx, stage := range plannedStages {
		stageSummary := &runRecord.Stages[sIdx]
		if active.IsTripped() || active.runCtx.Err() != nil {
			status := "canceled"
			taskStatus := "canceled"
			if active.IsTripped() {
				status = "aborted_circuit_breaker"
				taskStatus = "skipped_circuit_breaker"
			}
			stageSummary.Status = status
			for tIdx := range stageSummary.Tasks {
				stageSummary.Tasks[tIdx].Status = taskStatus
			}
			continue
		}

		stageStart := time.Now()
		stageSummary.Status = "running"
		g.persistUpdate(ctx, runRecord)
		emitGov("stage_started", map[string]any{
			"stage_index": stageSummary.StageIndex,
			"stage_name":  stage.name,
			"stage_kind":  stage.kind,
			"mode":        stage.mode,
			"task_count":  len(stage.tasks),
			"status":      "running",
		})

		// Allocate isolated TestContext for every specialist task in this stage upfront so each gets a distinct tenant & sandbox.
		taskContexts := make([]*domain.TestContext, len(stage.tasks))
		for tIdx, task := range stage.tasks {
			tenantID := allocateTenantID(policy.TenantPool, shortRunID, tenantSlot)
			tenantSlot++
			slug := sanitizeSlug(task.slug)
			sandboxDir := filepath.Join(g.sandboxBaseDir, runID, fmt.Sprintf("stage%d_t%02d_%s", stageSummary.StageIndex, tenantSlot, slug))
			_ = os.MkdirAll(sandboxDir, 0o755)
			taskContexts[tIdx] = &domain.TestContext{
				RunID:                runID,
				StageName:            stage.name,
				StageKind:            stage.kind,
				TargetURL:            strings.TrimSpace(req.TargetURL),
				TenantID:             tenantID,
				AccountID:            fmt.Sprintf("acct_%s_%s", tenantID, slug),
				DataPrefix:           fmt.Sprintf("qa_%s_t%02d_", shortRunID, tenantSlot),
				SandboxDir:           sandboxDir,
				ScopePolicy:          effectiveScope,
				RequireEvidenceChain: policy.RequireEvidenceChain,
			}
			stageSummary.Tasks[tIdx].TestContext = taskContexts[tIdx]
		}

		runOneTask := func(tIdx int, task plannedQATask, testCtx *domain.TestContext) {
			if active.IsTripped() || active.runCtx.Err() != nil {
				status := "canceled"
				if active.IsTripped() {
					status = "skipped_circuit_breaker"
				}
				recordMu.Lock()
				stageSummary.Tasks[tIdx] = domain.QAStageTaskResult{
					AgentID:     task.agentID,
					AgentName:   task.agentName,
					Skill:       task.skill,
					Status:      status,
					TestContext: testCtx,
				}
				recordMu.Unlock()
				return
			}

			if task.target == nil {
				recordMu.Lock()
				stageSummary.Tasks[tIdx] = domain.QAStageTaskResult{
					AgentName:   task.agentName,
					Skill:       task.skill,
					Status:      "failed",
					Error:       task.resolveErr,
					TestContext: testCtx,
				}
				recordMu.Unlock()
				return
			}

			subCtx, subCancel := context.WithCancel(active.runCtx)
			defer subCancel()

			subKey := fmt.Sprintf("s%d_t%d_%s", stageSummary.StageIndex, tIdx, task.target.ID)
			authHeader := g.agentSvc.DecryptAuthHeader(task.target)
			active.RegisterSubTask(subKey, task.target, authHeader, subCancel)
			defer active.UnregisterSubTask(subKey)

			prompt := buildScopedSpecialistPrompt(task, testCtx)
			meta := map[string]any{
				"conversation_id":  req.ConversationID,
				"message_id":       req.MessageID,
				"task_run_id":      req.TaskRunID,
				"delegation_depth": req.DelegationDepth + 1,
				"caller_agent_id":  req.CallerAgentID,
				"test_context":     testCtx,
			}
			if wd := strings.TrimSpace(req.WorkingDir); wd != "" {
				meta["working_dir"] = wd
			}

			var taskFindings []domain.QAFinding
			var findingsMu sync.Mutex

			res, invokeErr := invokeAgentWithCallbacks(
				subCtx,
				g.agentSvc,
				g.client,
				task.target,
				prompt,
				meta,
				func(a2aTaskID string) {
					active.SetSubTaskID(subKey, a2aTaskID)
				},
				func(subEv harness.ToolEvent) {
					if onSubEvent != nil {
						subEv.DisplayName = fmt.Sprintf("[Stage %d · %s] %s", stageSummary.StageIndex, task.target.Name, subEv.DisplayName)
						onSubEvent(subEv)
					}
				},
				func(f domain.QAFinding) {
					if f.AgentID == "" {
						f.AgentID = task.target.ID
					}
					if f.AgentName == "" {
						f.AgentName = task.target.Name
					}
					if f.Stage == "" {
						f.Stage = stage.name
					}
					if f.Skill == "" {
						f.Skill = task.skill
					}
					findingsMu.Lock()
					taskFindings = append(taskFindings, f)
					findingsMu.Unlock()
				},
				func(statusCode int, source string) {
					active.RecordHTTPStatus(statusCode, task.target.Name+":"+source)
				},
			)

			// Gather executed tool audit rows for deterministic cross-verification of any text-extracted or remote findings.
			var taskExecs []domain.ToolExecution
			if g.toolExecRepo != nil && strings.TrimSpace(req.ConversationID) != "" {
				if allExecs, err := g.toolExecRepo.List(context.Background(), req.ConversationID, 120); err == nil {
					for _, ex := range allExecs {
						if ex.AgentID == task.target.ID && !ex.CreatedAt.Before(stageStart.Add(-1*time.Second)) {
							taskExecs = append(taskExecs, ex)
						}
					}
				}
			}

			// Also extract optional ```qa_findings JSON blocks from the specialist's text reply so remote agents
			// are equally subject to the deterministic evidence-chain gate.
			if res != nil && strings.TrimSpace(res.Response) != "" {
				for _, tf := range harness.ExtractStructuredFindingsFromText(res.Response) {
					if tf.AgentID == "" {
						tf.AgentID = task.target.ID
					}
					if tf.AgentName == "" {
						tf.AgentName = task.target.Name
					}
					if tf.Stage == "" {
						tf.Stage = stage.name
					}
					if tf.Skill == "" {
						tf.Skill = task.skill
					}
					findingsMu.Lock()
					taskFindings = append(taskFindings, tf)
					findingsMu.Unlock()
				}
			}

			confirmedCount := 0
			suspectedCount := 0
			for _, f := range taskFindings {
				vf := addVerifiedFinding(f, testCtx.SandboxDir, taskExecs)
				if vf.Classification == domain.FindingConfirmedDefect {
					confirmedCount++
				} else {
					suspectedCount++
				}
			}

			taskRes := domain.QAStageTaskResult{
				AgentID:        task.target.ID,
				AgentName:      task.target.Name,
				Skill:          task.skill,
				TestContext:    testCtx,
				ConfirmedCount: confirmedCount,
				SuspectedCount: suspectedCount,
			}
			if invokeErr != nil {
				taskRes.Status = "failed"
				taskRes.Error = invokeErr.Error()
			} else if res != nil {
				taskRes.TaskID = res.TaskID
				taskRes.Status = res.Status
				taskRes.DurationMS = res.DurationMS
				taskRes.Error = res.Error
				taskRes.Response = res.Response
			}
			if active.IsTripped() && (taskRes.Status == "canceled" || taskRes.Status == "failed") {
				taskRes.Status = "canceled"
				if taskRes.Error == "" {
					taskRes.Error = "5xx 全局熔断触发 A2A Task Cancel"
				}
			}

			recordMu.Lock()
			stageSummary.Tasks[tIdx] = taskRes
			recordMu.Unlock()
		}

		if stage.mode == "sequential" {
			for tIdx, task := range stage.tasks {
				runOneTask(tIdx, task, taskContexts[tIdx])
				if active.IsTripped() || active.runCtx.Err() != nil {
					for rem := tIdx + 1; rem < len(stage.tasks); rem++ {
						status := "canceled"
						if active.IsTripped() {
							status = "skipped_circuit_breaker"
						}
						stageSummary.Tasks[rem].Status = status
						stageSummary.Tasks[rem].TestContext = taskContexts[rem]
					}
					break
				}
			}
		} else {
			var wg sync.WaitGroup
			for tIdx, task := range stage.tasks {
				wg.Add(1)
				go func(idx int, t plannedQATask, tc *domain.TestContext) {
					defer wg.Done()
					runOneTask(idx, t, tc)
				}(tIdx, task, taskContexts[tIdx])
			}
			wg.Wait()
		}

		stageSummary.DurationMS = time.Since(stageStart).Milliseconds()
		stageSummary.Status = computeStageStatus(stageSummary.Tasks, active.IsTripped(), active.runCtx.Err() != nil)
		runRecord.CircuitBreaker = active.Snapshot()
		g.persistUpdate(ctx, runRecord)

		emitGov("stage_completed", map[string]any{
			"stage_index": stageSummary.StageIndex,
			"stage_name":  stage.name,
			"stage_kind":  stage.kind,
			"mode":        stage.mode,
			"status":      stageSummary.Status,
			"duration_ms": stageSummary.DurationMS,
		})
	}

	// 5. Finalize QARunRecord and persist.
	now := time.Now()
	runRecord.FinishedAt = &now
	runRecord.CircuitBreaker = active.Snapshot()
	switch {
	case runRecord.CircuitBreaker.Tripped:
		runRecord.Status = "aborted_circuit_breaker"
		runRecord.Summary = fmt.Sprintf(
			"已触发 5xx 全局熔断（%s）；已中止 %d 个在途专家任务，累计核验确认缺陷 %d 项、疑似告警 %d 项。",
			runRecord.CircuitBreaker.Reason, runRecord.CircuitBreaker.CanceledTasksCount, runRecord.ConfirmedDefects, runRecord.SuspectedAlerts,
		)
	case ctx.Err() != nil:
		runRecord.Status = "canceled"
		runRecord.Summary = fmt.Sprintf("测试编排被取消，累计确认缺陷 %d 项、疑似告警 %d 项。", runRecord.ConfirmedDefects, runRecord.SuspectedAlerts)
	default:
		runRecord.Status = "completed"
		runRecord.Summary = fmt.Sprintf(
			"已完成 %d 个隔离阶段编排（共 %d 位专家任务）；证据链核验结果：确认缺陷 %d 项，疑似告警 %d 项；5xx 遥测 %d/%d (%.1f%%)。",
			len(runRecord.Stages), countTotalTasks(runRecord.Stages), runRecord.ConfirmedDefects, runRecord.SuspectedAlerts,
			runRecord.CircuitBreaker.Observed5xx, runRecord.CircuitBreaker.ObservedTotal, runRecord.CircuitBreaker.Observed5xxRate*100,
		)
	}
	g.persistUpdate(context.Background(), runRecord)

	emitGov("run_completed", map[string]any{
		"status":            runRecord.Status,
		"summary":           runRecord.Summary,
		"confirmed_defects": runRecord.ConfirmedDefects,
		"suspected_alerts":  runRecord.SuspectedAlerts,
		"circuit_breaker":   runRecord.CircuitBreaker,
	})

	return runRecord, nil
}

type plannedQATask struct {
	agentRef   string
	agentID    string
	agentName  string
	slug       string
	skill      string
	task       string
	target     *domain.Agent
	resolveErr string
}

type plannedQAStage struct {
	name  string
	kind  domain.QAStageKind
	mode  string // parallel | sequential
	tasks []plannedQATask
}

func (g *QAGovernanceService) buildStages(ctx context.Context, policy domain.QAGuardrailPolicy, req harness.StagedQAPlanRequest) ([]plannedQAStage, error) {
	resolveTask := func(in harness.QAPlanTaskInput) plannedQATask {
		pt := plannedQATask{
			agentRef:  strings.TrimSpace(in.Agent),
			agentName: strings.TrimSpace(in.Agent),
			slug:      strings.TrimSpace(in.Agent),
			skill:     strings.TrimSpace(in.Skill),
			task:      strings.TrimSpace(in.Task),
		}
		if pt.agentRef == "" {
			pt.resolveErr = "未指定专家 Agent"
			return pt
		}
		ag, err := g.agentSvc.FindByIDOrName(ctx, pt.agentRef)
		if err != nil {
			pt.resolveErr = "未找到目标专家 Agent: " + err.Error()
			return pt
		}
		if ag.ID == req.CallerAgentID {
			pt.resolveErr = "禁止总控 Agent 自我递归派单"
			return pt
		}
		if ag.Status == domain.AgentStatusDisabled {
			pt.resolveErr = "目标 Agent 当前处于停用状态"
			return pt
		}
		pt.target = ag
		pt.agentID = ag.ID
		pt.agentName = ag.Name
		if ag.PresetKey != "" {
			pt.slug = ag.PresetKey
		} else {
			pt.slug = ag.ID
		}
		return pt
	}

	if len(req.Stages) > 0 {
		out := make([]plannedQAStage, 0, len(req.Stages))
		for idx, st := range req.Stages {
			if len(st.Tasks) == 0 {
				continue
			}
			kind := normalizeStageKind(st.Kind)
			mode := strings.ToLower(strings.TrimSpace(st.Mode))
			if mode != "parallel" && mode != "sequential" {
				if kind == domain.QAStageIntrusiveHeavy && policy.IsolateHeavySequential {
					mode = "sequential"
				} else {
					mode = "parallel"
				}
			}
			// Always enforce sequential isolation for heavy/intrusive stage when policy demands it.
			if kind == domain.QAStageIntrusiveHeavy && policy.IsolateHeavySequential {
				mode = "sequential"
			}
			name := strings.TrimSpace(st.Name)
			if name == "" {
				name = defaultStageName(kind, idx+1)
			}
			tasks := make([]plannedQATask, 0, len(st.Tasks))
			for _, t := range st.Tasks {
				tasks = append(tasks, resolveTask(t))
			}
			out = append(out, plannedQAStage{
				name:  name,
				kind:  kind,
				mode:  mode,
				tasks: tasks,
			})
		}
		if policy.StagedExecution {
			sort.SliceStable(out, func(i, j int) bool {
				return stageKindOrder(out[i].kind) < stageKindOrder(out[j].kind)
			})
		}
		return out, nil
	}

	// Auto-partition flat tasks into Stage 1 (analysis) -> Stage 2 (readonly_light) -> Stage 3 (intrusive_heavy).
	resolved := make([]plannedQATask, 0, len(req.Tasks))
	for _, t := range req.Tasks {
		resolved = append(resolved, resolveTask(t))
	}
	if len(resolved) == 0 {
		return nil, nil
	}

	if !policy.StagedExecution {
		return []plannedQAStage{
			{
				name:  "并行隔离执行阶段",
				kind:  domain.QAStageReadonlyLight,
				mode:  "parallel",
				tasks: resolved,
			},
		}, nil
	}

	var stage1, stage2, stage3 []plannedQATask
	for _, pt := range resolved {
		switch classifyTaskStageKind(pt) {
		case domain.QAStageAnalysis:
			stage1 = append(stage1, pt)
		case domain.QAStageIntrusiveHeavy:
			stage3 = append(stage3, pt)
		default:
			stage2 = append(stage2, pt)
		}
	}

	var out []plannedQAStage
	if len(stage1) > 0 {
		out = append(out, plannedQAStage{
			name:  "Stage 1 · 变更与协议基线分析（只读）",
			kind:  domain.QAStageAnalysis,
			mode:  "parallel",
			tasks: stage1,
		})
	}
	if len(stage2) > 0 {
		out = append(out, plannedQAStage{
			name:  "Stage 2 · 只读/轻量级功能与 UI 并行测试",
			kind:  domain.QAStageReadonlyLight,
			mode:  "parallel",
			tasks: stage2,
		})
	}
	if len(stage3) > 0 {
		heavyMode := "parallel"
		if policy.IsolateHeavySequential {
			heavyMode = "sequential"
		}
		out = append(out, plannedQAStage{
			name:  "Stage 3 · 破坏性安全扫描与高负载压测（串行隔离）",
			kind:  domain.QAStageIntrusiveHeavy,
			mode:  heavyMode,
			tasks: stage3,
		})
	}
	return out, nil
}

func classifyTaskStageKind(pt plannedQATask) domain.QAStageKind {
	skillLower := strings.ToLower(pt.skill)
	nameLower := strings.ToLower(pt.agentName)
	preset := ""
	if pt.target != nil {
		preset = pt.target.PresetKey
	}

	// Stage 3: Intrusive / Heavy (security active scans, load testing, chaos injection)
	if preset == PresetKeyQASecurityCompliance || preset == PresetKeyQAPerformance {
		return domain.QAStageIntrusiveHeavy
	}
	switch skillLower {
	case "auth_bypass_check", "owasp_top10_scan", "load_test", "chaos_latency_inject":
		return domain.QAStageIntrusiveHeavy
	}
	if strings.Contains(nameLower, "安全") || strings.Contains(nameLower, "性能") ||
		strings.Contains(nameLower, "压测") || strings.Contains(nameLower, "security") ||
		strings.Contains(nameLower, "performance") || strings.Contains(nameLower, "load") ||
		strings.Contains(nameLower, "chaos") {
		return domain.QAStageIntrusiveHeavy
	}

	// Stage 1: Read-only baseline / diff / conformance analysis
	if preset == PresetKeyQACodeRegression || preset == PresetKeyQAA2AConformance {
		return domain.QAStageAnalysis
	}
	switch skillLower {
	case "diff_impact_test", "a2a_conformance_check":
		return domain.QAStageAnalysis
	}
	if strings.Contains(nameLower, "回归") || strings.Contains(nameLower, "合规") ||
		strings.Contains(nameLower, "regression") || strings.Contains(nameLower, "conformance") {
		return domain.QAStageAnalysis
	}

	// Stage 2: Readonly / lightweight functional & UI testing
	return domain.QAStageReadonlyLight
}

func normalizeStageKind(k domain.QAStageKind) domain.QAStageKind {
	switch k {
	case domain.QAStageAnalysis, domain.QAStageReadonlyLight, domain.QAStageIntrusiveHeavy:
		return k
	default:
		return domain.QAStageReadonlyLight
	}
}

func stageKindOrder(k domain.QAStageKind) int {
	switch k {
	case domain.QAStageAnalysis:
		return 1
	case domain.QAStageReadonlyLight:
		return 2
	case domain.QAStageIntrusiveHeavy:
		return 3
	default:
		return 2
	}
}

func defaultStageName(k domain.QAStageKind, idx int) string {
	switch k {
	case domain.QAStageAnalysis:
		return fmt.Sprintf("Stage %d · 基线与影响面分析", idx)
	case domain.QAStageIntrusiveHeavy:
		return fmt.Sprintf("Stage %d · 破坏性安全与压测隔离", idx)
	default:
		return fmt.Sprintf("Stage %d · 轻量级并行测试", idx)
	}
}

func buildScopedSpecialistPrompt(task plannedQATask, tc *domain.TestContext) string {
	var b strings.Builder
	if task.skill != "" {
		b.WriteString(fmt.Sprintf("[指定调用 Skill: %s]\n", task.skill))
	}
	if tc != nil {
		b.WriteString(fmt.Sprintf("[TestContext 隔离上下文] RunID=%s | Stage=%s | Tenant=%s | Account=%s | DataPrefix=%s | Sandbox=%s\n",
			tc.RunID, tc.StageName, tc.TenantID, tc.AccountID, tc.DataPrefix, tc.SandboxDir))
		if tc.TargetURL != "" {
			b.WriteString(fmt.Sprintf("[授权目标] %s\n", tc.TargetURL))
		}
	}
	b.WriteString(task.task)
	return b.String()
}

func resolveEffectiveScope(globalScope domain.ScopePolicy, reqDomains, reqCIDRs []string) (domain.ScopePolicy, error) {
	if !globalScope.EnforceScope {
		if len(reqDomains) == 0 && len(reqCIDRs) == 0 {
			return globalScope, nil
		}
		return domain.ScopePolicy{
			EnforceScope:   true,
			AllowedDomains: reqDomains,
			AllowedCIDRs:   reqCIDRs,
		}, nil
	}

	effective := domain.ScopePolicy{
		EnforceScope:   true,
		AllowedDomains: append([]string{}, globalScope.AllowedDomains...),
		AllowedCIDRs:   append([]string{}, globalScope.AllowedCIDRs...),
	}

	if len(reqDomains) > 0 {
		narrowed := make([]string, 0, len(reqDomains))
		for _, raw := range reqDomains {
			d := strings.ToLower(strings.TrimSpace(raw))
			if d == "" {
				continue
			}
			probeHost := d
			if d == "*" {
				if !containsExact(globalScope.AllowedDomains, "*") {
					return effective, fmt.Errorf("禁止通配放宽全局 Scope 白名单（不允许 '*'）")
				}
			} else {
				if strings.HasPrefix(d, "*.") {
					probeHost = "probe." + d[2:]
				}
				if err := globalScope.ValidateHost(probeHost, probeHost); err != nil {
					return effective, fmt.Errorf("请求的域名范围 %q 超出全局 Scope 白名单上限: %w", d, err)
				}
			}
			narrowed = append(narrowed, d)
		}
		if len(narrowed) > 0 {
			effective.AllowedDomains = narrowed
		}
	}

	if len(reqCIDRs) > 0 {
		narrowed := make([]string, 0, len(reqCIDRs))
		for _, raw := range reqCIDRs {
			c := strings.TrimSpace(raw)
			if c == "" {
				continue
			}
			if !isCIDRWithinGlobalScope(c, globalScope) {
				return effective, fmt.Errorf("请求的网段 %q 超出全局 Scope 白名单上限", c)
			}
			narrowed = append(narrowed, c)
		}
		if len(narrowed) > 0 {
			effective.AllowedCIDRs = narrowed
		}
	}

	return effective, nil
}

func isCIDRWithinGlobalScope(candidate string, globalScope domain.ScopePolicy) bool {
	if strings.Contains(candidate, "/") {
		ip, ipNet, err := net.ParseCIDR(candidate)
		if err != nil {
			return false
		}
		if globalScope.ValidateHost(ip.String(), ip.String()) != nil {
			return false
		}
		// Check last address in subnet is also permitted by globalScope.
		lastIP := make(net.IP, len(ipNet.IP))
		for i := range ipNet.IP {
			lastIP[i] = ipNet.IP[i] | ^ipNet.Mask[i]
		}
		return globalScope.ValidateHost(lastIP.String(), lastIP.String()) == nil
	}
	ip := net.ParseIP(candidate)
	if ip == nil {
		return false
	}
	return globalScope.ValidateHost(ip.String(), ip.String()) == nil
}

func validatePlanTargetsAgainstScope(scope domain.ScopePolicy, req harness.StagedQAPlanRequest) error {
	if !scope.EnforceScope {
		return nil
	}
	if strings.TrimSpace(req.TargetURL) != "" {
		if err := scope.ValidateURL(req.TargetURL); err != nil {
			return err
		}
	}
	if strings.TrimSpace(req.ProbeURL) != "" {
		if err := scope.ValidateURL(req.ProbeURL); err != nil {
			return err
		}
	}
	for _, t := range req.Tasks {
		for _, u := range domain.ExtractURLsFromText(t.Task) {
			if err := scope.ValidateURL(u); err != nil {
				return err
			}
		}
	}
	for _, st := range req.Stages {
		for _, t := range st.Tasks {
			for _, u := range domain.ExtractURLsFromText(t.Task) {
				if err := scope.ValidateURL(u); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func resolveProbeURL(targetURL, explicitProbeURL, probePath string) string {
	if p := strings.TrimSpace(explicitProbeURL); p != "" {
		return p
	}
	base := strings.TrimSpace(targetURL)
	if base == "" {
		return ""
	}
	pp := strings.TrimSpace(probePath)
	if pp == "" {
		return base
	}
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	if strings.HasPrefix(pp, "/") {
		u.Path = pp
	} else {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + pp
	}
	return u.String()
}

func allocateTenantID(pool []string, shortRunID string, slot int) string {
	if slot >= 0 && slot < len(pool) {
		return pool[slot]
	}
	return fmt.Sprintf("qa-tenant-%s-%02d", shortRunID, slot+1)
}

var nonSlugRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func sanitizeSlug(raw string) string {
	s := nonSlugRe.ReplaceAllString(strings.TrimSpace(raw), "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "specialist"
	}
	if len(s) > 32 {
		return s[:32]
	}
	return strings.ToLower(s)
}

func computeStageStatus(tasks []domain.QAStageTaskResult, tripped bool, canceled bool) string {
	if tripped {
		return "aborted_circuit_breaker"
	}
	if canceled {
		return "canceled"
	}
	failed := 0
	for _, t := range tasks {
		if t.Status != "completed" {
			failed++
		}
	}
	if failed == 0 {
		return "completed"
	}
	if failed == len(tasks) {
		return "failed"
	}
	return "partial_failed"
}

func countTotalTasks(stages []domain.QAStageSummary) int {
	n := 0
	for _, st := range stages {
		n += len(st.Tasks)
	}
	return n
}

func containsExact(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}

func (g *QAGovernanceService) persistCreate(ctx context.Context, run *domain.QARunRecord) {
	if g.qaRunRepo != nil {
		_ = g.qaRunRepo.Create(ctx, run)
	}
}

func (g *QAGovernanceService) persistUpdate(ctx context.Context, run *domain.QARunRecord) {
	if g.qaRunRepo != nil {
		_ = g.qaRunRepo.Update(ctx, run)
	}
}
