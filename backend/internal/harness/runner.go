package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"runtime"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
)

// RunRequest bundles everything needed for one Agent Harness turn.
type RunRequest struct {
	ConversationID         string
	MessageID              string
	TaskRunID              string
	Agent                  *domain.Agent
	LLMConfig              domain.LLMConfig
	HarnessConfig          domain.HarnessConfig
	ConversationWorkingDir string
	SystemPrompt           string
	Messages               []domain.LLMMessage
	SupportsImages         bool
	DelegationDepth        int
	TestContext            *domain.TestContext
}

// Callbacks streams text deltas, structured tool execution events, and A2A DataPart artifacts back to A2A / WebSocket.
type Callbacks struct {
	OnTextDelta func(delta string) error
	OnToolEvent func(ev ToolEvent) error
	OnDataPart  func(data map[string]any) error
}

// Runner orchestrates the multi-step LLM + laptop-tool ReAct loop with safety & approval gates.
type Runner struct {
	registry       *Registry
	approvals      *ApprovalManager
	execRepo       *repository.ToolExecutionRepo
	llmProvider    *llm.EinoProvider
	saveAttachment AttachmentSaver
	a2aBridge      A2ABridge
}

func NewRunner(
	registry *Registry,
	approvals *ApprovalManager,
	execRepo *repository.ToolExecutionRepo,
	llmProvider *llm.EinoProvider,
	saveAttachment AttachmentSaver,
) *Runner {
	return &Runner{
		registry:       registry,
		approvals:      approvals,
		execRepo:       execRepo,
		llmProvider:    llmProvider,
		saveAttachment: saveAttachment,
	}
}

// SetA2ABridge wires the A2A orchestration and conformance bridge into the runner.
func (r *Runner) SetA2ABridge(bridge A2ABridge) {
	r.a2aBridge = bridge
}

func (r *Runner) Registry() *Registry {
	return r.registry
}

func (r *Runner) Approvals() *ApprovalManager {
	return r.approvals
}

func (r *Runner) ListExecutions(ctx context.Context, conversationID string, limit int) ([]domain.ToolExecution, error) {
	if r.execRepo == nil {
		return nil, nil
	}
	return r.execRepo.List(ctx, conversationID, limit)
}

