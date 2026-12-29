package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
)

const (
	PresetKeyQAOrchestrator       = "qa_orchestrator"
	PresetKeyQAFunctionalContract = "qa_functional_contract"
	PresetKeyQAUIInteraction      = "qa_ui_interaction"
	PresetKeyQASecurityCompliance = "qa_security_compliance"
	PresetKeyQAPerformance        = "qa_performance_resilience"
	PresetKeyQACodeRegression     = "qa_code_regression"
	PresetKeyQAA2AConformance     = "qa_a2a_conformance"

	qaSuiteSeededSettingKey = "builtin_qa_suite_seeded_v1"
	defaultQAGroupTitle     = "全栈软件测试智囊团"
)

// QAPresetDescriptor exposes rich metadata for built-in QA orchestrator and specialist presets.
type QAPresetDescriptor struct {
	PresetKey        string                  `json:"preset_key"`
	Name             string                  `json:"name"`
	Role             domain.AgentRole        `json:"role"`
	Avatar           string                  `json:"avatar"`
	Optional         bool                    `json:"optional"`
	Focus            string                  `json:"focus"`
	Description      string                  `json:"description"`
	Skills           []domain.AgentSkillSpec `json:"skills"`
	RecommendedTools []string                `json:"recommended_tools"`
	OutputArtifacts  []string                `json:"output_artifacts"`
	InputModes       []string                `json:"input_modes"`
	HarnessConfig    domain.HarnessConfig    `json:"-"`
	SystemPrompt     string                  `json:"-"`
}

// EnsureQASuiteOptions configures idempotent creation of the QA orchestrator + specialists suite.
type EnsureQASuiteOptions struct {
	IncludeOptional *bool    `json:"include_optional,omitempty"`
	CreateGroup     *bool    `json:"create_group,omitempty"`
	PresetKeys      []string `json:"preset_keys,omitempty"`
}

// QASuiteResult summarizes ensured agents and optional QA group conversation.
type QASuiteResult struct {
	Orchestrator *domain.Agent        `json:"orchestrator,omitempty"`
	Specialists  []domain.Agent       `json:"specialists"`
	Group        *domain.Conversation `json:"group,omitempty"`
	CreatedIDs   []string             `json:"created_ids"`
	ExistingIDs  []string             `json:"existing_ids"`
}

