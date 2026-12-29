package repository

import (
	"context"
	"errors"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrNotFound = errors.New("record not found")

// AgentRepo implements domain.AgentRepository using GORM + SQLite.
type AgentRepo struct {
	db *gorm.DB
}

func NewAgentRepo(db *gorm.DB) *AgentRepo {
	return &AgentRepo{db: db}
}

func (r *AgentRepo) Create(ctx context.Context, agent *domain.Agent) error {
	return r.db.WithContext(ctx).Create(agent).Error
}

func (r *AgentRepo) GetByID(ctx context.Context, id string) (*domain.Agent, error) {
	var agent domain.Agent
	err := r.db.WithContext(ctx).First(&agent, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &agent, err
}

func (r *AgentRepo) List(ctx context.Context, agentType *domain.AgentType, status *domain.AgentStatus) ([]domain.Agent, error) {
	q := r.db.WithContext(ctx).Order("created_at ASC")
	if agentType != nil && *agentType != "" {
		q = q.Where("type = ?", *agentType)
	}
	if status != nil && *status != "" {
		q = q.Where("status = ?", *status)
	}
	var agents []domain.Agent
	if err := q.Find(&agents).Error; err != nil {
		return nil, err
	}
	return agents, nil
}

func (r *AgentRepo) Update(ctx context.Context, agent *domain.Agent) error {
	return r.db.WithContext(ctx).Save(agent).Error
}

func (r *AgentRepo) SoftDelete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.Agent{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ConversationRepo implements domain.ConversationRepository.
type ConversationRepo struct {
	db *gorm.DB
}

func NewConversationRepo(db *gorm.DB) *ConversationRepo {
	return &ConversationRepo{db: db}
}

func (r *ConversationRepo) Create(ctx context.Context, conv *domain.Conversation) error {
	return r.db.WithContext(ctx).Create(conv).Error
}

func (r *ConversationRepo) GetByID(ctx context.Context, id string) (*domain.Conversation, error) {
	var conv domain.Conversation
	err := r.db.WithContext(ctx).Preload("Members", func(db *gorm.DB) *gorm.DB {
		return db.Order("sort_order ASC")
	}).First(&conv, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &conv, err
}

func (r *ConversationRepo) FindDirectByAgentID(ctx context.Context, agentID string) (*domain.Conversation, error) {
	var conv domain.Conversation
	err := r.db.WithContext(ctx).
		Joins("JOIN conversation_members cm ON cm.conversation_id = conversations.id").
		Where("conversations.type = ? AND cm.agent_id = ?", domain.ConversationTypeDirect, agentID).
		Order("conversations.created_at ASC").
		Preload("Members").
		First(&conv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &conv, err
}

func (r *ConversationRepo) List(ctx context.Context) ([]domain.Conversation, error) {
	var convs []domain.Conversation
	err := r.db.WithContext(ctx).
		Preload("Members", func(db *gorm.DB) *gorm.DB {
			return db.Order("sort_order ASC")
		}).
		Order("updated_at DESC").
		Find(&convs).Error
	return convs, err
}

func (r *ConversationRepo) Update(ctx context.Context, conv *domain.Conversation) error {
	return r.db.WithContext(ctx).Save(conv).Error
}

func (r *ConversationRepo) Touch(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Model(&domain.Conversation{}).
		Where("id = ?", id).
		Update("updated_at", time.Now()).Error
}

func (r *ConversationRepo) Delete(ctx context.Context, id string) error {
	res := r.db.WithContext(ctx).Delete(&domain.Conversation{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *ConversationRepo) AddMember(ctx context.Context, member *domain.ConversationMember) error {
	return r.db.WithContext(ctx).Create(member).Error
}

func (r *ConversationRepo) RemoveMember(ctx context.Context, conversationID, agentID string) error {
	return r.db.WithContext(ctx).
		Delete(&domain.ConversationMember{}, "conversation_id = ? AND agent_id = ?", conversationID, agentID).Error
}

// MessageRepo implements domain.MessageRepository.
type MessageRepo struct {
	db *gorm.DB
}

func NewMessageRepo(db *gorm.DB) *MessageRepo {
	return &MessageRepo{db: db}
}

func (r *MessageRepo) Create(ctx context.Context, msg *domain.Message) error {
	return r.db.WithContext(ctx).Create(msg).Error
}

func (r *MessageRepo) GetByID(ctx context.Context, id string) (*domain.Message, error) {
	var msg domain.Message
	err := r.db.WithContext(ctx).First(&msg, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &msg, err
}

func (r *MessageRepo) ListByConversation(ctx context.Context, conversationID string, limit, offset int) ([]domain.Message, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	if offset < 0 {
		offset = 0
	}
	q := r.db.WithContext(ctx).
		Where("conversation_id = ?", conversationID).
		Order("created_at ASC").
		Limit(limit)
	if offset > 0 {
		q = q.Offset(offset)
	}
	var msgs []domain.Message
	err := q.Find(&msgs).Error
	return msgs, err
}

func (r *MessageRepo) UpdateStatus(ctx context.Context, id string, status domain.MessageStatus, partsJSON, errMsg string) error {
	updates := map[string]any{
		"status":        status,
		"error_message": errMsg,
	}
	if partsJSON != "" {
		updates["parts_json"] = partsJSON
	}
	return r.db.WithContext(ctx).Model(&domain.Message{}).Where("id = ?", id).Updates(updates).Error
}

// TaskRunRepo persists A2A task execution records.
type TaskRunRepo struct {
	db *gorm.DB
}

func NewTaskRunRepo(db *gorm.DB) *TaskRunRepo {
	return &TaskRunRepo{db: db}
}

func (r *TaskRunRepo) Create(ctx context.Context, run *domain.TaskRun) error {
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *TaskRunRepo) GetByID(ctx context.Context, id string) (*domain.TaskRun, error) {
	var run domain.TaskRun
	err := r.db.WithContext(ctx).First(&run, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &run, err
}

func (r *TaskRunRepo) Update(ctx context.Context, run *domain.TaskRun) error {
	return r.db.WithContext(ctx).Save(run).Error
}

func (r *TaskRunRepo) ListByConversation(ctx context.Context, conversationID string, limit int) ([]domain.TaskRun, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > domain.MaxPageLimit {
		limit = domain.MaxPageLimit
	}
	var runs []domain.TaskRun
	err := r.db.WithContext(ctx).
		Joins("JOIN messages m ON m.id = task_runs.message_id").
		Where("m.conversation_id = ?", conversationID).
		Order("task_runs.started_at DESC").
		Limit(limit).
		Find(&runs).Error
	return runs, err
}

// SettingRepo manages key-value application settings.
type SettingRepo struct {
	db *gorm.DB
}

func NewSettingRepo(db *gorm.DB) *SettingRepo {
	return &SettingRepo{db: db}
}

func (r *SettingRepo) GetAll(ctx context.Context) (map[string]string, error) {
	var rows []domain.AppSetting
	if err := r.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	res := make(map[string]string, len(rows))
	for _, row := range rows {
		res[row.Key] = row.Value
	}
	return res, nil
}

func (r *SettingRepo) SetMany(ctx context.Context, kv map[string]string) error {
	now := time.Now()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for k, v := range kv {
			row := domain.AppSetting{Key: k, Value: v, UpdatedAt: now}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "key"}},
				DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
