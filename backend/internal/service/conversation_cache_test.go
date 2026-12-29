package service_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	"github.com/a2a-think-tank/backend/internal/ws"
)

func setupCacheTestChatService(t *testing.T) (*service.ChatService, *repository.ConversationRepo, *repository.MessageRepo, *service.AgentService) {
	t.Helper()
	tmpDir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(tmpDir, "cache_test.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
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
	return chatSvc, convRepo, msgRepo, agentSvc
}

func TestConversationCacheCursorPaginationAndWriteThrough(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	conv := &domain.Conversation{
		ID:        "conv_deep_history",
		Type:      domain.ConversationTypeDirect,
		Title:     "超长历史会话",
		GroupMode: domain.GroupModeBroadcast,
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}

	// Seed 450 messages (exceeding default 400-message RAM tail window so both RAM and SQLite fallback are exercised).
	const totalSeeded = 450
	base := time.Now().Add(-10 * time.Hour).UTC().Truncate(time.Second)
	for i := 0; i < totalSeeded; i++ {
		sender := domain.SenderTypeUser
		if i%2 == 1 {
			sender = domain.SenderTypeAgent
		}
		if err := msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("msg_%04d", i),
			ConversationID: conv.ID,
			SenderType:     sender,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":"history turn %d"}]`, i),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("seed msg %d: %v", i, err)
		}
	}

	// 1. Cold latest page warms the cache (CacheHit == false on first miss, then true on second call).
	page1, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
		Limit:  50,
		Latest: true,
	})
	if err != nil {
		t.Fatalf("latest page 1: %v", err)
	}
	if page1.CacheHit {
		t.Fatalf("expected cold miss on initial fetch")
	}
	if len(page1.Items) != 50 || page1.Items[0].ID != "msg_0400" || page1.Items[49].ID != "msg_0449" {
		t.Fatalf("unexpected latest window: len=%d first=%s last=%s", len(page1.Items), page1.OldestID, page1.NewestID)
	}
	if !page1.HasMoreBefore || page1.HasMoreAfter || page1.Total != totalSeeded {
		t.Fatalf("unexpected pagination meta: before=%v after=%v total=%d", page1.HasMoreBefore, page1.HasMoreAfter, page1.Total)
	}

	// Second call hits RAM cache directly.
	page1Cached, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
		Limit:  50,
		Latest: true,
	})
	if err != nil {
		t.Fatalf("latest page 1 cached: %v", err)
	}
	if !page1Cached.CacheHit {
		t.Fatalf("expected cache hit on repeat latest fetch")
	}

	// 2. Walk backwards all the way from msg_0449 to msg_0000 via before_id cursor, crossing RAM -> SQLite boundary seamlessly.
	collected := append([]domain.Message(nil), page1.Items...)
	cursor := page1.OldestID
	hasMore := page1.HasMoreBefore
	cacheHitsWhilePaging := 0
	for hasMore {
		older, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
			Limit:    50,
			BeforeID: cursor,
		})
		if err != nil {
			t.Fatalf("before_id=%s failed: %v", cursor, err)
		}
		if older.CacheHit {
			cacheHitsWhilePaging++
		}
		if len(older.Items) == 0 {
			t.Fatalf("expected non-empty page when hasMore=true at cursor=%s", cursor)
		}
		collected = append(older.Items, collected...)
		cursor = older.OldestID
		hasMore = older.HasMoreBefore
	}
	if len(collected) != totalSeeded {
		t.Fatalf("expected %d total walked messages, got %d", totalSeeded, len(collected))
	}
	if cacheHitsWhilePaging == 0 {
		t.Fatalf("expected at least several backward pages inside the 400-message tail to hit RAM cache")
	}
	for i, m := range collected {
		expectedID := fmt.Sprintf("msg_%04d", i)
		if m.ID != expectedID {
			t.Fatalf("order/gap mismatch at index %d: expected %s got %s", i, expectedID, m.ID)
		}
	}

	// 3. Write-through: creating a new message keeps the cached tail updated without invalidating the cache!
	newMsg := &domain.Message{
		ID:             "msg_0450",
		ConversationID: conv.ID,
		SenderType:     domain.SenderTypeUser,
		PartsJSON:      `[{"kind":"text","text":"brand new turn"}]`,
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      base.Add(450 * time.Second),
	}
	if err := msgRepo.Create(ctx, newMsg); err != nil {
		t.Fatalf("create new msg: %v", err)
	}
	afterPage, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
		Limit:   10,
		AfterID: "msg_0448",
	})
	if err != nil {
		t.Fatalf("after_id query: %v", err)
	}
	if !afterPage.CacheHit {
		t.Fatalf("expected cache hit on after_id inside warm tail")
	}
	if len(afterPage.Items) != 2 || afterPage.Items[0].ID != "msg_0449" || afterPage.Items[1].ID != "msg_0450" {
		t.Fatalf("expected [msg_0449, msg_0450], got %+v", afterPage.Items)
	}
	if afterPage.Total != totalSeeded+1 {
		t.Fatalf("expected total %d, got %d", totalSeeded+1, afterPage.Total)
	}

	// 4. Deleting conversation evicts it cleanly from cache.
	if err := convRepo.Delete(ctx, conv.ID); err != nil {
		t.Fatalf("delete conv: %v", err)
	}
	if _, ok := chatSvc.Cache().GetConversation(conv.ID); ok {
		t.Fatalf("expected deleted conversation to be evicted from cache")
	}
}

