package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/google/uuid"
)

// GroupPolicy controls safety bounds for multi-round group conversations.
type GroupPolicy struct {
	MaxRounds     int `json:"max_rounds"`
	ContextWindow int `json:"context_window"`
}

func parseGroupPolicy(raw string) GroupPolicy {
	p := GroupPolicy{MaxRounds: 1, ContextWindow: 24}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	if p.MaxRounds < 1 {
		p.MaxRounds = 1
	}
	if p.MaxRounds > 5 {
		p.MaxRounds = 5 // Hard upper bound to prevent infinite loops / token runaway
	}
	if p.ContextWindow <= 0 {
		p.ContextWindow = 24
	}
	return p
}

// CreateGroupInput defines parameters for creating a multi-agent group conversation.
type CreateGroupInput struct {
	Title            string           `json:"title"`
	WorkingDir       string           `json:"working_dir,omitempty"`
	GroupMode        domain.GroupMode `json:"group_mode"`
	ModeratorAgentID *string          `json:"moderator_agent_id,omitempty"`
	MaxRounds        int              `json:"max_rounds,omitempty"`
	MemberIDs        []string         `json:"member_ids"`
}

// UpdateGroupInput defines editable fields for a direct or group conversation.
type UpdateGroupInput struct {
	Title            *string           `json:"title,omitempty"`
	WorkingDir       *string           `json:"working_dir,omitempty"`
	GroupMode        *domain.GroupMode `json:"group_mode,omitempty"`
	ModeratorAgentID *string           `json:"moderator_agent_id,omitempty"`
	MaxRounds        *int              `json:"max_rounds,omitempty"`
	MemberIDs        []string          `json:"member_ids,omitempty"`
}

func normalizeConversationWorkingDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("无法解析用户主目录: %w", err)
		}
		if trimmed == "~" {
			trimmed = home
		} else {
			trimmed = filepath.Join(home, trimmed[2:])
		}
	}
	cleaned := filepath.Clean(trimmed)
	if !filepath.IsAbs(cleaned) {
		abs, err := filepath.Abs(cleaned)
		if err != nil {
			return "", fmt.Errorf("无效的工作目录路径: %w", err)
		}
		cleaned = abs
	}
	info, err := os.Stat(cleaned)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("本地操作空间目录不存在: %s", cleaned)
		}
		return "", fmt.Errorf("无法访问目录 %s: %w", cleaned, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("所选路径不是文件夹: %s", cleaned)
	}
	return cleaned, nil
}

// CreateGroupConversation creates a new multi-agent group chat with initial members.
func (s *ChatService) CreateGroupConversation(ctx context.Context, in CreateGroupInput) (*domain.Conversation, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fmt.Errorf("group title is required")
	}
	if len(in.MemberIDs) == 0 {
		return nil, fmt.Errorf("at least one agent member is required")
	}

	mode := in.GroupMode
	if mode == "" {
		mode = domain.GroupModeBroadcast
	}

	uniqueIDs := dedupeStrings(in.MemberIDs)
	for _, aid := range uniqueIDs {
		if _, err := s.agentSvc.GetByID(ctx, aid); err != nil {
			return nil, fmt.Errorf("invalid member agent %s: %w", aid, err)
		}
	}

	policy := parseGroupPolicy("")
	if in.MaxRounds > 0 {
		policy.MaxRounds = in.MaxRounds
		if policy.MaxRounds > 5 {
			policy.MaxRounds = 5
		}
	}
	policyBytes, _ := json.Marshal(policy)

	workDir, err := normalizeConversationWorkingDir(in.WorkingDir)
	if err != nil {
		return nil, err
	}

	conv := &domain.Conversation{
		ID:               "conv_" + uuid.NewString()[:8],
		Type:             domain.ConversationTypeGroup,
		Title:            title,
		WorkingDir:       workDir,
		GroupMode:        mode,
		ModeratorAgentID: in.ModeratorAgentID,
		GroupPolicy:      string(policyBytes),
	}
	if err := s.convRepo.Create(ctx, conv); err != nil {
		return nil, err
	}

	members := make([]domain.ConversationMember, 0, len(uniqueIDs))
	now := time.Now()
	for idx, aid := range uniqueIDs {
		m := domain.ConversationMember{
			ID:             "mem_" + uuid.NewString()[:8],
			ConversationID: conv.ID,
			AgentID:        aid,
			A2AContextID:   a2a.NewContextID(),
			SortOrder:      idx,
			JoinedAt:       now,
		}
		if err := s.convRepo.AddMember(ctx, &m); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	conv.Members = members
	return conv, nil
}

