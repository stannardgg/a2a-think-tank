package service

import (
	"encoding/json"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

const (
	defaultMaxCachedConversations   = 64
	defaultMaxCachedMessagesPerConv = 400
)

// MessagePage holds a chronologically ordered slice of messages along with cursor pagination metadata.
type MessagePage struct {
	Items         []domain.Message `json:"items"`
	Total         int64            `json:"total"`
	HasMoreBefore bool             `json:"has_more_before"`
	HasMoreAfter  bool             `json:"has_more_after"`
	OldestID      string           `json:"oldest_id,omitempty"`
	NewestID      string           `json:"newest_id,omitempty"`
	CacheHit      bool             `json:"cache_hit,omitempty"`
}

// MessagePageQuery configures how a conversation's message window is queried.
type MessagePageQuery struct {
	Limit           int
	Offset          int
	Latest          bool
	BeforeID        string
	AfterID         string
	AroundMessageID string
}

// CacheStats exposes runtime cache observability metrics.
type CacheStats struct {
	Hits                int64 `json:"hits"`
	Misses              int64 `json:"misses"`
	CachedConversations int   `json:"cached_conversations"`
	InFlightMessages    int   `json:"in_flight_messages"`
}

type cachedConversation struct {
	conv           *domain.Conversation
	tailLoaded     bool
	tailMessages   []domain.Message // chronological ASC, contiguous up to newest message
	msgIndex       map[string]int   // messageID -> index in tailMessages
	hasOlderInDB   bool
	totalCount     int64
	lastAccessNano atomic.Int64
}

type inFlightSnapshot struct {
	mu              sync.Mutex
	conversationID  string
	text            string
	toolEvents      []map[string]any
	findings        []any
	govEvents       []map[string]any
	dirty           bool
	cachedPartsJSON string
}

func (s *inFlightSnapshot) renderPartsJSON() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty && s.cachedPartsJSON != "" {
		return s.cachedPartsJSON
	}
	parts := make([]domain.Part, 0, 4)
	if len(s.govEvents) > 0 {
		parts = append(parts, domain.Part{
			Kind: "data",
			Data: map[string]any{
				"type":              "qa_governance",
				"governance_events": s.govEvents,
			},
		})
	}
	if len(s.toolEvents) > 0 {
		parts = append(parts, domain.Part{
			Kind: "data",
			Data: map[string]any{
				"type":   "tool_events",
				"events": s.toolEvents,
			},
		})
	}
	if len(s.findings) > 0 {
		parts = append(parts, domain.Part{
			Kind: "data",
			Data: map[string]any{
				"type":     "qa_findings",
				"findings": s.findings,
			},
		})
	}
	parts = append(parts, domain.Part{Kind: "text", Text: s.text})
	raw, err := json.Marshal(parts)
	if err != nil {
		return s.cachedPartsJSON
	}
	s.cachedPartsJSON = string(raw)
	s.dirty = false
	return s.cachedPartsJSON
}

// ConversationCache is a bounded, lock-friendly in-memory LRU cache for conversation metadata,
// recent message timelines, and live in-flight streaming buffers.
// It allows history browsing and session switching to read from RAM without contending on SQLite's
// single writer connection during heavy agent execution.
type ConversationCache struct {
	maxConversations int
	maxTailMessages  int

	mu           sync.RWMutex
	entries      map[string]*cachedConversation
	msgConvByID  map[string]string // cached messageID -> conversationID
	inFlight     map[string]*inFlightSnapshot
	inFlightConv map[string]int // conversationID -> active in-flight message count

	hits   atomic.Int64
	misses atomic.Int64
}

func NewConversationCache(maxConversations, maxTailMessages int) *ConversationCache {
	if maxConversations <= 0 {
		maxConversations = defaultMaxCachedConversations
	}
	if maxTailMessages <= 0 {
		maxTailMessages = defaultMaxCachedMessagesPerConv
	}
	return &ConversationCache{
		maxConversations: maxConversations,
		maxTailMessages:  maxTailMessages,
		entries:          make(map[string]*cachedConversation, maxConversations),
		msgConvByID:      make(map[string]string, maxConversations*32),
		inFlight:         make(map[string]*inFlightSnapshot),
		inFlightConv:     make(map[string]int),
	}
}

func (c *ConversationCache) MaxTailMessages() int {
	return c.maxTailMessages
}

func (c *ConversationCache) Stats() CacheStats {
	c.mu.RLock()
	cachedConvs := len(c.entries)
	inFlightCount := len(c.inFlight)
	c.mu.RUnlock()
	return CacheStats{
		Hits:                c.hits.Load(),
		Misses:              c.misses.Load(),
		CachedConversations: cachedConvs,
		InFlightMessages:    inFlightCount,
	}
}

