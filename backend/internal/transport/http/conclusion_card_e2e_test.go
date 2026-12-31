package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/gin-gonic/gin"
)

type conclusionE2EEnv struct {
	router  *gin.Engine
	convID  string
	memRepo *repository.MemoryRepo
	memSvc  *service.MemoryService
	svc     *service.ConclusionCardService
}

func setupConclusionE2E(t *testing.T) *conclusionE2EEnv {
	t.Helper()
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "conclusion_e2e.db"), false)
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
	memSvc := service.NewMemoryService(memRepo, convRepo, msgRepo, nil)
	svc := service.NewConclusionCardService(cardRepo, convRepo, msgRepo, runRepo, toolRepo, attRepo, qaRepo, nil, memSvc, nil, nil)
	replaySvc := service.NewConversationReplayService(convRepo, msgRepo, runRepo, toolRepo, qaRepo, cardRepo, nil)

	ctx := context.Background()
	base := time.Now().Add(-5 * time.Minute).Truncate(time.Millisecond)
	conv := &domain.Conversation{ID: "conv_e2e_cards", Type: domain.ConversationTypeGroup, Title: "E2E 结论卡会话", GroupMode: domain.GroupModeRoundRobin, CreatedAt: base, UpdatedAt: base}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}
	agentID := "agent_e2e"
	seed := []*domain.Message{
		{
			ID: "e2e_m1", ConversationID: conv.ID, SenderType: domain.SenderTypeUser,
			PartsJSON: fmt.Sprintf(`[{"kind":"text","text":%q}]`, "请评审登录性能优化方案。"),
			Status:    domain.MessageStatusCompleted, CreatedAt: base,
		},
		{
			ID: "e2e_m2", ConversationID: conv.ID, SenderType: domain.SenderTypeAgent, SenderAgentID: &agentID,
			PartsJSON: fmt.Sprintf(`[{"kind":"text","text":%q}]`, "分析结论：登录瓶颈来自慢查询。\n建议：为登录日志表建立联合索引。\n假设：缓存穿透导致重复查询，需要验证。"),
			Status:    domain.MessageStatusCompleted, CreatedAt: base.Add(time.Second),
		},
	}
	for _, m := range seed {
		if err := msgRepo.Create(ctx, m); err != nil {
			t.Fatalf("seed msg: %v", err)
		}
	}

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:                db,
		MemorySvc:         memSvc,
		ConclusionCardSvc: svc,
		ReplaySvc:         replaySvc,
	})
	return &conclusionE2EEnv{router: router, convID: conv.ID, memRepo: memRepo, memSvc: memSvc, svc: svc}
}

