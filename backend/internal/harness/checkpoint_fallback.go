package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

const (
	// TimeoutFallbackMarker is included in timeout fallback notices so ChatService can avoid
	// appending duplicate fallback footers when the hosted agent already emitted one.
	TimeoutFallbackMarker = "进度断点已自动保存"
	// TimeoutResumeHintSuffix is the standard user-facing footer appended when an agent hits
	// its wait timeout after emitting already-processed results.
	TimeoutResumeHintSuffix = "\n\n---\n⏱️ **已达到等待时间上限，以上为目前已处理的阶段性结果，进度断点已自动保存。**\n输入「**继续**」即可从当前断点恢复后续执行。"
	// TimeoutEmptyFallbackText is emitted when timeout occurs before any model text or tool output arrived.
	TimeoutEmptyFallbackText = "⏱️ **已达到等待时间上限，暂未收到模型返回的阶段性正文，本次任务进度断点已自动保存。**\n输入「**继续**」即可从当前任务断点恢复执行。"
)

// BuildPlainTimeoutFallbackAppendix returns the fallback text to append for non-harness
// streaming runs (or empty runs) when the wait timeout is reached.
func BuildPlainTimeoutFallbackAppendix(existingText string) string {
	if strings.Contains(existingText, TimeoutFallbackMarker) {
		return ""
	}
	if strings.TrimSpace(existingText) == "" {
		return TimeoutEmptyFallbackText
	}
	return TimeoutResumeHintSuffix
}

// BuildTimeoutFallbackSummary produces a deterministic Markdown summary of already-processed
// results (text, completed/interrupted tool calls, pending tool calls) when timeout occurs.
func BuildTimeoutFallbackSummary(
	stepExecs []domain.ToolExecution,
	existingText string,
	pendingCalls []domain.CheckpointToolCall,
) string {
	if strings.Contains(existingText, TimeoutFallbackMarker) {
		return ""
	}
	if len(stepExecs) == 0 && len(pendingCalls) == 0 {
		return BuildPlainTimeoutFallbackAppendix(existingText)
	}

	var completed, failed, timedOut int
	for _, ex := range stepExecs {
		switch ex.Status {
		case "completed":
			completed++
		case "timed_out":
			timedOut++
		default:
			failed++
		}
	}

	var b strings.Builder
	b.WriteString("### ⏱️ 超时兜底 · 已处理阶段性结果汇总\n\n")
	b.WriteString(fmt.Sprintf("已累计执行 **%d** 项工具步骤（已完成 %d 项", len(stepExecs), completed))
	if timedOut > 0 {
		b.WriteString(fmt.Sprintf("，超时暂停 %d 项", timedOut))
	}
	if failed > 0 {
		b.WriteString(fmt.Sprintf("，异常/未批准 %d 项", failed))
	}
	b.WriteString("），当前已获取的关键处理结果如下：\n\n")

	start := 0
	if len(stepExecs) > 10 {
		start = len(stepExecs) - 10
		b.WriteString(fmt.Sprintf("- （已省略更早的 %d 步明细，均已保存至断点；以下展示最近 %d 步关键结果）\n", start, len(stepExecs)-start))
	}
	for _, ex := range stepExecs[start:] {
		label := fmt.Sprintf("`%s`", ex.ToolName)
		if s := strings.TrimSpace(ex.Summary); s != "" {
			label = fmt.Sprintf("`%s`（%s）", ex.ToolName, truncateMiddle(s, 90))
		}
		statusLabel := "已完成"
		switch ex.Status {
		case "timed_out":
			statusLabel = "超时暂停"
		case "failed":
			statusLabel = "执行失败"
		case "blocked":
			statusLabel = "已拦截"
		case "rejected":
			statusLabel = "未批准"
		case "canceled":
			statusLabel = "已取消"
		case "running", "awaiting_approval":
			statusLabel = "等待中暂停"
		}
		b.WriteString(fmt.Sprintf("- **步骤 #%d** %s — %s", ex.StepIndex, label, statusLabel))
		snippet := strings.TrimSpace(strings.ReplaceAll(ex.Output, "\r\n", "\n"))
		if snippet != "" && snippet != "(无输出)" && snippet != "(工具执行完成，无输出)" {
			b.WriteString("\n  > " + strings.ReplaceAll(truncateMiddle(snippet, 300), "\n", "\n  > "))
		} else if strings.TrimSpace(ex.ErrorMessage) != "" {
			b.WriteString("：" + truncateMiddle(strings.TrimSpace(ex.ErrorMessage), 160))
		}
		b.WriteString("\n")
	}

	if len(pendingCalls) > 0 {
		names := make([]string, 0, len(pendingCalls))
		for _, pc := range pendingCalls {
			if strings.TrimSpace(pc.Name) != "" {
				names = append(names, "`"+strings.TrimSpace(pc.Name)+"`")
			}
		}
		if len(names) > 0 {
			b.WriteString(fmt.Sprintf("\n**待恢复继续的步骤**：%s\n", strings.Join(names, "、")))
		}
	}

	b.WriteString(TimeoutResumeHintSuffix)
	return b.String()
}

