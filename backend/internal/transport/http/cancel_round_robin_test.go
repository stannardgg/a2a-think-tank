package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/a2a/hosted"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

// inProcessStreamingTransport executes HTTP/SSE requests directly against an http.Handler
// over an io.Pipe without opening TCP sockets, so streaming & cancellation tests work in sandboxes.
type inProcessStreamingTransport struct {
	handler http.Handler
}

func (t *inProcessStreamingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	pr, pw := io.Pipe()
	headerReady := make(chan struct{})
	rw := &pipeResponseWriter{
		header:      make(http.Header),
		pw:          pw,
		headerReady: headerReady,
	}

	go func() {
		defer func() {
			rw.markHeaderReady(http.StatusOK)
			_ = pw.Close()
		}()
		t.handler.ServeHTTP(rw, req)
	}()

	select {
	case <-headerReady:
		return &http.Response{
			StatusCode: rw.statusCode,
			Status:     http.StatusText(rw.statusCode),
			Header:     rw.header.Clone(),
			Body:       pr,
			Request:    req,
		}, nil
	case <-req.Context().Done():
		_ = pr.CloseWithError(req.Context().Err())
		return nil, req.Context().Err()
	}
}

type pipeResponseWriter struct {
	mu          sync.Mutex
	header      http.Header
	statusCode  int
	wroteHeader bool
	pw          *io.PipeWriter
	headerReady chan struct{}
	readyOnce   sync.Once
}

func (w *pipeResponseWriter) Header() http.Header {
	return w.header
}

func (w *pipeResponseWriter) markHeaderReady(code int) {
	w.mu.Lock()
	if !w.wroteHeader {
		w.statusCode = code
		w.wroteHeader = true
	}
	w.mu.Unlock()
	w.readyOnce.Do(func() { close(w.headerReady) })
}

func (w *pipeResponseWriter) WriteHeader(statusCode int) {
	w.markHeaderReady(statusCode)
}

func (w *pipeResponseWriter) Write(p []byte) (int, error) {
	w.markHeaderReady(http.StatusOK)
	return w.pw.Write(p)
}

func (w *pipeResponseWriter) Flush() {
	w.markHeaderReady(http.StatusOK)
}

type blockingLLM struct {
	calls          atomic.Int32
	firstStarted   chan struct{}
	firstStartOnce sync.Once
}

func (b *blockingLLM) StreamChat(ctx context.Context, cfg domain.LLMConfig, systemPrompt string, messages []domain.LLMMessage) (<-chan domain.LLMChunk, error) {
	b.calls.Add(1)
	b.firstStartOnce.Do(func() { close(b.firstStarted) })
	ch := make(chan domain.LLMChunk, 2)
	go func() {
		defer close(ch)
		ch <- domain.LLMChunk{Delta: "partial output..."}
		<-ctx.Done()
		ch <- domain.LLMChunk{Err: ctx.Err(), Done: true}
	}()
	return ch, nil
}

type recordingPub struct {
	mu      sync.Mutex
	events  []domain.StreamEnvelope
	roundCh chan domain.StreamEnvelope
}

func newRecordingPub() *recordingPub {
	return &recordingPub{roundCh: make(chan domain.StreamEnvelope, 8)}
}

func (p *recordingPub) Publish(conversationID string, event domain.StreamEnvelope) {
	p.mu.Lock()
	p.events = append(p.events, event)
	p.mu.Unlock()
	if event.Event == "round.done" {
		select {
		case p.roundCh <- event:
		default:
		}
	}
}

func (p *recordingPub) snapshot() []domain.StreamEnvelope {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := make([]domain.StreamEnvelope, len(p.events))
	copy(cp, p.events)
	return cp
}

type cancelTestEnv struct {
	agentSvc    *service.AgentService
	chatSvc     *service.ChatService
	msgRepo     *repository.MessageRepo
	runRepo     *repository.TaskRunRepo
	approvalMgr *harness.ApprovalManager
	pub         *recordingPub
}

