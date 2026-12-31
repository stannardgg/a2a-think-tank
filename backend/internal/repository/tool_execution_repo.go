package repository

import (
	"context"
	"errors"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// ToolExecutionRepo persists audit logs of local laptop operations executed by the agent harness.
type ToolExecutionRepo struct {
	db *gorm.DB
}

func NewToolExecutionRepo(db *gorm.DB) *ToolExecutionRepo {
	return &ToolExecutionRepo{db: db}
}

func (r *ToolExecutionRepo) Create(ctx context.Context, exec *domain.ToolExecution) error {
	return r.db.WithContext(ctx).Create(exec).Error
}

func (r *ToolExecutionRepo) Update(ctx context.Context, exec *domain.ToolExecution) error {
	return r.db.WithContext(ctx).Save(exec).Error
}

// GetByID loads a single tool execution audit record by ID.
func (r *ToolExecutionRepo) GetByID(ctx context.Context, id string) (*domain.ToolExecution, error) {
	var exec domain.ToolExecution
	err := r.db.WithContext(ctx).First(&exec, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &exec, err
}

func (r *ToolExecutionRepo) List(ctx context.Context, conversationID string, limit int) ([]domain.ToolExecution, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := r.db.WithContext(ctx).Order("created_at DESC").Limit(limit)
	if conversationID != "" {
		q = q.Where("conversation_id = ?", conversationID)
	}
	var items []domain.ToolExecution
	if err := q.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// RecoverStaleProcessing marks tool executions stuck in running / awaiting_approval after a
// crash or restart as canceled.
func (r *ToolExecutionRepo) RecoverStaleProcessing(ctx context.Context) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).
		Model(&domain.ToolExecution{}).
		Where("status IN ?", []string{"running", "awaiting_approval"}).
		Updates(map[string]any{
			"status":        "canceled",
			"error_message": "进程重启，执行已中断",
			"finished_at":   &now,
		})
	return res.RowsAffected, res.Error
}
