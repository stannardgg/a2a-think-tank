package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
)

// CreateMemoryInput defines parameters for manually creating a long-term memory.
type CreateMemoryInput struct {
	Scope          domain.MemoryScope    `json:"scope"`
	AgentID        *string               `json:"agent_id,omitempty"`
	ConversationID *string               `json:"conversation_id,omitempty"`
	Category       domain.MemoryCategory `json:"category"`
	Content        string                `json:"content"`
	Importance     *float64              `json:"importance,omitempty"`
}

// UpdateMemoryInput defines editable fields for a long-term memory.
type UpdateMemoryInput struct {
	Content    *string                `json:"content,omitempty"`
	Category   *domain.MemoryCategory `json:"category,omitempty"`
	Importance *float64               `json:"importance,omitempty"`
}

// CompactResult describes the outcome of a context compression pass.
type CompactResult struct {
	Compressed       bool    `json:"compressed"`
	CompressedCount  int     `json:"compressed_count"`
	BeforeRunes      int     `json:"before_runes"`
	AfterRunes       int     `json:"after_runes"`
	RollingSummary   string  `json:"rolling_summary"`
	SummaryUptoMsgID *string `json:"summary_upto_msg_id,omitempty"`
}

// ContextPolicy defines runtime thresholds controlling short-term context window compaction.
// MaxContextTokens is the primary (token-based) budget; the count/char thresholds are kept
// for backwards compatibility, and compaction triggers when ANY of them is exceeded.
type ContextPolicy struct {
	MaxContextTokens     int `json:"context_max_tokens"`
	SummaryThreshold     int `json:"summary_threshold"`
	SummaryCharThreshold int `json:"summary_char_threshold"`
	KeepRecentWindow     int `json:"keep_recent_window"`
}

const (
	defaultContextMaxTokens     = domain.DefaultContextMaxTokens
	defaultSummaryThreshold     = 160
	defaultSummaryCharThreshold = 500000
	defaultKeepRecentWindow     = 40

	minSummaryThreshold     = 4
	maxSummaryThreshold     = 1000
	minSummaryCharThreshold = 2000
	maxSummaryCharThreshold = domain.MaxContextMaxTokens
	minKeepRecentWindow     = 2
	maxKeepRecentWindow     = 400
	// maxCompactionScanMessages bounds how many uncompressed messages a compaction pass pulls.
	maxCompactionScanMessages = 1000
)

// MemoryService manages both short-term rolling summaries and long-term memory extraction/recall.
type MemoryService struct {
	memRepo     domain.MemoryRepository
	convRepo    domain.ConversationRepository
	msgRepo     domain.MessageRepository
	settingRepo domain.SettingRepository
	llm         *llm.EinoProvider

	MaxContextTokens     int // trigger rolling summary when uncompressed text exceeds this token budget
	SummaryThreshold     int // trigger rolling summary when uncompressed messages exceed this count
	SummaryCharThreshold int // trigger rolling summary when uncompressed text exceeds this rune count
	KeepRecentWindow     int // number of most recent messages left uncompressed
}

func (s *MemoryService) SetSettingRepo(repo domain.SettingRepository) {
	s.settingRepo = repo
}

