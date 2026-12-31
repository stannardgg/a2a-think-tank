package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2aproject/a2a-go/a2a"
)

// A2AHarnessBridge implements harness.A2ABridge using AgentService, A2A client, and QAGovernanceService.
type A2AHarnessBridge struct {
	agentSvc *AgentService
	client   domain.A2AClient
	qaGov    *QAGovernanceService
}

func NewA2AHarnessBridge(agentSvc *AgentService, client domain.A2AClient, qaGov ...*QAGovernanceService) *A2AHarnessBridge {
	var gov *QAGovernanceService
	if len(qaGov) > 0 {
		gov = qaGov[0]
	}
	return &A2AHarnessBridge{
		agentSvc: agentSvc,
		client:   client,
		qaGov:    gov,
	}
}

func (b *A2AHarnessBridge) SetQAGovernance(gov *QAGovernanceService) {
	b.qaGov = gov
}

func (b *A2AHarnessBridge) GetGuardrailPolicy(ctx context.Context) domain.QAGuardrailPolicy {
	if b.qaGov == nil {
		return domain.DefaultQAGuardrailPolicy().Normalize()
	}
	return b.qaGov.GetGuardrailPolicy(ctx)
}

func (b *A2AHarnessBridge) ValidateScopeURL(ctx context.Context, rawURL string) error {
	if b.qaGov == nil {
		return domain.DefaultQAGuardrailPolicy().Scope.ValidateURL(rawURL)
	}
	return b.qaGov.ValidateScopeURL(ctx, rawURL)
}

func (b *A2AHarnessBridge) RecordRunHTTPStatus(runID string, statusCode int, source string) {
	if b.qaGov != nil {
		b.qaGov.RecordRunHTTPStatus(runID, statusCode, source)
	}
}

func (b *A2AHarnessBridge) RunStagedQAPlan(
	ctx context.Context,
	req harness.StagedQAPlanRequest,
	onSubEvent func(ev harness.ToolEvent),
	onFinding func(f domain.QAFinding),
	onGovernanceEvent func(data map[string]any),
) (*domain.QARunRecord, error) {
	if b.qaGov == nil {
		return nil, domain.NewInternalError(errors.New("QA 治理与分阶段编排引擎未初始化"))
	}
	return b.qaGov.RunStagedQAPlan(ctx, req, onSubEvent, onFinding, onGovernanceEvent)
}

func (b *A2AHarnessBridge) ListAgents(ctx context.Context) ([]domain.Agent, error) {
	return b.agentSvc.List(ctx, nil, nil)
}

func (b *A2AHarnessBridge) FindAgent(ctx context.Context, idOrName string) (*domain.Agent, error) {
	return b.agentSvc.FindByIDOrName(ctx, idOrName)
}

func (b *A2AHarnessBridge) FetchAgentCard(ctx context.Context, idOrName, endpointURL, authHeader string) (string, error) {
	if strings.TrimSpace(idOrName) != "" {
		ag, err := b.agentSvc.FindByIDOrName(ctx, idOrName)
		if err != nil {
			return "", err
		}
		if ag.Type == domain.AgentTypeHosted {
			card := b.agentSvc.BuildHostedCard(ag, nil)
			raw, err := json.MarshalIndent(card, "", "  ")
			return string(raw), err
		}
		if strings.TrimSpace(authHeader) == "" {
			authHeader = b.agentSvc.DecryptAuthHeader(ag)
		}
		endpointURL = ag.EndpointURL
	}
	if strings.TrimSpace(endpointURL) == "" {
		return "", domain.NewValidationError("请提供已注册的 agent 名称/ID 或 endpoint_url")
	}
	if err := security.ValidateRemoteURL(endpointURL); err != nil {
		return "", err
	}
	card, _, err := b.client.DiscoverCard(ctx, endpointURL, authHeader)
	if err != nil {
		return "", err
	}
	raw, err := json.MarshalIndent(card, "", "  ")
	return string(raw), err
}

func (b *A2AHarnessBridge) InvokeAgent(
	ctx context.Context,
	target *domain.Agent,
	prompt string,
	metadata map[string]any,
	onSubEvent func(ev harness.ToolEvent),
	onFinding func(f domain.QAFinding),
) (*harness.A2AInvokeResult, error) {
	return invokeAgentWithCallbacks(ctx, b.agentSvc, b.client, target, prompt, metadata, nil, onSubEvent, onFinding, nil)
}

