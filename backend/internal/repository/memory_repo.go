package repository

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

const (
	// recallFTSLimit caps the BM25-ranked FTS5 candidates considered during recall.
	recallFTSLimit = 60
	// recallTopImportanceLimit caps the importance/recency candidates always considered.
	recallTopImportanceLimit = 60
	// recallCandidateLimit is the hard bound on candidates re-ranked in memory.
	recallCandidateLimit = 120
	// memoryTouchInterval is how often batched last_accessed_at updates are flushed.
	memoryTouchInterval = 2 * time.Second
	// memoryTouchPendingLimit flushes early once this many distinct IDs are queued.
	memoryTouchPendingLimit = 64
)

// MemoryRepo persists long-term memories with SQLite FTS5 + hybrid cosine retrieval.
type MemoryRepo struct {
	db *gorm.DB

	ngramMu    sync.RWMutex
	ngramCache map[string]ngramCacheEntry

	touchMu      sync.Mutex
	touchPending map[string]time.Time

	touchLifecycleMu sync.Mutex
	touchCancel      context.CancelFunc
	touchDone        chan struct{}
	touchWake        chan struct{}
	touchClosed      bool
}

type ngramCacheEntry struct {
	contentHash string
	vec         map[string]float64
}

func NewMemoryRepo(db *gorm.DB) *MemoryRepo {
	return &MemoryRepo{db: db}
}

func (r *MemoryRepo) Create(ctx context.Context, mem *domain.Memory) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(mem).Error; err != nil {
			return err
		}
		if FTSAvailable() {
			_ = tx.Exec(
				"INSERT INTO memories_fts (memory_id, content) VALUES (?, ?)",
				mem.ID, mem.Content,
			).Error
		}
		return nil
	})
}

func (r *MemoryRepo) GetByID(ctx context.Context, id string) (*domain.Memory, error) {
	var mem domain.Memory
	err := r.db.WithContext(ctx).First(&mem, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &mem, err
}

func (r *MemoryRepo) Update(ctx context.Context, mem *domain.Memory) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(mem).Error; err != nil {
			return err
		}
		if FTSAvailable() {
			_ = tx.Exec("DELETE FROM memories_fts WHERE memory_id = ?", mem.ID).Error
			_ = tx.Exec(
				"INSERT INTO memories_fts (memory_id, content) VALUES (?, ?)",
				mem.ID, mem.Content,
			).Error
		}
		return nil
	})
}

func (r *MemoryRepo) Delete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.Memory{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	if FTSAvailable() {
		_ = r.db.WithContext(ctx).Exec("DELETE FROM memories_fts WHERE memory_id = ?", id).Error
	}
	return nil
}