// Run executes the agent harness loop and returns the final assistant reply text.
func (r *Runner) Run(ctx context.Context, req RunRequest, cb Callbacks) (string, error) {
	cfg := req.HarnessConfig.Normalize()
	isQAAgent := req.TestContext != nil || strings.HasPrefix(req.Agent.PresetKey, "qa_")
	// Always make deterministic QA finding reporting available when running inside a QA TestContext or QA preset agent.
	if isQAAgent {
		if !isGroupEnabled(ToolGroupQA, cfg.ToolGroups) {
			cfg.ToolGroups = append(append([]string{}, cfg.ToolGroups...), string(ToolGroupQA))
		}
	}

	effectiveTestCtx := req.TestContext
	if effectiveTestCtx == nil && isQAAgent && r.a2aBridge != nil {
		policy := r.a2aBridge.GetGuardrailPolicy(ctx)
		if policy.Scope.EnforceScope || policy.RequireEvidenceChain {
			effectiveTestCtx = &domain.TestContext{
				ScopePolicy:          policy.Scope,
				RequireEvidenceChain: policy.RequireEvidenceChain,
			}
		}
	}

	toolSpecs := r.registry.FilterByGroups(cfg.ToolGroups)
	toolInfos := r.registry.EinoToolInfos(cfg.ToolGroups)
	convWorkDir := strings.TrimSpace(req.ConversationWorkingDir)
	effectiveBaseDir := cfg.WorkingDir
	if convWorkDir != "" {
		effectiveBaseDir = convWorkDir
	}
	workDir := resolveWorkingDir("", effectiveBaseDir)
	if effectiveTestCtx != nil && strings.TrimSpace(effectiveTestCtx.SandboxDir) != "" && strings.TrimSpace(effectiveBaseDir) == "" {
		_ = os.MkdirAll(effectiveTestCtx.SandboxDir, 0o755)
		workDir = effectiveTestCtx.SandboxDir
	}

	augmentedPrompt := buildHarnessSystemPrompt(req.SystemPrompt, workDir, cfg, toolSpecs, effectiveTestCtx)

	var stepExecs []domain.ToolExecution
	recordExec := func(a domain.ToolExecution) {
		for i := range stepExecs {
			if stepExecs[i].ID == a.ID {
				stepExecs[i] = a
				return
			}
		}
		stepExecs = append(stepExecs, a)
	}

	emitDataPart := func(data map[string]any) {
		if cb.OnDataPart != nil && len(data) > 0 {
			_ = cb.OnDataPart(data)
		}
	}

	execCtx := ExecContext{
		ConversationID:         req.ConversationID,
		MessageID:              req.MessageID,
		AgentID:                req.Agent.ID,
		AgentName:              req.Agent.Name,
		TaskRunID:              req.TaskRunID,
		WorkingDir:             workDir,
		ConversationWorkingDir: convWorkDir,
		CommandTimeoutS: cfg.CommandTimeoutSec,
		DelegationDepth: req.DelegationDepth,
		TestContext:     effectiveTestCtx,
		EnvVars:         effectiveTestCtx.EnvMap(),
		SaveAttachment:  r.saveAttachment,
		A2A:             r.a2aBridge,
		NotifyToolEvent: func(ev ToolEvent) {
			if cb.OnToolEvent != nil {
				_ = cb.OnToolEvent(ev)
			}
		},
		EmitFinding: func(f domain.QAFinding) {
			emitDataPart(map[string]any{
				"kind":    "qa_finding_artifact",
				"finding": f,
			})
		},
		EmitGovernance: func(data map[string]any) {
			emitDataPart(data)
		},
		OnHTTPStatus: func(statusCode int, source string) {
			if effectiveTestCtx != nil && effectiveTestCtx.RunID != "" && r.a2aBridge != nil {
				r.a2aBridge.RecordRunHTTPStatus(effectiveTestCtx.RunID, statusCode, source)
			}
			if statusCode >= 500 {
				emitDataPart(map[string]any{
					"kind":        "qa_http_telemetry",
					"status_code": statusCode,
					"source":      source,
				})
			}
		},
		ExecutedTools: func() []domain.ToolExecution {
			cp := make([]domain.ToolExecution, len(stepExecs))
			copy(cp, stepExecs)
			return cp
		},
	}

	toolModel, provider, err := r.llmProvider.NewToolCallingModel(ctx, req.LLMConfig, toolInfos)
	if err != nil {
		return "", err
	}

	if strings.EqualFold(provider, "mock") {
		return r.runMockHarness(ctx, req, cfg, execCtx, cb, recordExec)
	}

	convoMsgs := llm.BuildEinoMessages(augmentedPrompt, req.Messages)
	var fullAssistantText strings.Builder

	for step := 1; step <= cfg.MaxSteps; step++ {
		if ctx.Err() != nil {
			return fullAssistantText.String(), ctx.Err()
		}

		if compacted, savedRunes := compactHarnessMessages(convoMsgs, maxHarnessContextRunes); savedRunes > 0 {
			convoMsgs = compacted
			emitDataPart(map[string]any{
				"kind":         "context_compressed",
				"before_runes": savedRunes,
				"after_runes":  0,
				"summary":      "多步工具执行上下文过长，已自动压缩早期工具输出",
			})
		}

		streamReader, err := toolModel.Stream(ctx, convoMsgs)
		if err != nil {
			return fullAssistantText.String(), fmt.Errorf("harness llm stream (step %d): %w", step, err)
		}

		var chunks []*schema.Message
		var stepText strings.Builder

		for {
			chunk, recvErr := streamReader.Recv()
			if errors.Is(recvErr, io.EOF) {
				break
			}
			if recvErr != nil {
				streamReader.Close()
				return fullAssistantText.String(), recvErr
			}
			if chunk == nil {
				continue
			}
			chunks = append(chunks, chunk)
			if chunk.Content != "" {
				stepText.WriteString(chunk.Content)
				fullAssistantText.WriteString(chunk.Content)
				if cb.OnTextDelta != nil {
					if err := cb.OnTextDelta(chunk.Content); err != nil {
						streamReader.Close()
						return fullAssistantText.String(), err
					}
				}
			}
		}
		streamReader.Close()

		mergedMsg, err := mergeStreamChunks(chunks, stepText.String())
		if err != nil {
			return fullAssistantText.String(), fmt.Errorf("merge tool stream chunks: %w", err)
		}

		if len(mergedMsg.ToolCalls) == 0 {
			// Final answer reached without further tool invocations.
			return fullAssistantText.String(), nil
		}

		// Record assistant message with tool_calls in conversation loop.
		convoMsgs = append(convoMsgs, mergedMsg)

		// Add a paragraph break if the assistant streamed text before calling tools and will continue later.
		if stepText.Len() > 0 && !strings.HasSuffix(stepText.String(), "\n") {
			fullAssistantText.WriteString("\n\n")
			if cb.OnTextDelta != nil {
				_ = cb.OnTextDelta("\n\n")
			}
		}

		var pendingImages []*ToolResult

		for idx, tc := range mergedMsg.ToolCalls {
			if tc.ID == "" {
				tc.ID = fmt.Sprintf("call_%d_%d", step, idx)
			}
			res, err := r.executeOneToolCall(ctx, step, tc, cfg, execCtx, cb, recordExec)
			if err != nil {
				return fullAssistantText.String(), err
			}

			toolOutput := res.Output
			if strings.TrimSpace(toolOutput) == "" {
				toolOutput = "(工具执行完成，无输出)"
			}
			if isQAAgent && res.Meta != nil {
				if eid, _ := res.Meta["execution_id"].(string); eid != "" {
					toolOutput = fmt.Sprintf("[tool_execution_id: %s]\n%s", eid, toolOutput)
				}
			}
			convoMsgs = append(convoMsgs, schema.ToolMessage(toolOutput, tc.ID, schema.WithToolName(tc.Function.Name)))

			if res.ImageBase64 != "" && req.SupportsImages {
				pendingImages = append(pendingImages, res)
			}
		}

		// Inject captured screenshots as a follow-up multimodal user observation for vision-capable models.
		if len(pendingImages) > 0 {
			multiParts := []schema.MessageInputPart{
				{
					Type: schema.ChatMessagePartTypeText,
					Text: "[Harness 视觉观察] 以下是刚才截屏工具捕获的当前电脑画面，请结合画面继续下一步操作或回答用户：",
				},
			}
			for _, img := range pendingImages {
				mime := img.ImageMimeType
				if mime == "" {
					mime = "image/jpeg"
				}
				dataURL := fmt.Sprintf("data:%s;base64,%s", mime, img.ImageBase64)
				multiParts = append(multiParts, schema.MessageInputPart{
					Type: schema.ChatMessagePartTypeImageURL,
					Image: &schema.MessageInputImage{
						MessagePartCommon: schema.MessagePartCommon{
							URL:      &dataURL,
							MIMEType: mime,
						},
						Detail: schema.ImageURLDetailAuto,
					},
				})
			}
			convoMsgs = append(convoMsgs, &schema.Message{
				Role:                  schema.User,
				UserInputMultiContent: multiParts,
			})
		}
	}

	limitNote := fmt.Sprintf("\n\n⚠️ 已达到单轮最大连续执行步数上限（%d 步），已自动停止。如需继续，请发消息指示下一步。", cfg.MaxSteps)
	fullAssistantText.WriteString(limitNote)
	if cb.OnTextDelta != nil {
		_ = cb.OnTextDelta(limitNote)
	}
	return fullAssistantText.String(), nil
}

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

	execID := "texec_" + uuid.NewString()[:8]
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
		now := time.Now()
		audit.Status = "blocked"
		audit.ErrorMessage = decision.Reason
		audit.FinishedAt = &now
		r.saveAuditCreate(audit)
		emit("tool_result", "blocked", "", "", decision.Reason, "", 0)
		return &ToolResult{Output: "操作被安全护栏拦截：" + decision.Reason, IsError: true}, nil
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

		outcome, waitErr := r.approvals.Wait(ctx, approvalID, waitCh, 5*time.Minute)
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
			emit("tool_result", "rejected", approvalID, "", reason, "", 0)
			return &ToolResult{Output: "用户拒绝了此操作：" + reason, IsError: true}, nil
		}

		// Approved! Transition to running.
		audit.Status = "running"
		r.saveAuditUpdate(audit)
	} else {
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
			r.saveAuditUpdate(audit)
			emit("tool_result", "canceled", audit.ApprovalID, "", "任务已取消", "", durMS)
			return nil, context.Canceled
		}
		audit.Status = "failed"
		audit.ErrorMessage = execErr.Error()
		r.saveAuditUpdate(audit)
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

	audit.Output = truncateOutput(res.Output, 16000)
	audit.AttachmentID = res.ImageAttachmentID
	if res.IsError {
		audit.Status = "failed"
		audit.ErrorMessage = truncateMiddle(res.Output, 300)
	} else {
		audit.Status = "completed"
	}
	r.saveAuditUpdate(audit)
	if recordExec != nil {
		recordExec(*audit)
	}

	emit("tool_result", audit.Status, audit.ApprovalID, res.Output, audit.ErrorMessage, res.ImageAttachmentID, durMS)
	return res, nil
}