func (c *ConversationCache) RecordMiss() {
	c.misses.Add(1)
}

func (c *ConversationCache) GetConversation(conversationID string) (*domain.Conversation, bool) {
	c.mu.RLock()
	entry, ok := c.entries[conversationID]
	if !ok || entry.conv == nil {
		c.mu.RUnlock()
		return nil, false
	}
	entry.lastAccessNano.Store(time.Now().UnixNano())
	cp := cloneConversation(entry.conv)
	c.mu.RUnlock()
	return cp, true
}

func (c *ConversationCache) PutConversation(conv *domain.Conversation) {
	if conv == nil || conv.ID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.ensureEntryLocked(conv.ID)
	entry.conv = cloneConversation(conv)
	entry.lastAccessNano.Store(time.Now().UnixNano())
}

func (c *ConversationCache) PopulateTail(conv *domain.Conversation, tailMsgs []domain.Message, totalCount int64, hasOlderInDB bool) {
	if conv == nil || conv.ID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	entry := c.ensureEntryLocked(conv.ID)
	entry.conv = cloneConversation(conv)

	// Clear stale msgConvByID pointers for previously cached messages in this conversation.
	for _, old := range entry.tailMessages {
		if c.msgConvByID[old.ID] == conv.ID {
			delete(c.msgConvByID, old.ID)
		}
	}

	copied := make([]domain.Message, len(tailMsgs))
	copy(copied, tailMsgs)
	if len(copied) > c.maxTailMessages {
		copied = copied[len(copied)-c.maxTailMessages:]
		hasOlderInDB = true
	}

	idxMap := make(map[string]int, len(copied))
	for i, m := range copied {
		idxMap[m.ID] = i
		c.msgConvByID[m.ID] = conv.ID
	}

	entry.tailMessages = copied
	entry.msgIndex = idxMap
	entry.tailLoaded = true
	entry.hasOlderInDB = hasOlderInDB
	if totalCount < int64(len(copied)) {
		totalCount = int64(len(copied))
	}
	entry.totalCount = totalCount
	entry.lastAccessNano.Store(time.Now().UnixNano())
}

// HasTailLoaded reports whether the conversation's tail window is already resident in memory.
func (c *ConversationCache) HasTailLoaded(conversationID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.entries[conversationID]
	return ok && entry.tailLoaded
}

// GetLatestWindow serves the latest `limit` messages from RAM when the cached tail covers it.
func (c *ConversationCache) GetLatestWindow(conversationID string, limit int) (*MessagePage, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.entries[conversationID]
	if !ok || !entry.tailLoaded {
		return nil, false
	}
	if len(entry.tailMessages) < limit && entry.hasOlderInDB {
		return nil, false
	}

	entry.lastAccessNano.Store(time.Now().UnixNano())
	c.hits.Add(1)

	n := len(entry.tailMessages)
	start := 0
	if n > limit {
		start = n - limit
	}
	items := c.overlayInFlightLocked(entry.tailMessages[start:])
	hasMoreBefore := entry.hasOlderInDB || start > 0
	return buildPage(items, entry.totalCount, hasMoreBefore, false, true), true
}

// GetBeforeWindow serves up to `limit` messages strictly older than beforeID from RAM when covered.
func (c *ConversationCache) GetBeforeWindow(conversationID, beforeID string, limit int) (*MessagePage, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.entries[conversationID]
	if !ok || !entry.tailLoaded {
		return nil, false
	}
	idx, exists := entry.msgIndex[beforeID]
	if !exists {
		return nil, false
	}
	if idx < limit && entry.hasOlderInDB {
		// Older messages beyond our cached tail exist in SQLite; fall back to DB.
		return nil, false
	}

	entry.lastAccessNano.Store(time.Now().UnixNano())
	c.hits.Add(1)

	start := idx - limit
	if start < 0 {
		start = 0
	}
	items := c.overlayInFlightLocked(entry.tailMessages[start:idx])
	hasMoreBefore := entry.hasOlderInDB || start > 0
	hasMoreAfter := idx < len(entry.tailMessages)
	return buildPage(items, entry.totalCount, hasMoreBefore, hasMoreAfter, true), true
}