// buildTimeoutSummaryMessages constructs a tool-free synthesis prompt for the short grace window
// right after a soft timeout so the LLM can produce a crisp digest of already-processed work.
func buildTimeoutSummaryMessages(convoMsgs []*schema.Message, stepExecs []domain.ToolExecution, existingText string, transcriptBudgetRunes int) []*schema.Message {
	base := buildMaxStepsSummaryMessages(convoMsgs, stepExecs, transcriptBudgetRunes)
	if len(base) == 0 {
		return base
	}
	last := base[len(base)-1]
	if last != nil && last.Role == schema.User {
		cp := *last
		var extra strings.Builder
		extra.WriteString("\n\n[超时兜底阶段性汇总指令]\n")
		extra.WriteString("当前任务已到达单次等待时间上限，系统即将保存断点供用户输入「继续」恢复。\n")
		extra.WriteString("请你立即基于以上已收集和已处理的全部结果，简洁、清晰、结构化地输出：\n")
		extra.WriteString("1. 已完成的核心处理结果、关键发现或产出内容；\n")
		extra.WriteString("2. 当前执行到了哪一步、还有哪些未完成的后续步骤。\n")
		extra.WriteString("不要再调用工具，不要编造未执行的结果。")
		if strings.TrimSpace(existingText) != "" {
			extra.WriteString("\n（注意：此前已经输出的部分正文会保留，请重点补充总结工具结果与断点位置，避免整段重复。）")
		}
		cp.Content += extra.String()
		base[len(base)-1] = &cp
	}
	return base
}

