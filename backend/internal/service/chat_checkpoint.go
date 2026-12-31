package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
)

type agentResumeOptions struct {
	Checkpoint *domain.TaskCheckpoint
	ExtraNote  string
}

// EffectiveAgentWaitTimeout resolves the per-agent wait timeout, defaulting to 2 hours
// (domain.DefaultAgentWaitTimeout) for all agents to prevent premature timeouts.
func (s *ChatService) EffectiveAgentWaitTimeout(ctx context.Context) time.Duration {
	if s == nil {
		return domain.DefaultAgentWaitTimeout
	}
	s.mu.Lock()
	override := s.agentWaitTimeout
	settingRepo := s.settingRepo
	s.mu.Unlock()
	if override > 0 {
		return override
	}
	if settingRepo != nil {
		if kv, err := settingRepo.GetAll(ctx); err == nil {
			if raw := strings.TrimSpace(kv["agent_wait_timeout_sec"]); raw != "" {
				if sec, convErr := strconv.Atoi(raw); convErr == nil {
					if sec < domain.MinAgentWaitTimeoutSec {
						sec = domain.MinAgentWaitTimeoutSec
					}
					if sec > domain.MaxAgentWaitTimeoutSec {
						sec = domain.MaxAgentWaitTimeoutSec
					}
					return time.Duration(sec) * time.Second
				}
			}
		}
	}
	return domain.DefaultAgentWaitTimeout
}

// effectiveFallbackGrace computes the extra grace window granted to hosted agents after
// their soft deadline expires so they can stream fallback output and checkpoint data cleanly.
func (s *ChatService) effectiveFallbackGrace(waitTimeout time.Duration) time.Duration {
	if s != nil {
		s.mu.Lock()
		grace := s.fallbackGrace
		s.mu.Unlock()
		if grace > 0 {
			return grace
		}
	}
	if waitTimeout >= 2*time.Minute {
		return 25 * time.Second
	}
	g := waitTimeout
	if g < 500*time.Millisecond {
		g = 500 * time.Millisecond
	}
	if g > 2*time.Second {
		g = 2 * time.Second
	}
	return g
}

// ListActiveCheckpoints returns all active resumable breakpoints for a conversation.
func (s *ChatService) ListActiveCheckpoints(ctx context.Context, conversationID string) ([]domain.TaskCheckpoint, error) {
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return nil, err
	}
	return s.listActiveCheckpoints(ctx, conversationID)
}

