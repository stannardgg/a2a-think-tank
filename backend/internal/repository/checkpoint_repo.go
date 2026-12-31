package repository

import (
	"context"
	"errors"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// TaskCheckpointRepo implements domain.TaskCheckpointRepository using GORM + SQLite.
type TaskCheckpointRepo struct {
	db *gorm.DB
}

func NewTaskCheckpointRepo(db *gorm.DB) *TaskCheckpointRepo {
	return &TaskCheckpointRepo{db: db}
}

func (r *TaskCheckpointRepo) Create(ctx context.Context, cp *domain.TaskCheckpoint) error {
	if cp == nil {
		return nil
	}
	now := time.Now()
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	if cp.UpdatedAt.IsZero() {
		cp.UpdatedAt = now
	}
	return r.db.WithContext(ctx).Create(cp).Error
}

func (r *TaskCheckpointRepo) Update(ctx context.Context, cp *domain.TaskCheckpoint) error {
	if cp == nil {
		return nil
	}
	cp.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(cp).Error
}

func (r *TaskCheckpointRepo) GetByID(ctx context.Context, id string) (*domain.TaskCheckpoint, error) {
	var cp domain.TaskCheckpoint
	err := r.db.WithContext(ctx).First(&cp, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &cp, err
}

func (r *TaskCheckpointRepo) ListActiveByConversation(ctx context.Context, conversationID string) ([]domain.TaskCheckpoint, error) {
	var items []domain.TaskCheckpoint
	err := r.db.WithContext(ctx).
		Where("conversation_id = ? AND status = ?", conversationID, domain.CheckpointStatusActive).
		Order("created_at ASC, id ASC").
		Find(&items).Error
	return items, err
}

func (r *TaskCheckpointRepo) MarkStatus(ctx context.Context, id string, status domain.TaskCheckpointStatus) error {
	return r.db.WithContext(ctx).
		Model(&domain.TaskCheckpoint{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":     status,
			"updated_at": time.Now(),
		}).Error
}

func (r *TaskCheckpointRepo) SupersedeByConversation(ctx context.Context, conversationID string) error {
	return r.db.WithContext(ctx).
		Model(&domain.TaskCheckpoint{}).
		Where("conversation_id = ? AND status IN ?", conversationID, []domain.TaskCheckpointStatus{
			domain.CheckpointStatusActive,
			domain.CheckpointStatusResuming,
		}).
		Updates(map[string]any{
			"status":     domain.CheckpointStatusSuperseded,
			"updated_at": time.Now(),
		}).Error
}

func (r *TaskCheckpointRepo) SupersedeByConversationAgent(ctx context.Context, conversationID, agentID string) error {
	return r.db.WithContext(ctx).
		Model(&domain.TaskCheckpoint{}).
		Where("conversation_id = ? AND agent_id = ? AND status IN ?", conversationID, agentID, []domain.TaskCheckpointStatus{
			domain.CheckpointStatusActive,
			domain.CheckpointStatusResuming,
		}).
		Updates(map[string]any{
			"status":     domain.CheckpointStatusSuperseded,
			"updated_at": time.Now(),
		}).Error
}

func (r *TaskCheckpointRepo) DeleteByConversation(ctx context.Context, conversationID string) error {
	return r.db.WithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Delete(&domain.TaskCheckpoint{}).Error
}

// RecoverStaleResuming restores checkpoints that were mid-resume when the server crashed
// back to active so the user can still input "继续" after restart.
func (r *TaskCheckpointRepo) RecoverStaleResuming(ctx context.Context) (int64, error) {
	res := r.db.WithContext(ctx).
		Model(&domain.TaskCheckpoint{}).
		Where("status = ?", domain.CheckpointStatusResuming).
		Updates(map[string]any{
			"status":     domain.CheckpointStatusActive,
			"updated_at": time.Now(),
		})
	return res.RowsAffected, res.Error
}
