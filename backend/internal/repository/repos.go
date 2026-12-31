package repository

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var ErrNotFound = errors.New("record not found")

// AgentRepo implements domain.AgentRepository using GORM + SQLite.
type AgentRepo struct {
	db *gorm.DB
}

func NewAgentRepo(db *gorm.DB) *AgentRepo {
	return &AgentRepo{db: db}
}

func (r *AgentRepo) Create(ctx context.Context, agent *domain.Agent) error {
	return r.db.WithContext(ctx).Create(agent).Error
}

func (r *AgentRepo) GetByID(ctx context.Context, id string) (*domain.Agent, error) {
	var agent domain.Agent
	err := r.db.WithContext(ctx).First(&agent, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &agent, err
}

// GetByIDs loads multiple agents in a single query (used to avoid N+1 lookups).
func (r *AgentRepo) GetByIDs(ctx context.Context, ids []string) ([]domain.Agent, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var agents []domain.Agent
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&agents).Error; err != nil {
		return nil, err
	}
	return agents, nil
}

func (r *AgentRepo) List(ctx context.Context, agentType *domain.AgentType, status *domain.AgentStatus) ([]domain.Agent, error) {
	q := r.db.WithContext(ctx).Order("created_at ASC")
	if agentType != nil && *agentType != "" {
		q = q.Where("type = ?", *agentType)
	}
	if status != nil && *status != "" {
		q = q.Where("status = ?", *status)
	}
	var agents []domain.Agent
	if err := q.Find(&agents).Error; err != nil {
		return nil, err
	}
	return agents, nil
}

func (r *AgentRepo) Update(ctx context.Context, agent *domain.Agent) error {
	return r.db.WithContext(ctx).Save(agent).Error
}