func (s *ChatService) listActiveCheckpoints(ctx context.Context, conversationID string) ([]domain.TaskCheckpoint, error) {
	if s == nil || strings.TrimSpace(conversationID) == "" {
		return nil, nil
	}
	s.mu.Lock()
	repo := s.checkpointRepo
	s.mu.Unlock()
	if repo != nil {
		return repo.ListActiveByConversation(ctx, conversationID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.TaskCheckpoint
	for _, cp := range s.memCheckpoints {
		if cp != nil && cp.ConversationID == conversationID && cp.Status == domain.CheckpointStatusActive {
			out = append(out, *cp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *ChatService) saveCheckpoint(ctx context.Context, cp *domain.TaskCheckpoint) error {
	if s == nil || cp == nil {
		return nil
	}
	now := time.Now()
	if cp.ID == "" {
		cp.ID = domain.NewID("ckpt_")
	}
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	if cp.Status == "" {
		cp.Status = domain.CheckpointStatusActive
	}
	if cp.Reason == "" {
		cp.Reason = "timeout"
	}

	s.mu.Lock()
	repo := s.checkpointRepo
	s.mu.Unlock()
	if repo != nil {
		_ = repo.SupersedeByConversationAgent(ctx, cp.ConversationID, cp.AgentID)
		return repo.Create(ctx, cp)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.memCheckpoints == nil {
		s.memCheckpoints = make(map[string]*domain.TaskCheckpoint)
	}
	for _, existing := range s.memCheckpoints {
		if existing != nil && existing.ConversationID == cp.ConversationID && existing.AgentID == cp.AgentID &&
			(existing.Status == domain.CheckpointStatusActive || existing.Status == domain.CheckpointStatusResuming) {
			existing.Status = domain.CheckpointStatusSuperseded
			existing.UpdatedAt = now
		}
	}
	cpCopy := *cp
	s.memCheckpoints[cp.ID] = &cpCopy
	return nil
}

func (s *ChatService) markCheckpointStatus(ctx context.Context, checkpointID string, status domain.TaskCheckpointStatus) {
	if s == nil || strings.TrimSpace(checkpointID) == "" {
		return
	}
	s.mu.Lock()
	repo := s.checkpointRepo
	s.mu.Unlock()
	if repo != nil {
		_ = repo.MarkStatus(ctx, checkpointID, status)
		return
	}
	s.mu.Lock()
	if cp, ok := s.memCheckpoints[checkpointID]; ok && cp != nil {
		cp.Status = status
		cp.UpdatedAt = time.Now()
	}
	s.mu.Unlock()
}

func (s *ChatService) supersedeConversationCheckpoints(ctx context.Context, conversationID string) {
	if s == nil || strings.TrimSpace(conversationID) == "" {
		return
	}
	s.mu.Lock()
	repo := s.checkpointRepo
	s.mu.Unlock()
	if repo != nil {
		_ = repo.SupersedeByConversation(ctx, conversationID)
		return
	}
	now := time.Now()
	s.mu.Lock()
	for _, cp := range s.memCheckpoints {
		if cp != nil && cp.ConversationID == conversationID &&
			(cp.Status == domain.CheckpointStatusActive || cp.Status == domain.CheckpointStatusResuming) {
			cp.Status = domain.CheckpointStatusSuperseded
			cp.UpdatedAt = now
		}
	}
	s.mu.Unlock()
}

func (s *ChatService) deleteConversationCheckpoints(ctx context.Context, conversationID string) {
	if s == nil || strings.TrimSpace(conversationID) == "" {
		return
	}
	s.mu.Lock()
	repo := s.checkpointRepo
	s.mu.Unlock()
	if repo != nil {
		_ = repo.DeleteByConversation(ctx, conversationID)
		return
	}
	s.mu.Lock()
	for id, cp := range s.memCheckpoints {
		if cp != nil && cp.ConversationID == conversationID {
			delete(s.memCheckpoints, id)
		}
	}
	s.mu.Unlock()
}

func (s *ChatService) updateCheckpointGroupState(ctx context.Context, conversationID, agentID string, state domain.GroupResumeState) {
	if s == nil || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(agentID) == "" {
		return
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	active, err := s.listActiveCheckpoints(ctx, conversationID)
	if err != nil || len(active) == 0 {
		return
	}
	for i := len(active) - 1; i >= 0; i-- {
		if active[i].AgentID != agentID {
			continue
		}
		cp := active[i]
		cp.GroupStateJSON = string(raw)
		cp.UpdatedAt = time.Now()
		s.mu.Lock()
		repo := s.checkpointRepo
		s.mu.Unlock()
		if repo != nil {
			_ = repo.Update(ctx, &cp)
		} else {
			s.mu.Lock()
			if existing, ok := s.memCheckpoints[cp.ID]; ok && existing != nil {
				existing.GroupStateJSON = cp.GroupStateJSON
				existing.UpdatedAt = cp.UpdatedAt
			}
			s.mu.Unlock()
		}
		return
	}
}

var exactResumePhrases = map[string]bool{
	"继续":      true,
	"继续执行":    true,
	"继续处理":    true,
	"继续完成":    true,
	"继续输出":    true,
	"继续生成":    true,
	"继续任务":    true,
	"继续吧":     true,
	"请继续":     true,
	"恢复":      true,
	"恢复进度":    true,
	"恢复断点":    true,
	"断点恢复":    true,
	"断点续传":    true,
	"接着":      true,
	"接着做":     true,
	"接着说":     true,
	"接着输出":    true,
	"接着执行":    true,
	"接着处理":    true,
	"往下继续":    true,
	"continue": true,
	"resume":   true,
	"go on":    true,
	"keep going": true,
}

var prefixResumePhrases = []string{
	"继续执行",
	"继续处理",
	"继续完成",
	"继续输出",
	"继续生成",
	"继续任务",
	"恢复进度",
	"恢复断点",
	"断点恢复",
	"断点续传",
	"请继续",
	"接着执行",
	"接着处理",
	"接着输出",
	"继续",
	"continue",
	"resume",
}

// parseResumeIntent detects whether the user's message is a breakpoint resume command
// such as "继续", "继续执行", "@Agent 继续", or "继续，重点检查安全模块".
func parseResumeIntent(rawText string, memberNames []string) (bool, string) {
	cleaned := strings.TrimSpace(rawText)
	if cleaned == "" {
		return false, ""
	}
	// Strip known @MemberName mentions (longest first so names containing spaces strip cleanly).
	if len(memberNames) > 0 {
		sorted := make([]string, len(memberNames))
		copy(sorted, memberNames)
		sort.Slice(sorted, func(i, j int) bool {
			return len(sorted[i]) > len(sorted[j])
		})
		for _, name := range sorted {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			cleaned = strings.ReplaceAll(cleaned, "@"+name, " ")
		}
	}
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return false, ""
	}

	normalized := strings.ToLower(strings.TrimRightFunc(cleaned, isResumeTrailingPunct))
	normalized = strings.TrimSpace(normalized)
	if exactResumePhrases[normalized] {
		return true, ""
	}

	lower := strings.ToLower(cleaned)
	for _, prefix := range prefixResumePhrases {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		rest := cleaned[len(prefix):]
		if rest == "" {
			return true, ""
		}
		firstRune := []rune(rest)[0]
		if !isResumeDelimiter(firstRune) {
			// Guard against false positives such as "继续教育是什么".
			continue
		}
		extra := strings.TrimSpace(strings.TrimLeftFunc(rest, isResumeDelimiter))
		return true, extra
	}
	return false, ""
}

func isResumeTrailingPunct(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '.', '。', '!', '！', '?', '？', '~', '～', ',', '，', ';', '；', ':', '：':
		return true
	}
	return false
}

func isResumeDelimiter(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '，', ':', '：', ';', '；', '.', '。', '!', '！', '、', '-', '—':
		return true
	}
	return false
}

// buildLayer2TimeoutFallback builds a deterministic fallback summary and persisted checkpoint
// when ChatService hits a hard timeout (e.g. remote A2A agent or hosted agent past grace window).
func buildLayer2TimeoutFallback(
	conversationID string,
	agent *domain.Agent,
	userMsgID string,
	agentMsgID string,
	taskRunID string,
	originalPrompt string,
	workingDir string,
	rawPartialText string,
	toolEventOrder []string,
	toolEventsByID map[string]map[string]any,
	qaFindingOrder []string,
	qaFindingsByID map[string]any,
	resumeOpt *agentResumeOptions,
	elapsed time.Duration,
) (fallbackDelta string, cp *domain.TaskCheckpoint) {
	toolExecs := make([]domain.ToolExecution, 0, len(toolEventOrder))
	var pendingCalls []domain.CheckpointToolCall
	for idx, key := range toolEventOrder {
		item := toolEventsByID[key]
		if item == nil {
			continue
		}
		toolName, _ := item["tool_name"].(string)
		summary, _ := item["summary"].(string)
		argsJSON, _ := item["arguments_json"].(string)
		status, _ := item["status"].(string)
		output, _ := item["output"].(string)
		errMsg, _ := item["error"].(string)
		toolCallID, _ := item["tool_call_id"].(string)
		stepIdx := anyToInt(item["step_index"])
		if stepIdx <= 0 {
			stepIdx = idx + 1
		}
		if status == "running" || status == "awaiting_approval" {
			status = "timed_out"
			if strings.TrimSpace(errMsg) == "" {
				errMsg = "达到等待时间上限，已保存进度断点"
			}
			pendingCalls = append(pendingCalls, domain.CheckpointToolCall{
				ID:        toolCallID,
				Name:      toolName,
				Arguments: argsJSON,
			})
		}
		toolExecs = append(toolExecs, domain.ToolExecution{
			StepIndex:     stepIdx,
			ToolCallID:    toolCallID,
			ToolName:      toolName,
			Summary:       summary,
			ArgumentsJSON: argsJSON,
			Status:        status,
			Output:        output,
			ErrorMessage:  errMsg,
		})
	}

	var findingSummaries []string
	for _, k := range qaFindingOrder {
		if fm, ok := qaFindingsByID[k].(map[string]any); ok {
			title, _ := fm["title"].(string)
			sev, _ := fm["severity"].(string)
			cls, _ := fm["classification"].(string)
			if strings.TrimSpace(title) != "" {
				findingSummaries = append(findingSummaries, fmt.Sprintf("[%s/%s] %s", sev, cls, title))
			}
		}
	}

	fallbackDelta = harness.BuildTimeoutFallbackSummary(toolExecs, rawPartialText, pendingCalls)
	if fallbackDelta != "" && strings.TrimSpace(rawPartialText) != "" && (len(toolExecs) > 0 || len(pendingCalls) > 0) {
		if !strings.HasSuffix(rawPartialText, "\n\n") {
			if strings.HasSuffix(rawPartialText, "\n") {
				fallbackDelta = "\n" + fallbackDelta
			} else {
				fallbackDelta = "\n\n" + fallbackDelta
			}
		}
	}

	var prevCP *domain.TaskCheckpoint
	resumeCount := 0
	if resumeOpt != nil && resumeOpt.Checkpoint != nil {
		prevCP = resumeOpt.Checkpoint
		resumeCount = prevCP.ResumeCount + 1
	}

	completedSteps := 0
	for _, ex := range toolExecs {
		if ex.Status == "completed" {
			completedSteps++
		}
	}

	traj := harness.BuildCheckpointTrajectory(
		harness.RunRequest{
			OriginalPrompt:   originalPrompt,
			ResumeCheckpoint: prevCP,
		},
		completedSteps,
		len(toolExecs),
		0,
		rawPartialText,
		toolExecs,
		pendingCalls,
		elapsed,
	)
	if len(findingSummaries) > 0 {
		traj.QAFindingsSummary = findingSummaries
	}
	trajBytes, _ := json.Marshal(traj)

	cp = &domain.TaskCheckpoint{
		ID:             domain.NewID("ckpt_"),
		ConversationID: conversationID,
		AgentID:        agent.ID,
		AgentName:      agent.Name,
		UserMessageID:  userMsgID,
		MessageID:      agentMsgID,
		TaskRunID:      taskRunID,
		OriginalPrompt: traj.OriginalUserPrompt,
		PartialText:    traj.PartialText,
		ToolSummary:    harness.BuildToolExecDigest(toolExecs),
		TrajectoryJSON: string(trajBytes),
		CompletedSteps: traj.CompletedSteps,
		MaxSteps:       traj.MaxSteps,
		ResumeCount:    resumeCount,
		Reason:         "timeout",
		Status:         domain.CheckpointStatusActive,
		WorkingDir:     workingDir,
	}
	return fallbackDelta, cp
}

// buildCheckpointFromAgentDataPart constructs a TaskCheckpoint from the structured
// task_checkpoint DataPart emitted by a hosted agent's graceful soft-timeout handler.
func buildCheckpointFromAgentDataPart(
	conversationID string,
	agent *domain.Agent,
	userMsgID string,
	agentMsgID string,
	taskRunID string,
	fallbackOriginalPrompt string,
	workingDir string,
	dp map[string]any,
	qaFindingOrder []string,
	qaFindingsByID map[string]any,
	resumeOpt *agentResumeOptions,
) *domain.TaskCheckpoint {
	origPrompt, _ := dp["original_prompt"].(string)
	if strings.TrimSpace(origPrompt) == "" {
		origPrompt = fallbackOriginalPrompt
	}
	partialText, _ := dp["partial_text"].(string)
	toolSummary, _ := dp["tool_summary"].(string)
	completedSteps := anyToInt(dp["completed_steps"])
	maxSteps := anyToInt(dp["max_steps"])
	reason, _ := dp["reason"].(string)
	if strings.TrimSpace(reason) == "" {
		reason = "timeout"
	}

	var trajJSON string
	if rawTraj, ok := dp["trajectory"]; ok && rawTraj != nil {
		if b, err := json.Marshal(rawTraj); err == nil {
			var traj domain.CheckpointTrajectory
			if err := json.Unmarshal(b, &traj); err == nil {
				if len(qaFindingOrder) > 0 && len(traj.QAFindingsSummary) == 0 {
					for _, k := range qaFindingOrder {
						if fm, ok := qaFindingsByID[k].(map[string]any); ok {
							title, _ := fm["title"].(string)
							sev, _ := fm["severity"].(string)
							cls, _ := fm["classification"].(string)
							if strings.TrimSpace(title) != "" {
								traj.QAFindingsSummary = append(traj.QAFindingsSummary, fmt.Sprintf("[%s/%s] %s", sev, cls, title))
							}
						}
					}
					if updated, err := json.Marshal(traj); err == nil {
						b = updated
					}
				}
			}
			trajJSON = string(b)
		}
	}

	resumeCount := 0
	if resumeOpt != nil && resumeOpt.Checkpoint != nil {
		resumeCount = resumeOpt.Checkpoint.ResumeCount + 1
		if strings.TrimSpace(origPrompt) == "" {
			origPrompt = resumeOpt.Checkpoint.OriginalPrompt
		}
	}

	return &domain.TaskCheckpoint{
		ID:             domain.NewID("ckpt_"),
		ConversationID: conversationID,
		AgentID:        agent.ID,
		AgentName:      agent.Name,
		UserMessageID:  userMsgID,
		MessageID:      agentMsgID,
		TaskRunID:      taskRunID,
		OriginalPrompt: strings.TrimSpace(origPrompt),
		PartialText:    strings.TrimSpace(partialText),
		ToolSummary:    strings.TrimSpace(toolSummary),
		TrajectoryJSON: trajJSON,
		CompletedSteps: completedSteps,
		MaxSteps:       maxSteps,
		ResumeCount:    resumeCount,
		Reason:         reason,
		Status:         domain.CheckpointStatusActive,
		WorkingDir:     workingDir,
	}
}

func parseGroupResumeState(raw string) *domain.GroupResumeState {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var st domain.GroupResumeState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return nil
	}
	return &st
}
