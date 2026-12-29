package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
)

func TestTokenUsageEndpoints(t *testing.T) {
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "usage_http.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	usageRepo := repository.NewTokenUsageRepo(db)
	hub := ws.NewHub()

	chatSvc := service.NewChatService(nil, convRepo, msgRepo, runRepo, nil, nil, nil, hub)
	usageSvc := service.NewTokenUsageService(usageRepo, runRepo, hub)

	ctx := context.Background()
	conv := &domain.Conversation{
		ID:        "conv_http_usage",
		Type:      domain.ConversationTypeDirect,
		Title:     "Token 测试对话",
		GroupMode: domain.GroupModeBroadcast,
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}

	usageSvc.RecordUsage(ctx, domain.TokenUsageAttribution{
		ConversationID: conv.ID,
		Source:         "chat",
		CallID:         "call_http_1",
	}, "deepseek", "deepseek-chat", domain.TokenUsage{
		InputTokens:  420,
		OutputTokens: 180,
		TotalTokens:  600,
	})

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:            db,
		Hub:           hub,
		ChatSvc:       chatSvc,
		TokenUsageSvc: usageSvc,
		Version:       "test",
	})

	// 1. GET /api/v1/usage/overview?days=7
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/usage/overview?days=7", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("overview status=%d body=%s", w.Code, w.Body.String())
	}
	var overview domain.TokenUsageOverview
	if err := json.Unmarshal(w.Body.Bytes(), &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if overview.Today.InputTokens != 420 || overview.Today.OutputTokens != 180 || overview.Today.TotalTokens != 600 {
		t.Fatalf("unexpected overview.Today: %+v", overview.Today)
	}
	if len(overview.Conversations) != 1 || overview.Conversations[0].TotalTokens != 600 {
		t.Fatalf("unexpected overview.Conversations: %+v", overview.Conversations)
	}

	// 2. GET /api/v1/usage/conversations/:id
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/usage/conversations/"+conv.ID, nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("conv usage status=%d body=%s", w.Code, w.Body.String())
	}
	var convStats domain.ConversationTokenStats
	if err := json.Unmarshal(w.Body.Bytes(), &convStats); err != nil {
		t.Fatalf("decode conv stats: %v", err)
	}
	if convStats.InputTokens != 420 || convStats.OutputTokens != 180 || convStats.TotalTokens != 600 {
		t.Fatalf("unexpected conv stats: %+v", convStats)
	}

	// 3. GET /api/v1/usage/conversations/missing -> 404
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/usage/conversations/conv_missing", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing conversation, got %d", w.Code)
	}

	// 4. GET /api/v1/usage/daily?days=14 & invalid days validation
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/usage/daily?days=14", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("daily status=%d body=%s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/usage/daily?days=0", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for days=0, got %d", w.Code)
	}

	// 5. GET /api/v1/usage/records?conversation_id=...
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/usage/records?conversation_id="+conv.ID+"&limit=10", nil)
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("records status=%d body=%s", w.Code, w.Body.String())
	}
	var recResp struct {
		Items []domain.TokenUsageRecord `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &recResp); err != nil {
		t.Fatalf("decode records: %v", err)
	}
	if len(recResp.Items) != 1 || recResp.Items[0].TotalTokens != 600 || recResp.Items[0].Model != "deepseek-chat" {
		t.Fatalf("unexpected records: %+v", recResp.Items)
	}
}
