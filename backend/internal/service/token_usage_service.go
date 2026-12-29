package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
)

// TokenUsageService persists per-call token consumption, maintains task_runs.usage_json,
// serves per-conversation and daily aggregates, and pushes real-time WebSocket updates.
type TokenUsageService struct {
	repo    domain.TokenUsageRepository
	runRepo domain.TaskRunRepository
	pub     domain.EventPublisher
}

var _ domain.TokenUsageRecorder = (*TokenUsageService)(nil)

func NewTokenUsageService(
	repo domain.TokenUsageRepository,
	runRepo domain.TaskRunRepository,
	pub domain.EventPublisher,
) *TokenUsageService {
	return &TokenUsageService{
		repo:    repo,
		runRepo: runRepo,
		pub:     pub,
	}
}

// RecordUsage implements domain.TokenUsageRecorder.
// It stores one committed LLM call's token counts and broadcasts updated conversation & daily totals over WebSocket.
func (s *TokenUsageService) RecordUsage(
	ctx context.Context,
	attr domain.TokenUsageAttribution,
	provider, model string,
	usage domain.TokenUsage,
) {
	if s == nil || s.repo == nil {
		return
	}
	if usage.InputTokens < 0 {
		usage.InputTokens = 0
	}
	if usage.OutputTokens < 0 {
		usage.OutputTokens = 0
	}
	if usage.TotalTokens <= 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.TotalTokens == 0 {
		return
	}

	source := strings.TrimSpace(attr.Source)
	if source == "" {
		source = "chat"
	}
	now := time.Now()
	dayKey := now.In(time.Local).Format("2006-01-02")

	rec := &domain.TokenUsageRecord{
		ID:             domain.NewID("tok_"),
		ConversationID: strings.TrimSpace(attr.ConversationID),
		MessageID:      strings.TrimSpace(attr.MessageID),
		TaskRunID:      strings.TrimSpace(attr.TaskRunID),
		AgentID:        strings.TrimSpace(attr.AgentID),
		Source:         source,
		Provider:       strings.TrimSpace(provider),
		Model:          strings.TrimSpace(model),
		InputTokens:    usage.InputTokens,
		OutputTokens:   usage.OutputTokens,
		TotalTokens:    usage.TotalTokens,
		Estimated:      usage.Estimated,
		DayKey:         dayKey,
		CreatedAt:      now,
	}

	// Use a detached short context so canceled request contexts still persist consumed tokens.
	saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.repo.Create(saveCtx, rec); err != nil {
		obs.Logger(saveCtx).Error("save token usage record failed", "error", err, "conversation_id", rec.ConversationID, "task_run_id", rec.TaskRunID, "agent_id", rec.AgentID)
		return
	}

	// Keep task_runs.usage_json synchronized across single-turn or multi-step harness runs.
	// The task-run total comes from the materialized rollup (single-row lookup) and is written
	// back with a column-scoped UPDATE instead of reloading/rewriting the whole row.
	if rec.TaskRunID != "" && s.runRepo != nil {
		if runTotals, err := s.repo.GetTaskRunTotals(saveCtx, rec.TaskRunID); err == nil {
			if raw, err := json.Marshal(runTotals); err == nil {
				if err := s.runRepo.UpdateUsageJSON(saveCtx, rec.TaskRunID, string(raw)); err != nil {
					obs.Logger(saveCtx).Warn("update task run usage failed", "error", err, "task_run_id", rec.TaskRunID)
				}
			}
		}
	}

	if s.pub == nil {
		return
	}

	var convStats *domain.ConversationTokenStats
	if rec.ConversationID != "" {
		if st, err := s.repo.GetConversationStats(saveCtx, rec.ConversationID); err == nil {
			convStats = st
		}
	}
	todayStats, _ := s.repo.GetDayStats(saveCtx, dayKey)
	allTime, _ := s.repo.GetAllTimeTotals(saveCtx)

	payload := map[string]any{
		"kind":                "token_usage",
		"record_id":           rec.ID,
		"call_id":             strings.TrimSpace(attr.CallID),
		"source":              rec.Source,
		"provider":            rec.Provider,
		"model":               rec.Model,
		"estimated":           rec.Estimated,
		"day_key":             rec.DayKey,
		"delta_input_tokens":  rec.InputTokens,
		"delta_output_tokens": rec.OutputTokens,
		"delta_total_tokens":  rec.TotalTokens,
	}
	if convStats != nil {
		payload["conversation_usage"] = convStats
	}
	if todayStats != nil {
		payload["today_usage"] = todayStats
	}
	if allTime != nil {
		payload["all_time_usage"] = allTime
	}

	s.pub.Publish(rec.ConversationID, domain.StreamEnvelope{
		Event:          "token.usage",
		ConversationID: rec.ConversationID,
		MessageID:      rec.MessageID,
		AgentID:        rec.AgentID,
		TaskRunID:      rec.TaskRunID,
		Data:           payload,
	})
}

