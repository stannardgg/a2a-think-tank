package repository

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// MemoryRepo persists long-term memories with SQLite FTS5 + hybrid cosine retrieval.
type MemoryRepo struct {
	db *gorm.DB
}

func NewMemoryRepo(db *gorm.DB) *MemoryRepo {
	return &MemoryRepo{db: db}
}

func (r *MemoryRepo) Create(ctx context.Context, mem *domain.Memory) error {
	if err := r.db.WithContext(ctx).Create(mem).Error; err != nil {
		return err
	}
	_ = r.db.WithContext(ctx).Exec(
		"INSERT INTO memories_fts (memory_id, content) VALUES (?, ?)",
		mem.ID, mem.Content,
	).Error
	return nil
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
	if err := r.db.WithContext(ctx).Save(mem).Error; err != nil {
		return err
	}
	_ = r.db.WithContext(ctx).Exec("DELETE FROM memories_fts WHERE memory_id = ?", mem.ID).Error
	_ = r.db.WithContext(ctx).Exec(
		"INSERT INTO memories_fts (memory_id, content) VALUES (?, ?)",
		mem.ID, mem.Content,
	).Error
	return nil
}

func (r *MemoryRepo) Delete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.Memory{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	_ = r.db.WithContext(ctx).Exec("DELETE FROM memories_fts WHERE memory_id = ?", id).Error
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

// Recall retrieves the top-K relevant long-term memories across global, agent, and group scopes
// using hybrid scoring (FTS5 match + character n-gram cosine similarity + importance + recency).
func (r *MemoryRepo) Recall(ctx context.Context, agentID, conversationID, query string, topK int) ([]domain.Memory, error) {
	if topK <= 0 {
		topK = 5
	}

	var candidates []domain.Memory
	q := r.db.WithContext(ctx).Where(
		"scope = ? OR (scope = ? AND agent_id = ?) OR (scope = ? AND conversation_id = ?)",
		domain.MemoryScopeGlobal,
		domain.MemoryScopeAgent, agentID,
		domain.MemoryScopeGroup, conversationID,
	)
	if err := q.Find(&candidates).Error; err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	// Collect FTS5 hit IDs (best-effort; works for both CJK/ASCII terms).
	ftsHits := map[string]bool{}
	ftsQuery := sanitizeFTSQuery(query)
	if ftsQuery != "" {
		var ids []string
		if err := r.db.WithContext(ctx).Raw(
			"SELECT memory_id FROM memories_fts WHERE memories_fts MATCH ? LIMIT 20",
			ftsQuery,
		).Scan(&ids).Error; err == nil {
			for _, id := range ids {
				ftsHits[id] = true
			}
		}
	}

	queryVec := buildNgramVector(query)
	now := time.Now()

	type scored struct {
		mem   domain.Memory
		score float64
	}
	scoredList := make([]scored, 0, len(candidates))
	for _, m := range candidates {
		sim := CosineSimilarity(queryVec, buildNgramVector(m.Content))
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
		result = append(result, s.mem)
		idsToTouch = append(idsToTouch, s.mem.ID)
	}
	if len(idsToTouch) > 0 {
		_ = r.db.WithContext(ctx).Model(&domain.Memory{}).
			Where("id IN ?", idsToTouch).
			Update("last_accessed_at", now).Error
	}
	return result, nil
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
