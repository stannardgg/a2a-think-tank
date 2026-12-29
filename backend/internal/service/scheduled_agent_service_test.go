package service_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

type captureScheduledPub struct {
	mu     sync.Mutex
	events []domain.StreamEnvelope
}

func (p *captureScheduledPub) Publish(_ string, ev domain.StreamEnvelope) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}

func (p *captureScheduledPub) snapshot() []domain.StreamEnvelope {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := make([]domain.StreamEnvelope, len(p.events))
	copy(cp, p.events)
	return cp
}

type scheduledTestEnv struct {
	schedSvc   *service.ScheduledAgentService
	schedRepo  *repository.ScheduledAgentRepo
	gcSvc      *service.StorageGCService
	chatSvc    *service.ChatService
	agentSvc   *service.AgentService
	pub        *captureScheduledPub
	attDir     string
	sbDir      string
	activeRuns map[string]bool
}

func setupScheduledAgentTestEnv(t *testing.T) *scheduledTestEnv {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sched.db")
	attDir := filepath.Join(tmpDir, "attachments")
	sbDir := filepath.Join(tmpDir, "qa_sandboxes")
	_ = os.MkdirAll(attDir, 0o755)
	_ = os.MkdirAll(sbDir, 0o755)

	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = repository.CloseSQLite(db) })

	disk := storage.NewLocalDiskStorage(attDir)
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	schedRepo := repository.NewScheduledAgentRepo(db)

	secretBox, err := security.NewSecretBox(tmpDir)
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	client := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return "http://127.0.0.1:0" }, client, secretBox)
	fileSvc := service.NewFileService(attRepo, disk)
	pub := &captureScheduledPub{}
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, nil, client, pub)

	activeRuns := map[string]bool{}
	gcSvc := service.NewStorageGCService(
		settingRepo,
		attRepo,
		disk,
		tmpDir,
		dbPath,
		attDir,
		sbDir,
		func() map[string]bool {
			cp := make(map[string]bool, len(activeRuns))
			for k, v := range activeRuns {
				cp[k] = v
			}
			return cp
		},
	)

	schedSvc := service.NewScheduledAgentService(schedRepo, settingRepo, agentSvc, chatSvc, gcSvc, pub)
	return &scheduledTestEnv{
		schedSvc:   schedSvc,
		schedRepo:  schedRepo,
		gcSvc:      gcSvc,
		chatSvc:    chatSvc,
		agentSvc:   agentSvc,
		pub:        pub,
		attDir:     attDir,
		sbDir:      sbDir,
		activeRuns: activeRuns,
	}
}