func invokeAgentWithCallbacks(
	ctx context.Context,
	agentSvc *AgentService,
	client domain.A2AClient,
	target *domain.Agent,
	prompt string,
	metadata map[string]any,
	onTaskID func(taskID string),
	onSubEvent func(ev harness.ToolEvent),
	onFinding func(f domain.QAFinding),
	onHTTPStatus func(statusCode int, source string),
) (*harness.A2AInvokeResult, error) {
	if target == nil {
		return nil, domain.NewInternalError(errors.New("target agent is nil"))
	}
	start := time.Now()
	authHeader := agentSvc.DecryptAuthHeader(target)
	contextID := a2a.NewContextID()
	parts := []domain.Part{{Kind: "text", Text: prompt}}

	stream, err := client.SendStreamingMessage(ctx, target, authHeader, contextID, parts, metadata)
	if err != nil {
		return &harness.A2AInvokeResult{
			AgentID:    target.ID,
			AgentName:  target.Name,
			Status:     "failed",
			Error:      err.Error(),
			DurationMS: time.Since(start).Milliseconds(),
		}, nil
	}

	var fullText strings.Builder
	var taskID string
	var findings []domain.QAFinding
	observed5xx := 0
	observedHTTP := 0
	status := "completed"
	var errMsg string

	for {
		var ev domain.A2AStreamEvent
		var ok bool
		select {
		case ev, ok = <-stream:
			if !ok {
				goto invokeDone
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				status = "canceled"
			} else {
				status = "timed_out"
				errMsg = "专家任务达到等待时间上限，已保留已处理结果"
			}
			goto invokeDone
		}
		if ev.TaskID != "" && taskID == "" {
			taskID = ev.TaskID
			if onTaskID != nil {
				onTaskID(taskID)
			}
		} else if ev.TaskID != "" {
			taskID = ev.TaskID
		}
		if ev.Err != nil {
			if errors.Is(ev.Err, context.Canceled) {
				status = "canceled"
			} else if errors.Is(ev.Err, context.DeadlineExceeded) {
				status = "timed_out"
				errMsg = "专家任务达到等待时间上限，已保留已处理结果"
			} else {
				status = "failed"
				errMsg = ev.Err.Error()
			}
			break
		}
		for _, dp := range ev.DataParts {
			kind, _ := dp["kind"].(string)
			switch kind {
			case "harness_event":
				if onSubEvent != nil {
					if subEv, ok := mapToToolEvent(dp); ok {
						onSubEvent(subEv)
					}
				}
			case "qa_finding_artifact":
				if f, ok := mapToQAFinding(dp); ok {
					findings = append(findings, f)
					if onFinding != nil {
						onFinding(f)
					}
				}
			case "qa_http_telemetry":
				code := anyToInt(dp["status_code"])
				src, _ := dp["source"].(string)
				if code > 0 {
					observedHTTP++
					if code >= 500 {
						observed5xx++
					}
					if onHTTPStatus != nil && target.Type == domain.AgentTypeRemote {
						// Hosted agents already report directly via Runner.OnHTTPStatus; remote agents feed breaker via DataPart.
						onHTTPStatus(code, src)
					}
				}
			case "task_checkpoint":
				if timedOut, _ := dp["timed_out"].(bool); timedOut {
					status = "timed_out"
				}
			}
		}
		if ev.Delta != "" {
			fullText.WriteString(ev.Delta)
		}
		switch ev.State {
		case a2a.TaskStateCanceled:
			status = "canceled"
		case a2a.TaskStateFailed:
			status = "failed"
			if errMsg == "" {
				errMsg = "specialist task failed"
			}
		case a2a.TaskStateInputRequired:
			status = "input_required"
		}
	}

invokeDone:

	return &harness.A2AInvokeResult{
		AgentID:      target.ID,
		AgentName:    target.Name,
		TaskID:       taskID,
		Status:       status,
		Response:     fullText.String(),
		Error:        errMsg,
		DurationMS:   time.Since(start).Milliseconds(),
		Findings:     findings,
		Observed5xx:  observed5xx,
		ObservedHTTP: observedHTTP,
	}, nil
}