// UpdateConversation updates a group's title, mode, policy, and/or member roster.
func (s *ChatService) UpdateConversation(ctx context.Context, id string, in UpdateGroupInput) (*domain.Conversation, error) {
	conv, err := s.convRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Title != nil && strings.TrimSpace(*in.Title) != "" {
		conv.Title = strings.TrimSpace(*in.Title)
	}
	if in.WorkingDir != nil {
		workDir, err := normalizeConversationWorkingDir(*in.WorkingDir)
		if err != nil {
			return nil, err
		}
		conv.WorkingDir = workDir
	}
	if in.GroupMode != nil && *in.GroupMode != "" {
		conv.GroupMode = *in.GroupMode
	}
	if in.ModeratorAgentID != nil {
		trimmed := strings.TrimSpace(*in.ModeratorAgentID)
		if trimmed == "" {
			conv.ModeratorAgentID = nil
		} else {
			conv.ModeratorAgentID = &trimmed
		}
	}
	if in.MaxRounds != nil {
		p := parseGroupPolicy(conv.GroupPolicy)
		p.MaxRounds = *in.MaxRounds
		if p.MaxRounds < 1 {
			p.MaxRounds = 1
		}
		if p.MaxRounds > 5 {
			p.MaxRounds = 5
		}
		b, _ := json.Marshal(p)
		conv.GroupPolicy = string(b)
	}
	if err := s.convRepo.Update(ctx, conv); err != nil {
		return nil, err
	}

	if in.MemberIDs != nil {
		desired := dedupeStrings(in.MemberIDs)
		existingMap := make(map[string]domain.ConversationMember, len(conv.Members))
		for _, m := range conv.Members {
			existingMap[m.AgentID] = m
		}
		desiredSet := make(map[string]bool, len(desired))
		for _, aid := range desired {
			desiredSet[aid] = true
		}

		for aid := range existingMap {
			if !desiredSet[aid] {
				_ = s.convRepo.RemoveMember(ctx, conv.ID, aid)
			}
		}
		now := time.Now()
		for idx, aid := range desired {
			if _, ok := existingMap[aid]; !ok {
				if _, err := s.agentSvc.GetByID(ctx, aid); err != nil {
					return nil, fmt.Errorf("invalid member agent %s: %w", aid, err)
				}
				m := &domain.ConversationMember{
					ID:             "mem_" + uuid.NewString()[:8],
					ConversationID: conv.ID,
					AgentID:        aid,
					A2AContextID:   a2a.NewContextID(),
					SortOrder:      idx,
					JoinedAt:       now,
				}
				if err := s.convRepo.AddMember(ctx, m); err != nil {
					return nil, err
				}
			}
		}
	}

	return s.convRepo.GetByID(ctx, id)
}

func (s *ChatService) DeleteConversation(ctx context.Context, id string) error {
	_ = s.CancelAllInConversation(ctx, id)
	return s.convRepo.Delete(ctx, id)
}

