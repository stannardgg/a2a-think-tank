package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
	"gorm.io/gorm"
	"strings"
	"time"
)

// BranchConversationInput configures creating a new conversation branched from a specific message.
type BranchConversationInput struct {
	MessageID     string `json:"message_id"`
	TargetAgentID string `json:"target_agent_id,omitempty"`
}

// BranchConversation creates a new direct conversation containing all messages from the source
// conversation up to and including in.MessageID. When branching from a group chat, it opens a
// 1-on-1 direct conversation with the message's agent (or requested TargetAgentID / moderator).
func (s *ChatService) BranchConversation(ctx context.Context, conversationID string, in BranchConversationInput) (*domain.Conversation, error) {
	msgID := strings.TrimSpace(in.MessageID)
	if msgID == "" {
		return nil, domain.NewValidationError("message_id is required")
	}

	sourceConv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}

	targetMsg, err := s.msgRepo.GetByID(ctx, msgID)
	if err != nil {
		return nil, err
	}
	if targetMsg.ConversationID != conversationID {
		return nil, repository.ErrNotFound
	}

	// Resolve target agent for the new direct conversation.
	targetAgentID := strings.TrimSpace(in.TargetAgentID)
	if targetAgentID == "" && targetMsg.SenderAgentID != nil && strings.TrimSpace(*targetMsg.SenderAgentID) != "" {
		targetAgentID = strings.TrimSpace(*targetMsg.SenderAgentID)
	}
	if targetAgentID == "" && sourceConv.ModeratorAgentID != nil && strings.TrimSpace(*sourceConv.ModeratorAgentID) != "" {
		targetAgentID = strings.TrimSpace(*sourceConv.ModeratorAgentID)
	}
	if targetAgentID == "" && len(sourceConv.Members) > 0 {
		targetAgentID = sourceConv.Members[0].AgentID
	}
	if targetAgentID == "" {
		return nil, domain.NewValidationError("cannot determine target agent for branch")
	}

	agent, err := s.agentSvc.GetByID(ctx, targetAgentID)
	if err != nil {
		return nil, err
	}

	// Load all source messages up to and including targetMsg by paging backwards from the target,
	// so conversations longer than a single page (>200 messages) never lose intermediate context.
	prefix, err := s.loadMessagesUpTo(ctx, conversationID, targetMsg)
	if err != nil {
		return nil, err
	}

	title := agent.Name + " · 分支"
	if sourceConv.Type == domain.ConversationTypeGroup {
		title = fmt.Sprintf("%s · 来自「%s」", agent.Name, sourceConv.Title)
	}

	newConv := &domain.Conversation{
		ID:                   domain.NewID("conv_"),
		Type:                 domain.ConversationTypeDirect,
		Title:                title,
		WorkingDir:           sourceConv.WorkingDir,
		GroupMode:            domain.GroupModeBroadcast,
		ParentConversationID: &sourceConv.ID,
	}
	member := &domain.ConversationMember{
		ID:             domain.NewID("mem_"),
		ConversationID: newConv.ID,
		AgentID:        agent.ID,
		A2AContextID:   a2a.NewContextID(),
		SortOrder:      0,
		JoinedAt:       time.Now(),
	}

	baseTime := time.Now().Add(-time.Duration(len(prefix)) * time.Millisecond)
	clonedMsgs := make([]*domain.Message, 0, len(prefix))
	for i, src := range prefix {
		status := src.Status
		if status == domain.MessageStatusStreaming || status == domain.MessageStatusPending {
			status = domain.MessageStatusCompleted
		}
		clonedMsgs = append(clonedMsgs, &domain.Message{
			ID:             domain.NewID("msg_"),
			ConversationID: newConv.ID,
			SenderType:     src.SenderType,
			SenderAgentID:  src.SenderAgentID,
			PartsJSON:      src.PartsJSON,
			Status:         status,
			ErrorMessage:   src.ErrorMessage,
			CreatedAt:      baseTime.Add(time.Duration(i) * time.Millisecond),
		})
	}

	if err := s.convRepo.Transaction(ctx, func(tx *gorm.DB) error {
		txConv := s.convRepo.WithTx(tx)
		txMsg := s.msgRepo.WithTx(tx)
		if err := txConv.Create(ctx, newConv); err != nil {
			return err
		}
		if err := txConv.AddMember(ctx, member); err != nil {
			return err
		}
		for _, cloned := range clonedMsgs {
			if err := txMsg.Create(ctx, cloned); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return s.convRepo.GetByID(ctx, newConv.ID)
}

// loadMessagesUpTo returns every message in conversationID up to and including target, in ascending order.
// It pages backwards with cursor pagination so arbitrarily long conversations are reconstructed fully.
func (s *ChatService) loadMessagesUpTo(ctx context.Context, conversationID string, target *domain.Message) ([]domain.Message, error) {
	if target == nil {
		return nil, domain.NewValidationError("target message is required")
	}
	all := []domain.Message{*target}
	cursor := target.ID
	for {
		older, hasMore, err := s.msgRepo.ListBeforeMessage(ctx, conversationID, cursor, domain.MaxPageLimit)
		if err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				break
			}
			return nil, err
		}
		if len(older) == 0 {
			break
		}
		all = append(older, all...)
		cursor = older[0].ID
		if !hasMore {
			break
		}
	}
	return all, nil
}