// GetAfterWindow serves up to `limit` messages strictly newer than afterID from RAM when afterID is cached.
func (c *ConversationCache) GetAfterWindow(conversationID, afterID string, limit int) (*MessagePage, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.entries[conversationID]
	if !ok || !entry.tailLoaded {
		return nil, false
	}
	idx, exists := entry.msgIndex[afterID]
	if !exists {
		return nil, false
	}

	entry.lastAccessNano.Store(time.Now().UnixNano())
	c.hits.Add(1)

	start := idx + 1
	end := start + limit
	if end > len(entry.tailMessages) {
		end = len(entry.tailMessages)
	}
	var slice []domain.Message
	if start < len(entry.tailMessages) {
		slice = entry.tailMessages[start:end]
	}
	items := c.overlayInFlightLocked(slice)
	hasMoreBefore := entry.hasOlderInDB || start > 0
	hasMoreAfter := end < len(entry.tailMessages)
	return buildPage(items, entry.totalCount, hasMoreBefore, hasMoreAfter, true), true
}

// GetAroundWindow serves a window centered on aroundID from RAM when fully covered by the cached tail.
func (c *ConversationCache) GetAroundWindow(conversationID, aroundID string, limit int) (*MessagePage, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.entries[conversationID]
	if !ok || !entry.tailLoaded {
		return nil, false
	}
	idx, exists := entry.msgIndex[aroundID]
	if !exists {
		return nil, false
	}

	halfBefore := limit / 2
	halfAfter := limit - halfBefore - 1
	start := idx - halfBefore
	end := idx + 1 + halfAfter

	if start < 0 {
		if entry.hasOlderInDB {
			return nil, false
		}
		end += -start
		start = 0
	}
	if end > len(entry.tailMessages) {
		excess := end - len(entry.tailMessages)
		end = len(entry.tailMessages)
		start -= excess
		if start < 0 {
			if entry.hasOlderInDB {
				return nil, false
			}
			start = 0
		}
	}

	entry.lastAccessNano.Store(time.Now().UnixNano())
	c.hits.Add(1)

	items := c.overlayInFlightLocked(entry.tailMessages[start:end])
	hasMoreBefore := entry.hasOlderInDB || start > 0
	hasMoreAfter := end < len(entry.tailMessages)
	return buildPage(items, entry.totalCount, hasMoreBefore, hasMoreAfter, true), true
}

// GetOffsetWindow serves legacy (limit, offset) queries from RAM when the full conversation fits in cache.
func (c *ConversationCache) GetOffsetWindow(conversationID string, limit, offset int) (*MessagePage, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry, ok := c.entries[conversationID]
	if !ok || !entry.tailLoaded || entry.hasOlderInDB {
		return nil, false
	}

	entry.lastAccessNano.Store(time.Now().UnixNano())
	c.hits.Add(1)

	n := len(entry.tailMessages)
	if offset >= n {
		return buildPage([]domain.Message{}, entry.totalCount, n > 0, false, true), true
	}
	end := offset + limit
	if end > n {
		end = n
	}
	items := c.overlayInFlightLocked(entry.tailMessages[offset:end])
	return buildPage(items, entry.totalCount, offset > 0, end < n, true), true
}

// UpdateInFlight stores live streaming text / tool / governance state in RAM so reads during execution
// reflect up-to-the-moment agent progress without waiting for final SQLite flush.
func (c *ConversationCache) UpdateInFlight(
	conversationID string,
	messageID string,
	text string,
	toolEvents []map[string]any,
	findings []any,
	govEvents []map[string]any,
) {
	if messageID == "" {
		return
	}
	c.mu.Lock()
	snap, ok := c.inFlight[messageID]
	if !ok {
		snap = &inFlightSnapshot{conversationID: conversationID}
		c.inFlight[messageID] = snap
		c.inFlightConv[conversationID]++
	}
	c.mu.Unlock()

	// Copy slices outside the cache lock so concurrent readers are never blocked.
	var toolsCopy []map[string]any
	if len(toolEvents) > 0 {
		toolsCopy = make([]map[string]any, len(toolEvents))
		copy(toolsCopy, toolEvents)
	}
	var findingsCopy []any
	if len(findings) > 0 {
		findingsCopy = make([]any, len(findings))
		copy(findingsCopy, findings)
	}
	var govCopy []map[string]any
	if len(govEvents) > 0 {
		govCopy = make([]map[string]any, len(govEvents))
		copy(govCopy, govEvents)
	}

	snap.mu.Lock()
	snap.text = text
	snap.toolEvents = toolsCopy
	snap.findings = findingsCopy
	snap.govEvents = govCopy
	snap.dirty = true
	snap.mu.Unlock()
}