// resolveGroupTargets selects which members should respond based on group_mode and @mentions.
func (s *ChatService) resolveGroupTargets(
	ctx context.Context,
	conv *domain.Conversation,
	text string,
	mentionAgentIDs []string,
) ([]memberTarget, error) {
	allTargets := make([]memberTarget, 0, len(conv.Members))
	for _, m := range conv.Members {
		agent, err := s.agentSvc.GetByID(ctx, m.AgentID)
		if err != nil {
			continue
		}
		if agent.Status == domain.AgentStatusDisabled {
			continue
		}
		allTargets = append(allTargets, memberTarget{member: m, agent: agent})
	}
	if len(allTargets) == 0 {
		return nil, fmt.Errorf("群聊中没有可用的活跃 Agent 成员")
	}

	switch conv.GroupMode {
	case domain.GroupModeMention:
		mentionSet := make(map[string]bool, len(mentionAgentIDs))
		for _, id := range mentionAgentIDs {
			mentionSet[id] = true
		}
		var matched []memberTarget
		for _, t := range allTargets {
			if mentionSet[t.agent.ID] || strings.Contains(text, "@"+t.agent.Name) {
				matched = append(matched, t)
			}
		}
		if len(matched) == 0 {
			return nil, fmt.Errorf("当前群聊为「@点名模式」，请在消息中使用 @成员名 指定需要回复的 Agent")
		}
		return matched, nil

	case domain.GroupModeModerator:
		return s.selectModeratorTargets(ctx, conv, allTargets, text), nil

	default:
		// Broadcast and Round-Robin both involve all active members.
		return allTargets, nil
	}
}

// selectModeratorTargets routes the user's question to the most relevant specialist(s).
// When conv.ModeratorAgentID is set, the moderator itself is excluded from candidate specialists
// (it synthesizes the final verdict after specialists finish) and each specialist's declared A2A Skills
// are included in routing decisions.
func (s *ChatService) selectModeratorTargets(ctx context.Context, conv *domain.Conversation, all []memberTarget, userText string) []memberTarget {
	if len(all) <= 1 {
		return all
	}

	moderatorID := ""
	if conv != nil && conv.ModeratorAgentID != nil {
		moderatorID = strings.TrimSpace(*conv.ModeratorAgentID)
	}

	candidates := all
	if moderatorID != "" {
		filtered := make([]memberTarget, 0, len(all))
		for _, t := range all {
			if t.agent.ID != moderatorID {
				filtered = append(filtered, t)
			}
		}
		if len(filtered) > 0 {
			candidates = filtered
		}
	}
	if len(candidates) <= 1 {
		return candidates
	}

	maxPick := 2
	if moderatorID != "" {
		maxPick = 3
	}

	// Try LLM-based routing first when an LLM provider is configured.
	if s.memorySvc != nil && s.memorySvc.llm != nil {
		var roster strings.Builder
		for _, t := range candidates {
			skillSummary := formatSkillsForRouting(t.agent.Skills)
			if skillSummary != "" {
				roster.WriteString(fmt.Sprintf("- id=%s, name=%s, desc=%s, skills=[%s]\n", t.agent.ID, t.agent.Name, t.agent.Description, skillSummary))
			} else {
				roster.WriteString(fmt.Sprintf("- id=%s, name=%s, desc=%s\n", t.agent.ID, t.agent.Name, t.agent.Description))
			}
		}
		sys := fmt.Sprintf(`你是智囊团总控主持人。根据用户问题和专家名单（含各自声明的 A2A Skills），挑选最相关的 1 到 %d 位专家回答。
只输出 JSON 字符串数组（专家 id 列表），例如 ["agent_xxx"]，不要输出任何其他文字。`, maxPick)
		prompt := fmt.Sprintf("专家名单：\n%s\n用户问题：%s", roster.String(), userText)
		if raw, err := s.memorySvc.llm.CompleteOnce(ctx, sys, prompt); err == nil && raw != "" {
			if chosen := parseIDArray(raw, candidates); len(chosen) > 0 {
				if len(chosen) > maxPick {
					chosen = chosen[:maxPick]
				}
				return chosen
			}
		}
	}

	// Deterministic relevance fallback (works offline & in mock mode): rank by text similarity to name+desc+skills+prompt.
	type ranked struct {
		target memberTarget
		score  float64
	}
	list := make([]ranked, 0, len(candidates))
	userLower := strings.ToLower(userText)
	for _, t := range candidates {
		skillSummary := formatSkillsForRouting(t.agent.Skills)
		profile := t.agent.Name + " " + t.agent.Description + " " + skillSummary + " " + t.agent.SystemPrompt
		score := repository.TextSimilarity(userText, profile)
		if strings.Contains(userText, t.agent.Name) {
			score += 1.0
		}
		for _, sk := range t.agent.Skills {
			if sk.ID != "" && strings.Contains(userLower, strings.ToLower(sk.ID)) {
				score += 0.9
			}
		}
		list = append(list, ranked{target: t, score: score})
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].score > list[j].score
	})

	// Pick top 1 (and runner-ups if clearly relevant).
	selected := []memberTarget{list[0].target}
	for i := 1; i < len(list) && len(selected) < maxPick; i++ {
		if list[i].score >= 0.12 && list[i].score >= list[0].score*0.6 {
			selected = append(selected, list[i].target)
		}
	}
	return selected
}

