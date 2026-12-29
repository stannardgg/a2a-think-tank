package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/google/uuid"
)

var (
	placeholderMarkers = []string{
		"todo", "tbd", "<placeholder>", "<insert", "example_only", "假想", "推测", "臆测", "待补充", "未实际执行",
	}
	httpMethodOrCurlRe  = regexp.MustCompile(`(?i)\b(curl\s+|GET\s+/|POST\s+/|PUT\s+/|PATCH\s+/|DELETE\s+/|HEAD\s+/|OPTIONS\s+/|https?://)`)
	httpStatusLineRe    = regexp.MustCompile(`(?i)(HTTP/[12](?:\.\d)?\s+([1-5]\d{2})\b|(?:"status"|status_code|http_status|statusCode)\s*[:=]\s*([1-5]\d{2})\b|\b([1-5]\d{2})\s+(?:OK|Created|No Content|Bad Request|Unauthorized|Forbidden|Not Found|Internal Server Error|Bad Gateway|Service Unavailable|Gateway Timeout)\b)`)
	reproCmdIndicatorRe = regexp.MustCompile(`(?i)\b(curl|pytest|schemathesis|playwright|npx|node|python3?|go\s+test|k6|locust|nuclei|zap|git\s+diff|httpie|http\s+)\b`)
)

// VerifyQAFinding deterministically inspects every attached EvidenceItem and classifies the finding
// as either "confirmed_defect" (确认缺陷) or "suspected_alert" (疑似告警).
// It NEVER trusts LLM self-classification.
func VerifyQAFinding(
	in domain.QAFinding,
	sandboxDir string,
	workDir string,
	executedTools []domain.ToolExecution,
) domain.QAFinding {
	out := in
	if strings.TrimSpace(out.ID) == "" {
		out.ID = "finding_" + uuid.NewString()[:8]
	}
	if out.CreatedAt.IsZero() {
		out.CreatedAt = time.Now()
	}
	out.Severity = normalizeSeverity(out.Severity)

	execByID := make(map[string]domain.ToolExecution, len(executedTools))
	hasDeterministicExec := false
	for _, ex := range executedTools {
		execByID[ex.ID] = ex
		if isDeterministicToolEvidence(ex) {
			hasDeterministicExec = true
		}
	}

	if len(out.Evidence) == 0 {
		out.Classification = domain.FindingSuspectedAlert
		out.DowngradeReason = "未附带任何可复现证据链（需提供 Playwright Trace / 原始 HTTP 请求与响应 / 独立可运行复现脚本 / 实测落盘 Artifact），已自动降级为疑似告警"
		return out
	}

	verifiedCount := 0
	var failureReasons []string

	for i := range out.Evidence {
		ev := &out.Evidence[i]
		ev.Verified = false
		ev.VerifyNote = ""

		if ev.Type == "" {
			ev.Type = inferEvidenceType(*ev)
		}

		switch ev.Type {
		case domain.EvidenceHTTPExchange:
			ok, note := verifyHTTPExchange(ev, sandboxDir, workDir)
			ev.Verified = ok
			ev.VerifyNote = note
		case domain.EvidencePlaywrightTrace:
			ok, note := verifyPlaywrightEvidence(ev, sandboxDir, workDir)
			ev.Verified = ok
			ev.VerifyNote = note
		case domain.EvidenceReproScript:
			ok, note := verifyReproScript(ev, sandboxDir, workDir)
			ev.Verified = ok
			ev.VerifyNote = note
		case domain.EvidenceToolOutput:
			ok, note := verifyToolExecutionRef(ev, execByID, sandboxDir, workDir)
			ev.Verified = ok
			ev.VerifyNote = note
		case domain.EvidenceDiffRef, domain.EvidenceConformanceRaw:
			ok, note := verifyArtifactOrToolBacked(ev, execByID, sandboxDir, workDir, hasDeterministicExec)
			ev.Verified = ok
			ev.VerifyNote = note
		default:
			ok, note := verifyArtifactOrToolBacked(ev, execByID, sandboxDir, workDir, hasDeterministicExec)
			ev.Verified = ok
			ev.VerifyNote = note
		}

		if ev.Verified {
			verifiedCount++
		} else if ev.VerifyNote != "" {
			failureReasons = append(failureReasons, ev.VerifyNote)
		}
	}

	if verifiedCount > 0 {
		out.Classification = domain.FindingConfirmedDefect
		out.DowngradeReason = ""
	} else {
		out.Classification = domain.FindingSuspectedAlert
		if len(failureReasons) > 0 {
			out.DowngradeReason = "证据链核验未通过：" + strings.Join(failureReasons, "；") + "（已降级为疑似告警）"
		} else {
			out.DowngradeReason = "缺少通过确定性核验的可复现证据，已自动降级为疑似告警"
		}
	}

	return out
}

