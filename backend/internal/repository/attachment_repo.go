package repository

import (
	"context"
	"errors"
	"time"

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

// WithTx returns a repository handle bound to an existing transaction.
func (r *AttachmentRepo) WithTx(tx *gorm.DB) domain.AttachmentRepository {
	return &AttachmentRepo{db: tx}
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

// ListUnboundBefore returns uploaded attachments that were never bound to a message and are
// older than the cutoff (candidates for orphan garbage collection).
func (r *AttachmentRepo) ListUnboundBefore(ctx context.Context, cutoff time.Time, limit int) ([]domain.Attachment, error) {
	if limit <= 0 {
		limit = 200
	}
	var items []domain.Attachment
	err := r.db.WithContext(ctx).
		Where("(message_id IS NULL OR message_id = '') AND created_at < ?", cutoff).
		Order("created_at ASC").
		Limit(limit).
		Find(&items).Error
	return items, err
}

// ListOfDeletedConversations returns attachments referenced by messages belonging to
// soft-deleted conversations.
func (r *AttachmentRepo) ListOfDeletedConversations(ctx context.Context, limit int) ([]domain.Attachment, error) {
	if limit <= 0 {
		limit = 200
	}
	var items []domain.Attachment
	err := r.db.WithContext(ctx).
		Joins("JOIN messages m ON m.id = attachments.message_id").
		Joins("JOIN conversations c ON c.id = m.conversation_id").
		Where("c.deleted_at IS NOT NULL").
		Limit(limit).
		Find(&items).Error
	return items, err
}

// DeleteByIDs removes attachment rows by primary key.
func (r *AttachmentRepo) DeleteByIDs(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&domain.Attachment{}).Error
}