// CheckConformance executes automated A2A protocol conformance checks:
// 1. Agent Card (/.well-known/agent.json) discovery & schema validation
// 2. JSON-RPC streaming task state machine transition verification
// 3. SSE disconnect / task cancellation resilience & server recovery check
func (b *A2AHarnessBridge) CheckConformance(ctx context.Context, targetURL, authHeader, probeMessage string) (*harness.A2AConformanceReport, error) {
	if err := security.ValidateRemoteURL(targetURL); err != nil {
		return nil, err
	}
	if strings.TrimSpace(probeMessage) == "" {
		probeMessage = "[A2A Conformance Probe] 请简短确认你已就绪并返回你的核心职责。"
	}

	start := time.Now()
	report := &harness.A2AConformanceReport{
		TargetURL: strings.TrimRight(strings.TrimSpace(targetURL), "/"),
	}
	addCheck := func(category, name string, passed bool, detail string, evidence map[string]any) {
		report.Checks = append(report.Checks, harness.A2AConformanceCheckItem{
			Category: category,
			Name:     name,
			Passed:   passed,
			Detail:   detail,
			Evidence: evidence,
		})
		if passed {
			report.PassedCount++
		} else {
			report.FailedCount++
		}
	}

	// 1. Agent Card Discovery & Schema Compliance
	cardCtx, cardCancel := context.WithTimeout(ctx, 15*time.Second)
	card, _, cardErr := b.client.DiscoverCard(cardCtx, report.TargetURL, authHeader)
	cardCancel()

	if cardErr != nil {
		addCheck("agent_card", "Well-Known Agent Card 发现", false, "拉取 /.well-known/agent.json 失败: "+cardErr.Error(), nil)
		report.DurationMS = time.Since(start).Milliseconds()
		report.OverallPass = false
		return report, nil
	}

	report.AgentName = card.Name
	report.ProtocolVersion = card.ProtocolVersion
	addCheck("agent_card", "Well-Known Agent Card 发现", true, "成功解析标准 Agent Card JSON", map[string]any{
		"name":             card.Name,
		"url":              card.URL,
		"version":          card.Version,
		"protocol_version": card.ProtocolVersion,
		"streaming":        card.Capabilities.Streaming,
	})

	var missingFields []string
	if strings.TrimSpace(card.Name) == "" {
		missingFields = append(missingFields, "name")
	}
	if strings.TrimSpace(card.Description) == "" {
		missingFields = append(missingFields, "description")
	}
	if strings.TrimSpace(card.URL) == "" {
		missingFields = append(missingFields, "url")
	}
	if strings.TrimSpace(card.Version) == "" {
		missingFields = append(missingFields, "version")
	}
	if len(card.DefaultInputModes) == 0 {
		missingFields = append(missingFields, "defaultInputModes")
	}
	if len(card.DefaultOutputModes) == 0 {
		missingFields = append(missingFields, "defaultOutputModes")
	}
	addCheck(
		"agent_card",
		"Card 必填字段与模态声明校验",
		len(missingFields) == 0,
		func() string {
			if len(missingFields) == 0 {
				return fmt.Sprintf("所有必填字段完整，支持输入模态 %v，输出模态 %v", card.DefaultInputModes, card.DefaultOutputModes)
			}
			return "缺失必填字段: " + strings.Join(missingFields, ", ")
		}(),
		map[string]any{
			"missing_fields":       missingFields,
			"default_input_modes":  card.DefaultInputModes,
			"default_output_modes": card.DefaultOutputModes,
		},
	)

	skillIDs := make([]string, 0, len(card.Skills))
	validSkills := len(card.Skills) > 0
	for _, sk := range card.Skills {
		skillIDs = append(skillIDs, sk.ID)
		if strings.TrimSpace(sk.ID) == "" || strings.TrimSpace(sk.Name) == "" {
			validSkills = false
		}
	}
	addCheck(
		"agent_card",
		"Skills 声明合规性",
		validSkills,
		func() string {
			if validSkills {
				return fmt.Sprintf("声明了 %d 项合规 Skill: %s", len(card.Skills), strings.Join(skillIDs, ", "))
			}
			return "未声明 skills 或存在缺少 id/name 的不合规 Skill 定义"
		}(),
		map[string]any{"skill_ids": skillIDs},
	)

	rpcEndpoint := strings.TrimSpace(card.URL)
	if rpcEndpoint == "" {
		rpcEndpoint = report.TargetURL
	}
	probeAgent := &domain.Agent{
		ID:          "probe_target",
		Name:        card.Name,
		EndpointURL: rpcEndpoint,
	}

	// 2. Task State Machine Lifecycle Check (message/stream)
	smCtx, smCancel := context.WithTimeout(ctx, 45*time.Second)
	smStream, smErr := b.client.SendStreamingMessage(
		smCtx,
		probeAgent,
		authHeader,
		a2a.NewContextID(),
		[]domain.Part{{Kind: "text", Text: probeMessage}},
		map[string]any{"a2a_conformance_probe": true, "disable_harness": true},
	)
	if smErr != nil {
		smCancel()
		addCheck("state_machine", "JSON-RPC 流式任务启动", false, "建立 message/stream 失败: "+smErr.Error(), nil)
	} else {
		var states []string
		var taskID string
		var sawArtifact bool
		var sawFinal bool
		var streamErr error
		var replyPreview strings.Builder

		for ev := range smStream {
			if ev.TaskID != "" && taskID == "" {
				taskID = ev.TaskID
			}
			if ev.Err != nil {
				streamErr = ev.Err
				break
			}
			if ev.Delta != "" {
				sawArtifact = true
				if replyPreview.Len() < 240 {
					replyPreview.WriteString(ev.Delta)
				}
			}
			if ev.State != "" {
				states = append(states, string(ev.State))
			}
			if ev.Final {
				sawFinal = true
			}
		}
		smCancel()

		validTransition := streamErr == nil && sawFinal && len(states) > 0 &&
			(states[len(states)-1] == string(a2a.TaskStateCompleted) || states[len(states)-1] == string(a2a.TaskStateInputRequired))
		detail := fmt.Sprintf("状态序列: %s, TaskID=%s, Artifact=%v, Final=%v", strings.Join(states, " -> "), taskID, sawArtifact, sawFinal)
		if streamErr != nil {
			detail += "; 错误: " + streamErr.Error()
		}
		addCheck("state_machine", "任务状态机流转 (submitted -> working -> terminal)", validTransition, detail, map[string]any{
			"task_id":       taskID,
			"states":        states,
			"saw_artifact":  sawArtifact,
			"saw_final":     sawFinal,
			"reply_preview": replyPreview.String(),
		})
	}

	// 3. SSE Mid-Stream Disconnect / Cancellation Resilience Check
	discCtx, discCancel := context.WithTimeout(ctx, 20*time.Second)
	discStream, discErr := b.client.SendStreamingMessage(
		discCtx,
		probeAgent,
		authHeader,
		a2a.NewContextID(),
		[]domain.Part{{Kind: "text", Text: "[A2A SSE Disconnect Probe] 请输出一段详细说明用于测试流式断连取消。"}},
		map[string]any{"a2a_conformance_probe": true, "disable_harness": true},
	)
	if discErr != nil {
		discCancel()
		addCheck("sse_disconnect", "SSE 断连与任务取消健壮性", false, "无法发起 SSE 断连测试连接: "+discErr.Error(), nil)
	} else {
		var discTaskID string
		var cancelIssued bool
		for ev := range discStream {
			if ev.TaskID != "" && discTaskID == "" {
				discTaskID = ev.TaskID
			}
			// Simulate abrupt client SSE disconnect immediately after receiving first frame/status.
			if !cancelIssued {
				cancelIssued = true
				if discTaskID != "" {
					_ = b.client.CancelTask(ctx, probeAgent, authHeader, discTaskID)
				}
				discCancel()
				break
			}
		}
		discCancel()
		// Drain channel briefly to confirm clean shutdown.
		for range discStream {
		}

		// Follow-up health check: confirm Agent Card endpoint still responds cleanly after abrupt SSE disconnect.
		recCtx, recCancel := context.WithTimeout(ctx, 10*time.Second)
		_, _, recErr := b.client.DiscoverCard(recCtx, report.TargetURL, authHeader)
		recCancel()

		addCheck(
			"sse_disconnect",
			"SSE 断连/取消与服务恢复测试",
			recErr == nil,
			func() string {
				if recErr == nil {
					return fmt.Sprintf("中途断开 SSE 并尝试 tasks/cancel (task=%s) 后，目标服务无崩溃且后续探测正常响应", discTaskID)
				}
				return "SSE 断连测试后服务探测异常: " + recErr.Error()
			}(),
			map[string]any{
				"canceled_task_id": discTaskID,
				"recovered":        recErr == nil,
			},
		)
	}

	report.DurationMS = time.Since(start).Milliseconds()
	report.OverallPass = report.FailedCount == 0 && report.PassedCount > 0
	return report, nil
}

func mapToToolEvent(m map[string]any) (harness.ToolEvent, bool) {
	b, err := json.Marshal(m)
	if err != nil {
		return harness.ToolEvent{}, false
	}
	var ev harness.ToolEvent
	if err := json.Unmarshal(b, &ev); err != nil || ev.ToolName == "" {
		return harness.ToolEvent{}, false
	}
	return ev, true
}

func mapToQAFinding(m map[string]any) (domain.QAFinding, bool) {
	rawFinding, ok := m["finding"]
	if !ok || rawFinding == nil {
		return domain.QAFinding{}, false
	}
	b, err := json.Marshal(rawFinding)
	if err != nil {
		return domain.QAFinding{}, false
	}
	var f domain.QAFinding
	if err := json.Unmarshal(b, &f); err != nil || strings.TrimSpace(f.Title) == "" {
		return domain.QAFinding{}, false
	}
	return f, true
}

func anyToInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	default:
		return 0
	}
}