func TestInFlightOverlayAndConcurrentHistoryBrowsing(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	conv := &domain.Conversation{
		ID:        "conv_live_stream",
		Type:      domain.ConversationTypeDirect,
		Title:     "并发翻看历史测试",
		GroupMode: domain.GroupModeBroadcast,
	}
	if err := convRepo.Create(ctx, conv); err != nil {
		t.Fatalf("create conv: %v", err)
	}

	base := time.Now().Add(-1 * time.Hour).UTC()
	for i := 0; i < 80; i++ {
		if err := msgRepo.Create(ctx, &domain.Message{
			ID:             fmt.Sprintf("hist_%03d", i),
			ConversationID: conv.ID,
			SenderType:     domain.SenderTypeUser,
			PartsJSON:      fmt.Sprintf(`[{"kind":"text","text":"historical message %d"}]`, i),
			Status:         domain.MessageStatusCompleted,
			CreatedAt:      base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}

	// Insert an in-flight streaming placeholder (empty parts in SQLite, live progress in RAM cache).
	streamMsgID := "msg_streaming_live"
	if err := msgRepo.Create(ctx, &domain.Message{
		ID:             streamMsgID,
		ConversationID: conv.ID,
		SenderType:     domain.SenderTypeAgent,
		PartsJSON:      `[{"kind":"text","text":""}]`,
		Status:         domain.MessageStatusStreaming,
		CreatedAt:      base.Add(90 * time.Second),
	}); err != nil {
		t.Fatalf("create streaming placeholder: %v", err)
	}

	// Warm cache and simulate active streaming text + tool event.
	chatSvc.Cache().UpdateInFlight(
		conv.ID,
		streamMsgID,
		"正在分析历史日志并汇总结论...",
		[]map[string]any{{"execution_id": "exec_1", "tool_name": "read_file", "status": "running"}},
		nil,
		nil,
	)

	page, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
		Limit:  20,
		Latest: true,
	})
	if err != nil {
		t.Fatalf("list latest with in-flight overlay: %v", err)
	}
	last := page.Items[len(page.Items)-1]
	if last.ID != streamMsgID || !strings.Contains(last.PartsJSON, "正在分析历史日志并汇总结论") || !strings.Contains(last.PartsJSON, "exec_1") {
		t.Fatalf("expected live in-flight overlay in PartsJSON, got: %s", last.PartsJSON)
	}

	// Stress test: concurrent readers browsing older history while writers stream deltas and finalize.
	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for step := 0; step < 30; step++ {
				if _, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
					Limit:  25,
					Latest: true,
				}); err != nil {
					errCh <- err
					return
				}
				if _, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
					Limit:    25,
					BeforeID: "hist_060",
				}); err != nil {
					errCh <- err
					return
				}
			}
		}(r)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		var sb strings.Builder
		for i := 0; i < 40; i++ {
			sb.WriteString(fmt.Sprintf("chunk-%d ", i))
			chatSvc.Cache().UpdateInFlight(conv.ID, streamMsgID, sb.String(), nil, nil, nil)
			time.Sleep(time.Millisecond)
		}
		finalParts, _ := json.Marshal([]domain.Part{{Kind: "text", Text: sb.String() + "DONE"}})
		_ = msgRepo.UpdateStatus(ctx, streamMsgID, domain.MessageStatusCompleted, string(finalParts), "")
		chatSvc.Cache().ClearInFlight(streamMsgID)
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent history browse error: %v", err)
	}

	finalPage, err := chatSvc.ListMessagesPage(ctx, conv.ID, service.MessagePageQuery{
		Limit:  5,
		Latest: true,
	})
	if err != nil {
		t.Fatalf("final page: %v", err)
	}
	finalMsg := finalPage.Items[len(finalPage.Items)-1]
	if finalMsg.Status != domain.MessageStatusCompleted || !strings.Contains(finalMsg.PartsJSON, "DONE") {
		t.Fatalf("expected finalized completed message, got status=%s parts=%s", finalMsg.Status, finalMsg.PartsJSON)
	}
}