// EffectiveContextPolicy resolves active context window thresholds from persisted settings, falling back to struct defaults.
func (s *MemoryService) EffectiveContextPolicy(ctx context.Context) ContextPolicy {
	p := ContextPolicy{
		MaxContextTokens:     s.MaxContextTokens,
		SummaryThreshold:     s.SummaryThreshold,
		SummaryCharThreshold: s.SummaryCharThreshold,
		KeepRecentWindow:     s.KeepRecentWindow,
	}
	if p.MaxContextTokens <= 0 {
		p.MaxContextTokens = defaultContextMaxTokens
	}
	if p.SummaryThreshold <= 0 {
		p.SummaryThreshold = defaultSummaryThreshold
	}
	if p.SummaryCharThreshold <= 0 {
		p.SummaryCharThreshold = defaultSummaryCharThreshold
	}
	if p.KeepRecentWindow <= 0 {
		p.KeepRecentWindow = defaultKeepRecentWindow
	}
	if s.settingRepo != nil {
		if kv, err := s.settingRepo.GetAll(ctx); err == nil {
			if v, err := strconv.Atoi(strings.TrimSpace(kv["context_max_tokens"])); err == nil && v >= domain.MinContextMaxTokens && v <= domain.MaxContextMaxTokens {
				p.MaxContextTokens = v
			}
			if v, err := strconv.Atoi(strings.TrimSpace(kv["context_summary_threshold"])); err == nil && v >= minSummaryThreshold && v <= maxSummaryThreshold {
				p.SummaryThreshold = v
			}
			if v, err := strconv.Atoi(strings.TrimSpace(kv["context_char_threshold"])); err == nil && v >= minSummaryCharThreshold && v <= maxSummaryCharThreshold {
				p.SummaryCharThreshold = v
			}
			if v, err := strconv.Atoi(strings.TrimSpace(kv["context_keep_recent_window"])); err == nil && v >= minKeepRecentWindow && v <= maxKeepRecentWindow {
				p.KeepRecentWindow = v
			}
		}
	}
	if p.MaxContextTokens < domain.MinContextMaxTokens {
		p.MaxContextTokens = domain.MinContextMaxTokens
	}
	if p.MaxContextTokens > domain.MaxContextMaxTokens {
		p.MaxContextTokens = domain.MaxContextMaxTokens
	}
	if p.KeepRecentWindow >= p.SummaryThreshold {
		p.KeepRecentWindow = max(2, p.SummaryThreshold/2)
	}
	return p
}

func NewMemoryService(
	memRepo domain.MemoryRepository,
	convRepo domain.ConversationRepository,
	msgRepo domain.MessageRepository,
	llmProvider *llm.EinoProvider,
) *MemoryService {
	return &MemoryService{
		memRepo:              memRepo,
		convRepo:             convRepo,
		msgRepo:              msgRepo,
		llm:                  llmProvider,
		MaxContextTokens:     defaultContextMaxTokens,
		SummaryThreshold:     defaultSummaryThreshold,
		SummaryCharThreshold: defaultSummaryCharThreshold,
		KeepRecentWindow:     defaultKeepRecentWindow,
	}
}

func (s *MemoryService) Create(ctx context.Context, in CreateMemoryInput) (*domain.Memory, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return nil, domain.NewValidationError("memory content is required")
	}
	scope := in.Scope
	if scope == "" {
		scope = domain.MemoryScopeGlobal
	}
	cat := in.Category
	if cat == "" {
		cat = domain.MemoryCategoryFact
	}
	importance := 0.7
	if in.Importance != nil {
		importance = clamp(*in.Importance, 0.0, 1.0)
	}

	now := time.Now()
	mem := &domain.Memory{
		ID:             domain.NewID("mem_"),
		Scope:          scope,
		AgentID:        in.AgentID,
		ConversationID: in.ConversationID,
		Category:       cat,
		Content:        content,
		Importance:     importance,
		LastAccessedAt: now,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := s.memRepo.Create(ctx, mem); err != nil {
		return nil, err
	}
	return mem, nil
}

func (s *MemoryService) List(ctx context.Context, scope *domain.MemoryScope, agentID *string, query string, limit int) ([]domain.Memory, error) {
	if limit <= 0 {
		limit = 100
	}
	return s.memRepo.List(ctx, scope, agentID, query, limit)
}

func (s *MemoryService) Update(ctx context.Context, id string, in UpdateMemoryInput) (*domain.Memory, error) {
	mem, err := s.memRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.Content != nil && strings.TrimSpace(*in.Content) != "" {
		mem.Content = strings.TrimSpace(*in.Content)
	}
	if in.Category != nil && *in.Category != "" {
		mem.Category = *in.Category
	}
	if in.Importance != nil {
		mem.Importance = clamp(*in.Importance, 0.0, 1.0)
	}
	mem.UpdatedAt = time.Now()
	if err := s.memRepo.Update(ctx, mem); err != nil {
		return nil, err
	}
	return mem, nil
}

func (s *MemoryService) Delete(ctx context.Context, id string) error {
	return s.memRepo.Delete(ctx, id)
}