func (s *ChatService) ListConversations(ctx context.Context) ([]domain.Conversation, error) {
	return s.convRepo.List(ctx)
}

// EnsureConversationExists verifies that the given conversation exists in cache or storage.
func (s *ChatService) EnsureConversationExists(ctx context.Context, conversationID string) error {
	if strings.TrimSpace(conversationID) == "" {
		return repository.ErrNotFound
	}
	if s.cache != nil {
		if _, ok := s.cache.GetConversation(conversationID); ok {
			return nil
		}
	}
	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return err
	}
	if s.cache != nil {
		s.cache.PutConversation(conv)
	}
	return nil
}

func (s *ChatService) warmConversationCache(ctx context.Context, conversationID string) (*domain.Conversation, error) {
	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if s.cache == nil {
		return conv, nil
	}
	tail, hasOlder, err := s.msgRepo.ListTailForCache(ctx, conversationID, s.cache.MaxTailMessages())
	if err != nil {
		return nil, err
	}
	total := int64(len(tail))
	if hasOlder {
		if cnt, cntErr := s.msgRepo.CountByConversation(ctx, conversationID); cntErr == nil {
			total = cnt
		}
	}
	s.cache.PopulateTail(conv, tail, total, hasOlder)
	return conv, nil
}

// ListMessagesPage serves paginated conversation history backed by the in-memory ConversationCache
// with live in-flight streaming overlay so readers never stall on SQLite writes during agent execution.
func (s *ChatService) ListMessagesPage(ctx context.Context, conversationID string, q MessagePageQuery) (*MessagePage, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, repository.ErrNotFound
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}

	aroundID := strings.TrimSpace(q.AroundMessageID)
	beforeID := strings.TrimSpace(q.BeforeID)
	afterID := strings.TrimSpace(q.AfterID)

	// 1. Around-message window
	if aroundID != "" {
		if s.cache != nil {
			if page, ok := s.cache.GetAroundWindow(conversationID, aroundID, limit); ok {
				return page, nil
			}
			s.cache.RecordMiss()
		}
		if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
			return nil, err
		}
		msgs, hasMoreBefore, hasMoreAfter, err := s.msgRepo.ListAroundMessageWindow(ctx, conversationID, aroundID, limit)
		if err != nil {
			return nil, err
		}
		total, _ := s.msgRepo.CountByConversation(ctx, conversationID)
		if s.cache != nil {
			msgs = s.cache.OverlayInFlight(msgs)
		}
		return buildPage(msgs, total, hasMoreBefore, hasMoreAfter, false), nil
	}

	// 2. Cursor: strictly older messages before `before_id`
	if beforeID != "" {
		if s.cache != nil {
			if page, ok := s.cache.GetBeforeWindow(conversationID, beforeID, limit); ok {
				return page, nil
			}
			s.cache.RecordMiss()
		}
		if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
			return nil, err
		}
		msgs, hasMoreBefore, err := s.msgRepo.ListBeforeMessage(ctx, conversationID, beforeID, limit)
		if err != nil {
			return nil, err
		}
		total, _ := s.msgRepo.CountByConversation(ctx, conversationID)
		if s.cache != nil {
			msgs = s.cache.OverlayInFlight(msgs)
		}
		return buildPage(msgs, total, hasMoreBefore, true, false), nil
	}

	// 3. Cursor: strictly newer messages after `after_id`
	if afterID != "" {
		if s.cache != nil {
			if page, ok := s.cache.GetAfterWindow(conversationID, afterID, limit); ok {
				return page, nil
			}
			s.cache.RecordMiss()
		}
		if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
			return nil, err
		}
		msgs, hasMoreAfter, err := s.msgRepo.ListAfterMessage(ctx, conversationID, afterID, limit)
		if err != nil {
			return nil, err
		}
		total, _ := s.msgRepo.CountByConversation(ctx, conversationID)
		if s.cache != nil {
			msgs = s.cache.OverlayInFlight(msgs)
		}
		return buildPage(msgs, total, true, hasMoreAfter, false), nil
	}

	// 4. Latest tail window (preferred for smooth initial session opening)
	if q.Latest {
		if s.cache != nil {
			if page, ok := s.cache.GetLatestWindow(conversationID, limit); ok {
				return page, nil
			}
			s.cache.RecordMiss()
			if _, err := s.warmConversationCache(ctx, conversationID); err != nil {
				return nil, err
			}
			if page, ok := s.cache.GetLatestWindow(conversationID, limit); ok {
				page.CacheHit = false
				return page, nil
			}
		}
		if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
			return nil, err
		}
		msgs, hasMoreBefore, err := s.msgRepo.ListLatestByConversation(ctx, conversationID, limit)
		if err != nil {
			return nil, err
		}
		total, _ := s.msgRepo.CountByConversation(ctx, conversationID)
		if s.cache != nil {
			msgs = s.cache.OverlayInFlight(msgs)
		}
		return buildPage(msgs, total, hasMoreBefore, false, false), nil
	}

	// 5. Legacy ascending offset pagination (preserved for backwards compatibility)
	if s.cache != nil {
		if page, ok := s.cache.GetOffsetWindow(conversationID, limit, offset); ok {
			return page, nil
		}
		s.cache.RecordMiss()
		// Only warm the tail once: if the tail is already loaded but offset pagination falls
		// outside it, re-warming would just churn the cache on every poll. Go straight to SQLite.
		if !s.cache.HasTailLoaded(conversationID) {
			if _, err := s.warmConversationCache(ctx, conversationID); err != nil {
				return nil, err
			}
			if page, ok := s.cache.GetOffsetWindow(conversationID, limit, offset); ok {
				page.CacheHit = false
				return page, nil
			}
		}
	}
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return nil, err
	}
	msgs, err := s.msgRepo.ListByConversation(ctx, conversationID, limit, offset)
	if err != nil {
		return nil, err
	}
	total, _ := s.msgRepo.CountByConversation(ctx, conversationID)
	if s.cache != nil {
		msgs = s.cache.OverlayInFlight(msgs)
	}
	hasMoreBefore := offset > 0
	hasMoreAfter := int64(offset+len(msgs)) < total
	return buildPage(msgs, total, hasMoreBefore, hasMoreAfter, false), nil
}