// PublishLiveUsage implements domain.TokenUsageRecorder.
// It pushes non-persisted in-flight token counts while an LLM response is actively streaming.
func (s *TokenUsageService) PublishLiveUsage(
	attr domain.TokenUsageAttribution,
	callID, provider, model string,
	usage domain.TokenUsage,
) {
	if s == nil || s.pub == nil {
		return
	}
	if usage.InputTokens < 0 {
		usage.InputTokens = 0
	}
	if usage.OutputTokens < 0 {
		usage.OutputTokens = 0
	}
	if usage.TotalTokens <= 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	if usage.TotalTokens == 0 {
		return
	}
	source := strings.TrimSpace(attr.Source)
	if source == "" {
		source = "chat"
	}
	s.pub.Publish(strings.TrimSpace(attr.ConversationID), domain.StreamEnvelope{
		Event:          "token.usage_live",
		ConversationID: strings.TrimSpace(attr.ConversationID),
		MessageID:      strings.TrimSpace(attr.MessageID),
		AgentID:        strings.TrimSpace(attr.AgentID),
		TaskRunID:      strings.TrimSpace(attr.TaskRunID),
		Data: map[string]any{
			"kind":               "token_usage_live",
			"call_id":            callID,
			"source":             source,
			"provider":           strings.TrimSpace(provider),
			"model":              strings.TrimSpace(model),
			"estimated":          usage.Estimated,
			"live_input_tokens":  usage.InputTokens,
			"live_output_tokens": usage.OutputTokens,
			"live_total_tokens":  usage.TotalTokens,
		},
	})
}

// GetOverview returns today's totals, all-time totals, recent daily history, and per-conversation totals.
func (s *TokenUsageService) GetOverview(ctx context.Context, days int) (*domain.TokenUsageOverview, error) {
	if days <= 0 {
		days = 30
	}
	todayKey := time.Now().In(time.Local).Format("2006-01-02")

	today, err := s.repo.GetDayStats(ctx, todayKey)
	if err != nil {
		return nil, err
	}
	allTime, err := s.repo.GetAllTimeTotals(ctx)
	if err != nil {
		return nil, err
	}
	daily, err := s.repo.ListDailyStats(ctx, days)
	if err != nil {
		return nil, err
	}
	convs, err := s.repo.ListConversationStats(ctx)
	if err != nil {
		return nil, err
	}

	return &domain.TokenUsageOverview{
		Today:         *today,
		AllTime:       *allTime,
		Daily:         daily,
		Conversations: convs,
	}, nil
}

func (s *TokenUsageService) GetConversationStats(ctx context.Context, conversationID string) (*domain.ConversationTokenStats, error) {
	return s.repo.GetConversationStats(ctx, conversationID)
}

func (s *TokenUsageService) ListDailyStats(ctx context.Context, days int) ([]domain.DailyTokenStats, *domain.DailyTokenStats, error) {
	daily, err := s.repo.ListDailyStats(ctx, days)
	if err != nil {
		return nil, nil, err
	}
	todayKey := time.Now().In(time.Local).Format("2006-01-02")
	today, err := s.repo.GetDayStats(ctx, todayKey)
	if err != nil {
		return nil, nil, err
	}
	return daily, today, nil
}

func (s *TokenUsageService) ListRecords(ctx context.Context, conversationID string, limit int) ([]domain.TokenUsageRecord, error) {
	return s.repo.ListRecords(ctx, conversationID, limit)
}