func setupCancelTestEnv(t *testing.T, customLLM domain.LLMProvider) *cancelTestEnv {
	t.Helper()
	dir := t.TempDir()
	db, err := repository.OpenSQLite(filepath.Join(dir, "cancel.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	diskStorage := storage.NewLocalDiskStorage(filepath.Join(dir, "att"))
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	toolExecRepo := repository.NewToolExecutionRepo(db)

	if err := settingRepo.SetMany(context.Background(), map[string]string{
		"llm_provider": "mock",
	}); err != nil {
		t.Fatalf("seed mock provider setting: %v", err)
	}

	secretBox, err := security.NewSecretBox(dir)
	if err != nil {
		t.Fatalf("secret box: %v", err)
	}

	var handler http.Handler
	inProcClient := a2acli.NewWithHTTPClient(&http.Client{
		Timeout: 0,
		Transport: &inProcessStreamingTransport{
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handler.ServeHTTP(w, r)
			}),
		},
	})

	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://inprocess.local" }, inProcClient, secretBox)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	einoLLM := llm.NewEinoProvider(settingRepo)
	var memorySvc *service.MemoryService
	var harnessRunner *harness.Runner
	approvalMgr := harness.NewApprovalManager()

	hostedLLM := domain.LLMProvider(einoLLM)
	if customLLM != nil {
		hostedLLM = customLLM
	} else {
		memorySvc = service.NewMemoryService(memRepo, convRepo, msgRepo, einoLLM)
		harnessRegistry := harness.NewRegistry()
		harnessRunner = harness.NewRunner(harnessRegistry, approvalMgr, toolExecRepo, einoLLM, fileSvc.Upload)
	}

	hostedSrv := hosted.NewServer(agentSvc, hostedLLM, harnessRunner)
	pub := newRecordingPub()
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, inProcClient, pub)
	chatSvc.SetOnCancelConversation(func(conversationID string) {
		hostedSrv.CancelConversation(conversationID)
	})

	router := NewRouter(Dependencies{
		DB:            db,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		HarnessRunner: harnessRunner,
		SettingRepo:   settingRepo,
		Version:       "test",
	})
	hostedSrv.RegisterRoutes(router)
	handler = router

	return &cancelTestEnv{
		agentSvc:    agentSvc,
		chatSvc:     chatSvc,
		msgRepo:     msgRepo,
		runRepo:     runRepo,
		approvalMgr: approvalMgr,
		pub:         pub,
	}
}

