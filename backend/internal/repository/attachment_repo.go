package repository

import (
	"context"
	"errors"

	"github.com/a2a-think-tank/backend/internal/domain"
	"gorm.io/gorm"
)

// AttachmentRepo persists uploaded multimodal attachment metadata.
type AttachmentRepo struct {
	db *gorm.DB
}

func NewAttachmentRepo(db *gorm.DB) *AttachmentRepo {
	return &AttachmentRepo{db: db}
}

func (r *AttachmentRepo) Create(ctx context.Context, att *domain.Attachment) error {
	return r.db.WithContext(ctx).Create(att).Error
}

func (r *AttachmentRepo) GetByID(ctx context.Context, id string) (*domain.Attachment, error) {
	var att domain.Attachment
	err := r.db.WithContext(ctx).First(&att, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &att, err
}

func (r *AttachmentRepo) GetByIDs(ctx context.Context, ids []string) ([]domain.Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var items []domain.Attachment
	err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&items).Error
	return items, err
}

func (r *AttachmentRepo) BindToMessage(ctx context.Context, attachmentIDs []string, messageID string) error {
	if len(attachmentIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).
		Model(&domain.Attachment{}).
		Where("id IN ?", attachmentIDs).
		Update("message_id", messageID).Error
}
