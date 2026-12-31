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
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
	"gorm.io/gorm"
)

// moderatorRouteTimeout bounds synchronous LLM routing inside the message-send request path.
const moderatorRouteTimeout = 4 * time.Second

// GroupPolicy controls safety bounds for multi-round group conversations.
type GroupPolicy struct {
	MaxRounds     int `json:"max_rounds"`
	ContextWindow int `json:"context_window"`
	// ContextTokenBudget caps the estimated tokens of the shared group history prompt
	// (default 300000, aligned with the global 300K context baseline).
	ContextTokenBudget int `json:"context_token_budget"`
	// AutoGenerateConclusionCard enables automatic conclusion card generation when a
	// non-canceled round finishes with at least one valid response.
	AutoGenerateConclusionCard bool `json:"auto_generate_conclusion_card,omitempty"`
}

const (
	defaultGroupContextWindow      = 120
	defaultGroupContextTokenBudget = domain.DefaultContextMaxTokens
	// groupHistoryEntryRunes bounds a single speaker turn in the shared history prompt.
	groupHistoryEntryRunes = 16000
	// roundRobinPrepDraftRunes bounds the implicit pre-research draft carried into round-robin.
	roundRobinPrepDraftRunes = 12000
)

func parseGroupPolicy(raw string) GroupPolicy {
	p := GroupPolicy{MaxRounds: 1, ContextWindow: defaultGroupContextWindow, ContextTokenBudget: defaultGroupContextTokenBudget}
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
		p.ContextWindow = defaultGroupContextWindow
	}
	if p.ContextWindow > domain.MaxPageLimit-12 {
		p.ContextWindow = domain.MaxPageLimit - 12
	}
	if p.ContextTokenBudget <= 0 {
		p.ContextTokenBudget = defaultGroupContextTokenBudget
	}
	if p.ContextTokenBudget < domain.MinContextMaxTokens {
		p.ContextTokenBudget = domain.MinContextMaxTokens
	}
	if p.ContextTokenBudget > domain.MaxContextMaxTokens {
		p.ContextTokenBudget = domain.MaxContextMaxTokens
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
	// AutoGenerateConclusionCard toggles automatic conclusion card generation after each round.
	AutoGenerateConclusionCard *bool    `json:"auto_generate_conclusion_card,omitempty"`
	MemberIDs                  []string `json:"member_ids"`
}

// UpdateGroupInput defines editable fields for a direct or group conversation.
type UpdateGroupInput struct {
	Title            *string           `json:"title,omitempty"`
	WorkingDir       *string           `json:"working_dir,omitempty"`
	GroupMode        *domain.GroupMode `json:"group_mode,omitempty"`
	ModeratorAgentID *string           `json:"moderator_agent_id,omitempty"`
	MaxRounds        *int              `json:"max_rounds,omitempty"`
	// AutoGenerateConclusionCard toggles automatic conclusion card generation after each round.
	AutoGenerateConclusionCard *bool    `json:"auto_generate_conclusion_card,omitempty"`
	MemberIDs                  []string `json:"member_ids,omitempty"`
}

func normalizeConversationWorkingDir(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", domain.NewInternalError(fmt.Errorf("无法解析用户主目录: %w", err))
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
			return "", domain.NewValidationError("无效的工作目录路径: %v", err)
		}
		cleaned = abs
	}
	info, err := os.Stat(cleaned)
	if err != nil {
		if os.IsNotExist(err) {
			return "", domain.NewValidationError("本地操作空间目录不存在: %s", cleaned)
		}
		return "", domain.NewValidationError("无法访问目录 %s: %v", cleaned, err)
	}
	if !info.IsDir() {
		return "", domain.NewValidationError("所选路径不是文件夹: %s", cleaned)
	}
	return cleaned, nil
}