func formatSkillsForRouting(skills []domain.AgentSkillSpec) string {
	if len(skills) == 0 {
		return ""
	}
	parts := make([]string, 0, len(skills))
	for _, sk := range skills {
		if sk.Description != "" {
			parts = append(parts, fmt.Sprintf("%s(%s: %s)", sk.ID, sk.Name, sk.Description))
		} else {
			parts = append(parts, fmt.Sprintf("%s(%s)", sk.ID, sk.Name))
		}
	}
	return strings.Join(parts, "; ")
}

func parseIDArray(raw string, all []memberTarget) []memberTarget {
	start := strings.Index(raw, "[")
	end := strings.LastIndex(raw, "]")
	if start == -1 || end == -1 || end <= start {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw[start:end+1]), &ids); err != nil {
		return nil
	}
	byID := make(map[string]memberTarget, len(all))
	for _, t := range all {
		byID[t.agent.ID] = t
	}
	var out []memberTarget
	seen := map[string]bool{}
	for _, id := range ids {
		if t, ok := byID[id]; ok && !seen[id] {
			seen[id] = true
			out = append(out, t)
		}
	}
	return out
}

type memberTarget struct {
	member domain.ConversationMember
	agent  *domain.Agent
}

// buildGroupSharedHistory formats the most recent N group messages with explicit speaker labels.
func (s *ChatService) buildGroupSharedHistory(ctx context.Context, conversationID string, excludeMsgID string, windowSize int) string {
	if windowSize <= 0 {
		windowSize = 24
	}
	msgs, err := s.msgRepo.ListByConversation(ctx, conversationID, 200, 0)
	if err != nil || len(msgs) == 0 {
		return ""
	}

	filtered := make([]domain.Message, 0, len(msgs))
	for _, m := range msgs {
		if m.ID == excludeMsgID || m.Status == domain.MessageStatusStreaming || m.Status == domain.MessageStatusPending {
			continue
		}
		filtered = append(filtered, m)
	}
	if len(filtered) == 0 {
		return ""
	}
	if len(filtered) > windowSize {
		filtered = filtered[len(filtered)-windowSize:]
	}

	agentNameCache := map[string]string{}
	var b strings.Builder
	b.WriteString("[群聊共享历史上下文]\n以下是本群最近的讨论记录，请结合其他专家的观点发表你的看法：\n")
	for _, m := range filtered {
		speaker := "用户"
		if m.SenderType == domain.SenderTypeAgent && m.SenderAgentID != nil {
			aid := *m.SenderAgentID
			if name, ok := agentNameCache[aid]; ok {
				speaker = name
			} else if a, err := s.agentSvc.GetByID(ctx, aid); err == nil {
				speaker = a.Name
				agentNameCache[aid] = a.Name
			} else {
				speaker = aid
			}
		}
		text := extractPartsText(m.PartsJSON)
		if text != "" {
			b.WriteString(fmt.Sprintf("[%s]: %s\n", speaker, truncateRunes(text, 1600)))
		}
	}
	return b.String()
}

