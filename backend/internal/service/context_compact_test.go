package service_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
)

func TestAutoCompactContextByCharThreshold(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "compact.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	memRepo := repository.NewMemoryRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)

	memSvc := service.NewMemoryService(memRepo, convRepo, msgRepo, nil)
	memSvc.SummaryThreshold = 50      // high count threshold so only char threshold triggers
	memSvc.SummaryCharThreshold = 500 // low char threshold for test
	memSvc.KeepRecentWindow = 2

	ctx := context.Background()
	conv := &domain.Conversation{
		ID:        "conv_compact_test",
		Type:      domain.ConversationTypeDirect,
		Title:     "长上下文测试",
		GroupMode: domain.GroupModeBroadcast,
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}

	// Seed 4 long messages (far below count threshold 50, but > 500 runes total)
	base := time.Now().Add(-5 * time.Minute)
	for i := 0; i < 4; i++ {
		sender := domain.SenderTypeUser
		if i%2 == 1 {
			sender = domain.SenderTypeAgent
		}
		text := fmt.Sprintf("第%d轮详细讨论内容：%s", i+1, strings.Repeat("架构设计与上下文压缩策略", 20))
		if err := msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("msg_c_%d", i),
			ConversationID: conv.ID,
			SenderType:     sender,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":%q}]`, text),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("create msg %d: %v", i, err)
		}
	}

	res, err := memSvc.MaybeCompactContext(ctx, conv.ID)
	if err != nil {
		t.Fatalf("MaybeCompactContext failed: %v", err)
	}
	if !res.Compressed {
		t.Fatalf("expected context to be compressed by char threshold, got Compressed=false")
	}
	if res.CompressedCount != 2 {
		t.Fatalf("expected 2 older messages compressed (keeping 2 recent), got %d", res.CompressedCount)
	}
	if strings.TrimSpace(res.RollingSummary) == "" {
		t.Fatalf("expected non-empty rolling summary")
	}
	if res.AfterRunes >= res.BeforeRunes {
		t.Fatalf("expected AfterRunes (%d) < BeforeRunes (%d)", res.AfterRunes, res.BeforeRunes)
	}

	// Running again immediately without new messages should be a no-op
	res2, err := memSvc.MaybeCompactContext(ctx, conv.ID)
	if err != nil {
		t.Fatalf("second MaybeCompactContext failed: %v", err)
	}
	if res2.Compressed {
		t.Fatalf("expected second compression pass to be a no-op")
	}
}
