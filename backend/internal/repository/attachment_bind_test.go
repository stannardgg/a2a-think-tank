package repository

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestAttachmentRepoBindToMessageOnlyBindsUnbound(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "test.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	repo := NewAttachmentRepo(db)
	now := time.Now()
	atts := []*domain.Attachment{
		{ID: "att1", FileName: "a.png", MimeType: "image/png", SizeBytes: 1, StorageKey: "k1", CreatedAt: now},
		{ID: "att2", FileName: "b.png", MimeType: "image/png", SizeBytes: 1, StorageKey: "k2", CreatedAt: now},
	}
	for _, a := range atts {
		if err := db.Create(a).Error; err != nil {
			t.Fatalf("create attachment: %v", err)
		}
	}

	if err := repo.BindToMessage(ctx, []string{"att1", "att2"}, "msg1"); err != nil {
		t.Fatalf("initial bind: %v", err)
	}
	// Idempotent re-bind to the same message is allowed.
	if err := repo.BindToMessage(ctx, []string{"att1"}, "msg1"); err != nil {
		t.Fatalf("idempotent bind: %v", err)
	}
	// Cross-message re-bind must be rejected with a conflict.
	err = repo.BindToMessage(ctx, []string{"att1"}, "msg2")
	if err == nil {
		t.Fatal("expected conflict when re-binding attachment owned by another message")
	}
	var conflict *domain.AppError
	if !errors.As(err, &conflict) || conflict.Kind != domain.ErrorKindConflict {
		t.Fatalf("expected conflict AppError, got %v", err)
	}
	var stored domain.Attachment
	if err := db.First(&stored, "id = ?", "att1").Error; err != nil {
		t.Fatalf("reload attachment: %v", err)
	}
	if stored.MessageID == nil || *stored.MessageID != "msg1" {
		t.Fatalf("attachment should stay bound to msg1, got %v", stored.MessageID)
	}
}
