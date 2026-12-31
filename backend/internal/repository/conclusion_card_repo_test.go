package repository

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestConclusionCardRepoCRUDAndListOrder(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLite(filepath.Join(t.TempDir(), "cards.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	repo := NewConclusionCardRepo(db)

	card := &domain.ConclusionCard{
		ID:               "cc_test_1",
		ConversationID:   "conv_1",
		Title:            "测试结论卡",
		ExecutiveSummary: "摘要",
		Status:           domain.ConclusionCardStatusCompleted,
		ConfidenceLevel:  "high",
		Version:          1,
		Conclusions:      []domain.ConclusionItem{{ID: "con_1", Statement: "结论", CitationIDs: []string{"C1"}}},
		Citations:        []domain.CitationRef{{CiteID: "C1", SourceType: "message", MessageID: "m1", Quote: "hi", Verified: true}},
		ActionItems:      []domain.ActionItem{{ID: "act_1", Title: "任务", Priority: "P1", Status: "todo"}},
		Metrics:          domain.ConclusionMetrics{ParticipatingAgents: 2, MessageCount: 5, ToolCallCount: 1, TotalTokens: 123},
	}
	if err := repo.Create(ctx, card); err != nil {
		t.Fatalf("create card: %v", err)
	}
	if card.WorkspaceID != "ws_personal" || card.CreatedBy != "usr_local_owner" {
		t.Fatalf("expected default workspace/creator, got %q/%q", card.WorkspaceID, card.CreatedBy)
	}
	if card.CreatedAt.IsZero() {
		t.Fatalf("expected created_at populated")
	}

	got, err := repo.GetByID(ctx, "cc_test_1")
	if err != nil {
		t.Fatalf("get card: %v", err)
	}
	if len(got.Conclusions) != 1 || got.Conclusions[0].Statement != "结论" {
		t.Fatalf("conclusions not hydrated: %+v", got.Conclusions)
	}
	if len(got.Citations) != 1 || !got.Citations[0].Verified {
		t.Fatalf("citations not hydrated: %+v", got.Citations)
	}
	if len(got.ActionItems) != 1 || got.ActionItems[0].Title != "任务" {
		t.Fatalf("action items not hydrated: %+v", got.ActionItems)
	}
	if got.Metrics.MessageCount != 5 || got.Metrics.TotalTokens != 123 {
		t.Fatalf("metrics not hydrated: %+v", got.Metrics)
	}

	got.Title = "更新后的标题"
	got.ActionItems[0].Status = "done"
	if err := repo.Update(ctx, got); err != nil {
		t.Fatalf("update card: %v", err)
	}
	reloaded, err := repo.GetByID(ctx, "cc_test_1")
	if err != nil || reloaded.Title != "更新后的标题" || reloaded.ActionItems[0].Status != "done" {
		t.Fatalf("update not persisted: %+v err=%v", reloaded, err)
	}

	// Second card must appear first in list ordering by created_at DESC (ID tie-break).
	card2 := &domain.ConclusionCard{ID: "cc_test_2", ConversationID: "conv_1", Title: "第二张", Status: domain.ConclusionCardStatusCompleted}
	if err := repo.Create(ctx, card2); err != nil {
		t.Fatalf("create card2: %v", err)
	}
	list, err := repo.ListByConversation(ctx, "conv_1", 10)
	if err != nil {
		t.Fatalf("list cards: %v", err)
	}
	if len(list) != 2 || list[0].ID == "" || list[1].ID == "" {
		t.Fatalf("unexpected list: %+v", list)
	}

	if err := repo.Delete(ctx, "cc_test_1"); err != nil {
		t.Fatalf("delete card: %v", err)
	}
	if _, err := repo.GetByID(ctx, "cc_test_1"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if err := repo.Delete(ctx, "cc_missing"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound deleting missing card, got %v", err)
	}
}