// ClearInFlight removes the temporary streaming buffer once a message reaches a terminal state.
func (c *ConversationCache) ClearInFlight(messageID string) {
	if messageID == "" {
		return
	}
	c.mu.Lock()
	if snap, ok := c.inFlight[messageID]; ok {
		delete(c.inFlight, messageID)
		if rem := c.inFlightConv[snap.conversationID] - 1; rem <= 0 {
			delete(c.inFlightConv, snap.conversationID)
		} else {
			c.inFlightConv[snap.conversationID] = rem
		}
	}
	c.mu.Unlock()
}

// OverlayInFlight returns a copy of msgs with live streaming buffers overlaid onto in-flight messages.
func (c *ConversationCache) OverlayInFlight(msgs []domain.Message) []domain.Message {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.overlayInFlightLocked(msgs)
}

func (c *ConversationCache) overlayInFlightLocked(msgs []domain.Message) []domain.Message {
	out := make([]domain.Message, len(msgs))
	copy(out, msgs)
	if len(c.inFlight) == 0 {
		return out
	}
	for i := range out {
		if snap, ok := c.inFlight[out[i].ID]; ok {
			if partsJSON := snap.renderPartsJSON(); partsJSON != "" {
				out[i].PartsJSON = partsJSON
			}
		}
	}
	return out
}

// OnMessageCreated keeps the cached tail coherent whenever a message is inserted into SQLite.
func (c *ConversationCache) OnMessageCreated(msg *domain.Message) {
	if msg == nil || msg.ConversationID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[msg.ConversationID]
	if !ok || !entry.tailLoaded {
		return
	}

	cp := *msg
	if existingIdx, exists := entry.msgIndex[cp.ID]; exists {
		entry.tailMessages[existingIdx] = cp
		entry.lastAccessNano.Store(time.Now().UnixNano())
		return
	}

	n := len(entry.tailMessages)
	if n == 0 || compareMessages(entry.tailMessages[n-1], cp) < 0 {
		entry.tailMessages = append(entry.tailMessages, cp)
		entry.msgIndex[cp.ID] = n
		c.msgConvByID[cp.ID] = cp.ConversationID
	} else if entry.hasOlderInDB && compareMessages(cp, entry.tailMessages[0]) < 0 {
		// Inserted strictly before the cached tail window; only increment totalCount.
		entry.totalCount++
		entry.lastAccessNano.Store(time.Now().UnixNano())
		return
	} else {
		insertAt := sort.Search(n, func(i int) bool {
			return compareMessages(entry.tailMessages[i], cp) > 0
		})
		entry.tailMessages = append(entry.tailMessages, domain.Message{})
		copy(entry.tailMessages[insertAt+1:], entry.tailMessages[insertAt:])
		entry.tailMessages[insertAt] = cp
		c.rebuildIndexLocked(entry, cp.ConversationID)
	}

	entry.totalCount++
	if len(entry.tailMessages) > c.maxTailMessages {
		excess := len(entry.tailMessages) - c.maxTailMessages
		for i := 0; i < excess; i++ {
			evictedID := entry.tailMessages[i].ID
			if c.msgConvByID[evictedID] == cp.ConversationID {
				delete(c.msgConvByID, evictedID)
			}
		}
		entry.tailMessages = append([]domain.Message(nil), entry.tailMessages[excess:]...)
		entry.hasOlderInDB = true
		c.rebuildIndexLocked(entry, cp.ConversationID)
	}
	entry.lastAccessNano.Store(time.Now().UnixNano())
}

// OnMessageUpdated keeps the cached message status and parts coherent on Write-Through updates.
func (c *ConversationCache) OnMessageUpdated(messageID string, status domain.MessageStatus, partsJSON, errMsg string) {
	if messageID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	convID, ok := c.msgConvByID[messageID]
	if !ok {
		return
	}
	entry, ok := c.entries[convID]
	if !ok || !entry.tailLoaded {
		return
	}
	idx, exists := entry.msgIndex[messageID]
	if !exists || idx < 0 || idx >= len(entry.tailMessages) {
		return
	}
	entry.tailMessages[idx].Status = status
	entry.tailMessages[idx].ErrorMessage = errMsg
	if partsJSON != "" {
		entry.tailMessages[idx].PartsJSON = partsJSON
		entry.tailMessages[idx].SearchText = domain.ExtractPartsSearchText(partsJSON)
	}
	entry.lastAccessNano.Store(time.Now().UnixNano())
}

