package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
)

type autoCardTestPub struct{}

func (p *autoCardTestPub) Publish(_ string, _ domain.StreamEnvelope) {}

func TestMaybeAutoGenerateConclusionCardHonorsPolicyAndCancel(t *testing.T) {
	ctx := context.Background()
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "auto_card.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	toolRepo := repository.NewToolExecutionRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	qaRepo := repository.NewQARunRepo(db)
	cardRepo := repository.NewConclusionCardRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	memSvc := NewMemoryService(memRepo, convRepo, msgRepo, nil)
	cardSvc := NewConclusionCardService(cardRepo, convRepo, msgRepo, runRepo, toolRepo, attRepo, qaRepo, nil, memSvc, nil, nil)
	chat := NewChatService(nil, convRepo, msgRepo, runRepo, nil, memSvc, nil, &autoCardTestPub{})
	chat.SetConclusionCardService(cardSvc)

	conv := &domain.Conversation{
		ID: "conv_auto_card", Type: domain.ConversationTypeGroup, Title: "自动结论卡",
		GroupPolicy: `{"max_rounds":1,"auto_generate_conclusion_card":true}`,
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	agentID := "agent_auto"
	base := time.Now().Add(-time.Minute)
	for _, m := range []*domain.Message{
		{ID: "am1", ConversationID: conv.ID, SenderType: domain.SenderTypeUser, PartsJSON: `[{"kind":"text","text":"请给出方案建议"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base},
		{ID: "am2", ConversationID: conv.ID, SenderType: domain.SenderTypeAgent, SenderAgentID: &agentID, PartsJSON: `[{"kind":"text","text":"建议先做基准测试再优化慢查询。"}]`, Status: domain.MessageStatusCompleted, CreatedAt: base.Add(time.Second)},
	} {
		if err := msgRepo.Create(ctx, m); err != nil {
			t.Fatalf("seed msg: %v", err)
		}
	}

	// Canceled round or zero responses must never auto-generate a card.
	chat.maybeAutoGenerateConclusionCard(conv, 1, true)
	chat.maybeAutoGenerateConclusionCard(conv, 0, false)
	time.Sleep(80 * time.Millisecond)
	if cards, err := cardRepo.ListByConversation(ctx, conv.ID, 10); err != nil || len(cards) != 0 {
		t.Fatalf("expected no auto card for canceled/zero-response rounds, got %d err=%v", len(cards), err)
	}

	// Enabled policy + valid responses triggers asynchronous generation.
	chat.maybeAutoGenerateConclusionCard(conv, 1, false)
	deadline := time.Now().Add(3 * time.Second)
	var cards []domain.ConclusionCard
	for time.Now().Before(deadline) {
		cards, _ = cardRepo.ListByConversation(ctx, conv.ID, 10)
		if len(cards) > 0 && cards[0].Status == domain.ConclusionCardStatusCompleted {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(cards) == 0 || cards[0].Status != domain.ConclusionCardStatusCompleted {
		t.Fatalf("expected auto-generated completed card, got %+v", cards)
	}
}

func TestUpdateConversationPersistsAutoGenerateConclusionCard(t *testing.T) {
	ctx := context.Background()
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "auto_card_policy.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	chat := NewChatService(nil, convRepo, msgRepo, runRepo, nil, nil, nil, &autoCardTestPub{})

	conv := &domain.Conversation{ID: "conv_policy_toggle", Type: domain.ConversationTypeGroup, Title: "策略开关", GroupPolicy: `{"max_rounds":2}`}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	flag := true
	updated, err := chat.UpdateConversation(ctx, conv.ID, UpdateGroupInput{AutoGenerateConclusionCard: &flag})
	if err != nil {
		t.Fatalf("update conv enable: %v", err)
	}
	if !parseGroupPolicy(updated.GroupPolicy).AutoGenerateConclusionCard {
		t.Fatalf("expected auto_generate_conclusion_card enabled, policy=%s", updated.GroupPolicy)
	}
	if parseGroupPolicy(updated.GroupPolicy).MaxRounds != 2 {
		t.Fatalf("expected existing max_rounds preserved, policy=%s", updated.GroupPolicy)
	}
	reloaded, err := convRepo.GetByID(ctx, conv.ID)
	if err != nil {
		t.Fatalf("reload conv: %v", err)
	}
	if !parseGroupPolicy(reloaded.GroupPolicy).AutoGenerateConclusionCard {
		t.Fatalf("expected persisted auto_generate_conclusion_card, policy=%s", reloaded.GroupPolicy)
	}

	disabled := false
	updated, err = chat.UpdateConversation(ctx, conv.ID, UpdateGroupInput{AutoGenerateConclusionCard: &disabled})
	if err != nil {
		t.Fatalf("update conv disable: %v", err)
	}
	if parseGroupPolicy(updated.GroupPolicy).AutoGenerateConclusionCard {
		t.Fatalf("expected auto_generate_conclusion_card disabled, policy=%s", updated.GroupPolicy)
	}
	if parseGroupPolicy(updated.GroupPolicy).MaxRounds != 2 {
		t.Fatalf("expected max_rounds preserved after disable, policy=%s", updated.GroupPolicy)
	}
}