// BuildMemoryContext recalls relevant long-term memories and loads the conversation's short-term rolling summary.
func (s *MemoryService) BuildMemoryContext(ctx context.Context, agentID, conversationID, query string) ([]domain.Memory, string) {
	recalled, _ := s.memRepo.Recall(ctx, agentID, conversationID, query, 5)
	conv, _ := s.convRepo.GetByID(ctx, conversationID)

	var b strings.Builder
	if len(recalled) > 0 {
		b.WriteString("[长期记忆]\n以下是与当前问题相关的历史记忆，请在回答中自然参考：\n")
		for _, m := range recalled {
			b.WriteString(fmt.Sprintf("- (%s/%s) %s\n", m.Scope, m.Category, m.Content))
		}
	}
	if conv != nil && strings.TrimSpace(conv.RollingSummary) != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("[早期对话摘要]\n")
		b.WriteString(strings.TrimSpace(conv.RollingSummary))
	}
	return recalled, b.String()
}

// MaybeUpdateRollingSummary compresses older conversation turns into conversations.rolling_summary
// once either the uncompressed message count exceeds SummaryThreshold or total text length exceeds SummaryCharThreshold.
func (s *MemoryService) MaybeUpdateRollingSummary(ctx context.Context, conversationID string) error {
	_, err := s.MaybeCompactContext(ctx, conversationID)
	return err
}

// MaybeCompactContext checks whether the conversation's uncompressed history exceeds either the message count
// or character length budget, and compresses older turns into conversations.rolling_summary when needed.
func (s *MemoryService) MaybeCompactContext(ctx context.Context, conversationID string) (*CompactResult, error) {
	return s.compactContext(ctx, conversationID, false)
}

// ForceCompactContext manually compacts older uncompressed turns into conversations.rolling_summary
// even if the automatic threshold has not been reached yet.
func (s *MemoryService) ForceCompactContext(ctx context.Context, conversationID string) (*CompactResult, error) {
	return s.compactContext(ctx, conversationID, true)
}

// ClearRollingSummary resets the rolling summary and compression watermark for a conversation.
func (s *MemoryService) ClearRollingSummary(ctx context.Context, conversationID string) (*domain.Conversation, error) {
	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	conv.RollingSummary = ""
	conv.SummaryUptoMsgID = nil
	if err := s.convRepo.Update(ctx, conv); err != nil {
		return nil, err
	}
	return conv, nil
}

// listCompactionCandidates pulls up to maxCompactionScanMessages uncompressed messages in
// ascending chronological order, paging past domain.MaxPageLimit so long conversations are
// never clipped at a single page.
func (s *MemoryService) listCompactionCandidates(ctx context.Context, conversationID, watermark string) ([]domain.Message, error) {
	if watermark != "" {
		msgs, err := s.listMessagesAfterPaged(ctx, conversationID, watermark, maxCompactionScanMessages)
		if err == nil {
			return msgs, nil
		}
		if !errors.Is(err, repository.ErrNotFound) {
			return nil, err
		}
		// Watermark message no longer exists: fall through to the newest window.
	}
	return s.listLatestMessagesPaged(ctx, conversationID, maxCompactionScanMessages)
}

func (s *MemoryService) listMessagesAfterPaged(ctx context.Context, conversationID, afterID string, maxMessages int) ([]domain.Message, error) {
	var all []domain.Message
	cursor := afterID
	for len(all) < maxMessages {
		limit := domain.MaxPageLimit
		if rem := maxMessages - len(all); rem < limit {
			limit = rem
		}
		page, hasMore, err := s.msgRepo.ListAfterMessage(ctx, conversationID, cursor, limit)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		cursor = page[len(page)-1].ID
		if !hasMore || len(page) < limit {
			break
		}
	}
	return all, nil
}

func (s *MemoryService) listLatestMessagesPaged(ctx context.Context, conversationID string, maxMessages int) ([]domain.Message, error) {
	limit := domain.MaxPageLimit
	if maxMessages < limit {
		limit = maxMessages
	}
	newest, hasOlder, err := s.msgRepo.ListLatestByConversation(ctx, conversationID, limit)
	if err != nil {
		return nil, err
	}
	all := newest
	for hasOlder && len(all) < maxMessages {
		olderLimit := domain.MaxPageLimit
		if rem := maxMessages - len(all); rem < olderLimit {
			olderLimit = rem
		}
		older, more, err := s.msgRepo.ListBeforeMessage(ctx, conversationID, all[0].ID, olderLimit)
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
		hasOlder = more
	}
	if len(all) > maxMessages {
		all = all[len(all)-maxMessages:]
	}
	return all, nil
}