// dispatchGroupConcurrent fans out the user turn to all selected group agents concurrently.
func (s *ChatService) dispatchGroupConcurrent(
	conv *domain.Conversation,
	userMsgID string,
	userText string,
	attachments []domain.Attachment,
	transportParts []domain.Part,
	sharedHistory string,
	targets []memberTarget,
	refs []AgentRunRef,
	runs []*domain.TaskRun,
) {
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t memberTarget) {
			defer wg.Done()
			ref := refs[idx]
			run := runs[idx]

			if len(attachments) > 0 && s.fileSvc != nil {
				if err := s.fileSvc.ValidateAgentInputModes(t.agent, attachments); err != nil {
					s.finishWithError(conv.ID, t.agent.ID, ref.Message, run, err)
					return
				}
			}

			metadata := s.composeAgentMetadata(t.agent.ID, conv.ID, conv.WorkingDir, userText, sharedHistory)
			s.runAgentStream(
				conv.ID,
				t.agent,
				t.member.A2AContextID,
				userMsgID,
				userText,
				ref.Message,
				run,
				transportParts,
				metadata,
			)
		}(i, target)
	}

	wg.Wait()

	respondedCount := len(targets)

	// In moderator mode with an explicit designated moderator (e.g. 测试总控 Agent),
	// run a final synthesis turn after all routed specialists finish so the orchestrator
	// consolidates findings and renders a quality gate decision.
	if conv.GroupMode == domain.GroupModeModerator && conv.ModeratorAgentID != nil && strings.TrimSpace(*conv.ModeratorAgentID) != "" {
		modID := strings.TrimSpace(*conv.ModeratorAgentID)
		alreadySpoke := false
		for _, t := range targets {
			if t.agent.ID == modID {
				alreadySpoke = true
				break
			}
		}
		if !alreadySpoke {
			if modAgent, err := s.agentSvc.GetByID(context.Background(), modID); err == nil && modAgent.Status != domain.AgentStatusDisabled {
				modContextID := a2a.NewContextID()
				for _, m := range conv.Members {
					if m.AgentID == modID && m.A2AContextID != "" {
						modContextID = m.A2AContextID
						break
					}
				}
				if modMsg, modRun, err := s.createAgentPlaceholder(context.Background(), conv.ID, modAgent, modContextID, time.Millisecond); err == nil {
					policy := parseGroupPolicy(conv.GroupPolicy)
					freshHistory := s.buildGroupSharedHistory(context.Background(), conv.ID, userMsgID, policy.ContextWindow)
					synthesisNote := "[群聊总控汇总阶段]\n以上受派专家已完成本轮分析，请你作为总控主持人直接基于上述群聊记录汇总核心结论、对发现项做严重度分级并给出最终决策与下一步建议（无需重复派发子任务）。"
					if freshHistory != "" {
						freshHistory = freshHistory + "\n\n" + synthesisNote
					} else {
						freshHistory = synthesisNote
					}
					meta := s.composeAgentMetadata(modAgent.ID, conv.ID, conv.WorkingDir, userText, freshHistory)
					if meta == nil {
						meta = map[string]any{}
					}
					meta["disable_harness"] = true

					s.runAgentStream(
						conv.ID,
						modAgent,
						modContextID,
						userMsgID,
						userText,
						modMsg,
						modRun,
						[]domain.Part{{Kind: "text", Text: userText}},
						meta,
					)
					respondedCount++
				}
			}
		}
	}

	s.publish(conv.ID, domain.StreamEnvelope{
		Event:          "round.done",
		ConversationID: conv.ID,
		Data: map[string]any{
			"responded_count": respondedCount,
		},
	})
}