// BuildCheckpointTrajectory creates a bounded, serializable breakpoint snapshot from a harness run.
func BuildCheckpointTrajectory(
	req RunRequest,
	completedSteps int,
	lastStepIndex int,
	maxSteps int,
	partialText string,
	stepExecs []domain.ToolExecution,
	pendingCalls []domain.CheckpointToolCall,
	elapsed time.Duration,
) domain.CheckpointTrajectory {
	origPrompt := strings.TrimSpace(req.OriginalPrompt)
	if origPrompt == "" && req.ResumeCheckpoint != nil {
		origPrompt = strings.TrimSpace(req.ResumeCheckpoint.OriginalPrompt)
	}
	if origPrompt == "" {
		origPrompt = extractLatestUserPrompt(req.Messages)
	}

	var prevSteps []domain.CheckpointToolStep
	prevCompleted := 0
	if req.ResumeCheckpoint != nil && strings.TrimSpace(req.ResumeCheckpoint.TrajectoryJSON) != "" {
		var prev domain.CheckpointTrajectory
		if err := json.Unmarshal([]byte(req.ResumeCheckpoint.TrajectoryJSON), &prev); err == nil {
			prevSteps = prev.ToolSteps
			prevCompleted = prev.CompletedSteps
		}
	}

	stepOffset := 0
	for _, ps := range prevSteps {
		if ps.StepIndex > stepOffset {
			stepOffset = ps.StepIndex
		}
	}

	mergedSteps := make([]domain.CheckpointToolStep, 0, len(prevSteps)+len(stepExecs))
	mergedSteps = append(mergedSteps, prevSteps...)
	for _, ex := range stepExecs {
		mergedSteps = append(mergedSteps, domain.CheckpointToolStep{
			StepIndex:    ex.StepIndex + stepOffset,
			ToolCallID:   ex.ToolCallID,
			ToolName:     ex.ToolName,
			Summary:      truncateMiddle(strings.TrimSpace(ex.Summary), 200),
			Arguments:    truncateMiddle(strings.TrimSpace(ex.ArgumentsJSON), 500),
			Status:       ex.Status,
			Output:       truncateMiddle(strings.TrimSpace(ex.Output), 1600),
			ErrorMessage: truncateMiddle(strings.TrimSpace(ex.ErrorMessage), 300),
		})
	}
	// Bound total retained tool steps so checkpoint rows stay compact in SQLite.
	if len(mergedSteps) > 30 {
		mergedSteps = mergedSteps[len(mergedSteps)-30:]
	}

	combinedPartial := strings.TrimSpace(partialText)
	if req.ResumeCheckpoint != nil && strings.TrimSpace(req.ResumeCheckpoint.PartialText) != "" {
		prevPartial := strings.TrimSpace(req.ResumeCheckpoint.PartialText)
		if combinedPartial == "" {
			combinedPartial = prevPartial
		} else if !strings.Contains(combinedPartial, prevPartial) {
			combinedPartial = prevPartial + "\n\n" + combinedPartial
		}
	}
	if runes := []rune(combinedPartial); len(runes) > 12000 {
		head := 4000
		tail := 8000
		combinedPartial = string(runes[:head]) + "\n\n…[较早阶段输出已折叠]…\n\n" + string(runes[len(runes)-tail:])
	}

	return domain.CheckpointTrajectory{
		Version:            1,
		OriginalUserPrompt: truncateMiddle(origPrompt, 6000),
		CompletedSteps:     prevCompleted + completedSteps,
		MaxSteps:           maxSteps,
		LastStepIndex:      stepOffset + lastStepIndex,
		PartialText:        combinedPartial,
		ToolSteps:          mergedSteps,
		PendingToolCalls:   pendingCalls,
		ElapsedMS:          elapsed.Milliseconds(),
	}
}

