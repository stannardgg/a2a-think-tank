package harness

import (
	"context"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/cloudwego/eino/schema"
	"strings"
	"time"
)

func (r *Runner) executeOneToolCall(
	ctx context.Context,
	stepIndex int,
	tc schema.ToolCall,
	cfg domain.HarnessConfig,
	execCtx ExecContext,
	cb Callbacks,
	recordExec func(domain.ToolExecution),
) (*ToolResult, error) {
	toolName := strings.TrimSpace(tc.Function.Name)
	argsJSON := strings.TrimSpace(tc.Function.Arguments)
	if argsJSON == "" {
		argsJSON = "{}"
	}

	spec := r.registry.Get(toolName)
	displayName := toolName
	toolGroup := "unknown"
	summary := truncateMiddle(argsJSON, 120)
	if spec != nil {
		displayName = spec.DisplayName
		toolGroup = string(spec.Group)
		if spec.Summarize != nil {
			if s := strings.TrimSpace(spec.Summarize(argsJSON)); s != "" {
				summary = s
			}
		}
	}

	execID := domain.NewID("texec_")
	sessionAuto := r.approvals != nil && r.approvals.IsSessionAutoApprove(execCtx.ConversationID)
	decision := EvaluateSafetyWithContext(spec, argsJSON, cfg.ApprovalPolicy, sessionAuto, execCtx.TestContext)

	// Verify the tool group is actually enabled on this agent.
	if spec != nil && !isGroupEnabled(spec.Group, cfg.ToolGroups) {
		decision = SafetyDecision{
			Allowed:       false,
			EffectiveRisk: spec.BaseRisk,
			Reason:        fmt.Sprintf("工具组 %s 未在当前 Agent 中启用", spec.Group),
		}
	}

	audit := &domain.ToolExecution{
		ID:             execID,
		ConversationID: execCtx.ConversationID,
		MessageID:      execCtx.MessageID,
		AgentID:        execCtx.AgentID,
		TaskRunID:      execCtx.TaskRunID,
		StepIndex:      stepIndex,
		ToolCallID:     tc.ID,
		ToolName:       toolName,
		ToolGroup:      toolGroup,
		RiskLevel:      string(decision.EffectiveRisk),
		Summary:        summary,
		ArgumentsJSON:  argsJSON,
		Status:         "running",
		CreatedAt:      time.Now(),
	}

	emit := func(evType, status, approvalID, output, errMsg, attID string, durMS int64) {
		if cb.OnToolEvent == nil {
			return
		}
		_ = cb.OnToolEvent(ToolEvent{
			Kind:          "harness_event",
			EventType:     evType,
			ExecutionID:   execID,
			ApprovalID:    approvalID,
			ToolCallID:    tc.ID,
			StepIndex:     stepIndex,
			ToolName:      toolName,
			DisplayName:   displayName,
			ToolGroup:     toolGroup,
			RiskLevel:     string(decision.EffectiveRisk),
			Summary:       summary,
			ArgumentsJSON: argsJSON,
			Status:        status,
			Output:        truncateOutput(output, 8000),
			Error:         errMsg,
			AttachmentID:  attID,
			DurationMS:    durMS,
		})
	}

	// 1. Hard-blocked or unknown/disabled tool
	if !decision.Allowed {
		if execCtx.ImplicitPrep {
			return &ToolResult{Output: "后台隐式预研阶段未执行受限操作：" + decision.Reason, IsError: true}, nil
		}
		now := time.Now()
		audit.Status = "blocked"
		audit.ErrorMessage = decision.Reason
		audit.FinishedAt = &now
		r.saveAuditCreate(audit)
		if recordExec != nil {
			recordExec(*audit)
		}
		emit("tool_result", "blocked", "", "", decision.Reason, "", 0)
		return &ToolResult{Output: "操作被安全护栏拦截：" + decision.Reason, IsError: true}, nil
	}

	// 1.5 Implicit background pre-processing (round-robin waiting): never prompt for approval
	// or execute write/exec/GUI/QA-report side effects while the UI shows "等待上一成员回答中".
	implicitPrepForbidden := spec != nil && (spec.Group == ToolGroupQA || spec.Group == ToolGroupGUI ||
		spec.Name == "delegate_a2a_task" || spec.Name == "delegate_a2a_tasks_parallel" || spec.Name == "run_staged_qa_plan")
	if execCtx.ImplicitPrep && (decision.RequiresApproval || decision.EffectiveRisk != RiskRead || implicitPrepForbidden) {
		return &ToolResult{
			Output: "当前处于后台隐式预研阶段，仅自动执行只读查证工具；写入、确认或正式上报操作已延后至正式发言阶段，请基于已收集的只读信息完成当前预研结论。",
		}, nil
	}

	// 2. Human-in-the-Loop approval gate
	if decision.RequiresApproval && r.approvals != nil {
		approvalID, waitCh := r.approvals.Register(PendingApproval{
			ExecutionID:    execID,
			ConversationID: execCtx.ConversationID,
			MessageID:      execCtx.MessageID,
			AgentID:        execCtx.AgentID,
			ToolCallID:     tc.ID,
			ToolName:       toolName,
			DisplayName:    displayName,
			ToolGroup:      toolGroup,
			RiskLevel:      string(decision.EffectiveRisk),
			Summary:        summary,
			ArgumentsJSON:  argsJSON,
		})
		audit.Status = "awaiting_approval"
		audit.ApprovalID = approvalID
		r.saveAuditCreate(audit)

		emit("tool_approval_required", "awaiting_approval", approvalID, "", decision.Reason, "", 0)

		outcome, waitErr := r.approvals.Wait(ctx, approvalID, waitCh, domain.DefaultAgentWaitTimeout)
		if waitErr != nil {
			now := time.Now()
			if errors.Is(waitErr, context.Canceled) {
				audit.Status = "canceled"
				audit.ErrorMessage = "用户已取消任务"
				audit.FinishedAt = &now
				r.saveAuditUpdate(audit)
				emit("tool_result", "canceled", approvalID, "", "用户已取消任务", "", 0)
				return nil, context.Canceled
			}
			if errors.Is(waitErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				audit.Status = "timed_out"
				audit.ErrorMessage = "达到等待时间上限，已保存进度断点"
				audit.FinishedAt = &now
				r.saveAuditUpdate(audit)
				if recordExec != nil {
					recordExec(*audit)
				}
				emit("tool_result", "timed_out", approvalID, "", audit.ErrorMessage, "", 0)
				return nil, context.DeadlineExceeded
			}
			audit.Status = "rejected"
			audit.ErrorMessage = outcome.Reason
			audit.FinishedAt = &now
			r.saveAuditUpdate(audit)
			emit("tool_result", "rejected", approvalID, "", outcome.Reason, "", 0)
			return &ToolResult{Output: "用户未批准此操作：" + outcome.Reason, IsError: true}, nil
		}

		if outcome.Decision == DecisionReject {
			reason := strings.TrimSpace(outcome.Reason)
			if reason == "" {
				reason = "用户拒绝执行此操作"
			}
			now := time.Now()
			audit.Status = "rejected"
			audit.ErrorMessage = reason
			audit.FinishedAt = &now
			r.saveAuditUpdate(audit)
			if recordExec != nil {
				recordExec(*audit)
			}
			emit("tool_result", "rejected", approvalID, "", reason, "", 0)
			return &ToolResult{Output: "用户拒绝了此操作：" + reason, IsError: true}, nil
		}

		// Approved! Transition to running.
		audit.Status = "running"
		r.saveAuditUpdate(audit)
	} else if !execCtx.ImplicitPrep {
		r.saveAuditCreate(audit)
	}

	// 3. Execute tool on the local laptop
	startAt := time.Now()
	emit("tool_start", "running", audit.ApprovalID, "", "", "", 0)

	res, execErr := spec.Execute(ctx, argsJSON, execCtx)
	durMS := time.Since(startAt).Milliseconds()
	now := time.Now()
	audit.DurationMS = durMS
	audit.FinishedAt = &now

	if execErr != nil {
		if errors.Is(execErr, context.Canceled) || ctx.Err() == context.Canceled {
			audit.Status = "canceled"
			audit.ErrorMessage = "任务已取消"
			if !execCtx.ImplicitPrep {
				r.saveAuditUpdate(audit)
			}
			emit("tool_result", "canceled", audit.ApprovalID, "", "任务已取消", "", durMS)
			return nil, context.Canceled
		}
		if errors.Is(execErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			audit.Status = "timed_out"
			audit.ErrorMessage = "达到等待时间上限，已保留已处理输出"
			if res != nil {
				audit.Output = truncateOutput(res.Output, 16000)
			}
			if !execCtx.ImplicitPrep {
				r.saveAuditUpdate(audit)
			}
			if recordExec != nil {
				recordExec(*audit)
			}
			partialOut := ""
			if res != nil {
				partialOut = res.Output
			}
			emit("tool_result", "timed_out", audit.ApprovalID, partialOut, audit.ErrorMessage, "", durMS)
			return res, context.DeadlineExceeded
		}
		audit.Status = "failed"
		audit.ErrorMessage = execErr.Error()
		if !execCtx.ImplicitPrep {
			r.saveAuditUpdate(audit)
		}
		emit("tool_result", "failed", audit.ApprovalID, "", execErr.Error(), "", durMS)
		return &ToolResult{Output: "工具执行出错：" + execErr.Error(), IsError: true}, nil
	}
	if res == nil {
		res = &ToolResult{Output: "(无输出)"}
	}
	if res.Meta == nil {
		res.Meta = map[string]any{}
	}
	res.Meta["execution_id"] = execID

	agentTimedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	if !agentTimedOut {
		if flag, _ := res.Meta["agent_timed_out"].(bool); flag {
			agentTimedOut = true
		}
	}

	audit.Output = truncateOutput(res.Output, 16000)
	audit.AttachmentID = res.ImageAttachmentID
	if agentTimedOut {
		audit.Status = "timed_out"
		audit.ErrorMessage = "达到等待时间上限，已保留已处理输出"
	} else if res.IsError {
		audit.Status = "failed"
		audit.ErrorMessage = truncateMiddle(res.Output, 300)
	} else {
		audit.Status = "completed"
	}
	if !execCtx.ImplicitPrep {
		r.saveAuditUpdate(audit)
	}
	if recordExec != nil {
		recordExec(*audit)
	}

	emit("tool_result", audit.Status, audit.ApprovalID, res.Output, audit.ErrorMessage, res.ImageAttachmentID, durMS)
	if agentTimedOut {
		return res, context.DeadlineExceeded
	}
	return res, nil
}

