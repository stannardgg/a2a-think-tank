package service_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestBuildConversationContextUsesSummaryAndMessagesAfterWatermark(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	upto := "m2"
	conv := &domain.Conversation{
		ID:               "conv_ctx",
		Type:             domain.ConversationTypeDirect,
		Title:            "上下文单源",
		RollingSummary:   "早期摘要内容",
		SummaryUptoMsgID: &upto,
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	base := time.Now().Add(-5 * time.Minute)
	seed := []domain.Message{
		{ID: "m1", ConversationID: conv.ID, SenderType: domain.SenderTypeUser, PartsJSON: `[{"kind":"text","text":"old 1"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base},
		{ID: "m2", ConversationID: conv.ID, SenderType: domain.SenderTypeAgent, PartsJSON: `[{"kind":"text","text":"old 2"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base.Add(time.Second)},
		{ID: "m3", ConversationID: conv.ID, SenderType: domain.SenderTypeUser, PartsJSON: `[{"kind":"text","text":"recent user"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base.Add(2 * time.Second)},
		{ID: "m4", ConversationID: conv.ID, SenderType: domain.SenderTypeAgent, PartsJSON: `[{"kind":"text","text":"recent agent"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base.Add(3 * time.Second)},
		{ID: "m5", ConversationID: conv.ID, SenderType: domain.SenderTypeUser, PartsJSON: `[{"kind":"text","text":"current turn"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base.Add(4 * time.Second)},
		{ID: "m6", ConversationID: conv.ID, SenderType: domain.SenderTypeAgent, PartsJSON: `[{"kind":"text","text":""}]`, Status: domain.MessageStatusStreaming, CreatedAt: base.Add(5 * time.Second)},
	}
	for i := range seed {
		if err := msgRepo.Create(ctx, &seed[i]); err != nil {
			t.Fatalf("seed %s: %v", seed[i].ID, err)
		}
	}

	got, err := chatSvc.BuildConversationContext(ctx, conv.ID, "m5", 20)
	if err != nil {
		t.Fatalf("BuildConversationContext: %v", err)
	}
	// Summary first, then only m3/m4 (m1..m2 compressed, m5 excluded, m6 streaming).
	if len(got) != 3 {
		t.Fatalf("expected 3 messages (summary + 2), got %d: %+v", len(got), got)
	}
	if got[0].Role != "system" || got[0].Parts[0].Text != "[早期对话摘要]\n早期摘要内容" {
		t.Fatalf("expected persisted rolling summary first, got %+v", got[0])
	}
	if got[1].Role != "user" || got[1].Parts[0].Text != "recent user" {
		t.Fatalf("unexpected got[1]: %+v", got[1])
	}
	if got[2].Role != "assistant" || got[2].Parts[0].Text != "recent agent" {
		t.Fatalf("unexpected got[2]: %+v", got[2])
	}
}

func TestBuildConversationContextWithoutSummaryUsesPersistedTail(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	conv := &domain.Conversation{ID: "conv_ctx_tail", Type: domain.ConversationTypeDirect, Title: "无摘要"}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	base := time.Now().Add(-time.Minute)
	for i, text := range []string{"u1", "a1", "u2"} {
		role := domain.SenderTypeUser
		if i%2 == 1 {
			role = domain.SenderTypeAgent
		}
		msg := &domain.Message{
			ID:             "tail_" + text,
			ConversationID: conv.ID,
			SenderType:     role,
			PartsJSON:      `[{"kind":"text","text":"` + text + `"}]`,
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}
		if err := msgRepo.Create(ctx, msg); err != nil {
			t.Fatalf("seed %s: %v", text, err)
		}
	}

	got, err := chatSvc.BuildConversationContext(ctx, conv.ID, "tail_u2", 2)
	if err != nil {
		t.Fatalf("BuildConversationContext: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 messages, got %d: %+v", len(got), got)
	}
	if got[0].Role != "user" || got[0].Parts[0].Text != "u1" || got[1].Role != "assistant" || got[1].Parts[0].Text != "a1" {
		t.Fatalf("unexpected persisted tail: %+v", got)
	}
}

func TestBuildConversationContextLongHistoryWithin300KBudget(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	conv := &domain.Conversation{ID: "conv_long_300k", Type: domain.ConversationTypeDirect, Title: "长历史300K"}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	base := time.Now().Add(-10 * time.Minute)
	const total = 80
	texts := make([]string, total)
	for i := 0; i < total; i++ {
		sender := domain.SenderTypeUser
		if i%2 == 1 {
			sender = domain.SenderTypeAgent
		}
		// ~2900 CJK runes per message → ~150K tokens total across 80 messages (well within 300K).
		texts[i] = fmt.Sprintf("消息%03d:%s", i, strings.Repeat("历史上下文预算测试", 362))
		if err := msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("long_%03d", i),
			ConversationID: conv.ID,
			SenderType:     sender,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":%q}]`, texts[i]),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	got, err := chatSvc.BuildConversationContext(ctx, conv.ID, "", 200)
	if err != nil {
		t.Fatalf("BuildConversationContext: %v", err)
	}
	if len(got) != total {
		t.Fatalf("expected all %d messages loaded within 300K budget, got %d", total, len(got))
	}
	if got[0].Parts[0].Text != texts[0] || got[total-1].Parts[0].Text != texts[total-1] {
		t.Fatalf("unexpected first/last message after loading long history")
	}
}

func TestBuildConversationContextOverBudgetTrimsOldestKeepsSummary(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	conv := &domain.Conversation{
		ID:             "conv_trim_budget",
		Type:           domain.ConversationTypeDirect,
		Title:          "超预算裁剪",
		RollingSummary: "历史要点摘要",
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	base := time.Now().Add(-5 * time.Minute)
	const total = 6
	texts := make([]string, total)
	for i := 0; i < total; i++ {
		sender := domain.SenderTypeUser
		if i%2 == 1 {
			sender = domain.SenderTypeAgent
		}
		texts[i] = fmt.Sprintf("裁剪%02d:%s", i, strings.Repeat("超预算裁剪验证", 43))
		if err := msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("trim_%02d", i),
			ConversationID: conv.ID,
			SenderType:     sender,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":%q}]`, texts[i]),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	got, err := chatSvc.BuildConversationContextWithBudget(ctx, conv.ID, "", 200, 500)
	if err != nil {
		t.Fatalf("BuildConversationContextWithBudget: %v", err)
	}
	if len(got) < 2 || len(got) >= total+1 {
		t.Fatalf("expected oldest messages trimmed while keeping summary, got %d entries", len(got))
	}
	if got[0].Role != "system" || got[0].Parts[0].Text != "[早期对话摘要]\n历史要点摘要" {
		t.Fatalf("expected summary preserved at index 0, got %+v", got[0])
	}
	kept := got[1:]
	wantStart := total - len(kept)
	for i, m := range kept {
		if m.Parts[0].Text != texts[wantStart+i] {
			t.Fatalf("expected kept suffix starting at %d, mismatch at %d", wantStart, i)
		}
	}
	if got[len(got)-1].Parts[0].Text != texts[total-1] {
		t.Fatalf("expected newest message preserved")
	}
}