func isDeterministicToolEvidence(ex domain.ToolExecution) bool {
	if ex.ToolName == "" || ex.ToolName == "report_qa_finding" || ex.ToolName == "list_a2a_agents" {
		return false
	}
	if ex.Status == "completed" {
		return true
	}
	// Deterministic test runners (pytest / go test / schemathesis / a2a_conformance_check) exit non-zero
	// when they catch a real defect, recording status="failed" with non-empty actual execution output.
	if ex.Status == "failed" && strings.TrimSpace(ex.Output) != "" {
		return true
	}
	return false
}

func verifyHTTPExchange(ev *domain.EvidenceItem, sandboxDir, workDir string) (bool, string) {
	if path := strings.TrimSpace(ev.ArtifactPath); path != "" {
		resolved, ok, size := checkArtifactFileExists(path, sandboxDir, workDir)
		if ok {
			ev.ArtifactPath = resolved
			return true, fmt.Sprintf("已核验原始 HTTP 抓包/报文文件存在 (%d bytes)", size)
		}
		return false, fmt.Sprintf("指定的 HTTP 证据文件不存在或为空: %s", path)
	}
	req := strings.TrimSpace(ev.HTTPRequest)
	resp := strings.TrimSpace(ev.HTTPResponse)
	if req == "" || resp == "" {
		return false, "HTTP 证据不完整：必须同时包含原始请求 (http_request) 与实际响应 (http_response)"
	}
	if containsPlaceholder(req) || containsPlaceholder(resp) {
		return false, "HTTP 证据包含占位符或推测性内容"
	}
	if !httpMethodOrCurlRe.MatchString(req) {
		return false, "http_request 缺少明确的 HTTP 方法/URL 或 curl 命令"
	}
	if !httpStatusLineRe.MatchString(resp) {
		return false, "http_response 缺少明确的 HTTP 状态码（如 HTTP/1.1 500 或 status_code: 403）"
	}
	return true, "原始 HTTP 请求/响应证据格式完整且包含明确状态码"
}

func verifyPlaywrightEvidence(ev *domain.EvidenceItem, sandboxDir, workDir string) (bool, string) {
	if path := strings.TrimSpace(ev.ArtifactPath); path != "" {
		resolved, ok, size := checkArtifactFileExists(path, sandboxDir, workDir)
		if ok {
			ev.ArtifactPath = resolved
			return true, fmt.Sprintf("已核验磁盘 Artifact 文件存在 (%d bytes)", size)
		}
		return false, fmt.Sprintf("指定的 Playwright/截图 Artifact 文件不存在或为空: %s", path)
	}
	if len(ev.ConsoleErrors) > 0 && strings.TrimSpace(ev.DOMSnapshot) != "" {
		if containsPlaceholder(ev.DOMSnapshot) {
			return false, "DOM 快照包含占位符内容"
		}
		return true, fmt.Sprintf("包含 %d 条控制台/网络报错与 DOM 快照", len(ev.ConsoleErrors))
	}
	return false, "Playwright 证据需提供真实存在的 artifact_path（如 trace.zip / 截图）或同时提供 console_errors + dom_snapshot"
}