func (s *MemoryService) compactContext(ctx context.Context, conversationID string, force bool) (*CompactResult, error) {
	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	var uncompressed []domain.Message
	watermark := ""
	if conv.SummaryUptoMsgID != nil {
		watermark = strings.TrimSpace(*conv.SummaryUptoMsgID)
	}
	uncompressed, err = s.listCompactionCandidates(ctx, conversationID, watermark)
	if err != nil {
		return nil, err
	}
	if len(uncompressed) <= 2 {
		return &CompactResult{
			Compressed:       false,
			RollingSummary:   conv.RollingSummary,
			SummaryUptoMsgID: conv.SummaryUptoMsgID,
		}, nil
	}

	policy := s.EffectiveContextPolicy(ctx)

	// Parse PartsJSON exactly once per message; rune counts, token estimates and transcript text reuse the result.
	texts := make([]string, len(uncompressed))
	runeCounts := make([]int, len(uncompressed))
	tokenCounts := make([]int, len(uncompressed))
	totalRunes := 0
	totalTokens := 0
	for i, m := range uncompressed {
		text := extractPartsText(m.PartsJSON)
		texts[i] = text
		n := utf8.RuneCountInString(text)
		runeCounts[i] = n
		totalRunes += n
		tok := int(llm.EstimateTextTokens(text)) + 4
		tokenCounts[i] = tok
		totalTokens += tok
	}

	exceedsCount := policy.SummaryThreshold > 0 && len(uncompressed) >= policy.SummaryThreshold
	exceedsChars := policy.SummaryCharThreshold > 0 && totalRunes >= policy.SummaryCharThreshold
	exceedsTokens := policy.MaxContextTokens > 0 && totalTokens >= policy.MaxContextTokens
	if !force && !exceedsCount && !exceedsChars && !exceedsTokens {
		return &CompactResult{
			Compressed:       false,
			RollingSummary:   conv.RollingSummary,
			SummaryUptoMsgID: conv.SummaryUptoMsgID,
		}, nil
	}

	keep := policy.KeepRecentWindow
	if keep < 2 {
		keep = 2
	}
	if keep >= len(uncompressed) {
		keep = 2
	}
	// When triggered by length/token budget, shrink kept window further if recent messages alone
	// still exceed two-thirds of the active budget.
	if exceedsChars || exceedsTokens || force {
		recentRunes := 0
		recentTokens := 0
		for i := len(uncompressed) - keep; i < len(uncompressed); i++ {
			recentRunes += runeCounts[i]
			recentTokens += tokenCounts[i]
		}
		for keep > 2 {
			overChars := policy.SummaryCharThreshold > 0 && recentRunes > policy.SummaryCharThreshold*2/3
			overTokens := policy.MaxContextTokens > 0 && recentTokens > policy.MaxContextTokens*2/3
			if !overChars && !overTokens {
				break
			}
			idx := len(uncompressed) - keep
			recentRunes -= runeCounts[idx]
			recentTokens -= tokenCounts[idx]
			keep--
		}
	}

	cutCount := len(uncompressed) - keep
	if cutCount <= 0 {
		return &CompactResult{
			Compressed:       false,
			RollingSummary:   conv.RollingSummary,
			SummaryUptoMsgID: conv.SummaryUptoMsgID,
		}, nil
	}
	toCompress := uncompressed[:cutCount]

	beforeRunes := 0
	var transcript strings.Builder
	for i, m := range toCompress {
		role := "用户"
		if m.SenderType == domain.SenderTypeAgent {
			role = "Agent"
		}
		text := texts[i]
		if text != "" {
			beforeRunes += runeCounts[i]
			transcript.WriteString(fmt.Sprintf("%s: %s\n", role, truncateRunes(text, 1600)))
		}
	}

	prompt := fmt.Sprintf(
		"已有早期摘要：\n%s\n\n新增需要压缩的对话记录：\n%s\n\n请将上述内容合并压缩为简洁、信息密度高的中文摘要（保留关键事实、决策、代码/文件结论、约束与未决问题，不超过 1200 字）。",
		conv.RollingSummary,
		transcript.String(),
	)

	var newSummary string
	if s.llm != nil {
		sumCtx := domain.WithTokenUsageAttribution(ctx, domain.TokenUsageAttribution{
			ConversationID: conversationID,
			Source:         "summary",
		})
		if out, err := s.llm.CompleteOnce(sumCtx, "你是专业对话记忆压缩助手，只输出精炼摘要正文。", prompt); err == nil && out != "" {
			newSummary = out
		}
	}
	if newSummary == "" {
		// Deterministic extractive fallback (used in mock mode or offline).
		newSummary = buildExtractiveSummary(conv.RollingSummary, toCompress)
	}

	lastID := toCompress[len(toCompress)-1].ID
	conv.RollingSummary = newSummary
	conv.SummaryUptoMsgID = &lastID
	if err := s.convRepo.Update(ctx, conv); err != nil {
		return nil, err
	}
	return &CompactResult{
		Compressed:       true,
		CompressedCount:  len(toCompress),
		BeforeRunes:      beforeRunes,
		AfterRunes:       len([]rune(newSummary)),
		RollingSummary:   newSummary,
		SummaryUptoMsgID: conv.SummaryUptoMsgID,
	}, nil
}

