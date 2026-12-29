package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// ScheduledAgentRepo persists ScheduledAgentTask configurations and ScheduledAgentRun history.
type ScheduledAgentRepo struct {
	db *gorm.DB
}

func NewScheduledAgentRepo(db *gorm.DB) *ScheduledAgentRepo {
	return &ScheduledAgentRepo{db: db}
}

func (r *ScheduledAgentRepo) CreateTask(ctx context.Context, task *domain.ScheduledAgentTask) error {
	now := time.Now()
	if task.ID == "" {
		task.ID = domain.NewID("sched_")
	}
	if task.CreatedAt.IsZero() {
		task.CreatedAt = now
	}
	task.UpdatedAt = now
	return r.db.WithContext(ctx).Create(task).Error
}

func (r *ScheduledAgentRepo) UpdateTask(ctx context.Context, task *domain.ScheduledAgentTask) error {
	task.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(task).Error
}

func (r *ScheduledAgentRepo) DeleteTask(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&domain.ScheduledAgentRun{}, "task_id = ?", id).Error; err != nil {
			return err
		}
		res := tx.Delete(&domain.ScheduledAgentTask{}, "id = ?", id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (r *ScheduledAgentRepo) GetTaskByID(ctx context.Context, id string) (*domain.ScheduledAgentTask, error) {
	var task domain.ScheduledAgentTask
	err := r.db.WithContext(ctx).First(&task, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &task, err
}

func (r *ScheduledAgentRepo) GetTaskByPresetKey(ctx context.Context, presetKey string) (*domain.ScheduledAgentTask, error) {
	var task domain.ScheduledAgentTask
	err := r.db.WithContext(ctx).First(&task, "preset_key = ?", strings.TrimSpace(presetKey)).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &task, err
}

func (r *ScheduledAgentRepo) ListTasks(ctx context.Context) ([]domain.ScheduledAgentTask, error) {
	var tasks []domain.ScheduledAgentTask
	err := r.db.WithContext(ctx).
		Order("created_at ASC, id ASC").
		Find(&tasks).Error
	return tasks, err
}

func (r *ScheduledAgentRepo) CreateRun(ctx context.Context, run *domain.ScheduledAgentRun) error {
	if run.ID == "" {
		run.ID = domain.NewID("srun_")
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *ScheduledAgentRepo) UpdateRun(ctx context.Context, run *domain.ScheduledAgentRun) error {
	return r.db.WithContext(ctx).Save(run).Error
}

func (r *ScheduledAgentRepo) ListRuns(ctx context.Context, taskID string, limit int) ([]domain.ScheduledAgentRun, error) {
	if limit <= 0 {
		limit = 40
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	q := r.db.WithContext(ctx).Model(&domain.ScheduledAgentRun{})
	if tid := strings.TrimSpace(taskID); tid != "" {
		q = q.Where("task_id = ?", tid)
	}
	var runs []domain.ScheduledAgentRun
	err := q.Order("started_at DESC, id DESC").Limit(limit).Find(&runs).Error
	return runs, err
}

func (r *ScheduledAgentRepo) RecoverStaleRunning(ctx context.Context) (int64, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).
		Model(&domain.ScheduledAgentRun{}).
		Where("status = ?", "running").
		Updates(map[string]any{
			"status":        "failed",
			"error_message": "服务重启，上次未完成的定时任务已重置",
			"finished_at":   now,
		})
	return res.RowsAffected, res.Error
}
