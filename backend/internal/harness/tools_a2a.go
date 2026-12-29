package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

const maxDelegationDepth = 1
const maxParallelDelegations = 6

func a2aTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "list_a2a_agents",
			DisplayName: "发现 A2A 专家列表",
			Group:       ToolGroupA2A,
			BaseRisk:    RiskRead,
			Description: "列出当前平台内已注册的所有活跃 A2A Agent（包括专家 Agent 与远程 Agent），返回各自 ID、名称、角色、简介、端点 URL 及声明的 A2A Skills，用于总控 Agent 制定测试与协作派单计划。",
			Params:      map[string]*schema.ParameterInfo{},
			Summarize: func(argsJSON string) string {
				return "查询平台内可用 A2A 专家与声明 Skills"
			},
			Execute: execListA2AAgents,
		},
		{
			Name:        "get_a2a_agent_card",
			DisplayName: "查看 A2A Agent Card",
			Group:       ToolGroupA2A,
			BaseRisk:    RiskRead,
			Description: "读取指定已注册 Agent（按 ID 或名称）或外部 A2A URL 的完整 /.well-known/agent.json Agent Card，用于核对能力、支持模态与 Skill 声明。",
			Params: map[string]*schema.ParameterInfo{
				"agent": {
					Type: schema.String,
					Desc: "已注册的 Agent ID 或名称（与 endpoint_url 二选一）",
				},
				"endpoint_url": {
					Type: schema.String,
					Desc: "可选，外部 A2A 服务 Base URL（如 http://127.0.0.1:9000）",
				},
				"auth_header": {
					Type: schema.String,
					Desc: "可选，请求外部端点时附带的 Authorization Header",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Agent       string `json:"agent"`
					EndpointURL string `json:"endpoint_url"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if strings.TrimSpace(a.Agent) != "" {
					return "获取 Agent Card: " + strings.TrimSpace(a.Agent)
				}
				return "获取外部 Agent Card: " + truncateMiddle(strings.TrimSpace(a.EndpointURL), 80)
			},
			Execute: execGetA2AAgentCard,
		},
		{
			Name:        "delegate_a2a_task",
			DisplayName: "A2A 派发专家子任务",
			Group:       ToolGroupA2A,
			BaseRisk:    RiskRead,
			Description: "通过标准 A2A 协议向指定专家 Agent 派发一项子任务并等待其完成返回结果。适合串行依赖步骤（例如先执行代码变更回归分析，再将受影响接口交给功能或安全专家验证）。",
			Params: map[string]*schema.ParameterInfo{
				"agent": {
					Type:     schema.String,
					Desc:     "目标专家 Agent 的 ID 或名称（如 功能与契约 Agent / 安全与合规 Agent）",
					Required: true,
				},
				"task": {
					Type:     schema.String,
					Desc:     "清晰完整的子任务指令，包含被测目标、范围、期望产出 Artifact 与约束",
					Required: true,
				},
				"skill": {
					Type: schema.String,
					Desc: "可选，显式指定要调用的 Skill ID（如 api_contract_test / owasp_top10_scan）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Agent string `json:"agent"`
					Skill string `json:"skill"`
					Task  string `json:"task"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				if a.Skill != "" {
					return fmt.Sprintf("派单 -> %s [%s]: %s", a.Agent, a.Skill, truncateMiddle(a.Task, 64))
				}
				return fmt.Sprintf("派单 -> %s: %s", a.Agent, truncateMiddle(a.Task, 76))
			},
			Execute: execDelegateA2ATask,
		},
		{
			Name:        "delegate_a2a_tasks_parallel",
			DisplayName: "A2A 并行调度多专家",
			Group:       ToolGroupA2A,
			BaseRisk:    RiskRead,
			Description: "通过标准 A2A 协议同时向多位专家 Agent 并发派发子任务（最多 6 个），单个专家失败不影响其他专家，全部完成后汇总返回所有专家的原始报告与 Artifact。",
			Params: map[string]*schema.ParameterInfo{
				"tasks": {
					Type:     schema.Array,
					Desc:     "要并行执行的专家任务列表，每项包含 agent、task 与可选 skill",
					Required: true,
					ElemInfo: &schema.ParameterInfo{
						Type: schema.Object,
						SubParams: map[string]*schema.ParameterInfo{
							"agent": {
								Type:     schema.String,
								Desc:     "目标专家 Agent 的 ID 或名称",
								Required: true,
							},
							"task": {
								Type:     schema.String,
								Desc:     "派发给该专家的具体子任务描述",
								Required: true,
							},
							"skill": {
								Type: schema.String,
								Desc: "可选，目标 Skill ID",
							},
						},
					},
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Tasks []struct {
						Agent string `json:"agent"`
					} `json:"tasks"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				names := make([]string, 0, len(a.Tasks))
				for _, t := range a.Tasks {
					if s := strings.TrimSpace(t.Agent); s != "" {
						names = append(names, s)
					}
				}
				if len(names) == 0 {
					return "并行调度专家 Agent"
				}
				return fmt.Sprintf("并行派单(%d): %s", len(names), truncateMiddle(strings.Join(names, ", "), 88))
			},
			Execute: execDelegateA2ATasksParallel,
		},
		{
			Name:        "run_staged_qa_plan",
			DisplayName: "分阶段隔离测试编排",
			Group:       ToolGroupA2A,
			BaseRisk:    RiskRead,
			Description: "以最高治理级别编排多专家测试：1) 强制分阶段执行（Stage 1 变更/基线分析 -> Stage 2 只读/轻量并行如 UI 与功能 -> Stage 3 破坏性/高负载如安全扫描与性能压测严格串行隔离），并为每位专家分配独立 TestContext（专属租户/测试账号/数据前缀/独立沙箱目录）；2) 确定性证据链门禁，校验所有专家缺陷证据并区分「确认缺陷 (confirmed_defect)」与「疑似告警 (suspected_alert)」；3) 强制校验 Scope 白名单与实时 5xx 全局熔断（超阈值自动向所有在途专家发送 A2A Task Cancel）。",
			Params: map[string]*schema.ParameterInfo{
				"target_url": {
					Type:     schema.String,
					Desc:     "本次授权被测目标 Base URL（如 http://127.0.0.1:8080），必须命中全局 Scope 白名单",
					Required: true,
				},
				"probe_url": {
					Type: schema.String,
					Desc: "可选，健康探测 URL（用于 5xx 熔断器周期性探活，默认使用 target_url + 配置探测路径）",
				},
				"scope_domains": {
					Type: schema.Array,
					Desc: "可选，收窄本次运行的允许域名列表（不得超出全局 Scope 白名单）",
					ElemInfo: &schema.ParameterInfo{
						Type: schema.String,
					},
				},
				"scope_cidrs": {
					Type: schema.Array,
					Desc: "可选，收窄本次运行的允许 IP/CIDR 网段（不得超出全局 Scope 白名单）",
					ElemInfo: &schema.ParameterInfo{
						Type: schema.String,
					},
				},
				"max_5xx_rate": {
					Type: schema.Number,
					Desc: "可选，收紧本次运行的 5xx 错误率熔断阈值（0.01-1.0，不得高于全局上限）",
				},
				"max_5xx_count": {
					Type: schema.Integer,
					Desc: "可选，收紧本次运行的 5xx 绝对次数熔断硬上限（不得高于全局上限）",
				},
				"tasks": {
					Type: schema.Array,
					Desc: "扁平专家任务列表：系统自动按角色与 Skill 归类至 Stage 1(分析)/Stage 2(轻量并行)/Stage 3(破坏性串行隔离)",
					ElemInfo: &schema.ParameterInfo{
						Type: schema.Object,
						SubParams: map[string]*schema.ParameterInfo{
							"agent": {
								Type:     schema.String,
								Desc:     "目标专家 Agent 的 ID 或名称",
								Required: true,
							},
							"task": {
								Type:     schema.String,
								Desc:     "清晰完整的子任务指令",
								Required: true,
							},
							"skill": {
								Type: schema.String,
								Desc: "可选，目标 Skill ID",
							},
						},
					},
				},
				"stages": {
					Type: schema.Array,
					Desc: "可选，显式自定义阶段数组（每阶段含 name / kind(analysis|readonly_light|intrusive_heavy) / mode(parallel|sequential) / tasks）",
					ElemInfo: &schema.ParameterInfo{
						Type: schema.Object,
						SubParams: map[string]*schema.ParameterInfo{
							"name": {Type: schema.String, Desc: "阶段名称"},
							"kind": {Type: schema.String, Desc: "阶段类型：analysis | readonly_light | intrusive_heavy"},
							"mode": {Type: schema.String, Desc: "执行模式：parallel | sequential"},
							"tasks": {
								Type: schema.Array,
								ElemInfo: &schema.ParameterInfo{
									Type: schema.Object,
									SubParams: map[string]*schema.ParameterInfo{
										"agent": {Type: schema.String, Required: true},
										"task":  {Type: schema.String, Required: true},
										"skill": {Type: schema.String},
									},
								},
							},
						},
					},
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					TargetURL string             `json:"target_url"`
					Tasks     []QAPlanTaskInput  `json:"tasks"`
					Stages    []QAPlanStageInput `json:"stages"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				total := len(a.Tasks)
				for _, st := range a.Stages {
					total += len(st.Tasks)
				}
				return fmt.Sprintf("分阶段编排(%d 任务) -> %s", total, truncateMiddle(strings.TrimSpace(a.TargetURL), 72))
			},
			Execute: execRunStagedQAPlan,
		},
		{
			Name:        "a2a_conformance_check",
			DisplayName: "A2A 协议合规校验器",
			Group:       ToolGroupA2A,
			BaseRisk:    RiskRead,
			Description: "对目标 A2A Agent 端点执行自动化协议合规测试：1) Agent Card (/.well-known/agent.json) 规范校验；2) JSON-RPC 任务状态机流转验证；3) SSE 流式断连/取消与服务恢复测试，产出结构化合规报告。",
			Params: map[string]*schema.ParameterInfo{
				"endpoint_url": {
					Type: schema.String,
					Desc: "被测 A2A Agent 的 Base URL（与 agent 参数二选一）",
				},
				"agent": {
					Type: schema.String,
					Desc: "可选，已注册的 Agent ID 或名称（自动解析其 A2A 端点）",
				},
				"auth_header": {
					Type: schema.String,
					Desc: "可选，访问被测端点所需的 Authorization Header",
				},
				"probe_message": {
					Type: schema.String,
					Desc: "可选，状态机测试用的探针文本（默认使用内置健康探测消息）",
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Agent       string `json:"agent"`
					EndpointURL string `json:"endpoint_url"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				target := strings.TrimSpace(a.EndpointURL)
				if target == "" {
					target = strings.TrimSpace(a.Agent)
				}
				return "A2A 合规校验: " + truncateMiddle(target, 90)
			},
			Execute: execA2AConformanceCheck,
		},
	}
}

func execListA2AAgents(ctx context.Context, _ string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.A2A == nil {
		return &ToolResult{Output: "A2A 桥接服务未初始化", IsError: true}, nil
	}
	agents, err := execCtx.A2A.ListAgents(ctx)
	if err != nil {
		return &ToolResult{Output: "获取 Agent 列表失败: " + err.Error(), IsError: true}, nil
	}

	type agentSummary struct {
		ID             string                  `json:"id"`
		Name           string                  `json:"name"`
		Role           domain.AgentRole        `json:"role"`
		PresetKey      string                  `json:"preset_key,omitempty"`
		Type           domain.AgentType        `json:"type"`
		Status         domain.AgentStatus      `json:"status"`
		Description    string                  `json:"description"`
		EndpointURL    string                  `json:"endpoint_url"`
		HarnessEnabled bool                    `json:"harness_enabled"`
		Skills         []domain.AgentSkillSpec `json:"skills,omitempty"`
	}

	items := make([]agentSummary, 0, len(agents))
	for _, a := range agents {
		if a.ID == execCtx.AgentID || a.Status == domain.AgentStatusDisabled {
			continue
		}
		items = append(items, agentSummary{
			ID:             a.ID,
			Name:           a.Name,
			Role:           a.Role,
			PresetKey:      a.PresetKey,
			Type:           a.Type,
			Status:         a.Status,
			Description:    a.Description,
			EndpointURL:    a.EndpointURL,
			HarnessEnabled: a.HarnessConfig != nil && a.HarnessConfig.Enabled,
			Skills:         a.Skills,
		})
	}

	b, _ := json.MarshalIndent(map[string]any{
		"total":  len(items),
		"agents": items,
	}, "", "  ")
	return &ToolResult{Output: string(b)}, nil
}

func execGetA2AAgentCard(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.A2A == nil {
		return &ToolResult{Output: "A2A 桥接服务未初始化", IsError: true}, nil
	}
	var args struct {
		Agent       string `json:"agent"`
		EndpointURL string `json:"endpoint_url"`
		AuthHeader  string `json:"auth_header"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.EndpointURL) != "" {
		if err := execCtx.A2A.ValidateScopeURL(ctx, args.EndpointURL); err != nil {
			return &ToolResult{Output: "Scope 白名单安全边界拦截：" + err.Error(), IsError: true}, nil
		}
	}
	cardJSON, err := execCtx.A2A.FetchAgentCard(ctx, args.Agent, args.EndpointURL, args.AuthHeader)
	if err != nil {
		return &ToolResult{Output: "获取 Agent Card 失败: " + err.Error(), IsError: true}, nil
	}
	return &ToolResult{Output: cardJSON}, nil
}

func execDelegateA2ATask(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.A2A == nil {
		return &ToolResult{Output: "A2A 桥接服务未初始化", IsError: true}, nil
	}
	if execCtx.DelegationDepth >= maxDelegationDepth {
		return &ToolResult{
			Output:  "已达到 A2A 嵌套调度深度上限（防循环保护），请直接基于当前上下文完成本职分析并输出结果。",
			IsError: true,
		}, nil
	}

	var args struct {
		Agent string `json:"agent"`
		Task  string `json:"task"`
		Skill string `json:"skill"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if strings.TrimSpace(args.Agent) == "" || strings.TrimSpace(args.Task) == "" {
		return nil, errors.New("agent 和 task 均为必填参数")
	}

	res := invokeSingleDelegation(ctx, execCtx, args.Agent, args.Task, args.Skill)
	b, _ := json.MarshalIndent(res, "", "  ")
	return &ToolResult{
		Output:  truncateOutput(string(b), maxToolOutputBytes),
		IsError: res.Status != "completed",
	}, nil
}

func execDelegateA2ATasksParallel(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.A2A == nil {
		return &ToolResult{Output: "A2A 桥接服务未初始化", IsError: true}, nil
	}
	if execCtx.DelegationDepth >= maxDelegationDepth {
		return &ToolResult{
			Output:  "已达到 A2A 嵌套调度深度上限（防循环保护），请直接完成当前任务。",
			IsError: true,
		}, nil
	}

	var args struct {
		Tasks []struct {
			Agent string `json:"agent"`
			Task  string `json:"task"`
			Skill string `json:"skill"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}
	if len(args.Tasks) == 0 {
		return nil, errors.New("tasks 列表不能为空")
	}
	if len(args.Tasks) > maxParallelDelegations {
		args.Tasks = args.Tasks[:maxParallelDelegations]
	}

	results := make([]A2AInvokeResult, len(args.Tasks))
	var wg sync.WaitGroup
	for i, item := range args.Tasks {
		wg.Add(1)
		go func(idx int, agentRef, task, skill string) {
			defer wg.Done()
			results[idx] = invokeSingleDelegation(ctx, execCtx, agentRef, task, skill)
		}(i, item.Agent, item.Task, item.Skill)
	}
	wg.Wait()

	succeeded := 0
	for _, r := range results {
		if r.Status == "completed" {
			succeeded++
		}
	}

	b, _ := json.MarshalIndent(map[string]any{
		"total":     len(results),
		"succeeded": succeeded,
		"failed":    len(results) - succeeded,
		"results":   results,
	}, "", "  ")

	return &ToolResult{
		Output:  truncateOutput(string(b), maxToolOutputBytes),
		IsError: succeeded == 0,
	}, nil
}

func invokeSingleDelegation(ctx context.Context, execCtx ExecContext, agentRef, task, skill string) A2AInvokeResult {
	target, err := execCtx.A2A.FindAgent(ctx, agentRef)
	if err != nil {
		return A2AInvokeResult{
			AgentName: agentRef,
			Status:    "failed",
			Error:     "未找到目标专家 Agent: " + err.Error(),
		}
	}
	if target.ID == execCtx.AgentID {
		return A2AInvokeResult{
			AgentID:   target.ID,
			AgentName: target.Name,
			Status:    "failed",
			Error:     "禁止总控 Agent 自我递归派单",
		}
	}
	if target.Status == domain.AgentStatusDisabled {
		return A2AInvokeResult{
			AgentID:   target.ID,
			AgentName: target.Name,
			Status:    "failed",
			Error:     "目标 Agent 当前处于停用状态",
		}
	}

	// Enforce Scope Whitelist on any URLs referenced in delegated task instructions.
	for _, u := range domain.ExtractURLsFromText(task) {
		if execCtx.TestContext != nil && execCtx.TestContext.ScopePolicy.EnforceScope {
			if err := execCtx.TestContext.ScopePolicy.ValidateURL(u); err != nil {
				return A2AInvokeResult{
					AgentID:   target.ID,
					AgentName: target.Name,
					Status:    "blocked_scope",
					Error:     "Scope 白名单安全边界拦截：" + err.Error(),
				}
			}
		} else if err := execCtx.A2A.ValidateScopeURL(ctx, u); err != nil {
			return A2AInvokeResult{
				AgentID:   target.ID,
				AgentName: target.Name,
				Status:    "blocked_scope",
				Error:     "Scope 白名单安全边界拦截：" + err.Error(),
			}
		}
	}

	prompt := strings.TrimSpace(task)
	if s := strings.TrimSpace(skill); s != "" {
		prompt = fmt.Sprintf("[指定调用 Skill: %s]\n%s", s, prompt)
	}

	meta := map[string]any{
		"conversation_id":  execCtx.ConversationID,
		"message_id":       execCtx.MessageID,
		"task_run_id":      execCtx.TaskRunID,
		"delegation_depth": execCtx.DelegationDepth + 1,
		"caller_agent_id":  execCtx.AgentID,
	}
	if strings.TrimSpace(execCtx.ConversationWorkingDir) != "" {
		meta["working_dir"] = strings.TrimSpace(execCtx.ConversationWorkingDir)
	}
	if execCtx.TestContext != nil {
		meta["test_context"] = execCtx.TestContext
	}

	res, err := execCtx.A2A.InvokeAgent(ctx, target, prompt, meta, func(subEv ToolEvent) {
		if execCtx.NotifyToolEvent != nil {
			subEv.DisplayName = fmt.Sprintf("[%s] %s", target.Name, subEv.DisplayName)
			execCtx.NotifyToolEvent(subEv)
		}
	}, func(f domain.QAFinding) {
		if execCtx.EmitFinding != nil {
			execCtx.EmitFinding(f)
		}
	})
	if err != nil {
		return A2AInvokeResult{
			AgentID:   target.ID,
			AgentName: target.Name,
			Status:    "failed",
			Error:     err.Error(),
		}
	}
	return *res
}

func execRunStagedQAPlan(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.A2A == nil {
		return &ToolResult{Output: "A2A 桥接服务未初始化", IsError: true}, nil
	}
	if execCtx.DelegationDepth >= maxDelegationDepth {
		return &ToolResult{
			Output:  "已达到 A2A 嵌套调度深度上限（防循环保护），请直接完成当前任务。",
			IsError: true,
		}, nil
	}

	var req StagedQAPlanRequest
	if err := json.Unmarshal([]byte(argsJSON), &req); err != nil {
		return nil, fmt.Errorf("解析分阶段测试编排参数失败: %w", err)
	}
	if len(req.Tasks) == 0 && len(req.Stages) == 0 {
		return nil, errors.New("tasks 或 stages 至少需要提供一项")
	}

	req.ConversationID = execCtx.ConversationID
	req.MessageID = execCtx.MessageID
	req.TaskRunID = execCtx.TaskRunID
	req.CallerAgentID = execCtx.AgentID
	req.DelegationDepth = execCtx.DelegationDepth
	if strings.TrimSpace(req.WorkingDir) == "" && strings.TrimSpace(execCtx.ConversationWorkingDir) != "" {
		req.WorkingDir = strings.TrimSpace(execCtx.ConversationWorkingDir)
	}

	record, err := execCtx.A2A.RunStagedQAPlan(
		ctx,
		req,
		func(subEv ToolEvent) {
			if execCtx.NotifyToolEvent != nil {
				execCtx.NotifyToolEvent(subEv)
			}
		},
		func(f domain.QAFinding) {
			if execCtx.EmitFinding != nil {
				execCtx.EmitFinding(f)
			}
		},
		func(govData map[string]any) {
			if execCtx.EmitGovernance != nil {
				execCtx.EmitGovernance(govData)
			}
		},
	)
	if err != nil && record == nil {
		return &ToolResult{Output: "分阶段测试编排执行失败: " + err.Error(), IsError: true}, nil
	}

	b, _ := json.MarshalIndent(record, "", "  ")
	isErr := err != nil || record.Status == "blocked_scope" || record.Status == "aborted_circuit_breaker" || record.Status == "failed"
	return &ToolResult{
		Output:  truncateOutput(string(b), maxToolOutputBytes),
		IsError: isErr,
		Meta: map[string]any{
			"qa_run_id":         record.ID,
			"status":            record.Status,
			"confirmed_defects": record.ConfirmedDefects,
			"suspected_alerts":  record.SuspectedAlerts,
		},
	}, nil
}

func execA2AConformanceCheck(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	if execCtx.A2A == nil {
		return &ToolResult{Output: "A2A 桥接服务未初始化", IsError: true}, nil
	}
	var args struct {
		EndpointURL  string `json:"endpoint_url"`
		Agent        string `json:"agent"`
		AuthHeader   string `json:"auth_header"`
		ProbeMessage string `json:"probe_message"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析参数失败: %w", err)
	}

	targetURL := strings.TrimSpace(args.EndpointURL)
	authHeader := strings.TrimSpace(args.AuthHeader)
	if targetURL == "" && strings.TrimSpace(args.Agent) != "" {
		ag, err := execCtx.A2A.FindAgent(ctx, args.Agent)
		if err != nil {
			return &ToolResult{Output: "未找到目标 Agent: " + err.Error(), IsError: true}, nil
		}
		targetURL = ag.EndpointURL
	}
	if targetURL == "" {
		return nil, errors.New("请提供 endpoint_url 或已注册的 agent 名称/ID")
	}
	if err := execCtx.A2A.ValidateScopeURL(ctx, targetURL); err != nil {
		return &ToolResult{Output: "Scope 白名单安全边界拦截：" + err.Error(), IsError: true}, nil
	}

	report, err := execCtx.A2A.CheckConformance(ctx, targetURL, authHeader, args.ProbeMessage)
	if err != nil {
		return &ToolResult{Output: "执行 A2A 合规校验失败: " + err.Error(), IsError: true}, nil
	}

	b, _ := json.MarshalIndent(report, "", "  ")
	return &ToolResult{
		Output:  truncateOutput(string(b), maxToolOutputBytes),
		IsError: !report.OverallPass,
	}, nil
}