// runMockHarness provides deterministic tool-calling simulation when llm_provider == "mock"
// so unit/integration tests and offline demos can verify real tool execution, safety & approvals.
func (r *Runner) runMockHarness(
	parentCtx context.Context,
	workCtx context.Context,
	req RunRequest,
	cfg domain.HarnessConfig,
	execCtx ExecContext,
	cb Callbacks,
	recordExec func(domain.ToolExecution),
	emitDataPart func(map[string]any),
	startedAt time.Time,
) (string, error) {
	lastText := ""
	if len(req.Messages) > 0 {
		for _, p := range req.Messages[len(req.Messages)-1].Parts {
			if p.Text != "" {
				lastText += p.Text
			}
		}
	}

	// Support one or multiple explicit test directives (one per line or inline):
	//   [HARNESS_CALL:<tool_name>:<json_args>]
	// Supports {{LAST_EXEC_ID}} and {{SANDBOX_DIR}} placeholders for chained deterministic tests.
	type mockCall struct {
		toolName string
		argsJSON string
	}
	var calls []mockCall
	for _, line := range strings.Split(lastText, "\n") {
		if idx := strings.Index(line, "[HARNESS_CALL:"); idx >= 0 {
			rest := line[idx+len("[HARNESS_CALL:"):]
			if end := strings.LastIndex(rest, "]"); end > 0 {
				inner := rest[:end]
				if colon := strings.Index(inner, ":"); colon > 0 {
					calls = append(calls, mockCall{
						toolName: strings.TrimSpace(inner[:colon]),
						argsJSON: strings.TrimSpace(inner[colon+1:]),
					})
				}
			}
		}
	}
	if len(calls) == 0 {
		calls = []mockCall{{toolName: "system_info", argsJSON: "{}"}}
	}

	var lastExecID string
	var replies []string
	var mockExecs []domain.ToolExecution
	sandboxDir := ""
	if execCtx.TestContext != nil {
		sandboxDir = execCtx.TestContext.SandboxDir
	}

	reachedStepCap := len(calls) > cfg.MaxSteps
	execLimit := len(calls)
	if reachedStepCap {
		execLimit = cfg.MaxSteps
	}
	localRecord := func(a domain.ToolExecution) {
		mockExecs = append(mockExecs, a)
		if recordExec != nil {
			recordExec(a)
		}
	}

	timedOut := false
	completedSteps := 0
	var pendingCalls []domain.CheckpointToolCall
	for i := 0; i < execLimit; i++ {
		if workCtx.Err() != nil {
			if errors.Is(parentCtx.Err(), context.Canceled) || errors.Is(workCtx.Err(), context.Canceled) {
				return strings.Join(replies, "\n"), context.Canceled
			}
			for rem := i; rem < execLimit; rem++ {
				pendingCalls = append(pendingCalls, domain.CheckpointToolCall{
					Name:      calls[rem].toolName,
					Arguments: calls[rem].argsJSON,
				})
			}
			timedOut = true
			break
		}
		mc := calls[i]
		args := strings.ReplaceAll(mc.argsJSON, "{{LAST_EXEC_ID}}", lastExecID)
		if sandboxDir != "" {
			args = strings.ReplaceAll(args, "{{SANDBOX_DIR}}", sandboxDir)
		}
		tc := schema.ToolCall{
			ID:   fmt.Sprintf("mock_call_%d", i+1),
			Type: "function",
			Function: schema.FunctionCall{
				Name:      mc.toolName,
				Arguments: args,
			},
		}
		res, err := r.executeOneToolCall(workCtx, i+1, tc, cfg, execCtx, cb, localRecord)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && !errors.Is(parentCtx.Err(), context.Canceled) {
				for rem := i; rem < execLimit; rem++ {
					pendingCalls = append(pendingCalls, domain.CheckpointToolCall{
						Name:      calls[rem].toolName,
						Arguments: calls[rem].argsJSON,
					})
				}
				timedOut = true
				break
			}
			return strings.Join(replies, "\n"), err
		}
		completedSteps = i + 1
		if res != nil && res.Meta != nil {
			if eid, _ := res.Meta["execution_id"].(string); eid != "" {
				lastExecID = eid
			}
		}
		replies = append(replies, fmt.Sprintf("[Mock Harness 完成] 已调用工具 `%s`，结果摘要：\n%s", mc.toolName, truncateMiddle(res.Output, 600)))
	}

	reply := strings.Join(replies, "\n\n")
	if timedOut {
		var sb strings.Builder
		sb.WriteString(reply)
		if reply != "" && cb.OnTextDelta != nil {
			_ = cb.OnTextDelta(reply)
		}
		_ = r.emitTimeoutFallback(
			parentCtx,
			req,
			nil,
			mockExecs,
			pendingCalls,
			completedSteps,
			completedSteps,
			cfg.MaxSteps,
			"mock",
			"mock",
			"harness",
			req.MessageID,
			nil,
			&sb,
			cb,
			startedAt,
			emitDataPart,
		)
		return sb.String(), nil
	}
	if reachedStepCap {
		if fallback := buildDeterministicFallbackSummary(mockExecs, reply); fallback != "" {
			if reply != "" {
				reply += "\n\n"
			}
			reply += fallback
		}
	}
	if r.llmProvider != nil {
		if usageRecorder := r.llmProvider.UsageRecorder(); usageRecorder != nil {
			estIn := llm.EstimateMessagesInputTokens(req.SystemPrompt, req.Messages)
			estOut := llm.EstimateTextTokens(reply)
			if estIn > 0 || estOut > 0 {
				source := "harness"
				msgID := req.MessageID
				if req.ImplicitPrep {
					source = "round_robin_prep"
					msgID = ""
				}
				usageRecorder.RecordUsage(parentCtx, domain.TokenUsageAttribution{
					ConversationID: req.ConversationID,
					MessageID:      msgID,
					TaskRunID:      req.TaskRunID,
					AgentID:        req.Agent.ID,
					Source:         source,
					CallID:         domain.NewID("hmock_"),
				}, "mock", "mock", llm.NormalizeTokenUsage(estIn, estOut, 0, true))
			}
		}
	}
	if cb.OnTextDelta != nil {
		if err := cb.OnTextDelta(reply); err != nil {
			return reply, err
		}
	}
	return reply, nil
}

func (r *Runner) saveAuditCreate(a *domain.ToolExecution) {
	if r.execRepo == nil || a == nil {
		return
	}
	if err := r.execRepo.Create(context.Background(), a); err != nil {
		obs.Logger(context.Background()).Error("persist tool execution audit create failed",
			"error", err, "tool_execution_id", a.ID, "conversation_id", a.ConversationID, "task_run_id", a.TaskRunID, "agent_id", a.AgentID, "tool_name", a.ToolName)
	}
}

func (r *Runner) saveAuditUpdate(a *domain.ToolExecution) {
	if r.execRepo == nil || a == nil {
		return
	}
	if err := r.execRepo.Update(context.Background(), a); err != nil {
		obs.Logger(context.Background()).Error("persist tool execution audit update failed",
			"error", err, "tool_execution_id", a.ID, "conversation_id", a.ConversationID, "task_run_id", a.TaskRunID, "agent_id", a.AgentID, "tool_name", a.ToolName)
	}
}