func (s *ChatService) ListMessages(ctx context.Context, conversationID string, limit, offset int) ([]domain.Message, error) {
	page, err := s.ListMessagesPage(ctx, conversationID, MessagePageQuery{
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

func (s *ChatService) ListMessagesAround(ctx context.Context, conversationID, aroundMessageID string, limit int) ([]domain.Message, error) {
	page, err := s.ListMessagesPage(ctx, conversationID, MessagePageQuery{
		Limit:           limit,
		AroundMessageID: aroundMessageID,
	})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// LoadDirectContextHistory hydrates recent persisted dialogue turns for a hosted direct agent
// when its in-memory context cache is cold (e.g., after an app restart).
func (s *ChatService) LoadDirectContextHistory(ctx context.Context, conversationID, excludeMessageID string, maxMessages int) ([]domain.LLMMessage, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, nil
	}
	if maxMessages <= 0 {
		maxMessages = 40
	}
	var conv *domain.Conversation
	if s.cache != nil {
		if cached, ok := s.cache.GetConversation(conversationID); ok {
			conv = cached
		}
	}
	if conv == nil {
		var err error
		conv, err = s.convRepo.GetByID(ctx, conversationID)
		if err != nil {
			return nil, err
		}
	}
	if conv.Type != domain.ConversationTypeDirect {
		return nil, nil
	}

	page, err := s.ListMessagesPage(ctx, conversationID, MessagePageQuery{
		Limit:  min(domain.MaxPageLimit, maxMessages+6),
		Latest: true,
	})
	if err != nil || len(page.Items) == 0 {
		return nil, err
	}

	msgs := page.Items
	if conv.SummaryUptoMsgID != nil && *conv.SummaryUptoMsgID != "" {
		for i, m := range msgs {
			if m.ID == *conv.SummaryUptoMsgID {
				msgs = msgs[i+1:]
				break
			}
		}
	}

	out := make([]domain.LLMMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.ID == excludeMessageID ||
			m.Status == domain.MessageStatusStreaming ||
			m.Status == domain.MessageStatusPending ||
			m.Status == domain.MessageStatusFailed {
			continue
		}
		text := strings.TrimSpace(extractPartsText(m.PartsJSON))
		if text == "" {
			continue
		}
		role := "user"
		if m.SenderType == domain.SenderTypeAgent {
			role = "assistant"
		} else if m.SenderType == domain.SenderTypeSystem {
			role = "system"
		}
		out = append(out, domain.LLMMessage{
			Role:  role,
			Parts: []domain.Part{{Kind: "text", Text: text}},
		})
	}
	if len(out) > maxMessages {
		out = out[len(out)-maxMessages:]
	}
	return out, nil
}

// BuildConversationContext rebuilds the complete hosted-agent prompt context from SQLite:
// the conversation's persisted RollingSummary followed by messages after SummaryUptoMsgID.
// This is the single source of truth for hosted execution (no in-process transcript).
func (s *ChatService) BuildConversationContext(ctx context.Context, conversationID, excludeMessageID string, maxMessages int) ([]domain.LLMMessage, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, nil
	}
	if maxMessages <= 0 {
		maxMessages = 40
	}
	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if conv.Type != domain.ConversationTypeDirect {
		return nil, nil
	}

	watermark := ""
	if conv.SummaryUptoMsgID != nil {
		watermark = strings.TrimSpace(*conv.SummaryUptoMsgID)
	}
	windowSize := maxMessages + 10
	if windowSize > domain.MaxPageLimit {
		windowSize = domain.MaxPageLimit
	}

	// Prefer the newest window (served from the conversation cache when warm) so long
	// conversations never hand the model the oldest 200 messages after the watermark.
	var window []domain.Message
	if s.cache != nil {
		if page, ok := s.cache.GetLatestWindow(conversationID, windowSize); ok && page != nil {
			window = page.Items
		} else if _, err := s.warmConversationCache(ctx, conversationID); err == nil {
			if page, ok := s.cache.GetLatestWindow(conversationID, windowSize); ok && page != nil {
				window = page.Items
			}
		}
	}
	if window == nil {
		latest, _, latestErr := s.msgRepo.ListLatestByConversation(ctx, conversationID, windowSize)
		if latestErr != nil {
			return nil, latestErr
		}
		window = latest
	}

	var msgs []domain.Message
	if watermark != "" {
		idx := -1
		for i := range window {
			if window[i].ID == watermark {
				idx = i
				break
			}
		}
		if idx >= 0 {
			msgs = window[idx+1:]
		} else {
			// Watermark fell out of the latest window: fall back to the post-watermark query,
			// keeping only the newest maxMessages entries if it spans more than one page.
			after, _, afterErr := s.msgRepo.ListAfterMessage(ctx, conversationID, watermark, domain.MaxPageLimit)
			if afterErr != nil && !errors.Is(afterErr, repository.ErrNotFound) {
				return nil, afterErr
			}
			if len(after) > windowSize {
				after = after[len(after)-windowSize:]
			}
			msgs = after
		}
	} else {
		msgs = window
	}

	out := make([]domain.LLMMessage, 0, len(msgs)+1)
	if summary := strings.TrimSpace(conv.RollingSummary); summary != "" {
		out = append(out, domain.LLMMessage{
			Role:  "system",
			Parts: []domain.Part{{Kind: "text", Text: "[早期对话摘要]\n" + summary}},
		})
	}
	kept := 0
	for _, m := range msgs {
		if m.ID == excludeMessageID ||
			m.Status == domain.MessageStatusStreaming ||
			m.Status == domain.MessageStatusPending ||
			m.Status == domain.MessageStatusFailed {
			continue
		}
		text := strings.TrimSpace(extractPartsText(m.PartsJSON))
		if text == "" {
			continue
		}
		role := "user"
		if m.SenderType == domain.SenderTypeAgent {
			role = "assistant"
		} else if m.SenderType == domain.SenderTypeSystem {
			role = "system"
		}
		out = append(out, domain.LLMMessage{
			Role:  role,
			Parts: []domain.Part{{Kind: "text", Text: text}},
		})
		kept++
	}
	// Trim oldest non-summary messages to maxMessages while preserving the leading summary.
	if kept > maxMessages {
		start := len(out) - maxMessages
		if len(out) > 0 && out[0].Role == "system" && strings.HasPrefix(out[0].Parts[0].Text, "[早期对话摘要]") {
			trimmed := make([]domain.LLMMessage, 0, maxMessages+1)
			trimmed = append(trimmed, out[0])
			trimmed = append(trimmed, out[start:]...)
			out = trimmed
		} else {
			out = out[start:]
		}
	}
	return out, nil
}

func (s *ChatService) SearchMessages(ctx context.Context, query string, conversationID string, limit, offset int) ([]domain.MessageSearchHit, int64, error) {
	if convID := strings.TrimSpace(conversationID); convID != "" {
		if err := s.EnsureConversationExists(ctx, convID); err != nil {
			return nil, 0, err
		}
	}
	return s.msgRepo.Search(ctx, query, conversationID, limit, offset)
}

func (s *ChatService) ListTaskRuns(ctx context.Context, conversationID string, limit int) ([]domain.TaskRun, error) {
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return nil, err
	}
	return s.runRepo.ListByConversation(ctx, conversationID, limit)
}

// ClearConversationContext clears all persisted messages, FTS entries, task runs, and rolling summary
// for a conversation while preserving the conversation and its members, and rotates each member's
// A2A context ID so subsequent turns start from a completely clean context.
func (s *ChatService) ClearConversationContext(ctx context.Context, conversationID string) (*domain.Conversation, error) {
	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}

	// Stop any active agent streams / group dispatches before clearing persisted messages.
	_ = s.CancelAllInConversation(ctx, conversationID)

	var deletedCount int64
	if err := s.convRepo.Transaction(ctx, func(tx *gorm.DB) error {
		txConv := s.convRepo.WithTx(tx)
		txMsg := s.msgRepo.WithTx(tx)
		txRun := s.runRepo.WithTx(tx)

		// Detach message-bound attachments so GC can reclaim them safely without dangling references.
		if err := tx.Model(&domain.Attachment{}).
			Where("message_id IN (SELECT id FROM messages WHERE conversation_id = ?)", conversationID).
			Update("message_id", nil).Error; err != nil {
			return err
		}
		if err := txRun.DeleteByConversation(ctx, conversationID); err != nil {
			return err
		}
		n, err := txMsg.DeleteByConversation(ctx, conversationID)
		if err != nil {
			return err
		}
		deletedCount = n

		conv.RollingSummary = ""
		conv.SummaryUptoMsgID = nil
		conv.UpdatedAt = time.Now()
		if err := txConv.Update(ctx, conv); err != nil {
			return err
		}
		for _, member := range conv.Members {
			if err := txConv.UpdateMemberContextID(ctx, member.ID, a2a.NewContextID()); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}

	if s.cache != nil {
		s.cache.InvalidateConversation(conversationID)
	}
	s.deleteConversationCheckpoints(ctx, conversationID)

	s.publish(conversationID, domain.StreamEnvelope{
		Event:          "context.cleared",
		ConversationID: conversationID,
		Data: map[string]any{
			"deleted_messages": deletedCount,
		},
	})

	return s.convRepo.GetByID(ctx, conversationID)
}
