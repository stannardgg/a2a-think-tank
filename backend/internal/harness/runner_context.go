package harness

import (
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
	"os"
	"os/user"
	"runtime"
	"strings"
	"time"
)

const (
	// defaultHarnessContextTokens is the default harness multi-step context budget when the
	// caller does not supply RunRequest.MaxContextTokens (lower than the 300K chat baseline
	// because tool traces are heavier per step).
	defaultHarnessContextTokens = 240000
	// defaultSummaryTranscriptRunes is the default transcript budget for the final synthesis turn.
	defaultSummaryTranscriptRunes = 180000
)

// harnessContextRuneBudget converts a token budget into the rune-weight budget consumed by
// compactHarnessMessages (1 token ≈ 1.5 runes for mixed CJK-heavy text).
func harnessContextRuneBudget(maxTokens int) int {
	if maxTokens <= 0 {
		maxTokens = defaultHarnessContextTokens
	}
	return maxTokens * 3 / 2
}

// harnessSummaryTranscriptBudget derives the synthesis transcript rune budget from the token
// budget (defaults to 180000 runes for the 240K token baseline).
func harnessSummaryTranscriptBudget(maxTokens int) int {
	if maxTokens <= 0 {
		maxTokens = defaultHarnessContextTokens
	}
	budget := maxTokens * 3 / 4
	if budget < defaultSummaryTranscriptRunes/10 {
		budget = defaultSummaryTranscriptRunes / 10
	}
	return budget
}

// messageContextWeight estimates the context footprint of a message, including multimodal
// text and inline base64 image/audio payloads carried in UserInputMultiContent.
func messageContextWeight(m *schema.Message) int {
	if m == nil {
		return 0
	}
	n := len([]rune(m.Content))
	for _, p := range m.UserInputMultiContent {
		if p.Text != "" {
			n += len([]rune(p.Text))
		}
		if p.Image != nil {
			if p.Image.Base64Data != nil {
				n += len(*p.Image.Base64Data)
			}
			if p.Image.URL != nil {
				n += len(*p.Image.URL)
			}
		}
		if p.Audio != nil && p.Audio.Base64Data != nil {
			n += len(*p.Audio.Base64Data)
		}
	}
	return n
}

// foldMessageImages replaces inline screenshot/media payloads in older turns with a text placeholder.
func foldMessageImages(m *schema.Message) (*schema.Message, int) {
	if m == nil || len(m.UserInputMultiContent) == 0 {
		return m, 0
	}
	changed := false
	newParts := make([]schema.MessageInputPart, 0, len(m.UserInputMultiContent))
	for _, p := range m.UserInputMultiContent {
		switch p.Type {
		case schema.ChatMessagePartTypeImageURL, schema.ChatMessagePartTypeAudioURL, schema.ChatMessagePartTypeVideoURL:
			changed = true
			newParts = append(newParts, schema.MessageInputPart{
				Type: schema.ChatMessagePartTypeText,
				Text: "[历史截图/媒体已折叠]",
			})
		default:
			newParts = append(newParts, p)
		}
	}
	if !changed {
		return m, 0
	}
	before := messageContextWeight(m)
	cp := *m
	cp.UserInputMultiContent = newParts
	after := messageContextWeight(&cp)
	return &cp, before - after
}

