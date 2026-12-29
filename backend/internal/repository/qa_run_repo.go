package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// QARunRepo persists orchestrated QA stage runs, scope policies, circuit breaker telemetry, and verified findings.
type QARunRepo struct {
	db *gorm.DB
}

func NewQARunRepo(db *gorm.DB) *QARunRepo {
	return &QARunRepo{db: db}
}

func (r *QARunRepo) Create(ctx context.Context, run *domain.QARunRecord) error {
	dehydrateQARun(run)
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *QARunRepo) Update(ctx context.Context, run *domain.QARunRecord) error {
	dehydrateQARun(run)
	return r.db.WithContext(ctx).Save(run).Error
}

func (r *QARunRepo) GetByID(ctx context.Context, id string) (*domain.QARunRecord, error) {
	var run domain.QARunRecord
	err := r.db.WithContext(ctx).First(&run, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	hydrateQARun(&run)
	return &run, nil
}

func (r *QARunRepo) List(ctx context.Context, conversationID string, limit int) ([]domain.QARunRecord, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	q := r.db.WithContext(ctx).Order("started_at DESC").Limit(limit)
	if strings.TrimSpace(conversationID) != "" {
		q = q.Where("conversation_id = ?", strings.TrimSpace(conversationID))
	}
	var items []domain.QARunRecord
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	for i := range items {
		hydrateQARun(&items[i])
	}
	return items, nil
}

func dehydrateQARun(run *domain.QARunRecord) {
	if run == nil {
		return
	}
	if b, err := json.Marshal(run.Scope); err == nil {
		run.ScopeJSON = string(b)
	}
	if b, err := json.Marshal(run.CircuitBreaker); err == nil {
		run.CircuitBreakerJSON = string(b)
	}
	if b, err := json.Marshal(run.Stages); err == nil {
		run.StagesJSON = string(b)
	}
	if b, err := json.Marshal(run.Findings); err == nil {
		run.FindingsJSON = string(b)
	}
}

func hydrateQARun(run *domain.QARunRecord) {
	if run == nil {
		return
	}
	if strings.TrimSpace(run.ScopeJSON) != "" {
		_ = json.Unmarshal([]byte(run.ScopeJSON), &run.Scope)
	}
	if strings.TrimSpace(run.CircuitBreakerJSON) != "" {
		_ = json.Unmarshal([]byte(run.CircuitBreakerJSON), &run.CircuitBreaker)
	}
	if strings.TrimSpace(run.StagesJSON) != "" {
		_ = json.Unmarshal([]byte(run.StagesJSON), &run.Stages)
	}
	if strings.TrimSpace(run.FindingsJSON) != "" {
		_ = json.Unmarshal([]byte(run.FindingsJSON), &run.Findings)
	}
}

// RecoverStaleRunning marks QA runs left in "running" state by a crashed process as failed
// so they never stay permanently stuck in the UI.
func (r *QARunRepo) RecoverStaleRunning(ctx context.Context) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).
		Model(&domain.QARunRecord{}).
		Where("status = ?", "running").
		Updates(map[string]any{
			"status":      "failed",
			"summary":     "进程异常退出，运行中的 QA 任务已在重启时标记为中断",
			"finished_at": &now,
		})
	return res.RowsAffected, res.Error
}