// runMockHarness provides deterministic tool-calling simulation when llm_provider == "mock"
// so unit/integration tests and offline demos can verify real tool execution, safety & approvals.
func (r *Runner) runMockHarness(
	ctx context.Context,
	req RunRequest,
	cfg domain.HarnessConfig,
	execCtx ExecContext,
	cb Callbacks,
	recordExec func(domain.ToolExecution),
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
	sandboxDir := ""
	if execCtx.TestContext != nil {
		sandboxDir = execCtx.TestContext.SandboxDir
	}

	for i, mc := range calls {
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
		res, err := r.executeOneToolCall(ctx, i+1, tc, cfg, execCtx, cb, recordExec)
		if err != nil {
			return strings.Join(replies, "\n"), err
		}
		if res != nil && res.Meta != nil {
			if eid, _ := res.Meta["execution_id"].(string); eid != "" {
				lastExecID = eid
			}
		}
		replies = append(replies, fmt.Sprintf("[Mock Harness 完成] 已调用工具 `%s`，结果摘要：\n%s", mc.toolName, truncateMiddle(res.Output, 600)))
	}

	reply := strings.Join(replies, "\n\n")
	if cb.OnTextDelta != nil {
		if err := cb.OnTextDelta(reply); err != nil {
			return reply, err
		}
	}
	return reply, nil
}