// ExtractAndStoreFromTurn extracts durable long-term facts/preferences from a completed turn
// with deduplication and conflict updates.
func (s *MemoryService) ExtractAndStoreFromTurn(ctx context.Context, agentID, conversationID, sourceMsgID, userText, agentReply string) {
	extCtx := domain.WithTokenUsageAttribution(ctx, domain.TokenUsageAttribution{
		ConversationID: conversationID,
		MessageID:      sourceMsgID,
		AgentID:        agentID,
		Source:         "memory_extract",
	})
	extracted := s.extractCandidates(extCtx, userText, agentReply)
	if len(extracted) == 0 {
		return
	}

	// Only memories visible to this agent/conversation (global + this agent + this group) are
	// candidates for deduplication.
	existing, _ := s.memRepo.ListForDedupe(ctx, agentID, conversationID, 300)
	now := time.Now()

	for _, item := range extracted {
		content := strings.TrimSpace(item.Content)
		if content == "" {
			continue
		}
		if item.Scope == "" {
			item.Scope = domain.MemoryScopeGlobal
		}

		// Dedup / conflict update: merge only when the existing memory belongs to the SAME
		// scope owner (global, this agent's private memory, or this group's memory). Comparing
		// Scope alone would let one agent's private memory overwrite another agent's.
		var matched *domain.Memory
		for i := range existing {
			if !sameMemoryScope(&existing[i], item.Scope, agentID, conversationID) {
				continue
			}
			if repository.TextSimilarity(existing[i].Content, content) >= 0.72 {
				matched = &existing[i]
				break
			}
		}

		if matched != nil {
			matched.Content = content
			matched.Importance = maxFloat(matched.Importance, item.Importance)
			matched.UpdatedAt = now
			matched.LastAccessedAt = now
			if err := s.memRepo.Update(ctx, matched); err != nil {
				obs.Logger(ctx).Warn("update merged memory failed", "memory_id", matched.ID, "error", err)
			}
			continue
		}

		var aID *string
		if item.Scope == domain.MemoryScopeAgent {
			idCopy := agentID
			aID = &idCopy
		}
		var cID *string
		if item.Scope == domain.MemoryScopeGroup {
			cCopy := conversationID
			cID = &cCopy
		}
		srcCopy := sourceMsgID
		mem := &domain.Memory{
			ID:              domain.NewID("mem_"),
			Scope:           item.Scope,
			AgentID:         aID,
			ConversationID:  cID,
			Category:        item.Category,
			Content:         content,
			Importance:      clamp(item.Importance, 0.3, 1.0),
			SourceMessageID: &srcCopy,
			LastAccessedAt:  now,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if err := s.memRepo.Create(ctx, mem); err == nil {
			existing = append(existing, *mem)
		}
	}
}

// sameMemoryScope reports whether an existing memory belongs to the same ownership scope as a
// newly extracted item. Agent-scoped memories must match AgentID and group-scoped memories must
// match ConversationID; global memories are shared by all.
func sameMemoryScope(m *domain.Memory, scope domain.MemoryScope, agentID, conversationID string) bool {
	if m == nil || m.Scope != scope {
		return false
	}
	switch scope {
	case domain.MemoryScopeAgent:
		return m.AgentID != nil && strings.TrimSpace(*m.AgentID) != "" && *m.AgentID == agentID
	case domain.MemoryScopeGroup:
		return m.ConversationID != nil && strings.TrimSpace(*m.ConversationID) != "" && *m.ConversationID == conversationID
	default:
		return true
	}
}

type extractedItem struct {
	Scope      domain.MemoryScope    `json:"scope"`
	Category   domain.MemoryCategory `json:"category"`
	Content    string                `json:"content"`
	Importance float64               `json:"importance"`
}

func (s *MemoryService) extractCandidates(ctx context.Context, userText, agentReply string) []extractedItem {
	if s.llm != nil {
		sys := `你是长期记忆提炼器。仅提取值得跨会话长期记住的用户偏好、身份背景、项目约束或重要决策。
返回严格 JSON 数组，不要输出任何额外说明：
[{"scope":"global 或 agent","category":"fact|preference|decision|experience","content":"简洁中文陈述","importance":0.8}]
若没有值得长期记忆的内容，返回 []。`
		user := fmt.Sprintf("用户说：%s\nAgent 回复：%s", truncateRunes(userText, 600), truncateRunes(agentReply, 600))
		if raw, err := s.llm.CompleteOnce(ctx, sys, user); err == nil && raw != "" {
			if items := parseExtractedJSON(raw); len(items) > 0 {
				return items
			}
			// If LLM returned valid empty array [], honor it.
			if strings.TrimSpace(raw) == "[]" {
				return nil
			}
		}
	}

	// Lightweight heuristic fallback for mock/offline mode.
	triggers := []string{"记住", "我喜欢", "我偏好", "我的项目", "默认用", "我是", "技术栈是", "prefer", "remember"}
	lower := strings.ToLower(userText)
	for _, kw := range triggers {
		if strings.Contains(lower, kw) {
			return []extractedItem{
				{
					Scope:      domain.MemoryScopeGlobal,
					Category:   domain.MemoryCategoryPreference,
					Content:    truncateRunes(strings.TrimSpace(userText), 160),
					Importance: 0.85,
				},
			}
		}
	}
	return nil
}

func parseExtractedJSON(raw string) []extractedItem {
	start := strings.Index(raw, "[")
	end := strings.LastIndex(raw, "]")
	if start == -1 || end == -1 || end <= start {
		return nil
	}
	var items []extractedItem
	if err := json.Unmarshal([]byte(raw[start:end+1]), &items); err != nil {
		return nil
	}
	for i := range items {
		if items[i].Scope == "" {
			items[i].Scope = domain.MemoryScopeGlobal
		}
		if items[i].Category == "" {
			items[i].Category = domain.MemoryCategoryFact
		}
		if items[i].Importance == 0 {
			items[i].Importance = 0.7
		}
	}
	return items
}

func buildExtractiveSummary(prev string, msgs []domain.Message) string {
	var parts []string
	if strings.TrimSpace(prev) != "" {
		parts = append(parts, strings.TrimSpace(prev))
	}
	for _, m := range msgs {
		if m.SenderType == domain.SenderTypeUser {
			if t := extractPartsText(m.PartsJSON); t != "" {
				parts = append(parts, "用户提及："+truncateRunes(t, 60))
			}
		}
	}
	combined := strings.Join(parts, "；")
	return truncateRunes(combined, 350)
}

func extractPartsText(partsJSON string) string {
	var parts []domain.Part
	if err := json.Unmarshal([]byte(partsJSON), &parts); err != nil {
		return ""
	}
	var out []string
	for _, p := range parts {
		if p.Text != "" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, " ")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
