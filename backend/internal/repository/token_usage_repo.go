package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TokenUsageRepo persists LLM token consumption records and maintains materialized
// incremental rollups (global / per-day / per-conversation / per-task-run) so hot-path
// reads are single-row primary-key lookups instead of full-table SUM scans.
type TokenUsageRepo struct {
	db *gorm.DB
}

func NewTokenUsageRepo(db *gorm.DB) *TokenUsageRepo {
	return &TokenUsageRepo{db: db}
}

type tokenUsageDelta struct {
	InputTokens    int64
	OutputTokens   int64
	TotalTokens    int64
	EstimatedCalls int64
	LastUsedAt     time.Time
}

// Create persists one raw usage record and incrementally upserts its rollups atomically.
func (r *TokenUsageRepo) Create(ctx context.Context, rec *domain.TokenUsageRecord) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(rec).Error; err != nil {
			return err
		}
		return upsertTokenUsageRollups(tx, rec)
	})
}

func upsertTokenUsageRollups(tx *gorm.DB, rec *domain.TokenUsageRecord) error {
	delta := tokenUsageDelta{
		InputTokens:    rec.InputTokens,
		OutputTokens:   rec.OutputTokens,
		TotalTokens:    rec.TotalTokens,
		EstimatedCalls: 0,
		LastUsedAt:     rec.CreatedAt,
	}
	if rec.Estimated {
		delta.EstimatedCalls = 1
	}
	if delta.LastUsedAt.IsZero() {
		delta.LastUsedAt = time.Now()
	}

	targets := []struct{ scope, key string }{
		{domain.TokenUsageScopeGlobal, ""},
		{domain.TokenUsageScopeDay, rec.DayKey},
	}
	if strings.TrimSpace(rec.ConversationID) != "" {
		targets = append(targets, struct{ scope, key string }{domain.TokenUsageScopeConversation, rec.ConversationID})
	}
	if strings.TrimSpace(rec.TaskRunID) != "" {
		targets = append(targets, struct{ scope, key string }{domain.TokenUsageScopeTaskRun, rec.TaskRunID})
	}

	for _, t := range targets {
		if t.key == "" && t.scope != domain.TokenUsageScopeGlobal {
			continue
		}
		row := domain.TokenUsageRollup{
			Scope:          t.scope,
			ScopeKey:       t.key,
			InputTokens:    delta.InputTokens,
			OutputTokens:   delta.OutputTokens,
			TotalTokens:    delta.TotalTokens,
			CallCount:      1,
			EstimatedCalls: delta.EstimatedCalls,
			LastUsedAt:     delta.LastUsedAt,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "scope"}, {Name: "scope_key"}},
			DoUpdates: clause.Assignments(map[string]any{
				"input_tokens":    gorm.Expr("token_usage_rollups.input_tokens + ?", delta.InputTokens),
				"output_tokens":   gorm.Expr("token_usage_rollups.output_tokens + ?", delta.OutputTokens),
				"total_tokens":    gorm.Expr("token_usage_rollups.total_tokens + ?", delta.TotalTokens),
				"call_count":      gorm.Expr("token_usage_rollups.call_count + 1"),
				"estimated_calls": gorm.Expr("token_usage_rollups.estimated_calls + ?", delta.EstimatedCalls),
				"last_used_at":    gorm.Expr("MAX(token_usage_rollups.last_used_at, excluded.last_used_at)"),
			}),
		}).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *TokenUsageRepo) getRollup(ctx context.Context, scope, key string) (*domain.TokenUsageRollup, error) {
	var row domain.TokenUsageRollup
	err := r.db.WithContext(ctx).
		Where("scope = ? AND scope_key = ?", scope, key).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *TokenUsageRepo) GetAllTimeTotals(ctx context.Context) (*domain.TokenUsageTotals, error) {
	row, err := r.getRollup(ctx, domain.TokenUsageScopeGlobal, "")
	if errors.Is(err, ErrNotFound) {
		return &domain.TokenUsageTotals{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain.TokenUsageTotals{
		InputTokens:    row.InputTokens,
		OutputTokens:   row.OutputTokens,
		TotalTokens:    row.TotalTokens,
		CallCount:      row.CallCount,
		EstimatedCalls: row.EstimatedCalls,
	}, nil
}

func (r *TokenUsageRepo) GetTaskRunTotals(ctx context.Context, taskRunID string) (*domain.TokenUsageTotals, error) {
	row, err := r.getRollup(ctx, domain.TokenUsageScopeTaskRun, taskRunID)
	if errors.Is(err, ErrNotFound) {
		return &domain.TokenUsageTotals{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain.TokenUsageTotals{
		InputTokens:    row.InputTokens,
		OutputTokens:   row.OutputTokens,
		TotalTokens:    row.TotalTokens,
		CallCount:      row.CallCount,
		EstimatedCalls: row.EstimatedCalls,
	}, nil
}

func (r *TokenUsageRepo) GetDayStats(ctx context.Context, dayKey string) (*domain.DailyTokenStats, error) {
	row, err := r.getRollup(ctx, domain.TokenUsageScopeDay, dayKey)
	if errors.Is(err, ErrNotFound) {
		return &domain.DailyTokenStats{Date: dayKey}, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain.DailyTokenStats{
		Date:           dayKey,
		InputTokens:    row.InputTokens,
		OutputTokens:   row.OutputTokens,
		TotalTokens:    row.TotalTokens,
		CallCount:      row.CallCount,
		EstimatedCalls: row.EstimatedCalls,
	}, nil
}

// ListDailyStats returns daily aggregated token usage over the most recent `days` calendar days (newest first).
func (r *TokenUsageRepo) ListDailyStats(ctx context.Context, days int) ([]domain.DailyTokenStats, error) {
	if days <= 0 {
		days = 30
	}
	if days > 365 {
		days = 365
	}
	cutoff := time.Now().In(time.Local).AddDate(0, 0, -(days - 1)).Format("2006-01-02")

	var rows []domain.TokenUsageRollup
	err := r.db.WithContext(ctx).
		Where("scope = ? AND scope_key >= ?", domain.TokenUsageScopeDay, cutoff).
		Order("scope_key DESC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}

	out := make([]domain.DailyTokenStats, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.DailyTokenStats{
			Date:           row.ScopeKey,
			InputTokens:    row.InputTokens,
			OutputTokens:   row.OutputTokens,
			TotalTokens:    row.TotalTokens,
			CallCount:      row.CallCount,
			EstimatedCalls: row.EstimatedCalls,
		})
	}
	return out, nil
}

func (r *TokenUsageRepo) GetConversationStats(ctx context.Context, conversationID string) (*domain.ConversationTokenStats, error) {
	var row *domain.TokenUsageRollup
	var lastUsed sql.NullString

	rollup, err := r.getRollup(ctx, domain.TokenUsageScopeConversation, conversationID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	if rollup != nil {
		row = rollup
	}

	var convMeta struct {
		Title string
		Type  domain.ConversationType
	}
	_ = r.db.WithContext(ctx).
		Unscoped().
		Model(&domain.Conversation{}).
		Select("title, type").
		Where("id = ?", conversationID).
		Scan(&convMeta).Error

	stats := &domain.ConversationTokenStats{
		ConversationID:    conversationID,
		ConversationTitle: convMeta.Title,
		ConversationType:  convMeta.Type,
	}
	if row != nil {
		stats.InputTokens = row.InputTokens
		stats.OutputTokens = row.OutputTokens
		stats.TotalTokens = row.TotalTokens
		stats.CallCount = row.CallCount
		stats.EstimatedCalls = row.EstimatedCalls
		if !row.LastUsedAt.IsZero() {
			t := row.LastUsedAt
			stats.LastUsedAt = &t
		}
	}
	_ = lastUsed
	return stats, nil
}

// ListConversationStats returns aggregated token usage per conversation, including all active
// conversations (even with 0 usage) as well as any conversations with historical token usage.
func (r *TokenUsageRepo) ListConversationStats(ctx context.Context) ([]domain.ConversationTokenStats, error) {
	var aggRows []domain.TokenUsageRollup
	if err := r.db.WithContext(ctx).
		Where("scope = ?", domain.TokenUsageScopeConversation).
		Order("total_tokens DESC, last_used_at DESC").
		Find(&aggRows).Error; err != nil {
		return nil, err
	}

	var allConvs []struct {
		ID        string
		Title     string
		Type      domain.ConversationType
		DeletedAt gorm.DeletedAt
		UpdatedAt time.Time
	}
	if err := r.db.WithContext(ctx).
		Unscoped().
		Model(&domain.Conversation{}).
		Select("id, title, type, deleted_at, updated_at").
		Order("updated_at DESC").
		Find(&allConvs).Error; err != nil {
		return nil, err
	}

	convMetaByID := make(map[string]struct {
		Title   string
		Type    domain.ConversationType
		Deleted bool
	}, len(allConvs))
	for _, c := range allConvs {
		convMetaByID[c.ID] = struct {
			Title   string
			Type    domain.ConversationType
			Deleted bool
		}{
			Title:   c.Title,
			Type:    c.Type,
			Deleted: c.DeletedAt.Valid,
		}
	}

	seen := make(map[string]bool, len(aggRows)+len(allConvs))
	out := make([]domain.ConversationTokenStats, 0, len(aggRows)+len(allConvs))

	for _, row := range aggRows {
		convID := row.ScopeKey
		seen[convID] = true
		title := convID
		convType := domain.ConversationTypeDirect
		if meta, ok := convMetaByID[convID]; ok {
			if strings.TrimSpace(meta.Title) != "" {
				title = meta.Title
				if meta.Deleted {
					title += "（已删除）"
				}
			}
			if meta.Type != "" {
				convType = meta.Type
			}
		}
		var lastUsedAt *time.Time
		if !row.LastUsedAt.IsZero() {
			t := row.LastUsedAt
			lastUsedAt = &t
		}
		out = append(out, domain.ConversationTokenStats{
			ConversationID:    convID,
			ConversationTitle: title,
			ConversationType:  convType,
			InputTokens:       row.InputTokens,
			OutputTokens:      row.OutputTokens,
			TotalTokens:       row.TotalTokens,
			CallCount:         row.CallCount,
			EstimatedCalls:    row.EstimatedCalls,
			LastUsedAt:        lastUsedAt,
		})
	}

	// Include active conversations with zero token usage so users see every current chat in the dashboard.
	for _, c := range allConvs {
		if c.DeletedAt.Valid || seen[c.ID] {
			continue
		}
		out = append(out, domain.ConversationTokenStats{
			ConversationID:    c.ID,
			ConversationTitle: c.Title,
			ConversationType:  c.Type,
		})
	}

	return out, nil
}

func (r *TokenUsageRepo) ListRecords(ctx context.Context, conversationID string, limit int) ([]domain.TokenUsageRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	q := r.db.WithContext(ctx).Model(&domain.TokenUsageRecord{}).Order("created_at DESC").Limit(limit)
	if trimmed := strings.TrimSpace(conversationID); trimmed != "" {
		q = q.Where("conversation_id = ?", trimmed)
	}
	var records []domain.TokenUsageRecord
	if err := q.Find(&records).Error; err != nil {
		return nil, err
	}
	return records, nil
}

// backfillTokenUsageRollups rebuilds materialized rollups from legacy token_usage_records rows
// when upgrading databases that predate the rollup table.
func backfillTokenUsageRollups(db *gorm.DB) error {
	var rollupCount int64
	if err := db.Model(&domain.TokenUsageRollup{}).Count(&rollupCount).Error; err != nil {
		return err
	}
	if rollupCount > 0 {
		return nil
	}
	var recordCount int64
	if err := db.Model(&domain.TokenUsageRecord{}).Count(&recordCount).Error; err != nil {
		return err
	}
	if recordCount == 0 {
		return nil
	}
	return RebuildTokenUsageRollups(db)
}

// RebuildTokenUsageRollups recomputes all rollups from scratch from raw token_usage_records.
func RebuildTokenUsageRollups(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM token_usage_rollups").Error; err != nil {
			return err
		}

		type aggRow struct {
			ScopeKey       string
			InputTokens    int64
			OutputTokens   int64
			TotalTokens    int64
			CallCount      int64
			EstimatedCalls int64
			LastUsedAt     sql.NullString
		}
		insertRows := func(scope, key string, r aggRow) error {
			lastUsed := parseSQLiteTime(r.LastUsedAt)
			var ts time.Time
			if lastUsed != nil {
				ts = *lastUsed
			}
			return tx.Create(&domain.TokenUsageRollup{
				Scope:          scope,
				ScopeKey:       key,
				InputTokens:    r.InputTokens,
				OutputTokens:   r.OutputTokens,
				TotalTokens:    r.TotalTokens,
				CallCount:      r.CallCount,
				EstimatedCalls: r.EstimatedCalls,
				LastUsedAt:     ts,
			}).Error
		}

		sumSelect := `
			COALESCE(SUM(input_tokens), 0) AS input_tokens,
			COALESCE(SUM(output_tokens), 0) AS output_tokens,
			COALESCE(SUM(total_tokens), 0) AS total_tokens,
			COUNT(*) AS call_count,
			COALESCE(SUM(CASE WHEN estimated THEN 1 ELSE 0 END), 0) AS estimated_calls,
			MAX(created_at) AS last_used_at
		`

		// Global
		var global aggRow
		if err := tx.Model(&domain.TokenUsageRecord{}).Select(sumSelect).Scan(&global).Error; err != nil {
			return err
		}
		if global.CallCount > 0 {
			if err := insertRows(domain.TokenUsageScopeGlobal, "", global); err != nil {
				return err
			}
		}

		// Per-day
		var dayRows []aggRow
		if err := tx.Model(&domain.TokenUsageRecord{}).
			Select("day_key AS scope_key, " + sumSelect).
			Group("day_key").Scan(&dayRows).Error; err != nil {
			return err
		}
		for _, row := range dayRows {
			if err := insertRows(domain.TokenUsageScopeDay, row.ScopeKey, row); err != nil {
				return err
			}
		}

		// Per-conversation
		var convRows []aggRow
		if err := tx.Model(&domain.TokenUsageRecord{}).
			Where("conversation_id != ''").
			Select("conversation_id AS scope_key, " + sumSelect).
			Group("conversation_id").Scan(&convRows).Error; err != nil {
			return err
		}
		for _, row := range convRows {
			if err := insertRows(domain.TokenUsageScopeConversation, row.ScopeKey, row); err != nil {
				return err
			}
		}

		// Per-task-run
		var runRows []aggRow
		if err := tx.Model(&domain.TokenUsageRecord{}).
			Where("task_run_id != ''").
			Select("task_run_id AS scope_key, " + sumSelect).
			Group("task_run_id").Scan(&runRows).Error; err != nil {
			return err
		}
		for _, row := range runRows {
			if err := insertRows(domain.TokenUsageScopeTaskRun, row.ScopeKey, row); err != nil {
				return err
			}
		}
		return nil
	})
}

func parseSQLiteTime(raw sql.NullString) *time.Time {
	if !raw.Valid {
		return nil
	}
	s := strings.TrimSpace(raw.String)
	if s == "" {
		return nil
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999+00:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	return nil
}
