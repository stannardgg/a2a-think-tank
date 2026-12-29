package repository

import (
	"context"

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
