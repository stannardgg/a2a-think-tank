package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
)

func qaTools() []*ToolSpec {
	return []*ToolSpec{
		{
			Name:        "report_qa_finding",
			DisplayName: "上报缺陷与证据链 Artifact",
			Group:       ToolGroupQA,
			BaseRisk:    RiskRead,
			Description: "以标准 A2A Artifact 结构化上报一条测试发现。系统将进行确定性证据链核验：附带有效可复现证据（原始 HTTP 请求/响应、已落盘的 Playwright Trace/截图文件、可独立运行的复现脚本、或本轮工具执行 ID）才会判定为「确认缺陷 (confirmed_defect)」；缺乏有效证据将自动降级标记为「疑似告警 (suspected_alert)」。",
			Params: map[string]*schema.ParameterInfo{
				"title": {
					Type:     schema.String,
					Desc:     "缺陷或告警的简洁标题",
					Required: true,
				},
				"severity": {
					Type:     schema.String,
					Desc:     "严重程度：P0（阻断）| P1（高危）| P2（中危）| P3（低危/建议）",
					Required: true,
				},
				"description": {
					Type:     schema.String,
					Desc:     "问题现象、影响范围与根因分析",
					Required: true,
				},
				"skill": {
					Type: schema.String,
					Desc: "可选，发现该问题对应的 Skill ID（如 api_contract_test / auth_bypass_check）",
				},
				"recommendation": {
					Type: schema.String,
					Desc: "可选，可落地的修复建议",
				},
				"evidence": {
					Type: schema.Array,
					Desc: "可复现证据列表（无有效证据将被系统自动降级为疑似告警）",
					ElemInfo: &schema.ParameterInfo{
						Type: schema.Object,
						SubParams: map[string]*schema.ParameterInfo{
							"type": {
								Type: schema.String,
								Desc: "证据类型：http_exchange | playwright_trace | repro_script | tool_output | diff_ref | conformance_raw",
							},
							"title": {
								Type: schema.String,
								Desc: "证据说明标题",
							},
							"artifact_path": {
								Type: schema.String,
								Desc: "已落盘到 QA_SANDBOX_DIR 或工作目录的证据文件路径（如 trace.zip / error.png / repro.py）",
							},
							"tool_execution_id": {
								Type: schema.String,
								Desc: "本轮已执行的确定性工具审计 ID（如 texec_xxxx）",
							},
							"http_request": {
								Type: schema.String,
								Desc: "脱敏后的原始 HTTP 请求或可直接运行的 curl 命令",
							},
							"http_response": {
								Type: schema.String,
								Desc: "实际观察到的原始 HTTP 状态码、关键响应头与响应体片段",
							},
							"repro_script": {
								Type: schema.String,
								Desc: "可独立运行的复现脚本或命令行指令",
							},
							"console_errors": {
								Type: schema.Array,
								Desc: "前端控制台或网络错误日志列表",
								ElemInfo: &schema.ParameterInfo{
									Type: schema.String,
								},
							},
							"dom_snapshot": {
								Type: schema.String,
								Desc: "定位到异常元素的 DOM 快照或选择器片段",
							},
						},
					},
				},
			},
			Summarize: func(argsJSON string) string {
				var a struct {
					Title    string `json:"title"`
					Severity string `json:"severity"`
					Evidence []any  `json:"evidence"`
				}
				_ = json.Unmarshal([]byte(argsJSON), &a)
				return fmt.Sprintf("[%s] %s（附带 %d 条证据）", normalizeSeverity(a.Severity), truncateMiddle(a.Title, 70), len(a.Evidence))
			},
			Execute: execReportQAFinding,
		},
	}
}

func execReportQAFinding(_ context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error) {
	var args struct {
		Title          string                `json:"title"`
		Severity       string                `json:"severity"`
		Description    string                `json:"description"`
		Skill          string                `json:"skill"`
		Recommendation string                `json:"recommendation"`
		Evidence       []domain.EvidenceItem `json:"evidence"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return nil, fmt.Errorf("解析缺陷参数失败: %w", err)
	}
	if strings.TrimSpace(args.Title) == "" {
		return nil, errors.New("title 不能为空")
	}

	var runID, stageName, sandboxDir string
	if execCtx.TestContext != nil {
		runID = execCtx.TestContext.RunID
		stageName = execCtx.TestContext.StageName
		sandboxDir = execCtx.TestContext.SandboxDir
	}

	var executed []domain.ToolExecution
	if execCtx.ExecutedTools != nil {
		executed = execCtx.ExecutedTools()
	}

	rawFinding := domain.QAFinding{
		ID:             "finding_" + uuid.NewString()[:8],
		RunID:          runID,
		AgentID:        execCtx.AgentID,
		AgentName:      execCtx.AgentName,
		Stage:          stageName,
		Skill:          strings.TrimSpace(args.Skill),
		Title:          strings.TrimSpace(args.Title),
		Severity:       args.Severity,
		Description:    strings.TrimSpace(args.Description),
		Evidence:       args.Evidence,
		Recommendation: strings.TrimSpace(args.Recommendation),
		CreatedAt:      time.Now(),
	}

	// Deterministic evidence-chain gate
	verified := VerifyQAFinding(rawFinding, sandboxDir, execCtx.WorkingDir, executed)

	// Emit as a standard A2A DataPart Artifact so parent orchestrator and UI receive it live
	if execCtx.EmitFinding != nil {
		execCtx.EmitFinding(verified)
	}

	b, _ := json.MarshalIndent(verified, "", "  ")
	label := "确认缺陷 (confirmed_defect)"
	if verified.Classification == domain.FindingSuspectedAlert {
		label = "疑似告警 (suspected_alert)"
	}

	return &ToolResult{
		Output: fmt.Sprintf("缺陷已入库并作为 A2A Artifact 发出，系统确定性判定：%s\n%s", label, string(b)),
		Meta: map[string]any{
			"finding_id":     verified.ID,
			"classification": verified.Classification,
		},
	}, nil
}