// OnConversationMutated keeps cached conversation metadata coherent on updates or deletes.
func (c *ConversationCache) OnConversationMutated(event, conversationID string, conv *domain.Conversation) {
	if conversationID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	switch event {
	case "delete":
		c.evictLocked(conversationID)
	case "update":
		if entry, ok := c.entries[conversationID]; ok {
			if conv != nil {
				// Preserve existing preloaded Members if the update payload omitted them.
				next := cloneConversation(conv)
				if len(next.Members) == 0 && entry.conv != nil && len(entry.conv.Members) > 0 {
					next.Members = append([]domain.ConversationMember(nil), entry.conv.Members...)
				}
				entry.conv = next
			} else {
				entry.conv = nil
			}
			entry.lastAccessNano.Store(time.Now().UnixNano())
		}
	case "touch":
		if entry, ok := c.entries[conversationID]; ok && entry.conv != nil {
			entry.conv.UpdatedAt = time.Now()
			entry.lastAccessNano.Store(time.Now().UnixNano())
		}
	case "member_changed":
		if entry, ok := c.entries[conversationID]; ok {
			entry.conv = nil
		}
	}
}

// InvalidateConversation removes a conversation from the cache.
func (c *ConversationCache) InvalidateConversation(conversationID string) {
	c.mu.Lock()
	c.evictLocked(conversationID)
	c.mu.Unlock()
}

// InvalidateAll clears all cached conversation timelines (while leaving active in-flight buffers untouched).
func (c *ConversationCache) InvalidateAll() {
	c.mu.Lock()
	c.entries = make(map[string]*cachedConversation, c.maxConversations)
	c.msgConvByID = make(map[string]string, c.maxConversations*32)
	c.mu.Unlock()
}

func (c *ConversationCache) ensureEntryLocked(conversationID string) *cachedConversation {
	if existing, ok := c.entries[conversationID]; ok {
		return existing
	}
	if len(c.entries) >= c.maxConversations {
		c.evictOldestLocked()
	}
	entry := &cachedConversation{
		msgIndex: make(map[string]int),
	}
	entry.lastAccessNano.Store(time.Now().UnixNano())
	c.entries[conversationID] = entry
	return entry
}

func (c *ConversationCache) evictOldestLocked() {
	var victimID string
	var oldest int64
	first := true

	for id, entry := range c.entries {
		if c.inFlightConv[id] > 0 {
			continue
		}
		ts := entry.lastAccessNano.Load()
		if first || ts < oldest {
			victimID = id
			oldest = ts
			first = false
		}
	}
	// If all cached conversations are currently streaming, evict the oldest among them anyway.
	if victimID == "" {
		for id, entry := range c.entries {
			ts := entry.lastAccessNano.Load()
			if first || ts < oldest {
				victimID = id
				oldest = ts
				first = false
			}
		}
	}
	if victimID != "" {
		c.evictLocked(victimID)
	}
}

func (c *ConversationCache) evictLocked(conversationID string) {
	entry, ok := c.entries[conversationID]
	if !ok {
		return
	}
	for _, m := range entry.tailMessages {
		if c.msgConvByID[m.ID] == conversationID {
			delete(c.msgConvByID, m.ID)
		}
	}
	delete(c.entries, conversationID)
}

func (c *ConversationCache) rebuildIndexLocked(entry *cachedConversation, conversationID string) {
	entry.msgIndex = make(map[string]int, len(entry.tailMessages))
	for i, m := range entry.tailMessages {
		entry.msgIndex[m.ID] = i
		c.msgConvByID[m.ID] = conversationID
	}
}

func compareMessages(a, b domain.Message) int {
	if a.CreatedAt.Before(b.CreatedAt) {
		return -1
	}
	if a.CreatedAt.After(b.CreatedAt) {
		return 1
	}
	if a.ID < b.ID {
		return -1
	}
	if a.ID > b.ID {
		return 1
	}
	return 0
}

func cloneConversation(src *domain.Conversation) *domain.Conversation {
	if src == nil {
		return nil
	}
	cp := *src
	if src.ModeratorAgentID != nil {
		v := *src.ModeratorAgentID
		cp.ModeratorAgentID = &v
	}
	if src.SummaryUptoMsgID != nil {
		v := *src.SummaryUptoMsgID
		cp.SummaryUptoMsgID = &v
	}
	if len(src.Members) > 0 {
		cp.Members = make([]domain.ConversationMember, len(src.Members))
		copy(cp.Members, src.Members)
	}
	return &cp
}

func buildPage(items []domain.Message, total int64, hasMoreBefore, hasMoreAfter, cacheHit bool) *MessagePage {
	if items == nil {
		items = []domain.Message{}
	}
	page := &MessagePage{
		Items:         items,
		Total:         total,
		HasMoreBefore: hasMoreBefore,
		HasMoreAfter:  hasMoreAfter,
		CacheHit:      cacheHit,
	}
	if len(items) > 0 {
		page.OldestID = items[0].ID
		page.NewestID = items[len(items)-1].ID
	}
	return page
}
