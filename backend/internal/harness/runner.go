package harness

import (
	"context"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"io"
	"os"
	"strings"
	"sync"
	"time"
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
	ImplicitPrep           bool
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
	sandboxCleaner SandboxCleaner

	// newToolModelFn allows deterministic in-process tests without opening TCP sockets.
	newToolModelFn func(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error)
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

// SetSandboxCleaner wires the sandbox cache inspection/cleanup bridge into maintenance tools.
func (r *Runner) SetSandboxCleaner(cleaner SandboxCleaner) {
	r.sandboxCleaner = cleaner
}

func (r *Runner) createToolCallingModel(ctx context.Context, cfg domain.LLMConfig, tools []*schema.ToolInfo) (einoModel.ToolCallingChatModel, string, error) {
	if r.newToolModelFn != nil {
		return r.newToolModelFn(ctx, cfg, tools)
	}
	if r.llmProvider == nil {
		return nil, "", errors.New("llm provider not initialized")
	}
	return r.llmProvider.NewToolCallingModel(ctx, cfg, tools)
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
	if req.ImplicitPrep && cfg.MaxSteps > 6 {
		cfg.MaxSteps = 6
	}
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

	// Parallel read-only tool execution invokes callbacks/audit recorders from multiple
	// goroutines, so shared state must be guarded.
	var stepExecMu sync.Mutex
	var cbMu sync.Mutex

	var stepExecs []domain.ToolExecution
	recordExec := func(a domain.ToolExecution) {
		stepExecMu.Lock()
		defer stepExecMu.Unlock()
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
			cbMu.Lock()
			defer cbMu.Unlock()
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
		CommandTimeoutS:        cfg.CommandTimeoutSec,
		DelegationDepth:        req.DelegationDepth,
		ImplicitPrep:           req.ImplicitPrep,
		TestContext:            effectiveTestCtx,
		EnvVars:                effectiveTestCtx.EnvMap(),
		SaveAttachment:         r.saveAttachment,
		A2A:                    r.a2aBridge,
		SandboxCleaner:         r.sandboxCleaner,
		NotifyToolEvent: func(ev ToolEvent) {
			if cb.OnToolEvent != nil {
				cbMu.Lock()
				defer cbMu.Unlock()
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
			stepExecMu.Lock()
			defer stepExecMu.Unlock()
			cp := make([]domain.ToolExecution, len(stepExecs))
			copy(cp, stepExecs)
			return cp
		},
	}

	toolModel, provider, err := r.createToolCallingModel(ctx, req.LLMConfig, toolInfos)
	if err != nil {
		return "", err
	}
	resolvedModel := req.LLMConfig.Model
	var usageRecorder domain.TokenUsageRecorder
	if r.llmProvider != nil {
		_, _, _, resolvedModel = r.llmProvider.ResolveConfig(ctx, req.LLMConfig)
		usageRecorder = r.llmProvider.UsageRecorder()
	}

	if strings.EqualFold(provider, "mock") {
		return r.runMockHarness(ctx, req, cfg, execCtx, cb, recordExec)
	}

	usageSource := "harness"
	usageMsgID := req.MessageID
	if req.ImplicitPrep {
		usageSource = "round_robin_prep"
		usageMsgID = ""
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

		stepCallID := fmt.Sprintf("hstep_%d_%s", step, strings.TrimPrefix(domain.NewID(""), "-"))
		stepAttr := domain.TokenUsageAttribution{
			ConversationID: req.ConversationID,
			MessageID:      usageMsgID,
			TaskRunID:      req.TaskRunID,
			AgentID:        req.Agent.ID,
			Source:         usageSource,
			CallID:         stepCallID,
		}
		estInput := llm.EstimateEinoMessagesInputTokens(convoMsgs)
		if usageRecorder != nil && estInput > 0 {
			usageRecorder.PublishLiveUsage(stepAttr, stepCallID, provider, resolvedModel, llm.NormalizeTokenUsage(estInput, 0, estInput, true))
		}

		streamReader, err := toolModel.Stream(ctx, convoMsgs)
		if err != nil {
			return fullAssistantText.String(), fmt.Errorf("harness llm stream (step %d): %w", step, err)
		}

		var chunks []*schema.Message
		var stepText strings.Builder
		var stepUsage *domain.TokenUsage
		lastLivePush := time.Now()

		recordStepUsage := func(merged *schema.Message) {
			if usageRecorder == nil {
				return
			}
			var final domain.TokenUsage
			if stepUsage != nil && stepUsage.TotalTokens > 0 {
				final = *stepUsage
			} else {
				estOut := llm.EstimateOutputTokensFromMessage(merged, stepText.String())
				if estInput == 0 && estOut == 0 {
					return
				}
				final = llm.NormalizeTokenUsage(estInput, estOut, 0, true)
			}
			usageRecorder.RecordUsage(ctx, stepAttr, provider, resolvedModel, final)
		}

		for {
			chunk, recvErr := streamReader.Recv()
			if errors.Is(recvErr, io.EOF) {
				break
			}
			if recvErr != nil {
				streamReader.Close()
				if stepText.Len() > 0 || stepUsage != nil {
					recordStepUsage(nil)
				}
				return fullAssistantText.String(), recvErr
			}
			if chunk == nil {
				continue
			}
			chunks = append(chunks, chunk)
			if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
				if u := llm.TokenUsageFromEino(chunk.ResponseMeta.Usage); u != nil {
					stepUsage = u
				}
			}
			if chunk.Content != "" {
				stepText.WriteString(chunk.Content)
				fullAssistantText.WriteString(chunk.Content)
				if cb.OnTextDelta != nil {
					if err := cb.OnTextDelta(chunk.Content); err != nil {
						streamReader.Close()
						recordStepUsage(nil)
						return fullAssistantText.String(), err
					}
				}
			}
			if usageRecorder != nil && time.Since(lastLivePush) >= 220*time.Millisecond {
				lastLivePush = time.Now()
				if stepUsage != nil {
					usageRecorder.PublishLiveUsage(stepAttr, stepCallID, provider, resolvedModel, *stepUsage)
				} else if estOut := llm.EstimateTextTokens(stepText.String()); estInput > 0 || estOut > 0 {
					usageRecorder.PublishLiveUsage(stepAttr, stepCallID, provider, resolvedModel, llm.NormalizeTokenUsage(estInput, estOut, 0, true))
				}
			}
		}
		streamReader.Close()

		mergedMsg, err := mergeStreamChunks(chunks, stepText.String())
		if err != nil {
			recordStepUsage(nil)
			return fullAssistantText.String(), fmt.Errorf("merge tool stream chunks: %w", err)
		}
		recordStepUsage(mergedMsg)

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

		calls := mergedMsg.ToolCalls
		for idx := range calls {
			if calls[idx].ID == "" {
				calls[idx].ID = fmt.Sprintf("call_%d_%d", step, idx)
			}
		}

		// Read-only tool calls that need no human approval are independent (e.g. reading several
		// files or running diagnostics in parallel), so fan them out concurrently. Any step that
		// contains a write/exec tool or an approval gate keeps the strict sequential path.
		toolResults := make([]*ToolResult, len(calls))
		if len(calls) > 1 && r.allToolCallsParallelSafe(calls, cfg, execCtx) {
			var (
				wg       sync.WaitGroup
				errMu    sync.Mutex
				firstErr error
			)
			safeCB := callbacksWithCallbackLock(cb, &cbMu)
			safeRecord := func(a domain.ToolExecution) {
				stepExecMu.Lock()
				defer stepExecMu.Unlock()
				recordExecUnlocked(a, &stepExecs)
			}
			sem := make(chan struct{}, maxParallelToolCalls)
			for i := range calls {
				wg.Add(1)
				go func(idx int, tc schema.ToolCall) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					if ctx.Err() != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = ctx.Err()
						}
						errMu.Unlock()
						return
					}
					res, err := r.executeOneToolCall(ctx, step, tc, cfg, execCtx, safeCB, safeRecord)
					if err != nil {
						errMu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						errMu.Unlock()
						return
					}
					toolResults[idx] = res
				}(i, calls[i])
			}
			wg.Wait()
			if firstErr != nil {
				return fullAssistantText.String(), firstErr
			}
		} else {
			for idx, tc := range calls {
				res, err := r.executeOneToolCall(ctx, step, tc, cfg, execCtx, cb, recordExec)
				if err != nil {
					return fullAssistantText.String(), err
				}
				toolResults[idx] = res
			}
		}

		for idx, tc := range calls {
			res := toolResults[idx]
			if res == nil {
				res = &ToolResult{Output: "(工具执行完成，无输出)"}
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

	if ctx.Err() != nil {
		return fullAssistantText.String(), ctx.Err()
	}

	// Max steps reached while the model still requested tools: run a tool-free fallback synthesis
	// turn so the user always gets a coherent summary of gathered results instead of a limit error.
	stepExecMu.Lock()
	execSnapshot := make([]domain.ToolExecution, len(stepExecs))
	copy(execSnapshot, stepExecs)
	stepExecMu.Unlock()

	if err := r.synthesizeMaxStepsFallback(
		ctx,
		req,
		convoMsgs,
		execSnapshot,
		provider,
		resolvedModel,
		usageSource,
		usageMsgID,
		usageRecorder,
		&fullAssistantText,
		cb,
	); err != nil {
		return fullAssistantText.String(), err
	}
	return fullAssistantText.String(), nil
}

// synthesizeMaxStepsFallback performs a tool-free final summary turn over the gathered trajectory,
// falling back deterministically to structured execution highlights if the summary LLM call fails
// or produces empty output.
func (r *Runner) synthesizeMaxStepsFallback(
	ctx context.Context,
	req RunRequest,
	convoMsgs []*schema.Message,
	stepExecs []domain.ToolExecution,
	provider string,
	resolvedModel string,
	usageSource string,
	usageMsgID string,
	usageRecorder domain.TokenUsageRecorder,
	fullAssistantText *strings.Builder,
	cb Callbacks,
) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	emitSeparatorIfNeeded := func() error {
		if fullAssistantText.Len() == 0 {
			return nil
		}
		cur := fullAssistantText.String()
		if strings.HasSuffix(cur, "\n\n") {
			return nil
		}
		sep := "\n\n"
		if strings.HasSuffix(cur, "\n") {
			sep = "\n"
		}
		fullAssistantText.WriteString(sep)
		if cb.OnTextDelta != nil {
			return cb.OnTextDelta(sep)
		}
		return nil
	}

	summaryMsgs := buildMaxStepsSummaryMessages(convoMsgs, stepExecs)
	summaryModel, _, modelErr := r.createToolCallingModel(ctx, req.LLMConfig, nil)

	var summaryText strings.Builder
	streamedOK := false

	if modelErr == nil && summaryModel != nil {
		sumCallID := fmt.Sprintf("hsummary_%s", strings.TrimPrefix(domain.NewID(""), "-"))
		sumAttr := domain.TokenUsageAttribution{
			ConversationID: req.ConversationID,
			MessageID:      usageMsgID,
			TaskRunID:      req.TaskRunID,
			AgentID:        req.Agent.ID,
			Source:         usageSource,
			CallID:         sumCallID,
		}
		estInput := llm.EstimateEinoMessagesInputTokens(summaryMsgs)
		if usageRecorder != nil && estInput > 0 {
			usageRecorder.PublishLiveUsage(sumAttr, sumCallID, provider, resolvedModel, llm.NormalizeTokenUsage(estInput, 0, estInput, true))
		}

		streamReader, streamErr := summaryModel.Stream(ctx, summaryMsgs)
		if streamErr == nil {
			var stepUsage *domain.TokenUsage
			lastLivePush := time.Now()
			sepEmitted := false

			recordSummaryUsage := func() {
				if usageRecorder == nil {
					return
				}
				var final domain.TokenUsage
				if stepUsage != nil && stepUsage.TotalTokens > 0 {
					final = *stepUsage
				} else {
					estOut := llm.EstimateTextTokens(summaryText.String())
					if estInput == 0 && estOut == 0 {
						return
					}
					final = llm.NormalizeTokenUsage(estInput, estOut, 0, true)
				}
				usageRecorder.RecordUsage(ctx, sumAttr, provider, resolvedModel, final)
			}

			for {
				chunk, recvErr := streamReader.Recv()
				if errors.Is(recvErr, io.EOF) {
					streamedOK = true
					break
				}
				if recvErr != nil {
					streamReader.Close()
					if summaryText.Len() > 0 || stepUsage != nil {
						recordSummaryUsage()
					}
					if ctx.Err() != nil {
						return ctx.Err()
					}
					streamedOK = false
					break
				}
				if chunk == nil {
					continue
				}
				if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
					if u := llm.TokenUsageFromEino(chunk.ResponseMeta.Usage); u != nil {
						stepUsage = u
					}
				}
				if chunk.Content != "" {
					if !sepEmitted {
						if err := emitSeparatorIfNeeded(); err != nil {
							streamReader.Close()
							recordSummaryUsage()
							return err
						}
						sepEmitted = true
					}
					summaryText.WriteString(chunk.Content)
					fullAssistantText.WriteString(chunk.Content)
					if cb.OnTextDelta != nil {
						if err := cb.OnTextDelta(chunk.Content); err != nil {
							streamReader.Close()
							recordSummaryUsage()
							return err
						}
					}
				}
				if usageRecorder != nil && time.Since(lastLivePush) >= 220*time.Millisecond {
					lastLivePush = time.Now()
					if stepUsage != nil {
						usageRecorder.PublishLiveUsage(sumAttr, sumCallID, provider, resolvedModel, *stepUsage)
					} else if estOut := llm.EstimateTextTokens(summaryText.String()); estInput > 0 || estOut > 0 {
						usageRecorder.PublishLiveUsage(sumAttr, sumCallID, provider, resolvedModel, llm.NormalizeTokenUsage(estInput, estOut, 0, true))
					}
				}
			}
			streamReader.Close()
			if streamedOK {
				recordSummaryUsage()
			}
		}
	}

	if ctx.Err() != nil {
		return ctx.Err()
	}

	// Deterministic fallback if the summary LLM call failed or returned empty text.
	if !streamedOK || strings.TrimSpace(summaryText.String()) == "" {
		fallback := buildDeterministicFallbackSummary(stepExecs, fullAssistantText.String())
		if strings.TrimSpace(fallback) != "" {
			if err := emitSeparatorIfNeeded(); err != nil {
				return err
			}
			fullAssistantText.WriteString(fallback)
			if cb.OnTextDelta != nil {
				if err := cb.OnTextDelta(fallback); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// maxParallelToolCalls bounds concurrent read-only tool fan-out per step.
const maxParallelToolCalls = 4

// allToolCallsParallelSafe reports whether every call in the step is a known, enabled,
// read-only tool that requires no approval, making concurrent execution safe.
func (r *Runner) allToolCallsParallelSafe(calls []schema.ToolCall, cfg domain.HarnessConfig, execCtx ExecContext) bool {
	sessionAuto := r.approvals != nil && r.approvals.IsSessionAutoApprove(execCtx.ConversationID)
	for _, tc := range calls {
		spec := r.registry.Get(strings.TrimSpace(tc.Function.Name))
		if spec == nil || spec.Execute == nil {
			return false
		}
		// QA finding tools emit ordered artifacts into the stream; keep them serial.
		if spec.Group == ToolGroupQA {
			return false
		}
		if !isGroupEnabled(spec.Group, cfg.ToolGroups) {
			return false
		}
		argsJSON := strings.TrimSpace(tc.Function.Arguments)
		if argsJSON == "" {
			argsJSON = "{}"
		}
		decision := EvaluateSafetyWithContext(spec, argsJSON, cfg.ApprovalPolicy, sessionAuto, execCtx.TestContext)
		if !decision.Allowed || decision.RequiresApproval || decision.EffectiveRisk != RiskRead {
			return false
		}
	}
	return true
}

// callbacksWithCallbackLock returns a copy of cb whose callbacks are serialized by mu.
func callbacksWithCallbackLock(cb Callbacks, mu *sync.Mutex) Callbacks {
	out := Callbacks{}
	if cb.OnTextDelta != nil {
		out.OnTextDelta = func(delta string) error {
			mu.Lock()
			defer mu.Unlock()
			return cb.OnTextDelta(delta)
		}
	}
	if cb.OnToolEvent != nil {
		out.OnToolEvent = func(ev ToolEvent) error {
			mu.Lock()
			defer mu.Unlock()
			return cb.OnToolEvent(ev)
		}
	}
	if cb.OnDataPart != nil {
		out.OnDataPart = func(data map[string]any) error {
			mu.Lock()
			defer mu.Unlock()
			return cb.OnDataPart(data)
		}
	}
	return out
}

func recordExecUnlocked(a domain.ToolExecution, stepExecs *[]domain.ToolExecution) {
	for i := range *stepExecs {
		if (*stepExecs)[i].ID == a.ID {
			(*stepExecs)[i] = a
			return
		}
	}
	*stepExecs = append(*stepExecs, a)
}