// dispatchGroupRoundRobin runs experts sequentially across up to max_rounds (clamped <= 5),
// refreshing shared history after every expert so subsequent speakers react to earlier ones.
func (s *ChatService) dispatchGroupRoundRobin(
	conv *domain.Conversation,
	userMsgID string,
	userText string,
	attachments []domain.Attachment,
	transportParts []domain.Part,
	targets []memberTarget,
	refs []AgentRunRef,
	runs []*domain.TaskRun,
) {
	policy := parseGroupPolicy(conv.GroupPolicy)
	responded := 0

	for round := 0; round < policy.MaxRounds; round++ {
		for idx, t := range targets {
			var agentMsg *domain.Message
			var run *domain.TaskRun
			if round == 0 {
				agentMsg = refs[idx].Message
				run = runs[idx]
			} else {
				var err error
				agentMsg, run, err = s.createAgentPlaceholder(context.Background(), conv.ID, t.agent, t.member.A2AContextID, time.Millisecond)
				if err != nil {
					continue
				}
			}

			if len(attachments) > 0 && s.fileSvc != nil {
				if err := s.fileSvc.ValidateAgentInputModes(t.agent, attachments); err != nil {
					s.finishWithError(conv.ID, t.agent.ID, agentMsg, run, err)
					continue
				}
			}

			// Rebuild shared history before EACH speaker so they see the immediately preceding speaker's output.
			freshHistory := s.buildGroupSharedHistory(context.Background(), conv.ID, userMsgID, policy.ContextWindow)
			metadata := s.composeAgentMetadata(t.agent.ID, conv.ID, conv.WorkingDir, userText, freshHistory)

			s.runAgentStream(
				conv.ID,
				t.agent,
				t.member.A2AContextID,
				userMsgID,
				userText,
				agentMsg,
				run,
				transportParts,
				metadata,
			)
			responded++
		}
	}

	s.publish(conv.ID, domain.StreamEnvelope{
		Event:          "round.done",
		ConversationID: conv.ID,
		Data: map[string]any{
			"responded_count": responded,
			"rounds":          policy.MaxRounds,
		},
	})
}

func (s *ChatService) composeAgentMetadata(agentID, conversationID, workingDir, userText, sharedHistory string) map[string]any {
	var contextParts []string
	if s.memorySvc != nil {
		_, memBlock := s.memorySvc.BuildMemoryContext(context.Background(), agentID, conversationID, userText)
		if memBlock != "" {
			contextParts = append(contextParts, memBlock)
		}
	}
	if sharedHistory != "" {
		contextParts = append(contextParts, sharedHistory)
	}
	meta := map[string]any{}
	if len(contextParts) > 0 {
		meta["memory_context"] = strings.Join(contextParts, "\n\n")
	}
	if wd := strings.TrimSpace(workingDir); wd != "" {
		meta["working_dir"] = wd
	}
	if len(meta) == 0 {
		return nil
	}
	return meta
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out
}

func (s *ChatService) createAgentPlaceholder(ctx context.Context, conversationID string, agent *domain.Agent, contextID string, offset time.Duration) (*domain.Message, *domain.TaskRun, error) {
	emptyPartsJSON, _ := json.Marshal([]domain.Part{{Kind: "text", Text: ""}})
	agentIDCopy := agent.ID
	agentMsg := &domain.Message{
		ID:             "msg_" + uuid.NewString()[:8],
		ConversationID: conversationID,
		SenderType:     domain.SenderTypeAgent,
		SenderAgentID:  &agentIDCopy,
		PartsJSON:      string(emptyPartsJSON),
		Status:         domain.MessageStatusStreaming,
		CreatedAt:      time.Now().Add(offset),
	}
	if err := s.msgRepo.Create(ctx, agentMsg); err != nil {
		return nil, nil, err
	}

	run := &domain.TaskRun{
		ID:           "run_" + uuid.NewString()[:8],
		MessageID:    agentMsg.ID,
		AgentID:      agent.ID,
		A2AContextID: contextID,
		Status:       "submitted",
		StartedAt:    time.Now(),
	}
	if err := s.runRepo.Create(ctx, run); err != nil {
		return nil, nil, err
	}
	return agentMsg, run, nil
}