// BuildToolExecDigest returns a concise human-readable digest of tool executions for checkpoint storage.
func BuildToolExecDigest(stepExecs []domain.ToolExecution) string {
	if len(stepExecs) == 0 {
		return ""
	}
	var b strings.Builder
	start := 0
	if len(stepExecs) > 12 {
		start = len(stepExecs) - 12
		b.WriteString(fmt.Sprintf("（共 %d 步，以下为最近 %d 步）\n", len(stepExecs), len(stepExecs)-start))
	}
	for _, ex := range stepExecs[start:] {
		b.WriteString(fmt.Sprintf("- #%d %s [%s]", ex.StepIndex, ex.ToolName, ex.Status))
		if s := strings.TrimSpace(ex.Summary); s != "" {
			b.WriteString(" " + truncateMiddle(s, 100))
		}
		if out := strings.TrimSpace(ex.Output); out != "" && out != "(无输出)" {
			b.WriteString(" => " + truncateMiddle(strings.ReplaceAll(out, "\n", " "), 240))
		} else if errMsg := strings.TrimSpace(ex.ErrorMessage); errMsg != "" {
			b.WriteString(" => 错误: " + truncateMiddle(errMsg, 160))
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

// BuildCheckpointResumePrompt formats a persisted TaskCheckpoint into a provider-agnostic
// system/context instruction so the resumed agent seamlessly continues from the saved breakpoint.
func BuildCheckpointResumePrompt(cp *domain.TaskCheckpoint, extraInstruction string) string {
	if cp == nil {
		return ""
	}
	var traj domain.CheckpointTrajectory
	hasTraj := false
	if strings.TrimSpace(cp.TrajectoryJSON) != "" {
		if err := json.Unmarshal([]byte(cp.TrajectoryJSON), &traj); err == nil {
			hasTraj = true
		}
	}

	origPrompt := strings.TrimSpace(cp.OriginalPrompt)
	if origPrompt == "" && hasTraj {
		origPrompt = strings.TrimSpace(traj.OriginalUserPrompt)
	}

	var b strings.Builder
	b.WriteString(fmt.Sprintf("[断点恢复模式 · 第 %d 次继续执行]\n", cp.ResumeCount+1))
	b.WriteString("上一轮执行因达到等待时间上限而自动兜底保存了阶段性进度，用户现已输入「继续」请求从断点无缝恢复。\n\n")

	if origPrompt != "" {
		b.WriteString("【原始任务需求】\n")
		b.WriteString(truncateMiddle(origPrompt, 4000))
		b.WriteString("\n\n")
	}

	if hasTraj && len(traj.ToolSteps) > 0 {
		b.WriteString(fmt.Sprintf("【断点前已执行的工具进度（累计 %d 步，已完成步骤请直接复用结果，切勿重复执行）】\n", len(traj.ToolSteps)))
		for _, ts := range traj.ToolSteps {
			b.WriteString(fmt.Sprintf("- 步骤 #%d `%s` [%s]", ts.StepIndex, ts.ToolName, ts.Status))
			if ts.Summary != "" {
				b.WriteString(" (" + truncateMiddle(ts.Summary, 100) + ")")
			}
			if ts.Arguments != "" && ts.Summary == "" {
				b.WriteString(" args=" + truncateMiddle(ts.Arguments, 160))
			}
			b.WriteString("\n")
			if ts.Output != "" {
				b.WriteString("  输出摘要: " + truncateMiddle(ts.Output, 900) + "\n")
			}
			if ts.ErrorMessage != "" {
				b.WriteString("  状态说明: " + truncateMiddle(ts.ErrorMessage, 240) + "\n")
			}
		}
		b.WriteString("\n")
	} else if strings.TrimSpace(cp.ToolSummary) != "" {
		b.WriteString("【断点前已执行的工具摘要】\n")
		b.WriteString(truncateMiddle(strings.TrimSpace(cp.ToolSummary), 3000))
		b.WriteString("\n\n")
	}

	if hasTraj && len(traj.PendingToolCalls) > 0 {
		b.WriteString("【超时中断时待执行/未完成的工具调用（建议优先从此继续）】\n")
		for _, pc := range traj.PendingToolCalls {
			b.WriteString(fmt.Sprintf("- `%s`(%s)\n", pc.Name, truncateMiddle(pc.Arguments, 300)))
		}
		b.WriteString("\n")
	}

	if hasTraj && len(traj.QAFindingsSummary) > 0 {
		b.WriteString("【断点前已上报的发现项】\n")
		for _, f := range traj.QAFindingsSummary {
			b.WriteString("- " + f + "\n")
		}
		b.WriteString("\n")
	}

	partial := strings.TrimSpace(cp.PartialText)
	if partial == "" && hasTraj {
		partial = strings.TrimSpace(traj.PartialText)
	}
	if partial != "" {
		b.WriteString("【断点前已输出给用户的正文（无需从头重复，请紧接此处继续）】\n")
		runes := []rune(partial)
		if len(runes) > 6000 {
			b.WriteString(string(runes[:1800]))
			b.WriteString("\n…[中间已输出部分已折叠]…\n")
			b.WriteString(string(runes[len(runes)-4200:]))
		} else {
			b.WriteString(partial)
		}
		b.WriteString("\n\n")
	}

	if extra := strings.TrimSpace(extraInstruction); extra != "" {
		b.WriteString("【用户本次恢复时的补充要求】\n")
		b.WriteString(extra)
		b.WriteString("\n\n")
	}

	b.WriteString("【恢复执行要求】\n")
	b.WriteString("1. 严格从上述断点位置继续推进剩余工作或续写剩余内容，不要重复已经完成的工具操作或已经完整输出的章节。\n")
	b.WriteString("2. 如果某一步工具调用因超时中断（标记为 timed_out 或位于待执行列表），请从该步骤或其后续步骤继续。\n")
	b.WriteString("3. 直接输出清晰、连贯的后续处理结果与最终结论。")
	return b.String()
}

func extractLatestUserPrompt(msgs []domain.LLMMessage) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" {
			var parts []string
			for _, p := range msgs[i].Parts {
				if t := strings.TrimSpace(p.Text); t != "" {
					parts = append(parts, t)
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
		}
	}
	return ""
}