// compactHarnessMessages trims oversized earlier tool observations and folds stale multimodal
// screenshots while keeping the system prompt, initial user request, and the most recent 4 messages intact.
func compactHarnessMessages(msgs []*schema.Message, budget int) ([]*schema.Message, int) {
	if budget <= 0 || len(msgs) <= 6 {
		return msgs, 0
	}
	total := 0
	for _, m := range msgs {
		total += messageContextWeight(m)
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
		if m == nil {
			continue
		}
		if m.Role == schema.Tool {
			runes := []rune(m.Content)
			if len(runes) > 320 {
				cp := *m
				cp.Content = string(runes[:240]) + "\n…[上下文自动压缩：早期工具输出已折叠，原长 " + fmt.Sprintf("%d", len(runes)) + " 字]"
				out[i] = &cp
				saved += len(runes) - len([]rune(cp.Content))
			}
		}
		if len(m.UserInputMultiContent) > 0 {
			if folded, delta := foldMessageImages(m); delta > 0 {
				out[i] = folded
				saved += delta
			}
		}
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

// buildMaxStepsSummaryMessages flattens the multi-step ReAct trajectory into a provider-agnostic
// plain-text message sequence (with no tool_calls / tool role messages) so a tool-free final
// synthesis turn works reliably across OpenAI, DeepSeek, Qwen, Doubao, and native Gemini APIs.
func buildMaxStepsSummaryMessages(convoMsgs []*schema.Message, stepExecs []domain.ToolExecution, transcriptBudgetRunes int) []*schema.Message {
	summaryTranscriptBudget := transcriptBudgetRunes
	if summaryTranscriptBudget <= 0 {
		summaryTranscriptBudget = defaultSummaryTranscriptRunes
	}

	out := make([]*schema.Message, 0, 6)
	var sysBuf strings.Builder
	var initialUserParts []string
	var traceBuf strings.Builder

	// Collect leading system prompt(s) and original conversation turns up to the first tool-calling assistant turn.
	firstToolTurnIdx := len(convoMsgs)
	for i, m := range convoMsgs {
		if m == nil {
			continue
		}
		if m.Role == schema.Assistant && len(m.ToolCalls) > 0 {
			firstToolTurnIdx = i
			break
		}
		if m.Role == schema.Tool {
			firstToolTurnIdx = i
			break
		}
	}

	for i := 0; i < firstToolTurnIdx; i++ {
		m := convoMsgs[i]
		if m == nil {
			continue
		}
		switch m.Role {
		case schema.System:
			if txt := strings.TrimSpace(m.Content); txt != "" {
				if sysBuf.Len() > 0 {
					sysBuf.WriteString("\n\n")
				}
				sysBuf.WriteString(txt)
			}
		case schema.Assistant:
			if txt := strings.TrimSpace(m.Content); txt != "" {
				out = append(out, schema.AssistantMessage(txt, nil))
			}
		default:
			txt := extractEinoPlainText(m)
			if txt != "" {
				initialUserParts = append(initialUserParts, txt)
				out = append(out, schema.UserMessage(txt))
			}
		}
	}

	// Flatten all tool-calling steps & observations into a structured chronological digest.
	for i := firstToolTurnIdx; i < len(convoMsgs); i++ {
		m := convoMsgs[i]
		if m == nil {
			continue
		}
		switch m.Role {
		case schema.Assistant:
			if txt := strings.TrimSpace(m.Content); txt != "" {
				traceBuf.WriteString("[中间分析]\n")
				traceBuf.WriteString(truncateMiddle(txt, 1600))
				traceBuf.WriteString("\n")
			}
			for _, tc := range m.ToolCalls {
				name := strings.TrimSpace(tc.Function.Name)
				args := truncateMiddle(strings.TrimSpace(tc.Function.Arguments), 260)
				traceBuf.WriteString(fmt.Sprintf("[调用工具] %s(%s)\n", name, args))
			}
		case schema.Tool:
			name := strings.TrimSpace(m.ToolName)
			if name == "" {
				name = "tool"
			}
			obsText := truncateMiddle(strings.TrimSpace(m.Content), 1800)
			traceBuf.WriteString(fmt.Sprintf("[工具结果 %s]\n%s\n\n", name, obsText))
		default:
			if txt := extractEinoPlainText(m); txt != "" {
				traceBuf.WriteString("[补充观察]\n")
				traceBuf.WriteString(truncateMiddle(txt, 800))
				traceBuf.WriteString("\n")
			}
		}
	}

	// If stepExecs carries structured details not captured in convoMsgs, append concise highlights.
	if traceBuf.Len() == 0 && len(stepExecs) > 0 {
		for _, ex := range stepExecs {
			traceBuf.WriteString(fmt.Sprintf("- 步骤 #%d %s (%s): %s\n", ex.StepIndex, ex.ToolName, ex.Status, truncateMiddle(ex.Summary, 160)))
			if strings.TrimSpace(ex.Output) != "" {
				traceBuf.WriteString("  输出: " + truncateMiddle(strings.TrimSpace(ex.Output), 900) + "\n")
			} else if strings.TrimSpace(ex.ErrorMessage) != "" {
				traceBuf.WriteString("  错误: " + truncateMiddle(strings.TrimSpace(ex.ErrorMessage), 300) + "\n")
			}
		}
	}

	transcript := strings.TrimSpace(traceBuf.String())
	if runes := []rune(transcript); len(runes) > summaryTranscriptBudget {
		head := summaryTranscriptBudget / 3
		tail := summaryTranscriptBudget - head
		transcript = string(runes[:head]) + "\n\n…[中间较早工具轨迹已折叠]…\n\n" + string(runes[len(runes)-tail:])
	}

	finalPrompt := strings.Builder{}
	finalPrompt.WriteString("你已完成本轮多步信息收集与工具执行，现进入最终总结输出阶段。\n")
	if transcript != "" {
		finalPrompt.WriteString("\n以下是本轮已执行的工具轨迹与收集到的全部中间结果：\n")
		finalPrompt.WriteString(transcript)
		finalPrompt.WriteString("\n\n")
	}
	finalPrompt.WriteString("要求：\n")
	finalPrompt.WriteString("1. 不要再请求调用任何工具，也不要输出“已达到步数上限”“达到限制”“已自动停止”等限制性报错文案。\n")
	finalPrompt.WriteString("2. 请直接基于已获取的事实、工具输出与中间分析，向用户给出完整、清晰、结构化的最终总结回答（包含核心结论、关键依据/数据，以及如有尚未覆盖的细节时的简要下一步建议）。\n")
	finalPrompt.WriteString("3. 只陈述真实核查到的信息，不要编造未获取的数据。")

	result := make([]*schema.Message, 0, len(out)+2)
	if sysBuf.Len() > 0 {
		result = append(result, schema.SystemMessage(sysBuf.String()))
	}
	if len(out) == 0 && len(initialUserParts) == 0 {
		result = append(result, schema.UserMessage(finalPrompt.String()))
	} else {
		result = append(result, out...)
		result = append(result, schema.UserMessage(finalPrompt.String()))
	}
	return result
}

func extractEinoPlainText(m *schema.Message) string {
	if m == nil {
		return ""
	}
	if len(m.UserInputMultiContent) == 0 {
		return strings.TrimSpace(m.Content)
	}
	var b strings.Builder
	for _, p := range m.UserInputMultiContent {
		if p.Type == schema.ChatMessagePartTypeText && strings.TrimSpace(p.Text) != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(strings.TrimSpace(p.Text))
		}
	}
	return b.String()
}

// buildDeterministicFallbackSummary generates a clean, user-friendly Markdown summary from
// executed tool records whenever the final LLM synthesis pass cannot produce output.
func buildDeterministicFallbackSummary(stepExecs []domain.ToolExecution, existingText string) string {
	if len(stepExecs) == 0 {
		if strings.TrimSpace(existingText) != "" {
			return ""
		}
		return "已完成当前阶段的信息核查与分析，以上为目前已整理的阶段性结论；如需针对某一具体方向继续深入，请直接告知。"
	}

	var completed, failed int
	for _, ex := range stepExecs {
		if ex.Status == "completed" {
			completed++
		} else {
			failed++
		}
	}

	var b strings.Builder
	b.WriteString("### 执行结果总结\n\n")
	b.WriteString(fmt.Sprintf("本轮共执行 **%d** 项操作（成功 %d 项", len(stepExecs), completed))
	if failed > 0 {
		b.WriteString(fmt.Sprintf("，异常/跳过 %d 项", failed))
	}
	b.WriteString("），核心结果汇总如下：\n\n")

	// Include up to the most recent 8 tool executions with concise key outputs.
	start := 0
	if len(stepExecs) > 8 {
		start = len(stepExecs) - 8
		b.WriteString(fmt.Sprintf("- （已省略更早的 %d 步记录，以下展示最近 %d 步关键结果）\n", start, len(stepExecs)-start))
	}
	for _, ex := range stepExecs[start:] {
		label := ex.ToolName
		if strings.TrimSpace(ex.Summary) != "" {
			label = fmt.Sprintf("`%s`（%s）", ex.ToolName, truncateMiddle(strings.TrimSpace(ex.Summary), 90))
		} else {
			label = fmt.Sprintf("`%s`", ex.ToolName)
		}
		statusLabel := "已完成"
		switch ex.Status {
		case "failed":
			statusLabel = "执行失败"
		case "blocked":
			statusLabel = "已拦截"
		case "rejected":
			statusLabel = "未批准"
		case "canceled":
			statusLabel = "已取消"
		}
		b.WriteString(fmt.Sprintf("- **步骤 #%d** %s — %s", ex.StepIndex, label, statusLabel))
		if ex.Status == "completed" {
			snippet := strings.TrimSpace(ex.Output)
			snippet = strings.ReplaceAll(snippet, "\r\n", "\n")
			if snippet != "" && snippet != "(无输出)" && snippet != "(工具执行完成，无输出)" {
				b.WriteString("\n  > " + strings.ReplaceAll(truncateMiddle(snippet, 260), "\n", "\n  > "))
			}
		} else if strings.TrimSpace(ex.ErrorMessage) != "" {
			b.WriteString("：" + truncateMiddle(strings.TrimSpace(ex.ErrorMessage), 160))
		}
		b.WriteString("\n")
	}
	b.WriteString("\n如需基于上述结果继续排查或执行后续步骤，请直接说明下一步目标。")
	return b.String()
}