func TestCancelAllStopsRoundRobinAndPendingApproval(t *testing.T) {
	ctx := context.Background()
	env := setupCancelTestEnv(t, nil)

	harnessCfg := &domain.HarnessConfig{
		Enabled:        true,
		ApprovalPolicy: domain.HarnessApprovalAlwaysAsk,
		ToolGroups:     []string{"shell"},
		MaxSteps:       5,
	}
	var memberIDs []string
	for _, name := range []string{"专家A", "专家B", "专家C"} {
		ag, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
			Name:          name,
			SystemPrompt:  "你是" + name,
			HarnessConfig: harnessCfg,
		})
		if err != nil {
			t.Fatalf("create agent %s: %v", name, err)
		}
		memberIDs = append(memberIDs, ag.ID)
	}

	conv, err := env.chatSvc.CreateGroupConversation(ctx, service.CreateGroupInput{
		Title:     "轮流辩论测试群",
		GroupMode: domain.GroupModeRoundRobin,
		MaxRounds: 3,
		MemberIDs: memberIDs,
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	sendRes, err := env.chatSvc.SendMessage(ctx, conv.ID, `[HARNESS_CALL:run_shell:{"command":"echo hi"}]`, nil, nil)
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if len(sendRes.AgentMessages) != 3 {
		t.Fatalf("expected 3 round-0 placeholders, got %d", len(sendRes.AgentMessages))
	}

	// Wait until speaker #1 blocks at the approval gate (matching the screenshot state).
	deadline := time.Now().Add(3 * time.Second)
	for len(env.approvalMgr.ListPending(conv.ID)) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for speaker #1 pending approval")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Click "停止全员" (CancelAllInConversation).
	if err := env.chatSvc.CancelAllInConversation(ctx, conv.ID); err != nil {
		t.Fatalf("CancelAllInConversation: %v", err)
	}

	// round.done must arrive promptly with canceled=true.
	select {
	case ev := <-env.pub.roundCh:
		data, _ := ev.Data.(map[string]any)
		if canceled, _ := data["canceled"].(bool); !canceled {
			t.Fatalf("expected round.done canceled=true, got %+v", data)
		}
		if canGen, ok := data["can_generate_conclusion_card"].(bool); !ok || canGen {
			t.Fatalf("expected canceled round.done to forbid conclusion card generation, got %+v", data)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for round.done after CancelAllInConversation")
	}

	// Give any stray goroutine time to prove round-robin does NOT advance.
	time.Sleep(150 * time.Millisecond)

	// 1. Pending approval gate must be unblocked & cleaned up.
	if pending := env.approvalMgr.ListPending(conv.ID); len(pending) != 0 {
		t.Fatalf("expected 0 pending approvals after cancel-all, got %d", len(pending))
	}

	// 2. No extra messages created for round 2+, and all 3 round-0 placeholders are canceled (no awaiting_approval left).
	msgs, err := env.msgRepo.ListByConversation(ctx, conv.ID, 50, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 4 { // 1 user + 3 round-0 agent placeholders
		t.Fatalf("expected exactly 4 messages (no round 2+ messages), got %d", len(msgs))
	}
	for _, m := range msgs {
		if m.SenderType == domain.SenderTypeAgent {
			if m.Status != domain.MessageStatusCanceled {
				t.Fatalf("expected agent message %s canceled, got %s", m.ID, m.Status)
			}
			var parts []domain.Part
			_ = json.Unmarshal([]byte(m.PartsJSON), &parts)
			for _, p := range parts {
				if p.Kind == "data" {
					if dm, ok := p.Data.(map[string]any); ok {
						if rawEvs, ok := dm["events"].([]any); ok {
							for _, rawEv := range rawEvs {
								if em, ok := rawEv.(map[string]any); ok {
									if st, _ := em["status"].(string); st == "awaiting_approval" || st == "running" {
										t.Fatalf("expected canceled tool event in persisted parts, still got status=%s", st)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// 3. All task_runs must be marked canceled in SQLite.
	runs, err := env.runRepo.ListByConversation(ctx, conv.ID, 20)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	for _, r := range runs {
		if r.Status != "canceled" {
			t.Fatalf("expected task_run %s canceled, got %s", r.ID, r.Status)
		}
	}

	// 4. Neither speaker #2 nor speaker #3 may ever emit message.start.
	for _, ev := range env.pub.snapshot() {
		if ev.Event == "message.start" && ev.AgentID != memberIDs[0] {
			t.Fatalf("unexpected message.start for subsequent round-robin agent %s after cancel-all", ev.AgentID)
		}
	}
}

func TestCancelAllStopsModeratorSynthesis(t *testing.T) {
	ctx := context.Background()
	blocker := &blockingLLM{
		firstStarted: make(chan struct{}),
	}
	env := setupCancelTestEnv(t, blocker)

	mod, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Role:         domain.AgentRoleOrchestrator,
		Name:         "总控主持人",
		SystemPrompt: "你是总控主持人",
	})
	if err != nil {
		t.Fatalf("create moderator: %v", err)
	}
	spec, err := env.agentSvc.Create(ctx, service.CreateAgentInput{
		Name:         "性能专家",
		SystemPrompt: "你是性能专家",
	})
	if err != nil {
		t.Fatalf("create specialist: %v", err)
	}

	conv, err := env.chatSvc.CreateGroupConversation(ctx, service.CreateGroupInput{
		Title:            "主持人模式测试群",
		GroupMode:        domain.GroupModeModerator,
		ModeratorAgentID: &mod.ID,
		MemberIDs:        []string{mod.ID, spec.ID},
	})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	if _, err := env.chatSvc.SendMessage(ctx, conv.ID, "请性能专家评估并发瓶颈", nil, nil); err != nil {
		t.Fatalf("send message: %v", err)
	}

	select {
	case <-blocker.firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for specialist stream to start")
	}

	if err := env.chatSvc.CancelAllInConversation(ctx, conv.ID); err != nil {
		t.Fatalf("CancelAllInConversation: %v", err)
	}

	select {
	case <-env.pub.roundCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for round.done")
	}

	time.Sleep(120 * time.Millisecond)

	// Moderator synthesis must NOT have been spawned.
	if calls := blocker.calls.Load(); calls != 1 {
		t.Fatalf("expected only 1 LLM call (specialist only, no moderator synthesis), got %d", calls)
	}
	msgs, err := env.msgRepo.ListByConversation(ctx, conv.ID, 20, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 2 { // 1 user + 1 specialist; NO moderator synthesis message
		t.Fatalf("expected 2 messages (no moderator synthesis), got %d", len(msgs))
	}
}