func verifyReproScript(ev *domain.EvidenceItem, sandboxDir, workDir string) (bool, string) {
	if path := strings.TrimSpace(ev.ArtifactPath); path != "" {
		resolved, ok, size := checkArtifactFileExists(path, sandboxDir, workDir)
		if !ok {
			return false, fmt.Sprintf("复现脚本文件不存在或为空: %s", path)
		}
		ev.ArtifactPath = resolved
		return true, fmt.Sprintf("已核验独立复现脚本文件存在 (%d bytes)", size)
	}
	script := strings.TrimSpace(ev.ReproScript)
	if len(script) < 12 {
		return false, "复现脚本内容过短或为空"
	}
	if containsPlaceholder(script) {
		return false, "复现脚本包含未填充占位符"
	}
	if !reproCmdIndicatorRe.MatchString(script) && !strings.HasPrefix(script, "#!") {
		return false, "repro_script 未识别到可执行测试命令（如 curl / pytest / playwright / k6 / python3 / go test）"
	}
	return true, "包含可独立运行的复现脚本/命令"
}

func verifyToolExecutionRef(ev *domain.EvidenceItem, execByID map[string]domain.ToolExecution, sandboxDir, workDir string) (bool, string) {
	if id := strings.TrimSpace(ev.ToolExecutionID); id != "" {
		if ex, ok := execByID[id]; ok {
			if isDeterministicToolEvidence(ex) {
				return true, fmt.Sprintf("已交叉核验确定性工具执行记录 %s (%s, status=%s)", ex.ID, ex.ToolName, ex.Status)
			}
			return false, fmt.Sprintf("引用的工具执行记录 %s (%s) 状态为 %s，不可作为确定性实测证据", ex.ID, ex.ToolName, ex.Status)
		}
		return false, fmt.Sprintf("引用的工具执行 ID %q 在当前任务审计日志中不存在", id)
	}
	if path := strings.TrimSpace(ev.ArtifactPath); path != "" {
		resolved, ok, size := checkArtifactFileExists(path, sandboxDir, workDir)
		if ok {
			ev.ArtifactPath = resolved
			return true, fmt.Sprintf("已核验工具输出文件存在 (%d bytes)", size)
		}
		return false, fmt.Sprintf("指定的工具输出文件不存在: %s", path)
	}
	return false, "tool_output 证据必须提供有效的 tool_execution_id 或已落盘的 artifact_path"
}

func verifyArtifactOrToolBacked(ev *domain.EvidenceItem, execByID map[string]domain.ToolExecution, sandboxDir, workDir string, hasDeterministicExec bool) (bool, string) {
	if id := strings.TrimSpace(ev.ToolExecutionID); id != "" {
		return verifyToolExecutionRef(ev, execByID, sandboxDir, workDir)
	}
	if path := strings.TrimSpace(ev.ArtifactPath); path != "" {
		resolved, ok, size := checkArtifactFileExists(path, sandboxDir, workDir)
		if ok {
			ev.ArtifactPath = resolved
			return true, fmt.Sprintf("已核验磁盘证据文件存在 (%d bytes)", size)
		}
		return false, fmt.Sprintf("证据文件不存在或为空: %s", path)
	}
	if strings.TrimSpace(ev.HTTPRequest) != "" && strings.TrimSpace(ev.HTTPResponse) != "" {
		return verifyHTTPExchange(ev, sandboxDir, workDir)
	}
	if strings.TrimSpace(ev.ReproScript) != "" {
		return verifyReproScript(ev, sandboxDir, workDir)
	}
	if hasDeterministicExec && strings.TrimSpace(ev.DOMSnapshot) != "" {
		return true, "已有本轮确定性工具执行支撑且附带快照证据"
	}
	return false, "缺少可核验的磁盘 Artifact、工具执行 ID、原始 HTTP 报文或独立复现脚本"
}