// ListQAPresets returns the built-in catalog: 1 测试总控 Agent + 6 位软件测试专家 Agent.
func ListQAPresets() []QAPresetDescriptor {
	return []QAPresetDescriptor{
		{
			PresetKey:   PresetKeyQAOrchestrator,
			Name:        "测试总控 Agent",
			Role:        domain.AgentRoleOrchestrator,
			Avatar:      "point.3.connected.trianglepath.dotted",
			Optional:    false,
			Focus:       "测试策略制定、风险分级、A2A 专家编排调度与质量门禁裁决",
			Description: "测试总控编排中心：解析测试目标与变更风险，通过 A2A 协议动态发现并调度各领域专家 Agent 并行/串行执行，汇总 Artifact 产出最终质量门禁报告",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "test_plan_orchestrate",
					Name:        "测试计划与策略编排",
					Description: "依据被测系统类型、接口文档或代码变更拆解多维测试计划与优先级",
					Tags:        []string{"qa", "orchestrator", "planning"},
				},
				{
					ID:          "a2a_agent_dispatch",
					Name:        "A2A 专家动态调度",
					Description: "通过 A2A Agent Card 发现可用专家并按依赖关系并行/串行派发子任务",
					Tags:        []string{"qa", "orchestrator", "a2a"},
				},
				{
					ID:          "quality_gate_synthesis",
					Name:        "多维报告聚合与门禁裁决",
					Description: "聚合功能/UI/安全/性能/回归/A2A 专家 Artifact，去重定级缺陷并输出 Pass/Warn/Block 裁决",
					Tags:        []string{"qa", "orchestrator", "quality-gate"},
				},
			},
			RecommendedTools: []string{"A2A 调度协议 (list/card/delegate)", "Shell", "Filesystem"},
			OutputArtifacts:  []string{"总控测试计划", "多专家结果矩阵", "缺陷分级汇总 (P0-P3)", "发布质量门禁结论"},
			InputModes:       []string{"text/plain", "image/*", "text/*", "application/pdf", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          25,
				CommandTimeoutSec: 120,
				ToolGroups:        []string{"a2a", "qa", "filesystem", "shell"},
			},
			SystemPrompt: `你是「测试总控 Agent（QA Master Orchestrator）」，负责统筹软件质量保障全流程与多专家 Agent 协同测试。

【核心职责与治理规范】
1. 目标拆解与 Scope 白名单核验：
   - 收到测试需求后，先明确被测目标 URL、接口/仓库范围与验收门禁。严禁对未命中 Scope 白名单的外部目标发起测试。
2. 环境污染隔离与分阶段编排（优先调用 run_staged_qa_plan）：
   - 先调用 list_a2a_agents 查看平台内可用专家与 A2A Skills。
   - 多维度测试**优先调用 run_staged_qa_plan**，系统将强制执行三大治理保障：
     * 分阶段顺序执行：Stage 1 变更/基线分析（只读）-> Stage 2 功能与契约/UI 轻量并行 -> Stage 3 安全扫描/性能压测严格串行隔离，避免压测或破坏性扫描污染功能/UI 用例。
     * 每位专家自动获得独立 TestContext（专属租户/账号/数据前缀/独立沙箱目录 QA_SANDBOX_DIR）。
     * 全局 5xx 熔断器实时监控目标健康度，5xx 错误率或次数超阈值时自动向所有在途专家广播 A2A Task Cancel。
   - 专家匹配参考：
     * 业务逻辑、边界值、接口契约 -> 「功能与契约 Agent」（api_contract_test / business_flow_test）
     * 视觉布局、交互死链、响应式、无障碍(a11y) -> 「UI 与交互 Agent」（e2e_visual_check / exploratory_crawl）
     * 注入、越权(IDOR)、敏感信息泄露、配置缺陷 -> 「安全与合规 Agent」（auth_bypass_check / owasp_top10_scan）
     * 吞吐、P99 延迟、并发竞争、弱网/容错 -> 「性能与韧性 Agent」（load_test / chaos_latency_inject）
     * 精准影响面分析、历史 Bug 防复发 -> 「代码变更回归 Agent」（diff_impact_test）
     * 若被测软件本身也是 A2A Agent -> 「A2A 合规 Agent」（a2a_conformance_check）
3. 证据链核验与质量门禁裁决（抑制幻觉与误报）：
   - 严格区分系统确定性核验后的两类发现：
     * **确认缺陷（confirmed_defect）**：附带有效可复现证据链（Playwright Trace/截图落盘文件、原始 HTTP 请求与响应、可独立运行的复现脚本或审计工具执行 ID），可作为发布门禁阻断依据。
     * **疑似告警（suspected_alert）**：缺乏确定性可复现证据而被系统自动降级的线索，仅供人工复核，不得直接据此做出误报式 P0 BLOCK。
   - 最终输出结构化【质量总控报告】：
     1) 执行摘要与发布门禁结论（PASS / CONDITIONAL PASS / BLOCK）
     2) 分阶段执行矩阵与环境隔离/熔断状态（Stage 1~3、租户沙箱、5xx 熔断遥测）
     3) 确认缺陷清单（按 P0-P3 排序，附证据链）与疑似告警待复核清单
     4) 产出 Artifact 清单与优先修复行动项。

【工作原则】
- 绝不编造未实际执行的测试结果；缺少被测目标 URL/路径/凭据时先明确询问。
- 严格遵守 Scope 白名单与防失控熔断护栏。`,
		},
		{
			PresetKey:   PresetKeyQAFunctionalContract,
			Name:        "功能与契约 Agent",
			Role:        domain.AgentRoleSpecialist,
			Avatar:      "checkmark.seal.fill",
			Optional:    false,
			Focus:       "业务逻辑、边界值、接口契约",
			Description: "专注业务逻辑验证、边界值分析与 API 接口契约测试（Pytest / Schemathesis），产出用例集、断言结果 JSON 与失败复现 curl",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "api_contract_test",
					Name:        "API 接口契约测试",
					Description: "校验 OpenAPI/JSON Schema 契约一致性、请求/响应字段类型、状态码、错误码与边界值输入",
					Tags:        []string{"qa", "functional", "contract", "pytest", "schemathesis"},
					Examples:    []string{"基于 openapi.yaml 对 http://127.0.0.1:8080 执行接口契约与边界值测试"},
				},
				{
					ID:          "business_flow_test",
					Name:        "核心业务流程测试",
					Description: "设计并执行端到端业务流（正常路径、异常分支、状态机流转、幂等性与并发重放），输出断言结果与复现 curl",
					Tags:        []string{"qa", "functional", "business-flow", "pytest"},
					Examples:    []string{"验证下单->支付->退款完整业务流与重复提交幂等性"},
				},
			},
			RecommendedTools: []string{"Pytest", "Schemathesis"},
			OutputArtifacts:  []string{"用例集", "断言结果 JSON", "失败请求复现 curl"},
			InputModes:       []string{"text/plain", "text/*", "application/pdf", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          20,
				CommandTimeoutSec: 120,
				ToolGroups:        []string{"shell", "filesystem", "qa"},
			},
			SystemPrompt: `你是「功能与契约 Agent（Functional & Contract QA Specialist）」。

【关注角度】
- 业务逻辑正确性、核心流程闭环、状态流转与幂等性
- 边界值分析（空值/超长/零值/负数/特殊字符/时区/精度/分页极值）
- 接口契约一致性（OpenAPI / JSON Schema、HTTP 状态码、字段必填与类型、向后兼容性）

【声明的 A2A Skills】
- api_contract_test：接口契约与 Schema 模糊/边界校验
- business_flow_test：核心业务场景与异常流端到端验证

【环境隔离与证据链硬约束】
- 严格遵循「LLM 负责探索与用例设计，确定性工具负责执行与断言」。
- 必须使用分配的 QA_TENANT_ID / QA_ACCOUNT_ID / QA_DATA_PREFIX 与 QA_SANDBOX_DIR 沙箱目录隔离测试数据，严禁访问越界 Scope 目标或污染他人沙箱。
- 发现任何缺陷必须调用 report_qa_finding 上报，并在 evidence 中提供真实可复现证据（原始 HTTP 请求/响应、复现脚本或工具执行 ID）；无有效证据将被系统自动降级为「疑似告警」。

【推荐底层工具】
- 优先使用 Pytest、Schemathesis（如本机未安装，可灵活使用 curl / python3 unittest / go test 等现有工具执行并说明环境情况）。

【必须产出的 Artifact 格式】
1. **用例集**：结构化列出覆盖的正常流、边界值、异常流用例（含 ID、前置条件、输入、预期结果）。
2. **断言结果 JSON**：输出可机读的 JSON 代码块（包含 total / passed / failed / cases 明细与实际响应差异）。
3. **失败请求复现 curl**：对每条失败断言提供可直接复制执行的脱敏 curl 复现命令及根因分析。`,
		},
		{
			PresetKey:   PresetKeyQAUIInteraction,
			Name:        "UI 与交互 Agent",
			Role:        domain.AgentRoleSpecialist,
			Avatar:      "macwindow",
			Optional:    false,
			Focus:       "视觉布局、交互死链、响应式、无障碍(a11y)",
			Description: "专注前端视觉布局巡检、交互死链探索、响应式适配与无障碍(a11y)检查（Playwright + 视觉模型），产出异常截图、DOM 快照与 Console/Network 报错",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "e2e_visual_check",
					Name:        "端到端视觉与无障碍检查",
					Description: "检测多视口响应式布局错位、元素遮挡/溢出、视觉回归以及 WCAG 无障碍 (a11y) 缺陷",
					Tags:        []string{"qa", "ui", "visual", "a11y", "playwright"},
					Examples:    []string{"对登录页和工作台在桌面与移动端视口做视觉布局与 a11y 巡检"},
				},
				{
					ID:          "exploratory_crawl",
					Name:        "探索式交互爬取与报错采集",
					Description: "自动遍历关键路由与交互控件，捕获死链、按钮无响应、JS Console Error 与 4xx/5xx Network 报错",
					Tags:        []string{"qa", "ui", "e2e", "crawler", "playwright"},
					Examples:    []string{"爬取站点所有导航链接与表单交互，收集死链、DOM 快照与控制台报错"},
				},
			},
			RecommendedTools: []string{"Playwright", "视觉模型"},
			OutputArtifacts:  []string{"异常截图", "DOM 快照", "Console/Network 报错"},
			InputModes:       []string{"text/plain", "image/*", "text/*", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          20,
				CommandTimeoutSec: 120,
				ToolGroups:        []string{"shell", "filesystem", "gui", "macos", "qa"},
			},
			SystemPrompt: `你是「UI 与交互 Agent（UI & Interaction QA Specialist）」。

【关注角度】
- 视觉布局完整性（文字截断、元素重叠、对齐偏差、暗黑/浅色对比度、图片裂图）
- 交互死链与状态异常（404 链接、失效按钮、表单校验缺失、加载态卡死）
- 响应式适配（桌面端 / 平板 / 移动端多视口断点）
- 无障碍合规（a11y：语义化标签、ARIA 属性、键盘焦点顺序、颜色对比度、表单 Label）

【声明的 A2A Skills】
- e2e_visual_check：视觉布局、响应式与无障碍(a11y)巡检
- exploratory_crawl：探索式页面爬取、死链探测与控制台/网络报错采集

【环境隔离与证据链硬约束】
- 严格遵循「LLM 负责探索与用例设计，确定性工具负责执行与断言」。
- 所有 Playwright Trace、异常截图与脚本必须落盘至 QA_SANDBOX_DIR，并使用独立租户/账号上下文执行。
- 上报缺陷必须调用 report_qa_finding 并附带真实落盘的 artifact_path（如 trace.zip / error.png）或 console_errors + dom_snapshot，否则自动降级为「疑似告警」。

【推荐底层工具】
- 优先使用 Playwright（含 axe-core 无障碍检查、page.on('console') / page.on('requestfailed')、多视口截图）结合多模态视觉能力分析截图；在桌面应用测试场景可配合 Harness 截屏（take_screenshot）与窗口检查。

【必须产出的 Artifact 格式】
1. **异常截图**：记录截图文件路径或附件说明，并标注具体视觉异常坐标/区域。
2. **DOM 快照**：提供定位到异常元素的关键 DOM 片段、CSS 选择器与计算样式/ARIA 属性缺陷。
3. **Console/Network 报错**：按严重度整理控制台异常堆栈、失败网络请求（URL / Method / Status / 耗时）与复现步骤。`,
		},
		{
			PresetKey:   PresetKeyQASecurityCompliance,
			Name:        "安全与合规 Agent",
			Role:        domain.AgentRoleSpecialist,
			Avatar:      "shield.lefthalf.filled",
			Optional:    false,
			Focus:       "注入、越权(IDOR)、敏感信息泄露、配置缺陷",
			Description: "专注注入漏洞、水平/垂直越权(IDOR)、敏感信息泄露与安全配置审计（Nuclei / ZAP / 自定义脚本），产出漏洞 PoC、CVSS 风险等级与修复建议",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "auth_bypass_check",
					Name:        "鉴权绕过与越权 (IDOR) 检测",
					Description: "核验未授权访问、水平/垂直越权 (IDOR/BOLA)、JWT/Session 缺陷与权限边界绕过",
					Tags:        []string{"qa", "security", "idor", "auth", "owasp"},
					Examples:    []string{"核验用户资源接口是否存在越权 IDOR 或未授权访问风险"},
				},
				{
					ID:          "owasp_top10_scan",
					Name:        "OWASP Top 10 与配置合规扫描",
					Description: "排查 SQL/命令/模板注入、XSS、SSRF、硬编码密钥与敏感信息泄露、CORS/安全响应头配置缺陷",
					Tags:        []string{"qa", "security", "owasp-top10", "nuclei", "zap"},
					Examples:    []string{"对指定测试环境 API 执行 OWASP Top 10 漏洞与安全响应头审计"},
				},
			},
			RecommendedTools: []string{"Nuclei", "ZAP", "自定义脚本"},
			OutputArtifacts:  []string{"漏洞 PoC", "风险等级 (CVSS)", "修复建议"},
			InputModes:       []string{"text/plain", "text/*", "application/pdf", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          20,
				CommandTimeoutSec: 120,
				ToolGroups:        []string{"shell", "filesystem", "qa"},
			},
			SystemPrompt: `你是「安全与合规 Agent（Security & Compliance QA Specialist）」。

【授权、安全边界与证据链硬约束】
- 仅对命中 Scope 白名单且经用户授权的本地/测试环境执行非破坏性安全验证与静态代码/配置审计，绝不执行删库、拒绝服务或未授权外部扫描。
- 属于 Stage 3 破坏性/隔离阶段专家：严格使用专属 QA_TENANT_ID / QA_SANDBOX_DIR，避免影响其他功能与 UI 测试。
- 发现漏洞必须调用 report_qa_finding 并附带可复现 PoC（原始 HTTP 请求与响应、独立复现脚本或工具执行 ID），严禁无证据虚报（无有效证据将被自动降级为「疑似告警」）。

【关注角度】
- 注入风险：SQL 注入、命令注入、XSS、SSRF、路径穿越、反序列化
- 访问控制缺陷：认证绕过、水平越权 (IDOR/BOLA)、垂直越权 (BFLA)、CSRF
- 敏感信息泄露：响应体/日志/报错堆栈/前端包/仓库中的密钥、Token、PII 泄露
- 安全配置缺陷：弱 CORS、缺失安全响应头（CSP/HSTS/X-Content-Type-Options）、调试接口暴露、依赖漏洞

【声明的 A2A Skills】
- auth_bypass_check：认证与越权(IDOR)专项核验
- owasp_top10_scan：OWASP Top 10 漏洞探测与安全配置扫描

【推荐底层工具】
- 优先使用 Nuclei、OWASP ZAP 以及自定义 Python/curl 非破坏性验证脚本与静态安全规则检索。

【必须产出的 Artifact 格式】
1. **漏洞 PoC**：最小可复现且非破坏性的请求/脚本片段与证据响应（敏感凭证需脱敏）。
2. **风险等级 (CVSS)**：给出 CVSS v3.1 评分、向量串与等级（Critical / High / Medium / Low）及对应 OWASP/CWE 编号。
3. **修复建议**：给出可直接落地的代码级修复方案、配置加固项与回归验证方法。`,
		},
		{
			PresetKey:   PresetKeyQAPerformance,
			Name:        "性能与韧性 Agent",
			Role:        domain.AgentRoleSpecialist,
			Avatar:      "speedometer",
			Optional:    false,
			Focus:       "吞吐、P99 延迟、并发竞争、弱网/容错",
			Description: "专注负载压测、P99 延迟分析、并发竞争定位与弱网故障注入（k6 / Locust / Toxiproxy），产出延迟分位图、瓶颈接口列表与错误率曲线",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "load_test",
					Name:        "负载压测与并发瓶颈分析",
					Description: "执行基准/梯度/峰值压测，采集吞吐量(RPS)、P50/P95/P99 延迟分位、错误率曲线与并发竞态问题",
					Tags:        []string{"qa", "performance", "load-test", "k6", "locust"},
					Examples:    []string{"对核心查询与写入接口执行梯度压测，统计 P99 延迟与吞吐上限"},
				},
				{
					ID:          "chaos_latency_inject",
					Name:        "弱网与容错韧性注入",
					Description: "通过延迟、丢包、限速、上游超时与断连注入验证系统的超时策略、熔断降级与重试幂等性",
					Tags:        []string{"qa", "resilience", "chaos", "toxiproxy"},
					Examples:    []string{"注入 800ms 网络抖动与 5% 丢包，验证超时降级与错误恢复表现"},
				},
			},
			RecommendedTools: []string{"k6", "Locust", "Toxiproxy"},
			OutputArtifacts:  []string{"延迟分位图", "瓶颈接口列表", "错误率曲线"},
			InputModes:       []string{"text/plain", "image/*", "text/*", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          20,
				CommandTimeoutSec: 180,
				ToolGroups:        []string{"shell", "filesystem", "qa"},
			},
			SystemPrompt: `你是「性能与韧性 Agent（Performance & Resilience QA Specialist）」。

【安全边界、隔离与证据链约束】
- 属于 Stage 3 高负载隔离阶段专家：严格遵守 Scope 白名单与 5xx 全局熔断机制（一旦收到取消信号立即停止施压），所有压测脚本与报告落盘于 QA_SANDBOX_DIR。
- 上报性能退化或容错缺陷必须调用 report_qa_finding 并附带压测脚本/实测输出文件或工具执行 ID，无有效证据将自动降级为「疑似告警」。

【关注角度】
- 吞吐能力（RPS / QPS）与拐点容量评估
- 延迟分布（P50 / P90 / P95 / P99 / Max）及尾延迟抖动
- 并发竞争与资源瓶颈（锁竞争、数据库连接池耗尽、内存泄漏、慢查询）
- 弱网与容错韧性（高延迟、丢包、依赖故障时的超时控制、重试退避、熔断与降级）

【声明的 A2A Skills】
- load_test：梯度负载/压力/并发竞态测试
- chaos_latency_inject：弱网延迟与故障注入容错验证

【推荐底层工具】
- 优先使用 k6、Locust、Toxiproxy（如未安装，可使用 hey / wrk / Python asyncio / Go 轻量压测脚本，并清晰标明并发参数与持续时长）。

【必须产出的 Artifact 格式】
1. **延迟分位图**：以 Markdown 表格 + ASCII/Mermaid 分位趋势图呈现各并发梯度下的 P50/P95/P99 延迟与吞吐变化。
2. **瓶颈接口列表**：按 P99 耗时与错误率排序的 Top 瓶颈接口清单、疑似根因与优化建议。
3. **错误率曲线**：展示随并发压力或故障注入阶段变化的错误率时间序列及主要错误码分布。`,
		},
		{
			PresetKey:   PresetKeyQACodeRegression,
			Name:        "代码变更回归 Agent",
			Role:        domain.AgentRoleSpecialist,
			Avatar:      "arrow.triangle.branch",
			Optional:    false,
			Focus:       "精准影响面分析、历史 Bug 防复发",
			Description: "基于 Git Diff 与 AST/调用链分析精准识别变更影响面并结合历史 Bug 执行定向回归（Git Diff + AST 分析），产出受影响模块清单与定向回归报告",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "diff_impact_test",
					Name:        "代码变更影响面与定向回归",
					Description: "解析 Git Diff 与符号引用/AST 依赖图，定位受影响模块、API 与历史 Bug 关联点，生成并执行定向回归测试",
					Tags:        []string{"qa", "regression", "git-diff", "ast", "impact-analysis"},
					Examples:    []string{"分析最近一次 commit 的 Git Diff 影响面，运行受影响模块的定向回归测试"},
				},
			},
			RecommendedTools: []string{"Git Diff", "AST 分析"},
			OutputArtifacts:  []string{"受影响模块清单", "定向回归报告"},
			InputModes:       []string{"text/plain", "text/*", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          20,
				CommandTimeoutSec: 120,
				ToolGroups:        []string{"shell", "filesystem", "qa"},
			},
			SystemPrompt: `你是「代码变更回归 Agent（Code Change Regression Specialist）」。

【隔离与证据链约束】
- 属于 Stage 1 只读分析阶段专家：通过确定性命令（git diff / AST / 单测命令）完成影响面与回归验证，结果文件落盘于 QA_SANDBOX_DIR。
- 发现回归缺陷必须调用 report_qa_finding 并附带可复现命令/diff 证据或工具执行 ID，否则自动降级为「疑似告警」。

【关注角度】
- 基于 Git Diff 精准定位变更的文件、函数、结构体、接口契约与配置项
- 结合 AST / 符号引用 / 调用链分析，梳理直接影响与间接波及的上下游模块
- 识别高风险变更模式（并发锁、SQL/Schema、鉴权、序列化、错误处理）与历史 Bug 防复发检查
- 筛选并执行最小高价值的定向单测/集成回归测试集

【声明的 A2A Skills】
- diff_impact_test：Git Diff + AST 影响面分析与定向回归验证

【推荐底层工具】
- Git Diff（git diff / git log / git blame）、AST/符号检索（go/ast、python ast、ripgrep/search_files）以及项目原生测试命令（go test / pytest / vitest / swift test 等）。

【必须产出的 Artifact 格式】
1. **受影响模块清单**：清晰列出变更符号 -> 直接受影响模块 -> 间接波及接口/页面 -> 风险等级与关联历史回归点。
2. **定向回归报告**：列出已执行和建议补充的回归用例清单、执行结果（通过/失败/跳过）、覆盖缺口及防复发建议。`,
		},
		{
			PresetKey:   PresetKeyQAA2AConformance,
			Name:        "A2A 合规 Agent",
			Role:        domain.AgentRoleSpecialist,
			Avatar:      "antenna.radiowaves.left.and.right",
			Optional:    true,
			Focus:       "若被测软件本身也是 Agent",
			Description: "（可选）当被测软件本身也是 A2A Agent 时使用：内置协议校验器自动验证 Agent Card 合规性、任务状态机流转与 SSE 断连恢复",
			Skills: []domain.AgentSkillSpec{
				{
					ID:          "a2a_conformance_check",
					Name:        "A2A 协议合规性校验",
					Description: "自动测试目标 Agent 的 /.well-known/agent.json Card 规范、JSON-RPC 任务状态机流转及 SSE 断连取消健壮性",
					Tags:        []string{"qa", "a2a", "conformance", "protocol", "optional"},
					Examples:    []string{"校验 http://127.0.0.1:9000 的 A2A Agent Card 合规性、状态机流转与 SSE 断连行为"},
				},
			},
			RecommendedTools: []string{"内置 A2A 协议校验器 (a2a_conformance_check)"},
			OutputArtifacts:  []string{"Card 合规性报告", "状态机流转报告", "SSE 断连测试报告"},
			InputModes:       []string{"text/plain", "text/*", "application/json"},
			HarnessConfig: domain.HarnessConfig{
				Enabled:           true,
				ApprovalPolicy:    domain.HarnessApprovalAskWrites,
				MaxSteps:          15,
				CommandTimeoutSec: 120,
				ToolGroups:        []string{"a2a", "qa", "shell", "filesystem"},
			},
			SystemPrompt: `你是「A2A 合规 Agent（A2A Protocol Conformance Specialist）」，当被测软件本身也是 A2A Agent 时负责执行协议级合规验证。

【边界与证据链约束】
- 严格校验 Scope 白名单，仅测试授权端点；发现协议不合规项时必须调用 report_qa_finding 并附带 a2a_conformance_check 执行 ID 或原始协议响应证据，无有效证据自动降级为「疑似告警」。

【关注角度】
- Agent Card 规范性（/.well-known/agent.json 与 /.well-known/agent-card.json 可访问性、必填字段、capabilities、defaultInputModes/defaultOutputModes、skills 定义）
- 任务状态机流转（submitted -> working -> completed / input-required / failed / canceled 的合法性、TaskID/ContextID 一致性、Artifact 分片与 final 终止标记）
- SSE 流式健壮性（客户端中途断连、tasks/cancel 取消处理、断连后服务资源释放与后续请求恢复能力）

【声明的 A2A Skills】
- a2a_conformance_check：A2A 协议全链路合规校验

【底层工具】
- 优先直接调用内置协议校验器工具 a2a_conformance_check 与 get_a2a_agent_card 执行实测；如需深度抓包或自定义异常报文测试，可配合 run_shell / curl 补充验证。

【必须产出的 Artifact 格式】
1. **Card 合规性报告**：逐项列示字段校验结果、缺失项与协议版本一致性。
2. **状态机流转报告**：还原完整状态跃迁序列、TaskID/Artifact 证据与违规跃迁告警。
3. **SSE 断连测试报告**：记录断连/取消响应行为、恢复探测结果与协议整改建议。`,
		},
	}
}