func TestScheduledAgentService_SeedAndRunSandboxCleanup(t *testing.T) {
	env := setupScheduledAgentTestEnv(t)
	ctx := context.Background()

	// 1. Seed built-in scheduled sandbox cleanup agent & task (and verify idempotency).
	if err := env.schedSvc.SeedDefaultSandboxCleanupAgent(ctx); err != nil {
		t.Fatalf("SeedDefaultSandboxCleanupAgent: %v", err)
	}
	if err := env.schedSvc.SeedDefaultSandboxCleanupAgent(ctx); err != nil {
		t.Fatalf("second seed should be idempotent: %v", err)
	}

	tasks, err := env.schedSvc.ListTasks(ctx)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected 1 seeded scheduled task, got len=%d err=%v", len(tasks), err)
	}
	task := tasks[0]
	if task.PresetKey != service.ScheduledTaskPresetSandboxCleanup || !task.Enabled || task.TaskKind != domain.ScheduledTaskKindSandboxCleanup {
		t.Fatalf("unexpected seeded task: %+v", task)
	}
	if task.AgentID == "" || task.ConversationID == "" {
		t.Fatalf("expected seeded task bound to agent and conversation, got %+v", task)
	}

	// 2. Populate expired, fresh, and active-protected sandboxes + stale upload temp file.
	expiredDir := filepath.Join(env.sbDir, "qarun_old_cache")
	freshDir := filepath.Join(env.sbDir, "qarun_fresh_cache")
	activeDir := filepath.Join(env.sbDir, "qarun_live_cache")
	for _, d := range []string{expiredDir, freshDir, activeDir} {
		_ = os.MkdirAll(d, 0o755)
		_ = os.WriteFile(filepath.Join(d, "artifact.bin"), bytes.Repeat([]byte("z"), 4096), 0o644)
	}
	oldTS := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(expiredDir, oldTS, oldTS)
	_ = os.Chtimes(activeDir, oldTS, oldTS)
	env.activeRuns["qarun_live_cache"] = true

	staleTmp := filepath.Join(env.attDir, ".upload-stale-999")
	_ = os.WriteFile(staleTmp, bytes.Repeat([]byte("t"), 1024), 0o644)
	_ = os.Chtimes(staleTmp, oldTS, oldTS)

	// 3. Trigger immediate manual run.
	updatedTask, run, err := env.schedSvc.RunTaskNow(ctx, task.ID)
	if err != nil {
		t.Fatalf("RunTaskNow: %v", err)
	}
	if run.Status != "completed" || run.Trigger != "manual" {
		t.Fatalf("unexpected run state: %+v", run)
	}
	if run.BytesFreed < 4096+1024 || run.ItemsRemoved < 2 {
		t.Fatalf("expected expired sandbox + stale temp removed, got %+v", run)
	}
	if updatedTask.TotalRuns != 1 || updatedTask.TotalBytesFreed != run.BytesFreed {
		t.Fatalf("expected task totals updated, got %+v", updatedTask)
	}

	// Expired removed; fresh & active preserved!
	if _, err := os.Stat(expiredDir); !os.IsNotExist(err) {
		t.Fatalf("expected expired sandbox removed")
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatalf("expected fresh sandbox preserved: %v", err)
	}
	if _, err := os.Stat(activeDir); err != nil {
		t.Fatalf("expected active sandbox preserved: %v", err)
	}

	// 4. Verify report message posted into the agent's conversation & WebSocket event emitted.
	msgs, err := env.chatSvc.ListMessages(ctx, task.ConversationID, 20, 0)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("expected 1 cleanup report message posted to chat, got len=%d err=%v", len(msgs), err)
	}
	if !strings.Contains(msgs[0].PartsJSON, "沙箱目录 1 个") {
		t.Fatalf("expected cleanup details in posted message, got %s", msgs[0].PartsJSON)
	}
	foundEvent := false
	for _, ev := range env.pub.snapshot() {
		if ev.Event == "scheduler.run_completed" {
			foundEvent = true
		}
	}
	if !foundEvent {
		t.Fatalf("expected scheduler.run_completed event published")
	}

	// 5. Switch to daily schedule + ForceAll=true -> removes fresh sandbox, STILL protects active!
	dailyType := domain.ScheduledScheduleDaily
	dailyTime := "04:30"
	forceCfg := domain.DefaultSandboxCleanupTaskConfig()
	forceCfg.ForceAll = true
	_, err = env.schedSvc.UpdateTask(ctx, task.ID, service.UpdateScheduledTaskInput{
		ScheduleType:  &dailyType,
		DailyTime:     &dailyTime,
		SandboxConfig: &forceCfg,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	_, run2, err := env.schedSvc.RunTaskNow(ctx, task.ID)
	if err != nil {
		t.Fatalf("second RunTaskNow: %v", err)
	}
	if run2.BytesFreed < 4096 {
		t.Fatalf("expected force_all to reclaim fresh sandbox, got %+v", run2)
	}
	if _, err := os.Stat(freshDir); !os.IsNotExist(err) {
		t.Fatalf("expected fresh sandbox removed on force_all")
	}
	if _, err := os.Stat(activeDir); err != nil {
		t.Fatalf("active sandbox MUST remain protected even on force_all: %v", err)
	}
}

func TestScheduledAgentService_StartLoopExecutesDueTask(t *testing.T) {
	env := setupScheduledAgentTestEnv(t)
	ctx := context.Background()

	res, err := env.schedSvc.EnsureSandboxCleanupScheduledAgent(ctx)
	if err != nil {
		t.Fatalf("EnsureSandboxCleanupScheduledAgent: %v", err)
	}

	// Create one expired sandbox and mark task NextRunAt in the past so StartLoop fires immediately.
	expiredDir := filepath.Join(env.sbDir, "qarun_due_run")
	_ = os.MkdirAll(expiredDir, 0o755)
	_ = os.WriteFile(filepath.Join(expiredDir, "dump.log"), bytes.Repeat([]byte("d"), 2048), 0o644)
	oldTS := time.Now().Add(-72 * time.Hour)
	_ = os.Chtimes(expiredDir, oldTS, oldTS)

	past := time.Now().Add(-2 * time.Second)
	res.Task.NextRunAt = &past
	if err := env.schedRepo.UpdateTask(ctx, res.Task); err != nil {
		t.Fatalf("set due next_run_at: %v", err)
	}

	loopCtx, cancel := context.WithCancel(context.Background())
	done := env.schedSvc.StartLoop(loopCtx)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := env.schedSvc.ListRuns(ctx, res.Task.ID, 10)
		if len(runs) > 0 && runs[0].Status == "completed" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	runs, err := env.schedSvc.ListRuns(ctx, res.Task.ID, 10)
	if err != nil || len(runs) == 0 || runs[0].Trigger != "scheduled" || runs[0].Status != "completed" {
		t.Fatalf("expected scheduled run completed, got runs=%+v err=%v", runs, err)
	}
	if _, err := os.Stat(expiredDir); !os.IsNotExist(err) {
		t.Fatalf("expected due scheduled run to remove expired sandbox")
	}

	updated, _ := env.schedSvc.GetTask(ctx, res.Task.ID)
	if updated.NextRunAt == nil || !updated.NextRunAt.After(time.Now().Add(30*time.Minute)) {
		t.Fatalf("expected next_run_at advanced into the future, got %+v", updated.NextRunAt)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("StartLoop did not shut down cleanly on context cancel")
	}
}