func checkArtifactFileExists(rawPath, sandboxDir, workDir string) (string, bool, int64) {
	candidates := make([]string, 0, 3)
	trimmed := strings.TrimSpace(rawPath)
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "~") {
		candidates = append(candidates, expandHomePath(trimmed, workDir))
	} else {
		if sandboxDir != "" {
			candidates = append(candidates, filepath.Join(sandboxDir, trimmed))
		}
		if workDir != "" {
			candidates = append(candidates, filepath.Join(workDir, trimmed))
		}
		candidates = append(candidates, trimmed)
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p, true, info.Size()
		}
	}
	return trimmed, false, 0
}

func inferEvidenceType(ev domain.EvidenceItem) domain.EvidenceType {
	if strings.TrimSpace(ev.HTTPRequest) != "" || strings.TrimSpace(ev.HTTPResponse) != "" {
		return domain.EvidenceHTTPExchange
	}
	if strings.TrimSpace(ev.ReproScript) != "" {
		return domain.EvidenceReproScript
	}
	if strings.TrimSpace(ev.ToolExecutionID) != "" {
		return domain.EvidenceToolOutput
	}
	if len(ev.ConsoleErrors) > 0 || strings.TrimSpace(ev.DOMSnapshot) != "" ||
		strings.HasSuffix(strings.ToLower(ev.ArtifactPath), ".zip") ||
		strings.HasSuffix(strings.ToLower(ev.ArtifactPath), ".png") {
		return domain.EvidencePlaywrightTrace
	}
	return domain.EvidenceToolOutput
}

func containsPlaceholder(s string) bool {
	lower := strings.ToLower(s)
	for _, marker := range placeholderMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func normalizeSeverity(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "P0", "CRITICAL":
		return "P0"
	case "P1", "HIGH":
		return "P1"
	case "P2", "MEDIUM":
		return "P2"
	case "P3", "LOW", "INFO":
		return "P3"
	default:
		return "P2"
	}
}

var fencedFindingsRe = regexp.MustCompile("(?s)```(?:qa_findings|json)\\s*(\\[.*?\\]|\\{.*?\\})\\s*```")

// ExtractStructuredFindingsFromText parses optional ```qa_findings JSON blocks from a specialist's reply.
func ExtractStructuredFindingsFromText(text string) []domain.QAFinding {
	matches := fencedFindingsRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var out []domain.QAFinding
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		block := strings.TrimSpace(m[1])
		if strings.HasPrefix(block, "[") {
			var list []domain.QAFinding
			if err := json.Unmarshal([]byte(block), &list); err == nil {
				for _, f := range list {
					if strings.TrimSpace(f.Title) != "" {
						out = append(out, f)
					}
				}
			}
		} else if strings.HasPrefix(block, "{") {
			var wrapper struct {
				Findings []domain.QAFinding `json:"findings"`
				QAFinds  []domain.QAFinding `json:"qa_findings"`
			}
			if err := json.Unmarshal([]byte(block), &wrapper); err == nil {
				for _, f := range append(wrapper.Findings, wrapper.QAFinds...) {
					if strings.TrimSpace(f.Title) != "" {
						out = append(out, f)
					}
				}
			}
		}
	}
	return out
}

// ExtractHTTPStatusesFromOutput scans deterministic tool output (curl, pytest, k6, etc.) for HTTP status codes
// so the orchestrator's circuit breaker receives live 5xx telemetry from specialist runs.
func ExtractHTTPStatusesFromOutput(output string) []int {
	if strings.TrimSpace(output) == "" {
		return nil
	}
	matches := httpStatusLineRe.FindAllStringSubmatch(output, 64)
	if len(matches) == 0 {
		return nil
	}
	codes := make([]int, 0, len(matches))
	for _, m := range matches {
		for _, grp := range m[2:] {
			if grp == "" {
				continue
			}
			if code, err := strconv.Atoi(grp); err == nil && code >= 100 && code <= 599 {
				codes = append(codes, code)
				break
			}
		}
	}
	return codes
}