// CreateGroupConversation creates a new multi-agent group chat with initial members.
func (s *ChatService) CreateGroupConversation(ctx context.Context, in CreateGroupInput) (*domain.Conversation, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, domain.NewValidationError("group title is required")
	}
	if len(in.MemberIDs) == 0 {
		return nil, domain.NewValidationError("at least one agent member is required")
	}

	mode := in.GroupMode
	if mode == "" {
		mode = domain.GroupModeBroadcast
	}

	uniqueIDs := dedupeStrings(in.MemberIDs)
	agentsByID, err := s.agentSvc.GetByIDs(ctx, uniqueIDs)
	if err != nil {
		return nil, err
	}
	for _, aid := range uniqueIDs {
		if _, ok := agentsByID[aid]; !ok {
			return nil, domain.NewValidationError("invalid member agent %s", aid)
		}
	}

	policy := parseGroupPolicy("")
	if in.MaxRounds > 0 {
		policy.MaxRounds = in.MaxRounds
		if policy.MaxRounds > 5 {
			policy.MaxRounds = 5
		}
	}
	if in.AutoGenerateConclusionCard != nil {
		policy.AutoGenerateConclusionCard = *in.AutoGenerateConclusionCard
	}
	policyBytes, _ := json.Marshal(policy)

	workDir, err := normalizeConversationWorkingDir(in.WorkingDir)
	if err != nil {
		return nil, err
	}

	conv := &domain.Conversation{
		ID:               domain.NewID("conv_"),
		Type:             domain.ConversationTypeGroup,
		Title:            title,
		WorkingDir:       workDir,
		GroupMode:        mode,
		ModeratorAgentID: in.ModeratorAgentID,
		GroupPolicy:      string(policyBytes),
	}

	members := make([]domain.ConversationMember, 0, len(uniqueIDs))
	now := time.Now()
	for idx, aid := range uniqueIDs {
		members = append(members, domain.ConversationMember{
			ID:             domain.NewID("mem_"),
			ConversationID: conv.ID,
			AgentID:        aid,
			A2AContextID:   a2a.NewContextID(),
			SortOrder:      idx,
			JoinedAt:       now,
		})
	}

	// Conversation + member roster are persisted atomically so a failed insert never leaves a
	// group conversation without its members.
	if err := s.convRepo.Transaction(ctx, func(tx *gorm.DB) error {
		txConv := s.convRepo.WithTx(tx)
		if err := txConv.Create(ctx, conv); err != nil {
			return err
		}
		for i := range members {
			if err := txConv.AddMember(ctx, &members[i]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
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
	if in.AutoGenerateConclusionCard != nil {
		p := parseGroupPolicy(conv.GroupPolicy)
		p.AutoGenerateConclusionCard = *in.AutoGenerateConclusionCard
		b, _ := json.Marshal(p)
		conv.GroupPolicy = string(b)
	}
	if in.MemberIDs != nil {
		desired := dedupeStrings(in.MemberIDs)
		existingMap := make(map[string]domain.ConversationMember, len(conv.Members))
		for _, m := range conv.Members {
			existingMap[m.AgentID] = m
		}
		desiredSet := make(map[string]bool, len(desired))
		var added []string
		for _, aid := range desired {
			desiredSet[aid] = true
			if _, ok := existingMap[aid]; !ok {
				added = append(added, aid)
			}
		}
		// Validate newly added agents up front (single batch query) before opening the transaction.
		if len(added) > 0 {
			agentsByID, err := s.agentSvc.GetByIDs(ctx, added)
			if err != nil {
				return nil, err
			}
			for _, aid := range added {
				if _, ok := agentsByID[aid]; !ok {
					return nil, domain.NewValidationError("invalid member agent %s", aid)
				}
			}
		}

		now := time.Now()
		if err := s.convRepo.Transaction(ctx, func(tx *gorm.DB) error {
			txConv := s.convRepo.WithTx(tx)
			if err := txConv.Update(ctx, conv); err != nil {
				return err
			}
			for aid := range existingMap {
				if !desiredSet[aid] {
					if err := txConv.RemoveMember(ctx, conv.ID, aid); err != nil {
						return err
					}
				}
			}
			for idx, aid := range desired {
				if _, ok := existingMap[aid]; ok {
					continue
				}
				m := &domain.ConversationMember{
					ID:             domain.NewID("mem_"),
					ConversationID: conv.ID,
					AgentID:        aid,
					A2AContextID:   a2a.NewContextID(),
					SortOrder:      idx,
					JoinedAt:       now,
				}
				if err := txConv.AddMember(ctx, m); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if s.cache != nil {
			s.cache.InvalidateConversation(conv.ID)
		}
		return s.convRepo.GetByID(ctx, id)
	}

	if err := s.convRepo.Update(ctx, conv); err != nil {
		return nil, err
	}
	return s.convRepo.GetByID(ctx, id)
}

func (s *ChatService) DeleteConversation(ctx context.Context, id string) error {
	_ = s.CancelAllInConversation(ctx, id)
	s.deleteConversationCheckpoints(ctx, id)
	return s.convRepo.Delete(ctx, id)
}

// resolveGroupTargets selects which members should respond based on group_mode and @mentions.
func (s *ChatService) resolveGroupTargets(
	ctx context.Context,
	conv *domain.Conversation,
	text string,
	mentionAgentIDs []string,
) ([]memberTarget, error) {
	memberAgentIDs := make([]string, 0, len(conv.Members))
	for _, m := range conv.Members {
		memberAgentIDs = append(memberAgentIDs, m.AgentID)
	}
	agentsByID, err := s.agentSvc.GetByIDs(ctx, memberAgentIDs)
	if err != nil {
		return nil, err
	}
	allTargets := make([]memberTarget, 0, len(conv.Members))
	for _, m := range conv.Members {
		agent := agentsByID[m.AgentID]
		if agent == nil || agent.Status == domain.AgentStatusDisabled {
			continue
		}
		allTargets = append(allTargets, memberTarget{member: m, agent: agent})
	}
	if len(allTargets) == 0 {
		return nil, domain.NewValidationError("群聊中没有可用的活跃 Agent 成员")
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
			return nil, domain.NewValidationError("当前群聊为「@点名模式」，请在消息中使用 @成员名 指定需要回复的 Agent")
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
		routeConvID := ""
		if conv != nil {
			routeConvID = conv.ID
		}
		// Routing runs inline in the message-send request; bound it with a short timeout so a
		// slow upstream LLM degrades to the deterministic relevance fallback instead of hanging HTTP.
		baseRouteCtx := domain.WithTokenUsageAttribution(ctx, domain.TokenUsageAttribution{
			ConversationID: routeConvID,
			AgentID:        moderatorID,
			Source:         "moderator_route",
		})
		routeCtx, cancelRoute := context.WithTimeout(baseRouteCtx, moderatorRouteTimeout)
		raw, routeErr := s.memorySvc.llm.CompleteOnce(routeCtx, sys, prompt)
		cancelRoute()
		if routeErr == nil && raw != "" {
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

// buildGroupSharedHistory formats the most recent group messages with explicit speaker labels.
// The window is bounded by both the message count (windowSize) and the token budget (tokenBudget,
// default 300K): newest messages are kept first, older ones are dropped once the budget is spent,
// and each single turn is truncated at groupHistoryEntryRunes (16000) runes.
func (s *ChatService) buildGroupSharedHistory(ctx context.Context, conversationID string, excludeMsgID string, windowSize int, tokenBudget int) string {
	if windowSize <= 0 {
		windowSize = defaultGroupContextWindow
	}
	if tokenBudget <= 0 {
		tokenBudget = defaultGroupContextTokenBudget
	}
	if windowSize > domain.MaxPageLimit-12 {
		windowSize = domain.MaxPageLimit - 12
	}
	fetchLimit := windowSize + 12
	if fetchLimit > domain.MaxPageLimit {
		fetchLimit = domain.MaxPageLimit
	}
	page, err := s.ListMessagesPage(ctx, conversationID, MessagePageQuery{
		Limit:  fetchLimit,
		Latest: true,
	})
	if err != nil || page == nil || len(page.Items) == 0 {
		return ""
	}
	msgs := page.Items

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

	// Apply the token budget from newest to oldest so the most recent turns always survive.
	kept := make([]domain.Message, 0, len(filtered))
	keptText := make([]string, 0, len(filtered))
	usedTokens := 0
	for i := len(filtered) - 1; i >= 0; i-- {
		text := extractPartsText(filtered[i].PartsJSON)
		if text == "" {
			continue
		}
		text = truncateRunes(text, groupHistoryEntryRunes)
		cost := int(llm.EstimateTextTokens(text)) + 8
		if usedTokens+cost > tokenBudget && len(kept) > 0 {
			break
		}
		usedTokens += cost
		kept = append(kept, filtered[i])
		keptText = append(keptText, text)
	}
	if len(kept) == 0 {
		return ""
	}
	// Restore chronological order.
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
		keptText[i], keptText[j] = keptText[j], keptText[i]
	}

	senderIDs := make([]string, 0, len(kept))
	for _, m := range kept {
		if m.SenderType == domain.SenderTypeAgent && m.SenderAgentID != nil {
			senderIDs = append(senderIDs, *m.SenderAgentID)
		}
	}
	agentNameCache := map[string]string{}
	if len(senderIDs) > 0 {
		if agentsByID, err := s.agentSvc.GetByIDs(ctx, senderIDs); err == nil {
			for id, a := range agentsByID {
				agentNameCache[id] = a.Name
			}
		}
	}
	var b strings.Builder
	b.WriteString("[群聊共享历史上下文]\n以下是本群最近的讨论记录，请结合其他专家的观点发表你的看法：\n")
	for i, m := range kept {
		speaker := "用户"
		if m.SenderType == domain.SenderTypeAgent && m.SenderAgentID != nil {
			aid := *m.SenderAgentID
			if name, ok := agentNameCache[aid]; ok {
				speaker = name
			} else {
				speaker = aid
			}
		}
		if text := keptText[i]; text != "" {
			b.WriteString(fmt.Sprintf("[%s]: %s\n", speaker, text))
		}
	}
	return b.String()
}

// dispatchGroupConcurrent fans out the user turn to all selected group agents concurrently.
func (s *ChatService) dispatchGroupConcurrent(
	dispatchCtx context.Context,
	conv *domain.Conversation,
	userMsgID string,
	userText string,
	attachments []domain.Attachment,
	sharedHistory string,
	targets []memberTarget,
	refs []AgentRunRef,
	runs []*domain.TaskRun,
	resumeByAgent map[string]*agentResumeOptions,
	moderatorSynthOnResume bool,
) {
	if dispatchCtx == nil {
		dispatchCtx = context.Background()
	}
	// Materialize inline attachment payloads once in the background dispatch stage.
	transportParts, buildErr := s.buildTransportParts(dispatchCtx, userText, attachments)
	if buildErr != nil {
		for i := range targets {
			if opt := resumeByAgent[targets[i].agent.ID]; opt != nil && opt.Checkpoint != nil {
				s.markCheckpointStatus(context.Background(), opt.Checkpoint.ID, domain.CheckpointStatusActive)
			}
			s.finishWithError(conv.ID, targets[i].agent.ID, refs[i].Message, runs[i], buildErr)
		}
		s.publish(conv.ID, domain.StreamEnvelope{
			Event:          "round.done",
			ConversationID: conv.ID,
			Data: map[string]any{
				"responded_count":              0,
				"canceled":                     false,
				"can_generate_conclusion_card": false,
			},
		})
		return
	}
	var (
		wg               sync.WaitGroup
		statusMu         sync.Mutex
		timedOutAgentIDs []string
	)
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t memberTarget) {
			defer wg.Done()
			ref := refs[idx]
			run := runs[idx]
			var resumeOpt *agentResumeOptions
			if resumeByAgent != nil {
				resumeOpt = resumeByAgent[t.agent.ID]
			}

			if dispatchCtx.Err() != nil {
				if resumeOpt != nil && resumeOpt.Checkpoint != nil {
					s.markCheckpointStatus(context.Background(), resumeOpt.Checkpoint.ID, domain.CheckpointStatusActive)
				}
				s.cancelPendingPlaceholder(conv.ID, t.agent.ID, ref.Message, run)
				return
			}

			if len(attachments) > 0 && s.fileSvc != nil {
				if err := s.fileSvc.ValidateAgentInputModes(t.agent, attachments); err != nil {
					if resumeOpt != nil && resumeOpt.Checkpoint != nil {
						s.markCheckpointStatus(context.Background(), resumeOpt.Checkpoint.ID, domain.CheckpointStatusActive)
					}
					s.finishWithError(conv.ID, t.agent.ID, ref.Message, run, err)
					return
				}
			}

			metadata := s.composeAgentMetadata(t.agent.ID, conv.ID, conv.WorkingDir, userText, sharedHistory)
			status := s.runAgentStream(
				dispatchCtx,
				conv.ID,
				t.agent,
				t.member.A2AContextID,
				userMsgID,
				userText,
				ref.Message,
				run,
				transportParts,
				metadata,
				resumeOpt,
			)
			if status == domain.MessageStatusTimedOut {
				statusMu.Lock()
				timedOutAgentIDs = append(timedOutAgentIDs, t.agent.ID)
				statusMu.Unlock()
			}
		}(i, target)
	}

	wg.Wait()

	respondedCount := len(targets)

	// In moderator mode with an explicit designated moderator (e.g. 测试总控 Agent),
	// run a final synthesis turn after all routed specialists finish so the orchestrator
	// consolidates findings and renders a quality gate decision — unless the user canceled
	// or a specialist timed out (in which case synthesis is deferred until "继续" resumes it).
	if dispatchCtx.Err() == nil && conv.GroupMode == domain.GroupModeModerator && conv.ModeratorAgentID != nil && strings.TrimSpace(*conv.ModeratorAgentID) != "" {
		modID := strings.TrimSpace(*conv.ModeratorAgentID)
		alreadySpoke := false
		for _, t := range targets {
			if t.agent.ID == modID {
				alreadySpoke = true
				break
			}
		}
		if !alreadySpoke && len(timedOutAgentIDs) > 0 {
			for _, aid := range timedOutAgentIDs {
				s.updateCheckpointGroupState(context.Background(), conv.ID, aid, domain.GroupResumeState{
					GroupMode:           domain.GroupModeModerator,
					NeedsModeratorSynth: true,
					ModeratorAgentID:    modID,
				})
			}
		} else if !alreadySpoke && (len(resumeByAgent) == 0 || moderatorSynthOnResume) {
			if modAgent, err := s.agentSvc.GetByID(context.Background(), modID); err == nil && modAgent.Status != domain.AgentStatusDisabled {
				modContextID := a2a.NewContextID()
				for _, m := range conv.Members {
					if m.AgentID == modID && m.A2AContextID != "" {
						modContextID = m.A2AContextID
						break
					}
				}
				if dispatchCtx.Err() == nil {
					if modMsg, modRun, err := s.createAgentPlaceholder(context.Background(), conv.ID, modAgent, modContextID, time.Millisecond); err == nil {
						policy := parseGroupPolicy(conv.GroupPolicy)
						freshHistory := s.buildGroupSharedHistory(context.Background(), conv.ID, userMsgID, policy.ContextWindow, policy.ContextTokenBudget)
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
							dispatchCtx,
							conv.ID,
							modAgent,
							modContextID,
							userMsgID,
							userText,
							modMsg,
							modRun,
							[]domain.Part{{Kind: "text", Text: userText}},
							meta,
							nil,
						)
						respondedCount++
					}
				}
			}
		}
	}

	canceled := dispatchCtx.Err() != nil
	canGenerate := !canceled && respondedCount > 0
	s.publish(conv.ID, domain.StreamEnvelope{
		Event:          "round.done",
		ConversationID: conv.ID,
		Data: map[string]any{
			"responded_count":              respondedCount,
			"canceled":                     canceled,
			"can_generate_conclusion_card": canGenerate,
		},
	})
	s.maybeAutoGenerateConclusionCard(conv, respondedCount, canceled)
}

// maxRoundRobinImplicitPreps bounds how many waiting round-robin members pre-process concurrently.
const maxRoundRobinImplicitPreps = 3

// roundRobinPrepHandle tracks an implicit background pre-processing task for a waiting round-robin
// speaker. Nothing produced during implicit prep is published to WebSocket or persisted to the
// visible placeholder message, so the UI continues displaying "等待上一成员回答中" until its turn starts.
type roundRobinPrepHandle struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	text     strings.Builder
	toolLogs []string
	finished bool
}

func (h *roundRobinPrepHandle) collectAndStop() string {
	if h == nil {
		return ""
	}
	if h.cancel != nil {
		h.cancel()
	}
	if h.done != nil {
		select {
		case <-h.done:
		case <-time.After(350 * time.Millisecond):
		}
	}

	h.mu.Lock()
	rawText := strings.TrimSpace(h.text.String())
	finished := h.finished
	toolLogs := make([]string, len(h.toolLogs))
	copy(toolLogs, h.toolLogs)
	h.mu.Unlock()

	if len(toolLogs) == 0 && !finished && len([]rune(rawText)) < 20 {
		return ""
	}
	if len(toolLogs) == 0 && rawText == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("[后台隐式预研成果（仅你本人可见，等待前序成员回答期间已提前处理）]\n")
	if len(toolLogs) > 0 {
		b.WriteString("已提前完成的只读查证记录：\n")
		for _, line := range toolLogs {
			b.WriteString("- " + line + "\n")
		}
		b.WriteString("\n")
	}
	if rawText != "" {
		b.WriteString("提前整理的初步分析与要点草稿：\n")
		b.WriteString(truncateRunes(rawText, roundRobinPrepDraftRunes))
		b.WriteString("\n\n")
	}
	b.WriteString("请直接复用上述已提前完成的调研与要点（无需重复执行已获取的只读查证），并结合上方「群聊共享历史上下文」中前序成员刚刚发表的最新回答进行回应、补充或辩论，直接输出你的正式回答（不要提及“后台预研”等内部机制）。")
	return b.String()
}

func (h *roundRobinPrepHandle) abort() {
	if h == nil {
		return
	}
	if h.cancel != nil {
		h.cancel()
	}
	if h.done != nil {
		select {
		case <-h.done:
		case <-time.After(350 * time.Millisecond):
		}
	}
}

func (s *ChatService) startRoundRobinImplicitPrep(
	dispatchCtx context.Context,
	conv *domain.Conversation,
	userMsgID string,
	userText string,
	attachments []domain.Attachment,
	transportParts []domain.Part,
	roundBaseHistory string,
	target memberTarget,
	sem chan struct{},
) *roundRobinPrepHandle {
	if dispatchCtx == nil || dispatchCtx.Err() != nil || target.agent == nil {
		return nil
	}
	// Only pre-process hosted agents silently; external remote A2A agents may have external billing
	// or stateful remote sessions and do not recognize our internal implicit_prep hint.
	if target.agent.Type != domain.AgentTypeHosted || target.agent.Status == domain.AgentStatusDisabled {
		return nil
	}
	// Agents without any enabled tool groups gain nothing from implicit pre-research (it would
	// just double their token bill); skip it and let them answer in their turn.
	if target.agent.HarnessConfig == nil || !target.agent.HarnessConfig.Enabled || len(target.agent.HarnessConfig.ToolGroups) == 0 {
		return nil
	}
	if len(attachments) > 0 && s.fileSvc != nil {
		if err := s.fileSvc.ValidateAgentInputModes(target.agent, attachments); err != nil {
			return nil
		}
	}

	timeout := s.EffectiveAgentWaitTimeout(dispatchCtx)
	prepCtx, prepCancel := context.WithTimeout(dispatchCtx, timeout)
	handle := &roundRobinPrepHandle{
		cancel: prepCancel,
		done:   make(chan struct{}),
	}

	go func() {
		defer close(handle.done)
		defer prepCancel()

		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-prepCtx.Done():
			return
		}

		meta := s.composeAgentMetadata(target.agent.ID, conv.ID, conv.WorkingDir, userText, roundBaseHistory)
		if meta == nil {
			meta = map[string]any{}
		}
		meta["conversation_id"] = conv.ID
		meta["user_message_id"] = userMsgID
		meta["implicit_prep"] = true

		authHeader := s.agentSvc.DecryptAuthHeader(target.agent)
		stream, err := s.client.SendStreamingMessage(prepCtx, target.agent, authHeader, a2a.NewContextID(), transportParts, meta)
		if err != nil {
			return
		}

		for {
			select {
			case <-prepCtx.Done():
				return
			case ev, ok := <-stream:
				if !ok {
					handle.mu.Lock()
					handle.finished = true
					handle.mu.Unlock()
					return
				}
				if ev.Err != nil {
					return
				}
				if ev.Delta != "" {
					handle.mu.Lock()
					handle.text.WriteString(ev.Delta)
					handle.mu.Unlock()
				}
				for _, dp := range ev.DataParts {
					kind, _ := dp["kind"].(string)
					if kind != "harness_event" {
						continue
					}
					status, _ := dp["status"].(string)
					if status != "completed" {
						continue
					}
					toolName, _ := dp["tool_name"].(string)
					summary, _ := dp["summary"].(string)
					output, _ := dp["output"].(string)
					entry := toolName
					if strings.TrimSpace(summary) != "" {
						entry = fmt.Sprintf("%s(%s)", toolName, truncateRunes(strings.TrimSpace(summary), 80))
					}
					if trimmedOut := strings.TrimSpace(output); trimmedOut != "" {
						entry += ": " + truncateRunes(strings.ReplaceAll(trimmedOut, "\n", " "), 240)
					}
					handle.mu.Lock()
					if len(handle.toolLogs) < 12 {
						handle.toolLogs = append(handle.toolLogs, entry)
					}
					handle.mu.Unlock()
				}
			}
		}
	}()

	return handle
}

// dispatchGroupRoundRobin runs experts sequentially across up to max_rounds (clamped <= 5),
// refreshing shared history after every expert so subsequent speakers react to earlier ones.
// Waiting members implicitly pre-process the task in the background while their loading UI
// remains in the pending ("等待上一成员回答中") state until their turn begins.
// If any speaker hits the wait timeout, the remaining speakers/rounds are persisted onto its
// breakpoint checkpoint so inputting "继续" resumes the speaker and then continues the queue.
func (s *ChatService) dispatchGroupRoundRobin(
	dispatchCtx context.Context,
	conv *domain.Conversation,
	userMsgID string,
	userText string,
	attachments []domain.Attachment,
	targets []memberTarget,
	refs []AgentRunRef,
	runs []*domain.TaskRun,
	resumeByAgent map[string]*agentResumeOptions,
	rrResumeState *domain.GroupResumeState,
	memberTargetsByID map[string]memberTarget,
) {
	if dispatchCtx == nil {
		dispatchCtx = context.Background()
	}
	policy := parseGroupPolicy(conv.GroupPolicy)
	startRound := 0
	maxRounds := policy.MaxRounds
	allRoundTargets := targets
	if rrResumeState != nil {
		if rrResumeState.CurrentRound >= 0 {
			startRound = rrResumeState.CurrentRound
		}
		if rrResumeState.MaxRounds > 0 {
			maxRounds = rrResumeState.MaxRounds
		}
		if len(rrResumeState.AllSpeakerIDs) > 0 && len(memberTargetsByID) > 0 {
			rebuilt := make([]memberTarget, 0, len(rrResumeState.AllSpeakerIDs))
			for _, id := range rrResumeState.AllSpeakerIDs {
				if mt, ok := memberTargetsByID[id]; ok && mt.agent != nil && mt.agent.Status != domain.AgentStatusDisabled {
					rebuilt = append(rebuilt, mt)
				}
			}
			if len(rebuilt) > 0 {
				allRoundTargets = rebuilt
			}
		}
	}
	allSpeakerIDs := make([]string, 0, len(allRoundTargets))
	for _, mt := range allRoundTargets {
		allSpeakerIDs = append(allSpeakerIDs, mt.agent.ID)
	}

	responded := 0
	transportParts, buildErr := s.buildTransportParts(dispatchCtx, userText, attachments)
	if buildErr != nil {
		for i := range targets {
			if opt := resumeByAgent[targets[i].agent.ID]; opt != nil && opt.Checkpoint != nil {
				s.markCheckpointStatus(context.Background(), opt.Checkpoint.ID, domain.CheckpointStatusActive)
			}
			s.cancelPendingPlaceholder(conv.ID, targets[i].agent.ID, refs[i].Message, runs[i])
		}
		s.publish(conv.ID, domain.StreamEnvelope{
			Event:          "round.done",
			ConversationID: conv.ID,
			Data: map[string]any{
				"responded_count":              0,
				"canceled":                     false,
				"can_generate_conclusion_card": false,
			},
		})
		return
	}

	prepSem := make(chan struct{}, maxRoundRobinImplicitPreps)

roundLoop:
	for round := startRound; round < maxRounds; round++ {
		roundTargets := allRoundTargets
		if round == startRound {
			roundTargets = targets
		}
		if dispatchCtx.Err() != nil {
			if round == startRound {
				for rem := 0; rem < len(roundTargets); rem++ {
					s.cancelPendingPlaceholder(conv.ID, roundTargets[rem].agent.ID, refs[rem].Message, runs[rem])
				}
			}
			break roundLoop
		}

		// Prepare placeholders for this round. Initial round placeholders were created atomically in SendMessage;
		// subsequent rounds create their placeholders at the start of the round with waiting members marked pending.
		roundMsgs := make([]*domain.Message, len(roundTargets))
		roundRuns := make([]*domain.TaskRun, len(roundTargets))
		if round == startRound {
			for i := range roundTargets {
				roundMsgs[i] = refs[i].Message
				roundRuns[i] = runs[i]
			}
		} else {
			for i, t := range roundTargets {
				msg, run, err := s.createAgentPlaceholder(context.Background(), conv.ID, t.agent, t.member.A2AContextID, time.Duration(i+1)*time.Millisecond)
				if err != nil {
					continue
				}
				if i > 0 {
					msg.Status = domain.MessageStatusPending
					_ = s.msgRepo.UpdateStatus(context.Background(), msg.ID, domain.MessageStatusPending, "", "")
					s.publish(conv.ID, domain.StreamEnvelope{
						Event:          "message.status",
						ConversationID: conv.ID,
						MessageID:      msg.ID,
						AgentID:        t.agent.ID,
						TaskRunID:      run.ID,
						Data:           map[string]any{"status": string(domain.MessageStatusPending)},
					})
				}
				roundMsgs[i] = msg
				roundRuns[i] = run
			}
		}

		// Launch implicit background pre-processing for waiting speakers (idx >= 1) while speaker 0
		// begins visibly answering. No events are emitted to the UI during implicit prep.
		roundBaseHistory := s.buildGroupSharedHistory(context.Background(), conv.ID, userMsgID, policy.ContextWindow, policy.ContextTokenBudget)
		prepHandles := make([]*roundRobinPrepHandle, len(roundTargets))
		for i := 1; i < len(roundTargets); i++ {
			if roundMsgs[i] == nil {
				continue
			}
			prepHandles[i] = s.startRoundRobinImplicitPrep(
				dispatchCtx,
				conv,
				userMsgID,
				userText,
				attachments,
				transportParts,
				roundBaseHistory,
				roundTargets[i],
				prepSem,
			)
		}

		abortRemainingPreps := func(fromIdx int) {
			for j := fromIdx; j < len(prepHandles); j++ {
				if prepHandles[j] != nil {
					prepHandles[j].abort()
					prepHandles[j] = nil
				}
			}
		}

		for idx, t := range roundTargets {
			if dispatchCtx.Err() != nil {
				abortRemainingPreps(idx)
				for rem := idx; rem < len(roundTargets); rem++ {
					if roundMsgs[rem] != nil {
						s.cancelPendingPlaceholder(conv.ID, roundTargets[rem].agent.ID, roundMsgs[rem], roundRuns[rem])
					}
				}
				break roundLoop
			}

			agentMsg := roundMsgs[idx]
			run := roundRuns[idx]
			if agentMsg == nil || run == nil {
				continue
			}

			var prepNote string
			if prepHandles[idx] != nil {
				prepNote = prepHandles[idx].collectAndStop()
				prepHandles[idx] = nil
			}

			var resumeOpt *agentResumeOptions
			if round == startRound && resumeByAgent != nil {
				resumeOpt = resumeByAgent[t.agent.ID]
			}

			if len(attachments) > 0 && s.fileSvc != nil {
				if err := s.fileSvc.ValidateAgentInputModes(t.agent, attachments); err != nil {
					if resumeOpt != nil && resumeOpt.Checkpoint != nil {
						s.markCheckpointStatus(context.Background(), resumeOpt.Checkpoint.ID, domain.CheckpointStatusActive)
					}
					s.finishWithError(conv.ID, t.agent.ID, agentMsg, run, err)
					continue
				}
			}

			// Rebuild shared history before EACH speaker so they see the immediately preceding speaker's output.
			freshHistory := s.buildGroupSharedHistory(context.Background(), conv.ID, userMsgID, policy.ContextWindow, policy.ContextTokenBudget)
			combinedContext := freshHistory
			if prepNote != "" {
				if combinedContext != "" {
					combinedContext = combinedContext + "\n\n" + prepNote
				} else {
					combinedContext = prepNote
				}
			}
			metadata := s.composeAgentMetadata(t.agent.ID, conv.ID, conv.WorkingDir, userText, combinedContext)

			status := s.runAgentStream(
				dispatchCtx,
				conv.ID,
				t.agent,
				t.member.A2AContextID,
				userMsgID,
				userText,
				agentMsg,
				run,
				transportParts,
				metadata,
				resumeOpt,
			)
			responded++

			if status == domain.MessageStatusTimedOut {
				// Pause remaining speakers/rounds and store continuation plan on this speaker's checkpoint.
				abortRemainingPreps(idx + 1)
				remIDs := make([]string, 0, len(roundTargets)-idx-1)
				for rem := idx + 1; rem < len(roundTargets); rem++ {
					remIDs = append(remIDs, roundTargets[rem].agent.ID)
					if roundMsgs[rem] != nil {
						s.cancelPendingPlaceholder(conv.ID, roundTargets[rem].agent.ID, roundMsgs[rem], roundRuns[rem])
					}
				}
				if len(remIDs) > 0 || round+1 < maxRounds {
					s.updateCheckpointGroupState(context.Background(), conv.ID, t.agent.ID, domain.GroupResumeState{
						GroupMode:           domain.GroupModeRoundRobin,
						RemainingSpeakerIDs: remIDs,
						CurrentRound:        round,
						MaxRounds:           maxRounds,
						AllSpeakerIDs:       allSpeakerIDs,
					})
				}
				break roundLoop
			}

			if dispatchCtx.Err() != nil {
				abortRemainingPreps(idx + 1)
				for rem := idx + 1; rem < len(roundTargets); rem++ {
					if roundMsgs[rem] != nil {
						s.cancelPendingPlaceholder(conv.ID, roundTargets[rem].agent.ID, roundMsgs[rem], roundRuns[rem])
					}
				}
				break roundLoop
			}
		}

		abortRemainingPreps(0)
	}

	canceledFinal := dispatchCtx.Err() != nil
	canGenerateFinal := !canceledFinal && responded > 0
	s.publish(conv.ID, domain.StreamEnvelope{
		Event:          "round.done",
		ConversationID: conv.ID,
		Data: map[string]any{
			"responded_count":              responded,
			"rounds":                       maxRounds,
			"canceled":                     canceledFinal,
			"can_generate_conclusion_card": canGenerateFinal,
		},
	})
	s.maybeAutoGenerateConclusionCard(conv, responded, canceledFinal)
}

// maybeAutoGenerateConclusionCard triggers asynchronous conclusion card generation after a
// non-canceled round with valid responses, when enabled by group policy or global settings.
func (s *ChatService) maybeAutoGenerateConclusionCard(conv *domain.Conversation, responded int, canceled bool) {
	if conv == nil || canceled || responded <= 0 {
		return
	}
	s.mu.Lock()
	svc := s.conclusionCardSvc
	settingRepo := s.settingRepo
	s.mu.Unlock()
	if svc == nil {
		return
	}
	enabled := parseGroupPolicy(conv.GroupPolicy).AutoGenerateConclusionCard
	if !enabled && settingRepo != nil {
		if kv, err := settingRepo.GetAll(context.Background()); err == nil {
			v := strings.ToLower(strings.TrimSpace(kv["auto_generate_conclusion_card"]))
			enabled = v == "true" || v == "1"
		}
	}
	if !enabled {
		return
	}
	go func(convID string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		_, _ = svc.Generate(ctx, convID, GenerateConclusionCardInput{Scope: "latest_round", Async: true})
	}(conv.ID)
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

// buildAgentPlaceholder constructs an in-memory agent placeholder message and its task run
// (without persisting them) so callers can persist both inside a transaction.
func buildAgentPlaceholder(conversationID string, agent *domain.Agent, contextID string, offset time.Duration) (*domain.Message, *domain.TaskRun) {
	emptyPartsJSON, _ := json.Marshal([]domain.Part{{Kind: "text", Text: ""}})
	agentIDCopy := agent.ID
	now := time.Now()
	agentMsg := &domain.Message{
		ID:             domain.NewID("msg_"),
		ConversationID: conversationID,
		SenderType:     domain.SenderTypeAgent,
		SenderAgentID:  &agentIDCopy,
		PartsJSON:      string(emptyPartsJSON),
		Status:         domain.MessageStatusStreaming,
		CreatedAt:      now.Add(offset),
	}
	run := &domain.TaskRun{
		ID:           domain.NewID("run_"),
		MessageID:    agentMsg.ID,
		AgentID:      agent.ID,
		A2AContextID: contextID,
		Status:       "submitted",
		StartedAt:    now,
	}
	return agentMsg, run
}

func (s *ChatService) createAgentPlaceholder(ctx context.Context, conversationID string, agent *domain.Agent, contextID string, offset time.Duration) (*domain.Message, *domain.TaskRun, error) {
	agentMsg, run := buildAgentPlaceholder(conversationID, agent, contextID, offset)
	if err := s.msgRepo.Create(ctx, agentMsg); err != nil {
		return nil, nil, err
	}
	if err := s.runRepo.Create(ctx, run); err != nil {
		return nil, nil, err
	}
	return agentMsg, run, nil
}
