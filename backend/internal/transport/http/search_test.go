package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
)

func TestMessageSearchAndAroundEndpoint(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "search_test.db")
	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("OpenSQLite failed: %v", err)
	}

	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	diskStorage := storage.NewLocalDiskStorage(filepath.Join(tmpDir, "attachments"))
	hub := ws.NewHub()

	secretBox, _ := security.NewSecretBox(tmpDir)
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://127.0.0.1:0" }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:          db,
		Hub:         hub,
		AgentSvc:    agentSvc,
		ChatSvc:     chatSvc,
		FileSvc:     fileSvc,
		MemorySvc:   memorySvc,
		SettingRepo: settingRepo,
		Version:     "test-search",
	})

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	convA := &domain.Conversation{
		ID:        "conv-alpha",
		Type:      domain.ConversationTypeDirect,
		Title:     "架构讨论",
		CreatedAt: now,
		UpdatedAt: now,
	}
	convB := &domain.Conversation{
		ID:        "conv-beta",
		Type:      domain.ConversationTypeGroup,
		Title:     "性能评审群",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := convRepo.Create(ctx, convA); err != nil {
		t.Fatalf("create convA: %v", err)
	}
	if err := convRepo.Create(ctx, convB); err != nil {
		t.Fatalf("create convB: %v", err)
	}

	mustCreateMsg := func(id, convID string, sender domain.SenderType, parts []domain.Part, createdAt time.Time) {
		raw, _ := json.Marshal(parts)
		if err := msgRepo.Create(ctx, &domain.Message{
			ID:             id,
			ConversationID: convID,
			SenderType:     sender,
			PartsJSON:      string(raw),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      createdAt,
		}); err != nil {
			t.Fatalf("create msg %s: %v", id, err)
		}
	}

	mustCreateMsg("m1", convA.ID, domain.SenderTypeUser, []domain.Part{
		{Kind: "text", Text: "请分析 SQLite WAL 模式的并发写入性能瓶颈"},
	}, now.Add(1*time.Second))

	mustCreateMsg("m2", convA.ID, domain.SenderTypeAgent, []domain.Part{
		{Kind: "text", Text: "建议开启 busy_timeout 并限制单写连接，详情见附件报告。"},
		{Kind: "file", File: &domain.FilePart{Name: "sqlite_benchmark_2026.pdf", MimeType: "application/pdf"}},
	}, now.Add(2*time.Second))

	mustCreateMsg("m3", convB.ID, domain.SenderTypeUser, []domain.Part{
		{Kind: "text", Text: "压测发现 SQLite 在 100% 写入负载下有锁等待"},
	}, now.Add(3*time.Second))

	// Create 15 additional messages in convA to verify around_message_id windowing.
	for i := 4; i <= 18; i++ {
		mustCreateMsg(fmt.Sprintf("m%d", i), convA.ID, domain.SenderTypeUser, []domain.Part{
			{Kind: "text", Text: fmt.Sprintf("常规日志记录第 %d 条", i)},
		}, now.Add(time.Duration(i)*time.Second))
	}

	type searchResp struct {
		Items []domain.MessageSearchHit `json:"items"`
		Total int64                     `json:"total"`
	}

	doSearch := func(q, convID string) searchResp {
		path := "/api/v1/messages/search?q=" + url.QueryEscape(q)
		if convID != "" {
			path += "&conversation_id=" + url.QueryEscape(convID)
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
		}
		var out searchResp
		if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
			t.Fatalf("decode search resp: %v", err)
		}
		return out
	}

	// 1. Global search (case-insensitive, matches both convA & convB + attachment name)
	res := doSearch("sqlite", "")
	if res.Total != 3 || len(res.Items) != 3 {
		t.Fatalf("expected 3 global hits for 'sqlite', got total=%d len=%d", res.Total, len(res.Items))
	}
	if res.Items[0].MessageID != "m3" {
		t.Fatalf("expected newest hit m3 first, got %s", res.Items[0].MessageID)
	}
	if !strings.Contains(strings.ToLower(res.Items[0].Snippet), "sqlite") {
		t.Fatalf("expected snippet to contain matched term, got %q", res.Items[0].Snippet)
	}

	// 2. In-conversation search
	resConv := doSearch("sqlite", convA.ID)
	if resConv.Total != 2 || len(resConv.Items) != 2 {
		t.Fatalf("expected 2 hits in convA, got total=%d len=%d", resConv.Total, len(resConv.Items))
	}

	// 3. Multi-token Chinese + English search
	resMulti := doSearch("并发 瓶颈", "")
	if resMulti.Total != 1 || resMulti.Items[0].MessageID != "m1" {
		t.Fatalf("expected m1 for multi-token query, got %+v", resMulti)
	}

	// 4. JSON keys like "mimeType" must NOT false-match
	resKey := doSearch("mimeType", "")
	if resKey.Total != 0 {
		t.Fatalf("expected 0 hits for JSON key 'mimeType', got %d", resKey.Total)
	}

	// 5. LIKE wildcard escaping ('100%')
	resWildcard := doSearch("100%", "")
	if resWildcard.Total != 1 || resWildcard.Items[0].MessageID != "m3" {
		t.Fatalf("expected only m3 for '100%%', got %+v", resWildcard)
	}

	// 6. Streaming UpdateStatus updates search_text so completed agent output becomes searchable
	updatedParts, _ := json.Marshal([]domain.Part{{Kind: "text", Text: "最终流式结论：使用零拷贝通道"}})
	if err := msgRepo.UpdateStatus(ctx, "m4", domain.MessageStatusCompleted, string(updatedParts), ""); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	resUpdated := doSearch("零拷贝通道", convA.ID)
	if resUpdated.Total != 1 || resUpdated.Items[0].MessageID != "m4" {
		t.Fatalf("expected updated m4 to be searchable, got %+v", resUpdated)
	}

	// 7. around_message_id returns a chronological window centered on target
	aroundPath := fmt.Sprintf("/api/v1/conversations/%s/messages?around_message_id=m10&limit=5", convA.ID)
	req := httptest.NewRequest(http.MethodGet, aroundPath, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for around_message_id, got %d: %s", rec.Code, rec.Body.String())
	}
	var msgResp struct {
		Items []domain.Message `json:"items"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&msgResp); err != nil {
		t.Fatalf("decode around resp: %v", err)
	}
	if len(msgResp.Items) != 5 {
		t.Fatalf("expected 5 messages around m10, got %d", len(msgResp.Items))
	}
	// Verify chronological order and m10 included
	foundTarget := false
	for i, m := range msgResp.Items {
		if m.ID == "m10" {
			foundTarget = true
		}
		if i > 0 && m.CreatedAt.Before(msgResp.Items[i-1].CreatedAt) {
			t.Fatalf("messages not in ascending order at index %d", i)
		}
	}
	if !foundTarget {
		t.Fatalf("expected target m10 in around window")
	}

	// 8. Deleted conversation messages must be excluded from global search
	if err := convRepo.Delete(ctx, convB.ID); err != nil {
		t.Fatalf("delete convB: %v", err)
	}
	resAfterDel := doSearch("sqlite", "")
	if resAfterDel.Total != 2 {
		t.Fatalf("expected 2 hits after deleting convB, got %d", resAfterDel.Total)
	}
}