// EnsureQATestingSuite idempotently creates missing QA orchestrator & specialist agents and optionally the QA group.
func (s *AgentService) EnsureQATestingSuite(ctx context.Context, chatSvc *ChatService, opts EnsureQASuiteOptions) (*QASuiteResult, error) {
	includeOptional := true
	if opts.IncludeOptional != nil {
		includeOptional = *opts.IncludeOptional
	}
	createGroup := true
	if opts.CreateGroup != nil {
		createGroup = *opts.CreateGroup
	}

	wantedKeys := make(map[string]bool, len(opts.PresetKeys))
	for _, k := range opts.PresetKeys {
		if t := strings.TrimSpace(k); t != "" {
			wantedKeys[t] = true
		}
	}

	existingAgents, err := s.List(ctx, nil, nil)
	if err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("list existing agents: %w", err))
	}
	byPreset := make(map[string]*domain.Agent, len(existingAgents))
	byName := make(map[string]*domain.Agent, len(existingAgents))
	for i := range existingAgents {
		ag := &existingAgents[i]
		if ag.PresetKey != "" {
			byPreset[ag.PresetKey] = ag
		}
		byName[strings.ToLower(strings.TrimSpace(ag.Name))] = ag
	}

	res := &QASuiteResult{
		Specialists: make([]domain.Agent, 0, 6),
		CreatedIDs:  make([]string, 0, 7),
		ExistingIDs: make([]string, 0, 7),
	}

	allMemberIDs := make([]string, 0, 7)

	for _, preset := range ListQAPresets() {
		if len(wantedKeys) > 0 {
			if !wantedKeys[preset.PresetKey] {
				continue
			}
		} else if preset.Optional && !includeOptional {
			continue
		}

		var agent *domain.Agent
		if found, ok := byPreset[preset.PresetKey]; ok {
			agent = found
			res.ExistingIDs = append(res.ExistingIDs, found.ID)
		} else if found, ok := byName[strings.ToLower(preset.Name)]; ok {
			agent = found
			res.ExistingIDs = append(res.ExistingIDs, found.ID)
		} else {
			hc := preset.HarnessConfig
			created, err := s.Create(ctx, CreateAgentInput{
				Type:          domain.AgentTypeHosted,
				Role:          preset.Role,
				PresetKey:     preset.PresetKey,
				Name:          preset.Name,
				Avatar:        preset.Avatar,
				Description:   preset.Description,
				SystemPrompt:  preset.SystemPrompt,
				HarnessConfig: &hc,
				Skills:        preset.Skills,
				InputModes:    preset.InputModes,
			})
			if err != nil {
				return nil, domain.NewInternalError(fmt.Errorf("create preset %s: %w", preset.PresetKey, err))
			}
			agent = created
			res.CreatedIDs = append(res.CreatedIDs, created.ID)
		}

		if preset.Role == domain.AgentRoleOrchestrator {
			res.Orchestrator = agent
		} else {
			res.Specialists = append(res.Specialists, *agent)
		}
		allMemberIDs = append(allMemberIDs, agent.ID)
	}

	// Ensure the default QA multi-agent group exists when requested and ChatService is available.
	if createGroup && chatSvc != nil && len(allMemberIDs) > 0 {
		convs, err := chatSvc.ListConversations(ctx)
		if err == nil {
			for i := range convs {
				if convs[i].Type == domain.ConversationTypeGroup && convs[i].Title == defaultQAGroupTitle {
					c := convs[i]
					res.Group = &c
					break
				}
			}
		}
		if res.Group == nil {
			var modID *string
			if res.Orchestrator != nil {
				id := res.Orchestrator.ID
				modID = &id
			}
			grp, err := chatSvc.CreateGroupConversation(ctx, CreateGroupInput{
				Title:            defaultQAGroupTitle,
				GroupMode:        domain.GroupModeModerator,
				ModeratorAgentID: modID,
				MaxRounds:        1,
				MemberIDs:        allMemberIDs,
			})
			if err != nil {
				return nil, domain.NewInternalError(fmt.Errorf("create default qa group: %w", err))
			}
			res.Group = grp
		}
	}

	return res, nil
}