func TestConversationCacheLRUEvictionProtectsInFlight(t *testing.T) {
	cache := service.NewConversationCache(2, 50)
	c1 := &domain.Conversation{ID: "c1", Type: domain.ConversationTypeDirect, Title: "C1"}
	c2 := &domain.Conversation{ID: "c2", Type: domain.ConversationTypeDirect, Title: "C2"}
	c3 := &domain.Conversation{ID: "c3", Type: domain.ConversationTypeDirect, Title: "C3"}

	cache.PopulateTail(c1, []domain.Message{{ID: "m1", ConversationID: "c1"}}, 1, false)
	// Mark c1 as having an active in-flight stream so LRU eviction prefers idle c2 instead!
	cache.UpdateInFlight("c1", "m1", "streaming...", nil, nil, nil)
	time.Sleep(2 * time.Millisecond)

	cache.PopulateTail(c2, []domain.Message{{ID: "m2", ConversationID: "c2"}}, 1, false)
	time.Sleep(2 * time.Millisecond)

	// Inserting c3 exceeds capacity 2: should evict idle c2 and retain actively streaming c1.
	cache.PopulateTail(c3, []domain.Message{{ID: "m3", ConversationID: "c3"}}, 1, false)

	if _, ok := cache.GetConversation("c1"); !ok {
		t.Fatalf("expected actively streaming c1 to be protected from LRU eviction")
	}
	if _, ok := cache.GetConversation("c2"); ok {
		t.Fatalf("expected idle c2 to be evicted")
	}
	if _, ok := cache.GetConversation("c3"); !ok {
		t.Fatalf("expected newly inserted c3 to remain cached")
	}
}

func TestLoadDirectContextHistoryHydration(t *testing.T) {
	chatSvc, convRepo, msgRepo, _ := setupCacheTestChatService(t)
	ctx := context.Background()

	upto := "m2"
	conv := &domain.Conversation{
		ID:               "conv_hydrate",
		Type:             domain.ConversationTypeDirect,
		Title:            "冷启动上下文恢复",
		RollingSummary:   "早期摘要",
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

	hydrated, err := chatSvc.LoadDirectContextHistory(ctx, conv.ID, "m5", 20)
	if err != nil {
		t.Fatalf("LoadDirectContextHistory: %v", err)
	}
	// Should include ONLY m3 and m4 (skips m1..m2 already compressed in rolling summary, excludes current m5 and streaming m6).
	if len(hydrated) != 2 {
		t.Fatalf("expected 2 hydrated messages, got %d: %+v", len(hydrated), hydrated)
	}
	if hydrated[0].Role != "user" || hydrated[0].Parts[0].Text != "recent user" {
		t.Fatalf("unexpected hydrated[0]: %+v", hydrated[0])
	}
	if hydrated[1].Role != "assistant" || hydrated[1].Parts[0].Text != "recent agent" {
		t.Fatalf("unexpected hydrated[1]: %+v", hydrated[1])
	}
}