func (r *Runner) saveAuditCreate(a *domain.ToolExecution) {
	if r.execRepo != nil {
		_ = r.execRepo.Create(context.Background(), a)
	}
}

func (r *Runner) saveAuditUpdate(a *domain.ToolExecution) {
	if r.execRepo != nil {
		_ = r.execRepo.Update(context.Background(), a)
	}
}

const maxHarnessContextRunes = 32000

// compactHarnessMessages trims oversized earlier tool observations while keeping the system prompt,
// initial user request, and the most recent 4 messages intact so multi-step ReAct loops never overflow context.
func compactHarnessMessages(msgs []*schema.Message, budget int) ([]*schema.Message, int) {
	if budget <= 0 || len(msgs) <= 6 {
		return msgs, 0
	}
	total := 0
	for _, m := range msgs {
		if m != nil {
			total += len([]rune(m.Content))
		}
	}
	if total <= budget {
		return msgs, 0
	}

	// Preserve leading system/user messages (up to index 2) and trailing 4 messages.
	keepHead := 2
	if keepHead > len(msgs)-4 {
		keepHead = 1
	}
	keepTailStart := len(msgs) - 4

	out := make([]*schema.Message, len(msgs))
	copy(out, msgs)

	saved := 0
	for i := keepHead; i < keepTailStart; i++ {
		m := out[i]
		if m == nil || m.Role != schema.Tool {
			continue
		}
		runes := []rune(m.Content)
		if len(runes) <= 320 {
			continue
		}
		cp := *m
		cp.Content = string(runes[:240]) + "\n…[上下文自动压缩：早期工具输出已折叠，原长 " + fmt.Sprintf("%d", len(runes)) + " 字]"
		out[i] = &cp
		saved += len(runes) - len([]rune(cp.Content))
		if total-saved <= budget*3/4 {
			break
		}
	}
	return out, saved
}