func (r *AgentRepo) SoftDelete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.Agent{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// FindByCatalogEntryID returns the earliest active agent installed from the given catalog entry.
func (r *AgentRepo) FindByCatalogEntryID(ctx context.Context, catalogEntryID string) (*domain.Agent, error) {
	entryID := strings.TrimSpace(catalogEntryID)
	if entryID == "" {
		return nil, ErrNotFound
	}
	var agent domain.Agent
	err := r.db.WithContext(ctx).
		Where("catalog_entry_id = ?", entryID).
		Order("created_at ASC").
		First(&agent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &agent, err
}

// ListByCatalogEntryIDs batch-loads active agents mapped to any of the given catalog entry IDs.
func (r *AgentRepo) ListByCatalogEntryIDs(ctx context.Context, catalogEntryIDs []string) ([]domain.Agent, error) {
	if len(catalogEntryIDs) == 0 {
		return nil, nil
	}
	var agents []domain.Agent
	if err := r.db.WithContext(ctx).
		Where("catalog_entry_id IN ?", catalogEntryIDs).
		Find(&agents).Error; err != nil {
		return nil, err
	}
	return agents, nil
}

// ConversationRepo implements domain.ConversationRepository.
type ConversationRepo struct {
	db       *gorm.DB
	obsMu    sync.RWMutex
	onMutate func(event string, conversationID string, conv *domain.Conversation)
}

func NewConversationRepo(db *gorm.DB) *ConversationRepo {
	return &ConversationRepo{db: db}
}

// WithTx returns a repository handle bound to an existing transaction. Observers are omitted
// on purpose: cache coherence callbacks must only fire after the transaction commits.
func (r *ConversationRepo) WithTx(tx *gorm.DB) domain.ConversationRepository {
	return &ConversationRepo{db: tx}
}

// Transaction runs fn inside a database transaction on the writer connection.
func (r *ConversationRepo) Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error {
	return r.db.WithContext(ctx).Transaction(fn)
}

// SetObserver registers a cache-coherence callback invoked after conversation mutations.
func (r *ConversationRepo) SetObserver(fn func(event string, conversationID string, conv *domain.Conversation)) {
	r.obsMu.Lock()
	r.onMutate = fn
	r.obsMu.Unlock()
}

func (r *ConversationRepo) notifyMutate(event, conversationID string, conv *domain.Conversation) {
	r.obsMu.RLock()
	fn := r.onMutate
	r.obsMu.RUnlock()
	if fn != nil {
		fn(event, conversationID, conv)
	}
}

func (r *ConversationRepo) Create(ctx context.Context, conv *domain.Conversation) error {
	return r.db.WithContext(ctx).Create(conv).Error
}

func (r *ConversationRepo) GetByID(ctx context.Context, id string) (*domain.Conversation, error) {
	var conv domain.Conversation
	err := r.db.WithContext(ctx).Preload("Members", func(db *gorm.DB) *gorm.DB {
		return db.Order("sort_order ASC")
	}).First(&conv, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &conv, err
}

func (r *ConversationRepo) FindDirectByAgentID(ctx context.Context, agentID string) (*domain.Conversation, error) {
	var conv domain.Conversation
	err := r.db.WithContext(ctx).
		Joins("JOIN conversation_members cm ON cm.conversation_id = conversations.id").
		Where("conversations.type = ? AND cm.agent_id = ?", domain.ConversationTypeDirect, agentID).
		Order("conversations.created_at ASC").
		Preload("Members").
		First(&conv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &conv, err
}

func (r *ConversationRepo) List(ctx context.Context) ([]domain.Conversation, error) {
	var convs []domain.Conversation
	err := r.db.WithContext(ctx).
		Preload("Members", func(db *gorm.DB) *gorm.DB {
			return db.Order("sort_order ASC")
		}).
		Order("updated_at DESC").
		Find(&convs).Error
	return convs, err
}

func (r *ConversationRepo) Update(ctx context.Context, conv *domain.Conversation) error {
	if err := r.db.WithContext(ctx).Save(conv).Error; err != nil {
		return err
	}
	r.notifyMutate("update", conv.ID, conv)
	return nil
}

func (r *ConversationRepo) Touch(ctx context.Context, id string) error {
	if err := r.db.WithContext(ctx).Model(&domain.Conversation{}).
		Where("id = ?", id).
		Update("updated_at", time.Now()).Error; err != nil {
		return err
	}
	r.notifyMutate("touch", id, nil)
	return nil
}

func (r *ConversationRepo) Delete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.Conversation{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	// Soft-deleted conversations are excluded from search; purge their FTS postings so no
	// orphaned index rows accumulate.
	if FTSAvailable() {
		silentDB := r.db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
		_ = silentDB.Exec("DELETE FROM messages_fts WHERE conversation_id = ?", id).Error
	}
	r.notifyMutate("delete", id, nil)
	return nil
}

func (r *ConversationRepo) AddMember(ctx context.Context, member *domain.ConversationMember) error {
	if err := r.db.WithContext(ctx).Create(member).Error; err != nil {
		return err
	}
	r.notifyMutate("member_changed", member.ConversationID, nil)
	return nil
}

func (r *ConversationRepo) RemoveMember(ctx context.Context, conversationID, agentID string) error {
	if err := r.db.WithContext(ctx).
		Delete(&domain.ConversationMember{}, "conversation_id = ? AND agent_id = ?", conversationID, agentID).Error; err != nil {
		return err
	}
	r.notifyMutate("member_changed", conversationID, nil)
	return nil
}

func (r *ConversationRepo) UpdateMemberContextID(ctx context.Context, memberID, contextID string) error {
	return r.db.WithContext(ctx).
		Model(&domain.ConversationMember{}).
		Where("id = ?", memberID).
		Updates(domain.ConversationMember{A2AContextID: contextID}).Error
}

// MessageRepo implements domain.MessageRepository.
type MessageRepo struct {
	db              *gorm.DB
	obsMu           sync.RWMutex
	onCreate        func(msg *domain.Message)
	onUpdate        func(id string, status domain.MessageStatus, partsJSON, errMsg string)
	onInvalidateAll func()
}

func NewMessageRepo(db *gorm.DB) *MessageRepo {
	return &MessageRepo{db: db}
}

// WithTx returns a repository handle bound to an existing transaction (without cache observers).
func (r *MessageRepo) WithTx(tx *gorm.DB) domain.MessageRepository {
	return &MessageRepo{db: tx}
}

// SetObserver registers cache-coherence callbacks invoked after message persistence operations.
func (r *MessageRepo) SetObserver(
	onCreate func(msg *domain.Message),
	onUpdate func(id string, status domain.MessageStatus, partsJSON, errMsg string),
	onInvalidateAll func(),
) {
	r.obsMu.Lock()
	r.onCreate = onCreate
	r.onUpdate = onUpdate
	r.onInvalidateAll = onInvalidateAll
	r.obsMu.Unlock()
}

func (r *MessageRepo) Create(ctx context.Context, msg *domain.Message) error {
	if msg.SearchText == "" && msg.PartsJSON != "" {
		msg.SearchText = domain.ExtractPartsSearchText(msg.PartsJSON)
	}
	msg.SearchIndexVersion = domain.MessageSearchIndexVersion
	ftsEnabled := FTSAvailable() && msg.SearchText != ""
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(msg).Error; err != nil {
			return err
		}
		if ftsEnabled {
			// Best-effort: never fail message persistence because the optional FTS index is unavailable.
			silentDB := tx.Session(&gorm.Session{Logger: logger.Discard})
			_ = silentDB.Exec(
				"INSERT INTO messages_fts (message_id, conversation_id, content) VALUES (?, ?, ?)",
				msg.ID, msg.ConversationID, msg.SearchText,
			).Error
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.obsMu.RLock()
	fn := r.onCreate
	r.obsMu.RUnlock()
	if fn != nil {
		cp := *msg
		fn(&cp)
	}
	return nil
}

func (r *MessageRepo) GetByID(ctx context.Context, id string) (*domain.Message, error) {
	var msg domain.Message
	err := r.db.WithContext(ctx).First(&msg, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &msg, err
}

func (r *MessageRepo) CountByConversation(ctx context.Context, conversationID string) (int64, error) {
	var total int64
	err := r.db.WithContext(ctx).
		Model(&domain.Message{}).
		Where("conversation_id = ?", conversationID).
		Count(&total).Error
	return total, err
}

func (r *MessageRepo) ListByConversation(ctx context.Context, conversationID string, limit, offset int) ([]domain.Message, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	if offset < 0 {
		offset = 0
	}
	q := r.db.WithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Order("created_at ASC, id ASC").
		Limit(limit)
	if offset > 0 {
		q = q.Offset(offset)
	}
	var msgs []domain.Message
	err := q.Find(&msgs).Error
	return msgs, err
}

// ListLatestByConversation returns up to `limit` most recent messages in chronological ascending order,
// along with whether older messages exist before the returned window.
func (r *MessageRepo) ListLatestByConversation(ctx context.Context, conversationID string, limit int) ([]domain.Message, bool, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var msgs []domain.Message
	if err := r.db.WithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Order("created_at DESC, id DESC").
		Limit(limit + 1).
		Find(&msgs).Error; err != nil {
		return nil, false, err
	}
	hasMoreBefore := false
	if len(msgs) > limit {
		hasMoreBefore = true
		msgs = msgs[:limit]
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, hasMoreBefore, nil
}

// ListBeforeMessage returns up to `limit` messages strictly older than beforeMessageID in ascending order,
// along with whether even older messages exist before the returned window.
func (r *MessageRepo) ListBeforeMessage(ctx context.Context, conversationID, beforeMessageID string, limit int) ([]domain.Message, bool, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var anchor domain.Message
	err := r.db.WithContext(ctx).
		Where("id = ? AND conversation_id = ?", beforeMessageID, conversationID).
		First(&anchor).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}

	var msgs []domain.Message
	if err := r.db.WithContext(ctx).
		Where("conversation_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))",
			conversationID, anchor.CreatedAt, anchor.CreatedAt, anchor.ID).
		Order("created_at DESC, id DESC").
		Limit(limit + 1).
		Find(&msgs).Error; err != nil {
		return nil, false, err
	}
	hasMoreBefore := false
	if len(msgs) > limit {
		hasMoreBefore = true
		msgs = msgs[:limit]
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, hasMoreBefore, nil
}

// ListAfterMessage returns up to `limit` messages strictly newer than afterMessageID in ascending order,
// along with whether even newer messages exist after the returned window.
func (r *MessageRepo) ListAfterMessage(ctx context.Context, conversationID, afterMessageID string, limit int) ([]domain.Message, bool, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var anchor domain.Message
	err := r.db.WithContext(ctx).
		Where("id = ? AND conversation_id = ?", afterMessageID, conversationID).
		First(&anchor).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}

	var msgs []domain.Message
	if err := r.db.WithContext(ctx).
		Where("conversation_id = ? AND (created_at > ? OR (created_at = ? AND id > ?))",
			conversationID, anchor.CreatedAt, anchor.CreatedAt, anchor.ID).
		Order("created_at ASC, id ASC").
		Limit(limit + 1).
		Find(&msgs).Error; err != nil {
		return nil, false, err
	}
	hasMoreAfter := false
	if len(msgs) > limit {
		hasMoreAfter = true
		msgs = msgs[:limit]
	}
	return msgs, hasMoreAfter, nil
}

// ListTailForCache fetches up to maxCount most recent messages (may exceed MaxPageLimit for internal cache warming).
func (r *MessageRepo) ListTailForCache(ctx context.Context, conversationID string, maxCount int) ([]domain.Message, bool, error) {
	if maxCount <= 0 {
		maxCount = 400
	}
	var msgs []domain.Message
	if err := r.db.WithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Order("created_at DESC, id DESC").
		Limit(maxCount + 1).
		Find(&msgs).Error; err != nil {
		return nil, false, err
	}
	hasOlder := false
	if len(msgs) > maxCount {
		hasOlder = true
		msgs = msgs[:maxCount]
	}
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, hasOlder, nil
}

func (r *MessageRepo) UpdateStatus(ctx context.Context, id string, status domain.MessageStatus, partsJSON, errMsg string) error {
	updates := map[string]any{
		"status":        status,
		"error_message": errMsg,
	}
	var searchText string
	if partsJSON != "" {
		updates["parts_json"] = partsJSON
		searchText = domain.ExtractPartsSearchText(partsJSON)
		updates["search_text"] = searchText
		updates["search_index_version"] = domain.MessageSearchIndexVersion
	}
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&domain.Message{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		if partsJSON != "" && FTSAvailable() {
			silentDB := tx.Session(&gorm.Session{Logger: logger.Discard})
			_ = silentDB.Exec("DELETE FROM messages_fts WHERE message_id = ?", id).Error
			if searchText != "" {
				var convID string
				if err := tx.Model(&domain.Message{}).Select("conversation_id").Where("id = ?", id).Scan(&convID).Error; err == nil && convID != "" {
					_ = silentDB.Exec(
						"INSERT INTO messages_fts (message_id, conversation_id, content) VALUES (?, ?, ?)",
						id, convID, searchText,
					).Error
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	r.obsMu.RLock()
	fn := r.onUpdate
	r.obsMu.RUnlock()
	if fn != nil {
		fn(id, status, partsJSON, errMsg)
	}
	return nil
}

// ListAroundMessage returns up to `limit` messages ordered chronologically (created_at ASC)
// centered around targetMessageID within the given conversation.
func (r *MessageRepo) ListAroundMessage(ctx context.Context, conversationID, targetMessageID string, limit int) ([]domain.Message, error) {
	msgs, _, _, err := r.ListAroundMessageWindow(ctx, conversationID, targetMessageID, limit)
	return msgs, err
}

// ListAroundMessageWindow returns up to `limit` messages centered around targetMessageID
// along with whether older or newer messages exist outside the returned window.
func (r *MessageRepo) ListAroundMessageWindow(ctx context.Context, conversationID, targetMessageID string, limit int) ([]domain.Message, bool, bool, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var target domain.Message
	err := r.db.WithContext(ctx).
		Where("id = ? AND conversation_id = ?", targetMessageID, conversationID).
		First(&target).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, false, ErrNotFound
	}
	if err != nil {
		return nil, false, false, err
	}

	halfBefore := limit / 2
	halfAfter := limit - halfBefore - 1

	var before []domain.Message
	if halfBefore > 0 {
		if err := r.db.WithContext(ctx).
			Where("conversation_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))",
				conversationID, target.CreatedAt, target.CreatedAt, target.ID).
			Order("created_at DESC, id DESC").
			Limit(halfBefore).
			Find(&before).Error; err != nil {
			return nil, false, false, err
		}
		for i, j := 0, len(before)-1; i < j; i, j = i+1, j-1 {
			before[i], before[j] = before[j], before[i]
		}
	}

	var after []domain.Message
	if halfAfter > 0 {
		if err := r.db.WithContext(ctx).
			Where("conversation_id = ? AND (created_at > ? OR (created_at = ? AND id > ?))",
				conversationID, target.CreatedAt, target.CreatedAt, target.ID).
			Order("created_at ASC, id ASC").
			Limit(halfAfter).
			Find(&after).Error; err != nil {
			return nil, false, false, err
		}
	}

	remaining := limit - (len(before) + 1 + len(after))
	if remaining > 0 && len(before) < halfBefore && len(after) == halfAfter {
		var extraAfter []domain.Message
		last := target
		if len(after) > 0 {
			last = after[len(after)-1]
		}
		if err := r.db.WithContext(ctx).
			Where("conversation_id = ? AND (created_at > ? OR (created_at = ? AND id > ?))",
				conversationID, last.CreatedAt, last.CreatedAt, last.ID).
			Order("created_at ASC, id ASC").
			Limit(remaining).
			Find(&extraAfter).Error; err == nil {
			after = append(after, extraAfter...)
		}
	} else if remaining > 0 && len(after) < halfAfter && len(before) == halfBefore {
		var extraBefore []domain.Message
		first := target
		if len(before) > 0 {
			first = before[0]
		}
		if err := r.db.WithContext(ctx).
			Where("conversation_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))",
				conversationID, first.CreatedAt, first.CreatedAt, first.ID).
			Order("created_at DESC, id DESC").
			Limit(remaining).
			Find(&extraBefore).Error; err == nil && len(extraBefore) > 0 {
			for i, j := 0, len(extraBefore)-1; i < j; i, j = i+1, j-1 {
				extraBefore[i], extraBefore[j] = extraBefore[j], extraBefore[i]
			}
			before = append(extraBefore, before...)
		}
	}

	result := make([]domain.Message, 0, len(before)+1+len(after))
	result = append(result, before...)
	result = append(result, target)
	result = append(result, after...)

	var hasMoreBefore, hasMoreAfter bool
	if len(result) > 0 {
		first := result[0]
		var probeBefore string
		if err := r.db.WithContext(ctx).
			Model(&domain.Message{}).
			Select("id").
			Where("conversation_id = ? AND (created_at < ? OR (created_at = ? AND id < ?))",
				conversationID, first.CreatedAt, first.CreatedAt, first.ID).
			Limit(1).
			Scan(&probeBefore).Error; err == nil && probeBefore != "" {
			hasMoreBefore = true
		}

		last := result[len(result)-1]
		var probeAfter string
		if err := r.db.WithContext(ctx).
			Model(&domain.Message{}).
			Select("id").
			Where("conversation_id = ? AND (created_at > ? OR (created_at = ? AND id > ?))",
				conversationID, last.CreatedAt, last.CreatedAt, last.ID).
			Limit(1).
			Scan(&probeAfter).Error; err == nil && probeAfter != "" {
			hasMoreAfter = true
		}
	}

	return result, hasMoreBefore, hasMoreAfter, nil
}

// Search performs case-insensitive keyword search over message plain text,
// supporting both global search (empty conversationID) and single-conversation search.
// It prefers the FTS5 trigram index (MATCH) and transparently falls back to LIKE scans when
// FTS is unavailable or when every token is shorter than a trigram.
func (r *MessageRepo) Search(ctx context.Context, query string, conversationID string, limit, offset int) ([]domain.MessageSearchHit, int64, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return []domain.MessageSearchHit{}, 0, nil
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	if offset < 0 {
		offset = 0
	}

	tokens := strings.Fields(trimmed)
	convID := strings.TrimSpace(conversationID)

	if ftsQuery, ok := buildMessageFTSQuery(tokens); ok && FTSAvailable() {
		hits, total, err := r.searchWithFTS(ctx, tokens, ftsQuery, convID, limit, offset)
		if err == nil {
			return hits, total, nil
		}
		// FTS index may be missing or corrupt on legacy databases; fall through to LIKE.
	}

	return r.searchWithLike(ctx, tokens, convID, limit, offset)
}

// buildMessageFTSQuery builds an AND-ed FTS5 phrase query where every token has at least
// 3 runes (the trigram tokenizer's minimum match length). Returns ok=false otherwise.
func buildMessageFTSQuery(tokens []string) (string, bool) {
	if len(tokens) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if len([]rune(tok)) < 3 {
			return "", false
		}
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		parts = append(parts, `"`+escaped+`"`)
	}
	return strings.Join(parts, " AND "), true
}

type messageSearchRow struct {
	MessageID         string
	ConversationID    string
	ConversationTitle string
	ConversationType  domain.ConversationType
	SenderType        domain.SenderType
	SenderAgentID     *string
	SearchText        string
	CreatedAt         time.Time
}

func (r *MessageRepo) searchWithFTS(ctx context.Context, tokens []string, ftsQuery, convID string, limit, offset int) ([]domain.MessageSearchHit, int64, error) {
	base := r.db.WithContext(ctx).
		Table("messages m").
		Joins("JOIN conversations c ON c.id = m.conversation_id AND c.deleted_at IS NULL").
		Where("m.id IN (SELECT message_id FROM messages_fts WHERE messages_fts MATCH ?)", ftsQuery)
	if convID != "" {
		base = base.Where("m.conversation_id = ?", convID)
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []domain.MessageSearchHit{}, 0, nil
	}

	var rows []messageSearchRow
	q := base.Select(
		"m.id AS message_id, m.conversation_id, c.title AS conversation_title, c.type AS conversation_type, m.sender_type, m.sender_agent_id, m.search_text, m.created_at",
	).Order("m.created_at DESC, m.id DESC").Limit(limit)
	if offset > 0 {
		q = q.Offset(offset)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	return buildSearchHits(rows, tokens), total, nil
}

func (r *MessageRepo) searchWithLike(ctx context.Context, tokens []string, convID string, limit, offset int) ([]domain.MessageSearchHit, int64, error) {
	base := r.db.WithContext(ctx).
		Table("messages m").
		Joins("JOIN conversations c ON c.id = m.conversation_id AND c.deleted_at IS NULL").
		Where("m.search_text != ''")
	if convID != "" {
		base = base.Where("m.conversation_id = ?", convID)
	}
	for _, tok := range tokens {
		escaped := escapeSQLLike(strings.ToLower(tok))
		base = base.Where("LOWER(m.search_text) LIKE ? ESCAPE '\\'", "%"+escaped+"%")
	}

	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []domain.MessageSearchHit{}, 0, nil
	}

	var rows []messageSearchRow
	q := base.Select(
		"m.id AS message_id, m.conversation_id, c.title AS conversation_title, c.type AS conversation_type, m.sender_type, m.sender_agent_id, m.search_text, m.created_at",
	).Order("m.created_at DESC, m.id DESC").Limit(limit)
	if offset > 0 {
		q = q.Offset(offset)
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	return buildSearchHits(rows, tokens), total, nil
}

func buildSearchHits(rows []messageSearchRow, tokens []string) []domain.MessageSearchHit {
	hits := make([]domain.MessageSearchHit, 0, len(rows))
	for _, row := range rows {
		hits = append(hits, domain.MessageSearchHit{
			MessageID:         row.MessageID,
			ConversationID:    row.ConversationID,
			ConversationTitle: row.ConversationTitle,
			ConversationType:  row.ConversationType,
			SenderType:        row.SenderType,
			SenderAgentID:     row.SenderAgentID,
			Snippet:           buildSearchSnippet(row.SearchText, tokens, 42, 68),
			CreatedAt:         row.CreatedAt,
		})
	}
	return hits
}

func escapeSQLLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func buildSearchSnippet(text string, tokens []string, beforeRunes, afterRunes int) string {
	// Normalize newlines/tabs into single spaces for compact preview snippets.
	clean := strings.Join(strings.Fields(text), " ")
	runes := []rune(clean)
	if len(runes) == 0 {
		return ""
	}
	lowerRunes := []rune(strings.ToLower(clean))

	matchIdx := -1
	for _, tok := range tokens {
		tokRunes := []rune(strings.ToLower(tok))
		if len(tokRunes) == 0 {
			continue
		}
		if idx := indexRunes(lowerRunes, tokRunes); idx >= 0 {
			if matchIdx < 0 || idx < matchIdx {
				matchIdx = idx
			}
		}
	}
	if matchIdx < 0 {
		matchIdx = 0
	}

	start := matchIdx - beforeRunes
	if start < 0 {
		start = 0
	}
	end := matchIdx + afterRunes
	if end > len(runes) {
		end = len(runes)
	}

	var sb strings.Builder
	if start > 0 {
		sb.WriteString("…")
	}
	sb.WriteString(string(runes[start:end]))
	if end < len(runes) {
		sb.WriteString("…")
	}
	return sb.String()
}

func indexRunes(haystack, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	for i := 0; i <= limit; i++ {
		matched := true
		for j := 0; j < len(needle); j++ {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}

func (r *MessageRepo) ListProcessingByConversation(ctx context.Context, conversationID string) ([]domain.Message, error) {
	var msgs []domain.Message
	err := r.db.WithContext(ctx).
		Where("conversation_id = ? AND status IN ?", conversationID, []domain.MessageStatus{
			domain.MessageStatusStreaming,
			domain.MessageStatusPending,
		}).
		Order("created_at ASC").
		Find(&msgs).Error
	return msgs, err
}

func (r *MessageRepo) RecoverStaleProcessing(ctx context.Context) (int64, error) {
	res := r.db.WithContext(ctx).
		Model(&domain.Message{}).
		Where("status IN ?", []domain.MessageStatus{
			domain.MessageStatusStreaming,
			domain.MessageStatusPending,
		}).
		Updates(map[string]any{
			"status": domain.MessageStatusCanceled,
		})
	if res.Error == nil && res.RowsAffected > 0 {
		r.obsMu.RLock()
		fn := r.onInvalidateAll
		r.obsMu.RUnlock()
		if fn != nil {
			fn()
		}
	}
	return res.RowsAffected, res.Error
}

func (r *MessageRepo) DeleteByConversation(ctx context.Context, conversationID string) (int64, error) {
	res := r.db.WithContext(ctx).Where("conversation_id = ?", conversationID).Delete(&domain.Message{})
	if res.Error != nil {
		return 0, res.Error
	}
	if FTSAvailable() {
		silentDB := r.db.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard})
		_ = silentDB.Exec("DELETE FROM messages_fts WHERE conversation_id = ?", conversationID).Error
	}
	return res.RowsAffected, nil
}

// TaskRunRepo persists A2A task execution records.
type TaskRunRepo struct {
	db *gorm.DB
}

func NewTaskRunRepo(db *gorm.DB) *TaskRunRepo {
	return &TaskRunRepo{db: db}
}

// WithTx returns a repository handle bound to an existing transaction.
func (r *TaskRunRepo) WithTx(tx *gorm.DB) domain.TaskRunRepository {
	return &TaskRunRepo{db: tx}
}

// UpdateUsageJSON updates only the usage_json column without rewriting the full task run row.
func (r *TaskRunRepo) UpdateUsageJSON(ctx context.Context, id, usageJSON string) error {
	return r.db.WithContext(ctx).
		Model(&domain.TaskRun{}).
		Where("id = ?", id).
		UpdateColumn("usage_json", usageJSON).Error
}

func (r *TaskRunRepo) Create(ctx context.Context, run *domain.TaskRun) error {
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *TaskRunRepo) GetByID(ctx context.Context, id string) (*domain.TaskRun, error) {
	var run domain.TaskRun
	err := r.db.WithContext(ctx).First(&run, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &run, err
}

// Update persists task-run lifecycle fields while leaving usage_json untouched: token usage is
// written asynchronously by TokenUsageService via UpdateUsageJSON, and a full-row Save from a
// stale in-memory copy would otherwise clobber it back to empty.
func (r *TaskRunRepo) Update(ctx context.Context, run *domain.TaskRun) error {
	return r.db.WithContext(ctx).Omit("usage_json").Save(run).Error
}

func (r *TaskRunRepo) CancelProcessingByConversation(ctx context.Context, conversationID string) error {
	now := time.Now()
	return r.db.WithContext(ctx).
		Model(&domain.TaskRun{}).
		Where("message_id IN (SELECT id FROM messages WHERE conversation_id = ?) AND status IN ?",
			conversationID, []string{"submitted", "working", "pending", "streaming"}).
		Updates(map[string]any{
			"status":      string(domain.MessageStatusCanceled),
			"finished_at": &now,
		}).Error
}

func (r *TaskRunRepo) RecoverStaleProcessing(ctx context.Context) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).
		Model(&domain.TaskRun{}).
		Where("status IN ?", []string{"submitted", "working", "pending", "streaming"}).
		Updates(map[string]any{
			"status":      string(domain.MessageStatusCanceled),
			"finished_at": &now,
		})
	return res.RowsAffected, res.Error
}

func (r *TaskRunRepo) ListByConversation(ctx context.Context, conversationID string, limit int) ([]domain.TaskRun, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var runs []domain.TaskRun
	err := r.db.WithContext(ctx).
		Joins("JOIN messages m ON m.id = task_runs.message_id").
		Where("m.conversation_id = ?", conversationID).
		Order("task_runs.started_at DESC").
		Limit(limit).
		Find(&runs).Error
	return runs, err
}

func (r *TaskRunRepo) DeleteByConversation(ctx context.Context, conversationID string) error {
	return r.db.WithContext(ctx).
		Where("message_id IN (SELECT id FROM messages WHERE conversation_id = ?)", conversationID).
		Delete(&domain.TaskRun{}).Error
}

// SettingRepo manages key-value application settings with an in-process read cache.
type SettingRepo struct {
	db *gorm.DB

	mu       sync.RWMutex
	cache    map[string]string
	cachedAt time.Time
	cacheTTL time.Duration
	// gen increments on every invalidation so a slow GetAll read that raced with a write
	// cannot repopulate the cache with stale rows.
	gen uint64
}

func NewSettingRepo(db *gorm.DB) *SettingRepo {
	return &SettingRepo{db: db, cacheTTL: 15 * time.Second}
}

// InvalidateCache drops the cached settings snapshot (called after mutations or TTL expiry).
func (r *SettingRepo) InvalidateCache() {
	r.mu.Lock()
	r.cache = nil
	r.cachedAt = time.Time{}
	r.gen++
	r.mu.Unlock()
}

// GetAll returns a snapshot copy of all settings, served from an in-memory cache when fresh.
func (r *SettingRepo) GetAll(ctx context.Context) (map[string]string, error) {
	r.mu.RLock()
	if r.cache != nil && (r.cacheTTL <= 0 || time.Since(r.cachedAt) < r.cacheTTL) {
		cached := r.cache
		r.mu.RUnlock()
		res := make(map[string]string, len(cached))
		for k, v := range cached {
			res[k] = v
		}
		return res, nil
	}
	genBefore := r.gen
	r.mu.RUnlock()

	var rows []domain.AppSetting
	if err := r.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	res := make(map[string]string, len(rows))
	for _, row := range rows {
		res[row.Key] = row.Value
	}

	r.mu.Lock()
	if r.gen == genBefore {
		r.cache = res
		r.cachedAt = time.Now()
	}
	r.mu.Unlock()

	cp := make(map[string]string, len(res))
	for k, v := range res {
		cp[k] = v
	}
	return cp, nil
}

func (r *SettingRepo) SetMany(ctx context.Context, kv map[string]string) error {
	now := time.Now()
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for k, v := range kv {
			row := domain.AppSetting{Key: k, Value: v, UpdatedAt: now}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "key"}},
				DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		r.InvalidateCache()
	}
	return err
}
