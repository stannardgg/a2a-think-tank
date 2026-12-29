package service_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
)

type capturePublisher struct {
	mu     sync.Mutex
	events []domain.StreamEnvelope
}

func (c *capturePublisher) Publish(_ string, env domain.StreamEnvelope) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, env)
}

func (c *capturePublisher) snapshot() []domain.StreamEnvelope {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]domain.StreamEnvelope, len(c.events))
	copy(out, c.events)
	return out
}

func TestTokenUsageServicePerConversationDailyAndRealtimeEvents(t *testing.T) {
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "usage.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	usageRepo := repository.NewTokenUsageRepo(db)
	pub := &capturePublisher{}
	usageSvc := service.NewTokenUsageService(usageRepo, runRepo, pub)

	ctx := context.Background()
	convA := &domain.Conversation{
		ID:        "conv_alpha",
		Type:      domain.ConversationTypeDirect,
		Title:     "架构评审助手",
		GroupMode: domain.GroupModeBroadcast,
	}
	convB := &domain.Conversation{
		ID:        "conv_beta",
		Type:      domain.ConversationTypeGroup,
		Title:     "后端智囊团",
		GroupMode: domain.GroupModeBroadcast,
	}
	if err := convRepo.Create(ctx, convA); err != nil {
		t.Fatalf("create convA: %v", err)
	}
	if err := convRepo.Create(ctx, convB); err != nil {
		t.Fatalf("create convB: %v", err)
	}

	msgA := &domain.Message{
		ID:             "msg_a1",
		ConversationID: convA.ID,
		SenderType:     domain.SenderTypeAgent,
		PartsJSON:      `[{"kind":"text","text":"ok"}]`,
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      time.Now(),
	}
	if err := msgRepo.Create(ctx, msgA); err != nil {
		t.Fatalf("create msgA: %v", err)
	}
	runA := &domain.TaskRun{
		ID:           "run_a1",
		MessageID:    msgA.ID,
		AgentID:      "agent_1",
		A2AContextID: "ctx_1",
		Status:       "completed",
		StartedAt:    time.Now(),
	}
	if err := runRepo.Create(ctx, runA); err != nil {
		t.Fatalf("create runA: %v", err)
	}

	// Seed a historical record from yesterday directly via repo to test multi-day daily stats.
	yesterday := time.Now().In(time.Local).AddDate(0, 0, -1)
	yesterdayKey := yesterday.Format("2006-01-02")
	if err := usageRepo.Create(ctx, &domain.TokenUsageRecord{
		ID:             "tok_yesterday",
		ConversationID: convA.ID,
		Source:         "chat",
		Provider:       "openai",
		Model:          "gpt-4o-mini",
		InputTokens:    500,
		OutputTokens:   200,
		TotalTokens:    700,
		Estimated:      false,
		DayKey:         yesterdayKey,
		CreatedAt:      yesterday,
	}); err != nil {
		t.Fatalf("seed yesterday usage: %v", err)
	}

	// Publish live in-flight progress, then commit two multi-step harness records on convA and one chat record on convB.
	attrA1 := domain.TokenUsageAttribution{
		ConversationID: convA.ID,
		MessageID:      msgA.ID,
		TaskRunID:      runA.ID,
		AgentID:        "agent_1",
		Source:         "harness",
		CallID:         "call_step_1",
	}
	usageSvc.PublishLiveUsage(attrA1, attrA1.CallID, "gemini", "gemini-4-hydrogen", domain.TokenUsage{
		InputTokens:  300,
		OutputTokens: 50,
		TotalTokens:  350,
		Estimated:    true,
	})
	usageSvc.RecordUsage(ctx, attrA1, "gemini", "gemini-4-hydrogen", domain.TokenUsage{
		InputTokens:  1000,
		OutputTokens: 400,
		TotalTokens:  1400,
		Estimated:    false,
	})
	usageSvc.RecordUsage(ctx, domain.TokenUsageAttribution{
		ConversationID: convA.ID,
		MessageID:      msgA.ID,
		TaskRunID:      runA.ID,
		AgentID:        "agent_1",
		Source:         "summary",
		CallID:         "call_sum_1",
	}, "gemini", "gemini-4-hydrogen", domain.TokenUsage{
		InputTokens:  250,
		OutputTokens: 150,
		Estimated:    true, // TotalTokens omitted -> auto-computed as 400
	})
	usageSvc.RecordUsage(ctx, domain.TokenUsageAttribution{
		ConversationID: convB.ID,
		AgentID:        "agent_2",
		Source:         "chat",
		CallID:         "call_b_1",
	}, "deepseek", "deepseek-chat", domain.TokenUsage{
		InputTokens:  600,
		OutputTokens: 300,
		TotalTokens:  900,
		Estimated:    false,
	})

	// 1. Verify overview totals (today, all-time, daily, per-conversation).
	overview, err := usageSvc.GetOverview(ctx, 7)
	if err != nil {
		t.Fatalf("GetOverview: %v", err)
	}

	todayKey := time.Now().In(time.Local).Format("2006-01-02")
	if overview.Today.Date != todayKey {
		t.Fatalf("expected today date %s, got %s", todayKey, overview.Today.Date)
	}
	// Today: (1000+250+600)=1850 input, (400+150+300)=850 output, 2700 total, 3 calls (1 estimated)
	if overview.Today.InputTokens != 1850 || overview.Today.OutputTokens != 850 || overview.Today.TotalTokens != 2700 {
		t.Fatalf("unexpected today usage: %+v", overview.Today)
	}
	if overview.Today.CallCount != 3 || overview.Today.EstimatedCalls != 1 {
		t.Fatalf("unexpected today call counts: %+v", overview.Today)
	}

	// All-time includes yesterday (500/200/700) + today (1850/850/2700) = 2350/1050/3400
	if overview.AllTime.InputTokens != 2350 || overview.AllTime.OutputTokens != 1050 || overview.AllTime.TotalTokens != 3400 {
		t.Fatalf("unexpected all-time usage: %+v", overview.AllTime)
	}
	if len(overview.Daily) != 2 {
		t.Fatalf("expected 2 daily buckets, got %d: %+v", len(overview.Daily), overview.Daily)
	}
	if overview.Daily[0].Date != todayKey || overview.Daily[1].Date != yesterdayKey {
		t.Fatalf("unexpected daily ordering: %+v", overview.Daily)
	}

	// Per-conversation stats: convA (500+1000+250=1750 in, 200+400+150=750 out, 2500 total), convB (600/300/900)
	if len(overview.Conversations) != 2 {
		t.Fatalf("expected 2 conversations, got %d", len(overview.Conversations))
	}
	if overview.Conversations[0].ConversationID != convA.ID ||
		overview.Conversations[0].InputTokens != 1750 ||
		overview.Conversations[0].OutputTokens != 750 ||
		overview.Conversations[0].TotalTokens != 2500 ||
		overview.Conversations[0].ConversationTitle != "架构评审助手" {
		t.Fatalf("unexpected convA stats: %+v", overview.Conversations[0])
	}
	if overview.Conversations[1].ConversationID != convB.ID ||
		overview.Conversations[1].InputTokens != 600 ||
		overview.Conversations[1].OutputTokens != 300 ||
		overview.Conversations[1].TotalTokens != 900 {
		t.Fatalf("unexpected convB stats: %+v", overview.Conversations[1])
	}

	// 2. Verify task_runs.usage_json accumulated both steps on runA (1250 in / 550 out / 1800 total).
	updatedRun, err := runRepo.GetByID(ctx, runA.ID)
	if err != nil {
		t.Fatalf("GetByID runA: %v", err)
	}
	var runUsage domain.TokenUsageTotals
	if err := json.Unmarshal([]byte(updatedRun.UsageJSON), &runUsage); err != nil {
		t.Fatalf("unmarshal task_runs.usage_json (%q): %v", updatedRun.UsageJSON, err)
	}
	if runUsage.InputTokens != 1250 || runUsage.OutputTokens != 550 || runUsage.TotalTokens != 1800 || runUsage.CallCount != 2 {
		t.Fatalf("unexpected runA usage_json: %+v", runUsage)
	}

	// 3. Verify real-time WebSocket events: 1 live + 3 committed.
	events := pub.snapshot()
	if len(events) != 4 {
		t.Fatalf("expected 4 published events (1 live + 3 committed), got %d", len(events))
	}
	if events[0].Event != "token.usage_live" {
		t.Fatalf("expected first event token.usage_live, got %s", events[0].Event)
	}
	if events[3].Event != "token.usage" || events[3].ConversationID != convB.ID {
		t.Fatalf("expected last event token.usage for convB, got %+v", events[3])
	}
}