func mergeStreamChunks(chunks []*schema.Message, fallbackText string) (*schema.Message, error) {
	if len(chunks) == 0 {
		return schema.AssistantMessage(fallbackText, nil), nil
	}
	merged, err := schema.ConcatMessages(chunks)
	if err != nil {
		// Defensive manual merge if provider omits role/index consistency on some chunks
		var tcByIdx = map[int]*schema.ToolCall{}
		var tcOrder []int
		for _, ch := range chunks {
			for i, tc := range ch.ToolCalls {
				idx := i
				if tc.Index != nil {
					idx = *tc.Index
				}
				existing, ok := tcByIdx[idx]
				if !ok {
					copyTC := tc
					tcByIdx[idx] = &copyTC
					tcOrder = append(tcOrder, idx)
				} else {
					if tc.ID != "" {
						existing.ID += tc.ID
					}
					if tc.Type != "" {
						existing.Type = tc.Type
					}
					existing.Function.Name += tc.Function.Name
					existing.Function.Arguments += tc.Function.Arguments
				}
			}
		}
		var mergedCalls []schema.ToolCall
		for _, idx := range tcOrder {
			mergedCalls = append(mergedCalls, *tcByIdx[idx])
		}
		return schema.AssistantMessage(fallbackText, mergedCalls), nil
	}
	if merged.Role == "" {
		merged.Role = schema.Assistant
	}
	return merged, nil
}

func isGroupEnabled(group ToolGroup, enabled []string) bool {
	if len(enabled) == 0 {
		return true
	}
	for _, g := range enabled {
		if ToolGroup(strings.ToLower(strings.TrimSpace(g))) == group {
			return true
		}
	}
	return false
}