// List returns memories filtered by optional scope, agentID, and keyword query.
func (r *MemoryRepo) List(ctx context.Context, scope *domain.MemoryScope, agentID *string, query string, limit int) ([]domain.Memory, error) {
	q := r.db.WithContext(ctx).Order("importance DESC, updated_at DESC")
	if scope != nil && *scope != "" {
		q = q.Where("scope = ?", *scope)
	}
	if agentID != nil && *agentID != "" {
		q = q.Where("agent_id = ?", *agentID)
	}
	trimmed := strings.TrimSpace(query)
	if trimmed != "" {
		q = q.Where("content LIKE ?", "%"+trimmed+"%")
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	q = q.Limit(limit)
	var items []domain.Memory
	err := q.Find(&items).Error
	return items, err
}

// ListForDedupe loads visible memories for the given agent/conversation in bounded pages,
// newest first, so extraction deduplication never scans the whole memories table.
func (r *MemoryRepo) ListForDedupe(ctx context.Context, agentID, conversationID string, limit int) ([]domain.Memory, error) {
	if limit <= 0 {
		limit = 300
	}
	var items []domain.Memory
	err := r.db.WithContext(ctx).
		Where(
			"scope = ? OR (scope = ? AND agent_id = ?) OR (scope = ? AND conversation_id = ?)",
			domain.MemoryScopeGlobal,
			domain.MemoryScopeAgent, agentID,
			domain.MemoryScopeGroup, conversationID,
		).
		Order("updated_at DESC").
		Limit(limit).
		Find(&items).Error
	return items, err
}

// Recall retrieves the top-K relevant long-term memories across global, agent, and group scopes
// using hybrid scoring (FTS5/BM25 prefiltered candidates + character n-gram cosine similarity +
// importance + recency). Candidate selection is bounded (no full-table load), and last_accessed_at
// updates are batched asynchronously so recall never contends for the single SQLite writer.
func (r *MemoryRepo) Recall(ctx context.Context, agentID, conversationID, query string, topK int) ([]domain.Memory, error) {
	if topK <= 0 {
		topK = 5
	}

	scopeWhere := "scope = ? OR (scope = ? AND agent_id = ?) OR (scope = ? AND conversation_id = ?)"
	scopeArgs := []any{
		domain.MemoryScopeGlobal,
		domain.MemoryScopeAgent, agentID,
		domain.MemoryScopeGroup, conversationID,
	}

	candidates := make([]domain.Memory, 0, recallCandidateLimit)
	seen := make(map[string]struct{}, recallCandidateLimit)
	appendCandidates := func(items []domain.Memory) {
		for _, m := range items {
			if _, ok := seen[m.ID]; ok || len(candidates) >= recallCandidateLimit {
				continue
			}
			seen[m.ID] = struct{}{}
			candidates = append(candidates, m)
		}
	}

	ftsHits := map[string]bool{}
	// Trigram FTS cannot match terms shorter than 3 runes (e.g. 2-character CJK words); those
	// queries skip FTS entirely and rely on the importance/recency candidates + n-gram scoring
	// instead of degrading into a full-table LIKE scan.
	ftsQuery := ""
	if ftsEligibleQuery(query) {
		ftsQuery = sanitizeFTSQuery(query)
	}
	if ftsQuery != "" && FTSAvailable() {
		// Apply the scope predicate inside the ranked query before LIMIT so memories from other
		// agents/conversations can never crowd out this caller's top matches.
		var matched []domain.Memory
		args := []any{ftsQuery}
		args = append(args, scopeArgs...)
		args = append(args, recallFTSLimit)
		if err := r.db.WithContext(ctx).Raw(
			"SELECT m.* FROM memories_fts f JOIN memories m ON m.id = f.memory_id "+
				"WHERE memories_fts MATCH ? AND ("+scopeWhere+") "+
				"ORDER BY bm25(memories_fts) LIMIT ?",
			args...,
		).Scan(&matched).Error; err == nil && len(matched) > 0 {
			for _, m := range matched {
				ftsHits[m.ID] = true
			}
			appendCandidates(matched)
		}
	}

	// Always include the most important / recently updated memories so low-lexical-overlap
	// but high-importance facts are never starved by the FTS prefilter.
	var topImp []domain.Memory
	if err := r.db.WithContext(ctx).
		Where("("+scopeWhere+")", scopeArgs...).
		Order("importance DESC, updated_at DESC").
		Limit(recallTopImportanceLimit).
		Find(&topImp).Error; err != nil {
		return nil, err
	}
	appendCandidates(topImp)

	if len(candidates) == 0 {
		return nil, nil
	}

	queryVec := buildNgramVector(query)
	now := time.Now()

	type scored struct {
		mem   domain.Memory
		score float64
	}
	scoredList := make([]scored, 0, len(candidates))
	for i := range candidates {
		m := candidates[i]
		sim := CosineSimilarity(queryVec, r.cachedNgramVector(m.ID, m.Content))
		ftsBoost := 0.0
		if ftsHits[m.ID] {
			ftsBoost = 0.25
		}
		days := now.Sub(m.LastAccessedAt).Hours() / 24.0
		if days < 0 {
			days = 0
		}
		recency := 1.0 / (1.0 + days*0.05)

		// Hybrid score: semantic/lexical similarity + FTS hit + importance + recency
		total := sim*0.55 + ftsBoost + m.Importance*0.15 + recency*0.05
		// Always allow high-importance global/agent facts if query is short, otherwise require minimal relevance.
		if sim > 0.05 || ftsBoost > 0 || m.Importance >= 0.75 {
			scoredList = append(scoredList, scored{mem: m, score: total})
		}
	}

	sort.Slice(scoredList, func(i, j int) bool {
		return scoredList[i].score > scoredList[j].score
	})

	if len(scoredList) > topK {
		scoredList = scoredList[:topK]
	}

	result := make([]domain.Memory, 0, len(scoredList))
	idsToTouch := make([]string, 0, len(scoredList))
	for _, s := range scoredList {
		mem := s.mem
		mem.LastAccessedAt = now
		result = append(result, mem)
		idsToTouch = append(idsToTouch, s.mem.ID)
	}
	if len(idsToTouch) > 0 {
		r.touchAsync(idsToTouch, now)
	}
	return result, nil
}

func (r *MemoryRepo) cachedNgramVector(id, content string) map[string]float64 {
	r.ngramMu.RLock()
	if r.ngramCache != nil {
		if entry, ok := r.ngramCache[id]; ok && entry.contentHash == content {
			r.ngramMu.RUnlock()
			return entry.vec
		}
	}
	r.ngramMu.RUnlock()

	vec := buildNgramVector(content)

	r.ngramMu.Lock()
	if r.ngramCache == nil || len(r.ngramCache) > 2000 {
		r.ngramCache = make(map[string]ngramCacheEntry)
	}
	r.ngramCache[id] = ngramCacheEntry{contentHash: content, vec: vec}
	r.ngramMu.Unlock()
	return vec
}

// touchAsync queues memory IDs for a batched last_accessed_at update. The flush runs on a
// background goroutine (debounced), never on the recall critical path.
func (r *MemoryRepo) touchAsync(ids []string, at time.Time) {
	r.ensureTouchLoop()
	r.touchMu.Lock()
	if r.touchPending == nil {
		r.touchPending = make(map[string]time.Time, len(ids))
	}
	for _, id := range ids {
		r.touchPending[id] = at
	}
	pending := len(r.touchPending)
	r.touchMu.Unlock()
	if pending >= memoryTouchPendingLimit {
		// Wake the background loop instead of doing a synchronous DB write on the recall path.
		select {
		case r.touchWake <- struct{}{}:
		default:
		}
	}
}

// ensureTouchLoop starts the single background access-touch flusher on first use.
func (r *MemoryRepo) ensureTouchLoop() {
	r.touchLifecycleMu.Lock()
	defer r.touchLifecycleMu.Unlock()
	if r.touchDone != nil || r.touchClosed {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.touchCancel = cancel
	r.touchDone = make(chan struct{})
	if r.touchWake == nil {
		r.touchWake = make(chan struct{}, 1)
	}
	go r.touchLoop(ctx)
}

func (r *MemoryRepo) touchLoop(ctx context.Context) {
	defer close(r.touchDone)
	ticker := time.NewTicker(memoryTouchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// Final flush with a bounded context so queued touches are not lost on shutdown.
			flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = r.FlushAccessTouches(flushCtx)
			cancel()
			return
		case <-ticker.C:
			_ = r.FlushAccessTouches(ctx)
		case <-r.touchWake:
			_ = r.FlushAccessTouches(ctx)
		}
	}
}

// Close stops the background touch flusher, flushes pending updates, and waits for the loop to
// exit or for ctx to expire. Safe to call multiple times and on a never-started repo.
func (r *MemoryRepo) Close(ctx context.Context) {
	r.touchLifecycleMu.Lock()
	r.touchClosed = true
	cancel := r.touchCancel
	done := r.touchDone
	r.touchLifecycleMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done == nil {
		_ = r.FlushAccessTouches(ctx)
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// ftsEligibleQuery reports whether the longest alphanumeric run in q is at least 3 runes,
// matching the minimum token length of the trigram tokenizer.
func ftsEligibleQuery(q string) bool {
	run := 0
	for _, ch := range q {
		if unicode.IsLetter(ch) || unicode.IsDigit(ch) {
			run++
			if run >= 3 {
				return true
			}
		} else {
			run = 0
		}
	}
	return false
}

// FlushAccessTouches writes all queued last_accessed_at updates in a single UPDATE statement.
func (r *MemoryRepo) FlushAccessTouches(ctx context.Context) error {
	r.touchMu.Lock()
	if len(r.touchPending) == 0 {
		r.touchMu.Unlock()
		return nil
	}
	pending := r.touchPending
	r.touchPending = make(map[string]time.Time)
	r.touchMu.Unlock()

	ids := make([]string, 0, len(pending))
	var latest time.Time
	for id, at := range pending {
		ids = append(ids, id)
		if at.After(latest) {
			latest = at
		}
	}
	if latest.IsZero() {
		latest = time.Now()
	}
	// Bound the IN list so a huge batch never exceeds SQLite's variable limit.
	const chunk = 400
	for start := 0; start < len(ids); start += chunk {
		end := start + chunk
		if end > len(ids) {
			end = len(ids)
		}
		if err := r.db.WithContext(ctx).
			Model(&domain.Memory{}).
			Where("id IN ?", ids[start:end]).
			UpdateColumn("last_accessed_at", latest).Error; err != nil {
			// Re-queue failed IDs for a later retry without blocking callers.
			r.touchMu.Lock()
			if r.touchPending == nil {
				r.touchPending = make(map[string]time.Time)
			}
			for _, id := range ids[start:end] {
				r.touchPending[id] = latest
			}
			r.touchMu.Unlock()
			return err
		}
	}
	return nil
}

// CosineSimilarity computes cosine similarity between two n-gram frequency maps.
func CosineSimilarity(a, b map[string]float64) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	var dot, normA, normB float64
	for k, va := range a {
		normA += va * va
		if vb, ok := b[k]; ok {
			dot += va * vb
		}
	}
	for _, vb := range b {
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// TextSimilarity exposes normalized similarity for memory deduplication.
func TextSimilarity(a, b string) float64 {
	return CosineSimilarity(buildNgramVector(a), buildNgramVector(b))
}

func buildNgramVector(text string) map[string]float64 {
	var runes []rune
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			runes = append(runes, r)
		}
	}
	vec := make(map[string]float64)
	for i := 0; i < len(runes); i++ {
		vec[string(runes[i:i+1])] += 0.3
		if i+2 <= len(runes) {
			vec[string(runes[i:i+2])] += 1.0
		}
		if i+3 <= len(runes) {
			vec[string(runes[i:i+3])] += 1.2
		}
	}
	return vec
}

func sanitizeFTSQuery(q string) string {
	var tokens []string
	var cur []rune
	for _, r := range q {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur = append(cur, r)
		} else if len(cur) > 0 {
			tokens = append(tokens, `"`+string(cur)+`"`)
			cur = nil
		}
	}
	if len(cur) > 0 {
		tokens = append(tokens, `"`+string(cur)+`"`)
	}
	if len(tokens) == 0 {
		return ""
	}
	if len(tokens) > 8 {
		tokens = tokens[:8]
	}
	return strings.Join(tokens, " OR ")
}