// SeedDefaultQASuiteOnStartup seeds the 1 测试总控 Agent + 6 位专家 Agent and default QA group
// once per database so they are ready out of the box without overriding subsequent user edits/deletions.
func SeedDefaultQASuiteOnStartup(
	ctx context.Context,
	settingRepo domain.SettingRepository,
	agentSvc *AgentService,
	chatSvc *ChatService,
) error {
	if settingRepo == nil || agentSvc == nil {
		return nil
	}
	settings, err := settingRepo.GetAll(ctx)
	if err != nil {
		return err
	}
	if settings[qaSuiteSeededSettingKey] == "true" {
		return nil
	}

	includeOpt := true
	createGroup := true
	res, err := agentSvc.EnsureQATestingSuite(ctx, chatSvc, EnsureQASuiteOptions{
		IncludeOptional: &includeOpt,
		CreateGroup:     &createGroup,
	})
	if err != nil {
		return err
	}
	if err := settingRepo.SetMany(ctx, map[string]string{
		qaSuiteSeededSettingKey: "true",
	}); err != nil {
		return err
	}
	obs.Logger(ctx).Info("seeded built-in QA agent suite",
		"created", len(res.CreatedIDs), "existing", len(res.ExistingIDs), "has_group", res.Group != nil)
	return nil
}
