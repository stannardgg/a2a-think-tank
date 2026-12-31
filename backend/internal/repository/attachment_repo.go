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

// ListByMessageIDs returns all attachments bound to the given messages in chronological order.
func (r *AttachmentRepo) ListByMessageIDs(ctx context.Context, messageIDs []string) ([]domain.Attachment, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	var items []domain.Attachment
	err := r.db.WithContext(ctx).
		Where("message_id IN ?", messageIDs).
		Order("created_at ASC").
		Find(&items).Error
	return items, err
}

func (r *AttachmentRepo) BindToMessage(ctx context.Context, attachmentIDs []string, messageID string) error {
	if len(attachmentIDs) == 0 {
		return nil
	}
	// Only attach still-unbound uploads: re-binding an attachment that belongs to another
	// message would silently move evidence between messages.
	res := r.db.WithContext(ctx).
		Model(&domain.Attachment{}).
		Where("id IN ?", attachmentIDs).
		Where("(message_id IS NULL OR message_id = '')").
		Update("message_id", messageID)
	if res.Error != nil {
		return res.Error
	}
	if int(res.RowsAffected) < len(attachmentIDs) {
		// Idempotent when already bound to this same message; reject cross-message re-binding.
		var foreign int64
		if err := r.db.WithContext(ctx).
			Model(&domain.Attachment{}).
			Where("id IN ?", attachmentIDs).
			Where("message_id IS NOT NULL AND message_id <> '' AND message_id <> ?", messageID).
			Count(&foreign).Error; err != nil {
			return err
		}
		if foreign > 0 {
			return domain.NewConflictError("附件已绑定到其他消息，无法重复绑定")
		}
	}
	return nil
}

const unboundAttachmentWhere = `(attachments.message_id IS NULL OR attachments.message_id = '')
AND NOT EXISTS (
	SELECT 1 FROM tool_executions te
	JOIN conversations c ON c.id = te.conversation_id
	WHERE te.attachment_id = attachments.id
)`

// ListUnboundBefore returns uploaded attachments that were never bound to a message (nor
// referenced by an active conversation's tool execution) and are older than the cutoff.
func (r *AttachmentRepo) ListUnboundBefore(ctx context.Context, cutoff time.Time, limit int) ([]domain.Attachment, error) {
	if limit <= 0 {
		limit = 200
	}
	var items []domain.Attachment
	err := r.db.WithContext(ctx).
		Where(unboundAttachmentWhere+" AND attachments.created_at < ?", cutoff).
		Order("attachments.created_at ASC").
		Limit(limit).
		Find(&items).Error
	return items, err
}

// CountUnbound returns the total number of attachments currently unbound to any message
// or active tool execution.
func (r *AttachmentRepo) CountUnbound(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&domain.Attachment{}).
		Where(unboundAttachmentWhere).
		Count(&count).Error
	return count, err
}

const deletedConversationAttachmentWhere = `(
	EXISTS (
		SELECT 1 FROM messages m
		JOIN conversations c ON c.id = m.conversation_id
		WHERE m.id = attachments.message_id AND c.deleted_at IS NOT NULL
	)
	OR (
		(attachments.message_id IS NULL OR attachments.message_id = '')
		AND EXISTS (
			SELECT 1 FROM tool_executions te
			JOIN conversations c ON c.id = te.conversation_id
			WHERE te.attachment_id = attachments.id AND c.deleted_at IS NOT NULL
		)
	)
)`

// ListOfDeletedConversations returns attachments referenced by messages or tool executions
// belonging to soft-deleted conversations.
func (r *AttachmentRepo) ListOfDeletedConversations(ctx context.Context, limit int) ([]domain.Attachment, error) {
	if limit <= 0 {
		limit = 200
	}
	var items []domain.Attachment
	err := r.db.WithContext(ctx).
		Where(deletedConversationAttachmentWhere).
		Order("attachments.created_at ASC").
		Limit(limit).
		Find(&items).Error
	return items, err
}

// CountOfDeletedConversations returns the count of attachments belonging to soft-deleted conversations.
func (r *AttachmentRepo) CountOfDeletedConversations(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Model(&domain.Attachment{}).
		Where(deletedConversationAttachmentWhere).
		Count(&count).Error
	return count, err
}

// DeleteByIDs removes attachment rows by primary key.
func (r *AttachmentRepo) DeleteByIDs(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Where("id IN ?", ids).Delete(&domain.Attachment{}).Error
}
