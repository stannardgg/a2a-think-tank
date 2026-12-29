package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/service"
)

func TestCursorHistoryPaginationHTTPContract(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	agent, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "历史分页测试专家",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "test",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conv, err := env.chatSvc.GetOrCreateDirectConversation(ctx, agent.ID)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	base := time.Now().Add(-30 * time.Minute).UTC().Truncate(time.Second)
	for i := 0; i < 65; i++ {
		if err := env.msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("m_%03d", i),
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeUser,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":"message %d"}]`, i),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	type pageResp struct {
		Items         []domain.Message `json:"items"`
		Total         int64            `json:"total"`
		HasMoreBefore bool             `json:"has_more_before"`
		HasMoreAfter  bool             `json:"has_more_after"`
		OldestID      string           `json:"oldest_id"`
		NewestID      string           `json:"newest_id"`
		CacheHit      bool             `json:"cache_hit"`
	}

	// 1. Fetch latest 20 messages
	w := doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?latest=true&limit=20", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("latest=true expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var p1 pageResp
	if err := json.Unmarshal(w.Body.Bytes(), &p1); err != nil {
		t.Fatalf("decode p1: %v", err)
	}
	if len(p1.Items) != 20 || p1.OldestID != "m_045" || p1.NewestID != "m_064" || p1.Total != 65 || !p1.HasMoreBefore || p1.HasMoreAfter {
		t.Fatalf("unexpected latest page: %+v", p1)
	}

	// 2. Second request hits RAM cache
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?latest=true&limit=20", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("cached latest expected 200, got %d", w.Code)
	}
	var p1Cached pageResp
	_ = json.Unmarshal(w.Body.Bytes(), &p1Cached)
	if !p1Cached.CacheHit || len(p1Cached.Items) != 20 {
		t.Fatalf("expected cache_hit=true on repeat call, got %+v", p1Cached)
	}

	// 3. Fetch older page with before_id=m_045
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?before_id=m_045&limit=20", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("before_id expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var pOlder pageResp
	_ = json.Unmarshal(w.Body.Bytes(), &pOlder)
	if len(pOlder.Items) != 20 || pOlder.OldestID != "m_025" || pOlder.NewestID != "m_044" || !pOlder.HasMoreBefore || !pOlder.HasMoreAfter {
		t.Fatalf("unexpected before_id page: %+v", pOlder)
	}

	// 4. Fetch newer page with after_id=m_050
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?after_id=m_050&limit=10", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("after_id expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var pNewer pageResp
	_ = json.Unmarshal(w.Body.Bytes(), &pNewer)
	if len(pNewer.Items) != 10 || pNewer.OldestID != "m_051" || pNewer.NewestID != "m_060" || !pNewer.HasMoreAfter {
		t.Fatalf("unexpected after_id page: %+v", pNewer)
	}

	// 5. Around window reports both has_more_before and has_more_after
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?around_message_id=m_030&limit=11", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("around_message_id expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var pAround pageResp
	_ = json.Unmarshal(w.Body.Bytes(), &pAround)
	if len(pAround.Items) != 11 || !pAround.HasMoreBefore || !pAround.HasMoreAfter || pAround.Total != 65 {
		t.Fatalf("unexpected around page: %+v", pAround)
	}

	// 6. Validation errors: mutually exclusive cursor params & bad latest flag -> 400
	badQueries := []string{
		"latest=true&before_id=m_045",
		"before_id=m_045&after_id=m_010",
		"latest=maybe",
		"around_message_id=m_030&latest=true",
	}
	for _, q := range badQueries {
		w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?"+q, nil)
		if w.Code != http.StatusBadRequest {
			t.Errorf("query %q expected 400, got %d (%s)", q, w.Code, w.Body.String())
		}
	}

	// 7. Unknown cursor ID returns 404
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?before_id=msg_nonexistent&limit=10", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown before_id expected 404, got %d (%s)", w.Code, w.Body.String())
	}
}

func TestClearConversationContextHTTPContract(t *testing.T) {
	env := setupValidationEnv(t)
	ctx := context.Background()

	agent, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "上下文清理测试专家",
		Type:         domain.AgentTypeHosted,
		SystemPrompt: "test",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	conv, err := env.chatSvc.GetOrCreateDirectConversation(ctx, agent.ID)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if len(conv.Members) == 0 {
		t.Fatalf("expected conversation member")
	}
	origContextID := conv.Members[0].A2AContextID

	msgID := "msg_clear_target_1"
	if err := env.msgRepo.Create(ctx, &domain.Message{
		ID:             msgID,
		ConversationID: conv.ID,
		SenderType:     domain.SenderTypeUser,
		PartsJSON:      `[{"kind":"text","text":"uniqueclearcontextneedle hello"}]`,
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	conv.RollingSummary = "historical summary"
	conv.SummaryUptoMsgID = &msgID
	if err := env.convRepo.Update(ctx, conv); err != nil {
		t.Fatalf("update summary: %v", err)
	}

	// Warm message cache & verify search sees the message before clearing
	w := doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?latest=true&limit=20", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("pre-clear list messages failed: %d", w.Code)
	}
	w = doReq(env.router, http.MethodGet, "/api/v1/messages/search?q=uniqueclearcontextneedle&conversation_id="+conv.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("pre-clear search failed: %d", w.Code)
	}

	// Clear conversation context
	w = doReq(env.router, http.MethodDelete, "/api/v1/conversations/"+conv.ID+"/messages", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("clear context expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var updated domain.Conversation
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode cleared conversation: %v", err)
	}
	if updated.RollingSummary != "" || updated.SummaryUptoMsgID != nil {
		t.Fatalf("expected cleared summary, got summary=%q upto=%v", updated.RollingSummary, updated.SummaryUptoMsgID)
	}
	if len(updated.Members) == 0 || updated.Members[0].A2AContextID == origContextID {
		t.Fatalf("expected rotated A2A context ID, still %q", origContextID)
	}

	// Messages list should now be empty (and cache invalidated)
	w = doReq(env.router, http.MethodGet, "/api/v1/conversations/"+conv.ID+"/messages?latest=true&limit=20", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("post-clear list messages failed: %d", w.Code)
	}
	var page struct {
		Items []domain.Message `json:"items"`
		Total int64            `json:"total"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Items) != 0 || page.Total != 0 {
		t.Fatalf("expected 0 messages after clear, got items=%d total=%d", len(page.Items), page.Total)
	}

	// Search should also find 0 hits (FTS cleaned)
	w = doReq(env.router, http.MethodGet, "/api/v1/messages/search?q=uniqueclearcontextneedle&conversation_id="+conv.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("post-clear search failed: %d", w.Code)
	}
	var searchResp struct {
		Items []domain.MessageSearchHit `json:"items"`
		Total int64                     `json:"total"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &searchResp)
	if searchResp.Total != 0 || len(searchResp.Items) != 0 {
		t.Fatalf("expected 0 search hits after clear, got total=%d", searchResp.Total)
	}

	// Non-existent conversation returns 404
	w = doReq(env.router, http.MethodDelete, "/api/v1/conversations/conv_missing/messages", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown conversation expected 404, got %d", w.Code)
	}
}
