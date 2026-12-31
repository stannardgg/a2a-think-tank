package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/google/uuid"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const qaGuardrailPolicySettingKey = "qa_guardrail_policy"

// QAGovernanceService manages the three QA governance pillars:
// 1. Environment isolation (staged execution ordering + per-specialist TestContext tenant/sandbox allocation)
// 2. Hallucination suppression (deterministic evidence-chain verification: confirmed_defect vs suspected_alert)
// 3. Security boundaries & runaway prevention (Scope Whitelist + global 5xx Circuit Breaker with A2A Task Cancel)
type QAGovernanceService struct {
	settingRepo    domain.SettingRepository
	qaRunRepo      domain.QARunRepository
	toolExecRepo   domain.ToolExecutionRepository
	agentSvc       *AgentService
	client         domain.A2AClient
	pub            domain.EventPublisher
	sandboxBaseDir string

	mu         sync.Mutex
	activeRuns map[string]*activeQARun
	asyncWG    sync.WaitGroup // tracks background async QA plan executions
}

func NewQAGovernanceService(
	settingRepo domain.SettingRepository,
	qaRunRepo domain.QARunRepository,
	toolExecRepo domain.ToolExecutionRepository,
	agentSvc *AgentService,
	client domain.A2AClient,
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
				return norm, domain.NewValidationError("无效的 CIDR 网段 %q: %v", c, err)
			}
		} else if net.ParseIP(c) == nil {
			return norm, domain.NewValidationError("无效的 IP 地址 %q", c)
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

// ActiveRunIDs returns a snapshot set of QA run IDs currently executing so storage GC never
// removes an in-flight sandbox directory.
func (g *QAGovernanceService) ActiveRunIDs() map[string]bool {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.activeRuns) == 0 {
		return nil
	}
	out := make(map[string]bool, len(g.activeRuns))
	for id := range g.activeRuns {
		out[id] = true
	}
	return out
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
	return g.runStagedQAPlanWithHooks(ctx, req, onSubEvent, onFinding, onGovernanceEvent, nil)
}

// RunStagedQAPlanAsync creates the QA run synchronously (returning as soon as the run record
// exists so HTTP callers can respond 202 + run_id) and executes the multi-stage plan in the
// background. Execution errors that occur before the run record is created are returned directly.
func (g *QAGovernanceService) RunStagedQAPlanAsync(req harness.StagedQAPlanRequest) (*domain.QARunRecord, error) {
	if g == nil || g.agentSvc == nil || g.client == nil {
		return nil, domain.NewInternalError(errors.New("QA governance service dependencies not initialized"))
	}
	type readyResult struct {
		run *domain.QARunRecord
		err error
	}
	readyCh := make(chan readyResult, 1)
	var once sync.Once
	signal := func(res readyResult) {
		once.Do(func() { readyCh <- res })
	}

	g.asyncWG.Add(1)
	go func() {
		defer g.asyncWG.Done()
		defer func() {
			if r := recover(); r != nil {
				obs.Logger(context.Background()).Error("qa async run panic", "panic", fmt.Sprint(r))
				signal(readyResult{err: domain.InternalErrorf("QA 任务执行异常: %v", r)})
			}
		}()
		runCtx, runCancel := context.WithTimeout(context.Background(), domain.DefaultAgentWaitTimeout)
		defer runCancel()
		run, err := g.runStagedQAPlanWithHooks(runCtx, req, nil, nil, nil, func(run *domain.QARunRecord) {
			// Hand the HTTP layer a detached snapshot: the background goroutine keeps mutating
			// the live record (stages/findings/status) while the response is being serialized.
			signal(readyResult{run: cloneQARunRecordSnapshot(run)})
		})
		signal(readyResult{run: run, err: err})
	}()

	select {
	case res := <-readyCh:
		return res.run, res.err
	case <-time.After(15 * time.Second):
		return nil, domain.NewInternalError(errors.New("QA 任务入队超时，请稍后重试"))
	}
}

