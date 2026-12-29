package repository

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestTaskRunRepoCancelAndRecoverStale(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "test.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	msgRepo := NewMessageRepo(db)
	runRepo := NewTaskRunRepo(db)
	now := time.Now()

	msgs := []*domain.Message{
		{ID: "m1", ConversationID: "c1", SenderType: domain.SenderTypeAgent, PartsJSON: `[]`, Status: domain.MessageStatusStreaming, CreatedAt: now},
		{ID: "m2", ConversationID: "c1", SenderType: domain.SenderTypeAgent, PartsJSON: `[]`, Status: domain.MessageStatusCompleted, CreatedAt: now},
		{ID: "m3", ConversationID: "c2", SenderType: domain.SenderTypeAgent, PartsJSON: `[]`, Status: domain.MessageStatusStreaming, CreatedAt: now},
	}
	for _, m := range msgs {
		if err := msgRepo.Create(ctx, m); err != nil {
			t.Fatalf("create msg %s: %v", m.ID, err)
		}
	}

	runs := []*domain.TaskRun{
		{ID: "r1", MessageID: "m1", AgentID: "a1", Status: "submitted", StartedAt: now},
		{ID: "r2", MessageID: "m2", AgentID: "a1", Status: "completed", StartedAt: now},
		{ID: "r3", MessageID: "m3", AgentID: "a1", Status: "working", StartedAt: now},
	}
	for _, r := range runs {
		if err := runRepo.Create(ctx, r); err != nil {
			t.Fatalf("create run %s: %v", r.ID, err)
		}
	}

	// Cancel only conversation c1 in-flight runs.
	if err := runRepo.CancelProcessingByConversation(ctx, "c1"); err != nil {
		t.Fatalf("CancelProcessingByConversation: %v", err)
	}
	r1, _ := runRepo.GetByID(ctx, "r1")
	r2, _ := runRepo.GetByID(ctx, "r2")
	r3, _ := runRepo.GetByID(ctx, "r3")
	if r1.Status != "canceled" || r1.FinishedAt == nil {
		t.Fatalf("expected r1 canceled with finished_at, got status=%s finished_at=%v", r1.Status, r1.FinishedAt)
	}
	if r2.Status != "completed" {
		t.Fatalf("expected r2 untouched completed, got %s", r2.Status)
	}
	if r3.Status != "working" {
		t.Fatalf("expected r3 in c2 still working, got %s", r3.Status)
	}

	// Recover remaining stale runs across all conversations.
	n, err := runRepo.RecoverStaleProcessing(ctx)
	if err != nil {
		t.Fatalf("RecoverStaleProcessing: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 recovered run, got %d", n)
	}
	r3, _ = runRepo.GetByID(ctx, "r3")
	if r3.Status != "canceled" || r3.FinishedAt == nil {
		t.Fatalf("expected r3 canceled with finished_at, got status=%s finished_at=%v", r3.Status, r3.FinishedAt)
	}
}