func buildHarnessSystemPrompt(basePrompt, workDir string, cfg domain.HarnessConfig, specs []*ToolSpec, testCtx *domain.TestContext) string {
	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	hostname, _ := os.Hostname()
	perms := CheckMacPermissions()

	var toolNames []string
	for _, s := range specs {
		toolNames = append(toolNames, fmt.Sprintf("%s(%s)", s.Name, s.DisplayName))
	}

	var b strings.Builder
	if strings.TrimSpace(basePrompt) != "" {
		b.WriteString(strings.TrimSpace(basePrompt))
		b.WriteString("\n\n")
	}

	b.WriteString("[Mac Agent Harness 运行环境]\n")
	b.WriteString(fmt.Sprintf("- 操作系统: %s (%s), 主机: %s, 当前用户: %s\n", runtime.GOOS, runtime.GOARCH, hostname, username))
	b.WriteString(fmt.Sprintf("- 当前时间: %s\n", time.Now().Format("2006-01-02 15:04:05 MST")))
	b.WriteString(fmt.Sprintf("- 默认工作目录: %s\n", workDir))
	if perms.ScreenWidth > 0 && perms.ScreenHeight > 0 {
		b.WriteString(fmt.Sprintf("- 主屏逻辑坐标: %dx%d（缩放 %.1fx），辅助功能权限: %v，录屏权限: %v\n",
			perms.ScreenWidth, perms.ScreenHeight, perms.ScaleFactor, perms.Accessibility, perms.ScreenRecording))
	}
	b.WriteString(fmt.Sprintf("- 安全确认策略: %s，单轮最大步数: %d\n", cfg.ApprovalPolicy, cfg.MaxSteps))
	b.WriteString(fmt.Sprintf("- 已启用的工具: %s\n", strings.Join(toolNames, ", ")))
	if testCtx != nil {
		b.WriteString("\n[TestContext 执行隔离与安全治理约束]\n")
		if testCtx.RunID != "" {
			b.WriteString(fmt.Sprintf("- RunID: %s | 当前阶段: %s (%s)\n", testCtx.RunID, testCtx.StageName, testCtx.StageKind))
		}
		if testCtx.TenantID != "" || testCtx.AccountID != "" || testCtx.DataPrefix != "" {
			b.WriteString(fmt.Sprintf("- 专属隔离租户: %s | 专属测试账号: %s | 数据前缀: %s\n", testCtx.TenantID, testCtx.AccountID, testCtx.DataPrefix))
		}
		if testCtx.SandboxDir != "" {
			b.WriteString(fmt.Sprintf("- 专属沙箱目录 (QA_SANDBOX_DIR): %s（所有脚本、截图、Playwright Trace 与报告文件必须落盘于此，严禁污染其他专家目录）\n", testCtx.SandboxDir))
		}
		if testCtx.TargetURL != "" {
			b.WriteString(fmt.Sprintf("- 本次授权被测目标: %s\n", testCtx.TargetURL))
		}
		if testCtx.ScopePolicy.EnforceScope {
			b.WriteString(fmt.Sprintf("- 强制 Scope 白名单已启用：仅允许访问域名 %v / 网段 %v，任何越界请求将被安全护栏硬性拦截。\n", testCtx.ScopePolicy.AllowedDomains, testCtx.ScopePolicy.AllowedCIDRs))
		}
		if testCtx.RequireEvidenceChain {
			b.WriteString("- 证据链强校验已启用：遵循「LLM 负责探索与用例设计，确定性工具负责执行与断言」。发现任何 Bug 时必须调用 report_qa_finding 上报，并在 evidence 中提供真实可复现证据（原始 HTTP 请求/响应、已落盘 Playwright Trace/截图 artifact_path、可独立运行的复现脚本或工具执行 ID）；无有效证据将被系统确定性降级为「疑似告警」。\n")
		}
	}
	if isGroupEnabled(ToolGroupA2A, cfg.ToolGroups) {
		b.WriteString(`
[A2A 协议协同与治理原则]
- 执行多维度软件测试时，优先调用 run_staged_qa_plan：自动按「Stage 1 变更分析 -> Stage 2 只读/轻量级并行(UI/功能) -> Stage 3 破坏性/高负载隔离(安全/性能)」分阶段调度，为每位专家分配独立 TestContext 租户沙箱，强制校验 Scope 白名单与 5xx 熔断（超阈值自动向所有 Agent 发送 A2A Task Cancel），并自动核验专家证据链（区分「确认缺陷」与「疑似告警」）。
- 若需校验某个 A2A Agent 端点的协议合规性，可直接调用 a2a_conformance_check 与 get_a2a_agent_card。`)
	}
	b.WriteString(`
[本机操作原则]
1. 你可以直接调用上述工具来检查、自动化操作用户的 macOS 笔记本电脑，不要编造未实际查询到的文件或命令输出。
2. 优先使用精确、低风险、可验证的方式：能用文件系统/Shell/AppleScript 一步完成的任务，优先于盲目模拟键鼠点击。
3. 需要 GUI 点击时，先调用 list_windows 或 take_screenshot 确认目标窗口和按钮的逻辑坐标，再执行 mouse_click / keyboard_type / key_press，操作后可再次截屏验证结果。
4. 若某次工具调用被用户拒绝或权限不足，请尊重用户的选择，简明说明替代方案或提示开启对应 macOS 系统权限，切勿强行重试同一被拒操作。
5. 完成操作后，向用户清晰汇总你执行了什么以及最终结果。`)

	return b.String()
}