func TestConclusionCardHTTPFlow(t *testing.T) {
	env := setupConclusionE2E(t)

	// 1. Generate synchronously.
	w := doReq(env.router, http.MethodPost, "/api/v1/conversations/"+env.convID+"/conclusion-cards", map[string]any{
		"scope": "full_conversation",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST conclusion-cards expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var card domain.ConclusionCard
	if err := json.Unmarshal(w.Body.Bytes(), &card); err != nil {
		t.Fatalf("decode created card: %v body=%s", err, w.Body.String())
	}
	if card.ID == "" || card.Status != domain.ConclusionCardStatusCompleted {
		t.Fatalf("unexpected created card: %+v", card)
	}
	if len(card.Conclusions) == 0 || len(card.Citations) == 0 {
		t.Fatalf("expected structured conclusions and citations: %+v", card)
	}
	for _, c := range card.Citations {
		if !c.Verified {
			t.Fatalf("expected verified citation in e2e card, got %+v", c)
		}
	}

	// 2. List cards.
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+env.convID+"/conclusion-cards", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET list expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []domain.ConclusionCard `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil || len(listResp.Items) != 1 || listResp.Items[0].ID != card.ID {
		t.Fatalf("unexpected list response: %s err=%v", w.Body.String(), err)
	}

	// 3. Get single card.
	w = doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+card.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET card expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// 4. Patch action item status + title.
	if len(card.ActionItems) == 0 {
		t.Fatalf("expected deterministic action items in e2e card")
	}
	updatedActions := card.ActionItems
	updatedActions[0].Status = "done"
	w = doReq(env.router, http.MethodPatch, "/api/v1/conclusion-cards/"+card.ID, map[string]any{
		"title":        "E2E 修订标题",
		"action_items": updatedActions,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var patched domain.ConclusionCard
	if err := json.Unmarshal(w.Body.Bytes(), &patched); err != nil || patched.Title != "E2E 修订标题" || patched.ActionItems[0].Status != "done" {
		t.Fatalf("unexpected patched card: %s err=%v", w.Body.String(), err)
	}

	// 5. Export 3 formats + invalid format.
	mdResp := doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+card.ID+"/export?format=markdown", nil)
	if mdResp.Code != http.StatusOK {
		t.Fatalf("export markdown expected 200, got %d", mdResp.Code)
	}
	if !strings.Contains(mdResp.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected attachment disposition, got %q", mdResp.Header().Get("Content-Disposition"))
	}
	if !strings.Contains(mdResp.Body.String(), "引用溯源表") || !strings.Contains(mdResp.Body.String(), "## 行动项") {
		t.Fatalf("unexpected markdown export body: %s", mdResp.Body.String())
	}
	jsonResp := doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+card.ID+"/export?format=json", nil)
	if jsonResp.Code != http.StatusOK || !strings.Contains(jsonResp.Body.String(), card.ID) {
		t.Fatalf("export json failed: %d %s", jsonResp.Code, jsonResp.Body.String())
	}
	htmlResp := doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+card.ID+"/export?format=html", nil)
	if htmlResp.Code != http.StatusOK || !strings.Contains(htmlResp.Body.String(), "<!DOCTYPE html>") {
		t.Fatalf("export html failed: %d", htmlResp.Code)
	}
	badResp := doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+card.ID+"/export?format=pdf", nil)
	if badResp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsupported format, got %d: %s", badResp.Code, badResp.Body.String())
	}

	// 6. Promote conclusions into long-term memory.
	w = doReq(env.router, http.MethodPost, "/api/v1/conclusion-cards/"+card.ID+"/promote-memories", map[string]any{
		"conclusion_ids":  []string{card.Conclusions[0].ID},
		"action_item_ids": []string{card.ActionItems[0].ID},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("promote-memories expected 201, got %d: %s", w.Code, w.Body.String())
	}
	memList, err := env.memRepo.List(context.Background(), nil, nil, "", 20)
	if err != nil || len(memList) < 2 {
		t.Fatalf("expected promoted memories persisted, got %d err=%v", len(memList), err)
	}
	for _, m := range memList {
		if m.Category != domain.MemoryCategoryDecision {
			t.Fatalf("expected decision category, got %+v", m)
		}
	}

	// 7. Replay timeline scoped by card.
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+env.convID+"/replay?card_id="+card.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET replay expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var timeline domain.ReplayTimeline
	if err := json.Unmarshal(w.Body.Bytes(), &timeline); err != nil {
		t.Fatalf("decode replay: %v body=%s", err, w.Body.String())
	}
	if timeline.CardID != card.ID || len(timeline.Steps) == 0 {
		t.Fatalf("unexpected replay timeline: %+v", timeline)
	}
	hasCardStep, hasUserStep := false, false
	for _, step := range timeline.Steps {
		if step.EventType == "conclusion_card" {
			hasCardStep = true
		}
		if step.EventType == "user_prompt" {
			hasUserStep = true
		}
	}
	if !hasCardStep || !hasUserStep {
		t.Fatalf("replay timeline missing expected steps: %+v", timeline.Steps)
	}

	// 8. Async generation returns 202 and reaches completed.
	w = doReq(env.router, http.MethodPost, "/api/v1/conversations/"+env.convID+"/conclusion-cards", map[string]any{
		"scope": "latest_round",
		"async": true,
	})
	if w.Code != http.StatusAccepted {
		t.Fatalf("async POST expected 202, got %d: %s", w.Code, w.Body.String())
	}
	var asyncCard domain.ConclusionCard
	if err := json.Unmarshal(w.Body.Bytes(), &asyncCard); err != nil || asyncCard.ID == "" {
		t.Fatalf("decode async card: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	finalStatus := ""
	for time.Now().Before(deadline) {
		gotW := doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+asyncCard.ID, nil)
		if gotW.Code == http.StatusOK {
			var c domain.ConclusionCard
			_ = json.Unmarshal(gotW.Body.Bytes(), &c)
			finalStatus = c.Status
			if c.Status == domain.ConclusionCardStatusCompleted || c.Status == domain.ConclusionCardStatusFailed {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if finalStatus != domain.ConclusionCardStatusCompleted {
		t.Fatalf("async card did not complete in time, status=%q", finalStatus)
	}

	// 9. Delete and confirm 404.
	delResp := doReq(env.router, http.MethodDelete, "/api/v1/conclusion-cards/"+card.ID, nil)
	if delResp.Code != http.StatusNoContent {
		t.Fatalf("DELETE expected 204, got %d: %s", delResp.Code, delResp.Body.String())
	}
	gone := doReq(env.router, http.MethodGet, "/api/v1/conclusion-cards/"+card.ID, nil)
	if gone.Code != http.StatusNotFound {
		t.Fatalf("GET after delete expected 404, got %d", gone.Code)
	}

	// 10. Invalid conversation generation returns 404.
	missing := doReq(env.router, http.MethodPost, "/api/v1/conversations/conv_missing/conclusion-cards", map[string]any{"scope": "full_conversation"})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing conversation, got %d: %s", missing.Code, missing.Body.String())
	}
}

// Ensure httptest import is used via helper for unexpected statuses if needed later.
var _ = httptest.NewRecorder