// cloneQARunRecordSnapshot deep-copies a QA run record at a single point in time so callers
// (HTTP JSON serialization) never race with background mutations of the live pointer.
func cloneQARunRecordSnapshot(run *domain.QARunRecord) *domain.QARunRecord {
	if run == nil {
		return nil
	}
	raw, err := json.Marshal(run)
	if err == nil {
		var out domain.QARunRecord
		if unmarshalErr := json.Unmarshal(raw, &out); unmarshalErr == nil {
			return &out
		}
	}
	cp := *run
	return &cp
}

func (g *QAGovernanceService) runStagedQAPlanWithHooks(
	ctx context.Context,
	req harness.StagedQAPlanRequest,
	onSubEvent func(ev harness.ToolEvent),
	onFinding func(f domain.QAFinding),
	onGovernanceEvent func(data map[string]any),
	onReady func(run *domain.QARunRecord),
) (*domain.QARunRecord, error) {
	if g == nil || g.agentSvc == nil || g.client == nil {
		return nil, domain.NewInternalError(errors.New("QA governance service dependencies not initialized"))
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
		if onReady != nil {
			onReady(blockedRun)
		}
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
		return nil, domain.NewValidationError("未解析到任何可执行的专家测试任务")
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
	if onReady != nil {
		onReady(runRecord)
	}

	active := newActiveQARun(ctx, req, runID, breakerCfg, effectiveScope, g.client, func(st domain.CircuitBreakerState) {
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
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		runRecord.Status = "timed_out"
		runRecord.Summary = fmt.Sprintf(
			"测试编排达到等待时间上限，已保留已执行的阶段结果与证据；累计核验确认缺陷 %d 项、疑似告警 %d 项，可输入「继续」恢复未完成测试。",
			runRecord.ConfirmedDefects, runRecord.SuspectedAlerts,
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

var nonSlugRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

func (g *QAGovernanceService) persistCreate(ctx context.Context, run *domain.QARunRecord) {
	if g.qaRunRepo == nil {
		return
	}
	if err := g.qaRunRepo.Create(ctx, run); err != nil && run != nil {
		obs.Logger(ctx).Error("persist QA run create failed", "qa_run_id", run.ID, "error", err)
	}
}

func (g *QAGovernanceService) persistUpdate(ctx context.Context, run *domain.QARunRecord) {
	if g.qaRunRepo == nil {
		return
	}
	if err := g.qaRunRepo.Update(ctx, run); err != nil && run != nil {
		obs.Logger(ctx).Error("persist QA run update failed", "qa_run_id", run.ID, "error", err)
	}
}

// Shutdown aborts all in-flight QA runs and waits (bounded by ctx) for async runners to unwind.
func (g *QAGovernanceService) Shutdown(ctx context.Context) {
	if g == nil {
		return
	}
	g.mu.Lock()
	runs := make([]*activeQARun, 0, len(g.activeRuns))
	for id, r := range g.activeRuns {
		delete(g.activeRuns, id)
		if r != nil {
			runs = append(runs, r)
		}
	}
	g.mu.Unlock()
	for _, r := range runs {
		r.Trip("service shutdown")
		if r.runCancel != nil {
			r.runCancel()
		}
	}
	done := make(chan struct{})
	go func() {
		g.asyncWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// RecoverStaleRuns resets QA runs and tool execution audit rows left in non-terminal states by a crash.
func (g *QAGovernanceService) RecoverStaleRuns(ctx context.Context) (int64, int64, error) {
	if g == nil {
		return 0, 0, nil
	}
	var qaCount, toolCount int64
	if g.qaRunRepo != nil {
		n, err := g.qaRunRepo.RecoverStaleRunning(ctx)
		if err != nil {
			return 0, 0, err
		}
		qaCount = n
	}
	if g.toolExecRepo != nil {
		n, err := g.toolExecRepo.RecoverStaleProcessing(ctx)
		if err != nil {
			return qaCount, 0, err
		}
		toolCount = n
	}
	return qaCount, toolCount, nil
}
