package service_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

func setupStorageGCEnv(t *testing.T) (
	*service.StorageGCService,
	*repository.AttachmentRepo,
	*repository.ConversationRepo,
	*repository.MessageRepo,
	*repository.ToolExecutionRepo,
	*service.FileService,
	string,
	string,
	*map[string]bool,
) {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "thinktank.db")
	attDir := filepath.Join(tmpDir, "attachments")
	sbDir := filepath.Join(tmpDir, "qa_sandboxes")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatalf("mkdir attachments: %v", err)
	}
	if err := os.MkdirAll(sbDir, 0o755); err != nil {
		t.Fatalf("mkdir sandboxes: %v", err)
	}

	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = repository.CloseSQLite(db) })

	disk := storage.NewLocalDiskStorage(attDir)
	attRepo := repository.NewAttachmentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	toolExecRepo := repository.NewToolExecutionRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	fileSvc := service.NewFileService(attRepo, disk)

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
	return gcSvc, attRepo, convRepo, msgRepo, toolExecRepo, fileSvc, attDir, sbDir, &activeRuns
}

func TestStorageGCService_PolicyPersistenceAndValidation(t *testing.T) {
	gcSvc, _, _, _, _, _, _, _, _ := setupStorageGCEnv(t)
	ctx := context.Background()

	def := gcSvc.GetPolicy(ctx)
	if !def.Enabled || def.IntervalMinutes != 60 || def.UnboundAttachmentMaxAgeHrs != 24 || def.SandboxMaxAgeDays != 7 {
		t.Fatalf("unexpected default policy: %+v", def)
	}

	// Reject out-of-range values.
	bad := def
	bad.IntervalMinutes = 1
	if _, err := gcSvc.UpdatePolicy(ctx, bad); err == nil {
		t.Fatalf("expected validation error for interval_minutes=1")
	}
	bad = def
	bad.UnboundAttachmentMaxAgeHrs = 0
	if _, err := gcSvc.UpdatePolicy(ctx, bad); err == nil {
		t.Fatalf("expected validation error for unbound_attachment_max_age_hours=0")
	}
	bad = def
	bad.SandboxMaxAgeDays = 999
	if _, err := gcSvc.UpdatePolicy(ctx, bad); err == nil {
		t.Fatalf("expected validation error for sandbox_max_age_days=999")
	}

	custom := service.StorageGCPolicy{
		Enabled:                    false,
		IntervalMinutes:            15,
		UnboundAttachmentMaxAgeHrs: 6,
		SandboxMaxAgeDays:          3,
		CleanDeletedConvAttach:     false,
		CleanOrphanTempFiles:       true,
	}
	saved, err := gcSvc.UpdatePolicy(ctx, custom)
	if err != nil {
		t.Fatalf("UpdatePolicy failed: %v", err)
	}
	if saved != custom {
		t.Fatalf("saved policy mismatch: got %+v want %+v", saved, custom)
	}
	reloaded := gcSvc.GetPolicy(ctx)
	if reloaded != custom {
		t.Fatalf("reloaded policy mismatch: got %+v want %+v", reloaded, custom)
	}
}

func TestStorageGCService_CleansTargetsAndProtectsActiveWork(t *testing.T) {
	gcSvc, attRepo, convRepo, msgRepo, toolExecRepo, fileSvc, attDir, sbDir, activeRuns := setupStorageGCEnv(t)
	ctx := context.Background()

	// 1. Active conversation + screenshot referenced only via tool_executions (must NOT be removed as unbound).
	activeConv := &domain.Conversation{ID: "conv_active", Type: domain.ConversationTypeDirect, Title: "Active"}
	if err := convRepo.Create(ctx, activeConv); err != nil {
		t.Fatalf("create active conv: %v", err)
	}
	shotAtt, err := fileSvc.Upload(ctx, "shot.png", "image/png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}))
	if err != nil {
		t.Fatalf("upload shot: %v", err)
	}
	if err := toolExecRepo.Create(ctx, &domain.ToolExecution{
		ID:             "texec_shot",
		ConversationID: activeConv.ID,
		ToolName:       "take_screenshot",
		Status:         "completed",
		AttachmentID:   shotAtt.ID,
		CreatedAt:      time.Now().Add(-48 * time.Hour),
	}); err != nil {
		t.Fatalf("create tool exec: %v", err)
	}

	// 2. Truly unbound attachment.
	orphanAtt, err := fileSvc.Upload(ctx, "orphan.txt", "text/plain", bytes.NewBufferString("stale upload payload"))
	if err != nil {
		t.Fatalf("upload orphan: %v", err)
	}

	// 3. Soft-deleted conversation with a bound message attachment AND a tool screenshot.
	delConv := &domain.Conversation{ID: "conv_deleted", Type: domain.ConversationTypeDirect, Title: "Deleted"}
	if err := convRepo.Create(ctx, delConv); err != nil {
		t.Fatalf("create deleted conv: %v", err)
	}
	delMsg := &domain.Message{ID: "msg_del", ConversationID: delConv.ID, SenderType: domain.SenderTypeUser, PartsJSON: "[]"}
	if err := msgRepo.Create(ctx, delMsg); err != nil {
		t.Fatalf("create del msg: %v", err)
	}
	delBoundAtt, err := fileSvc.Upload(ctx, "bound.txt", "text/plain", bytes.NewBufferString("deleted conv bound file"))
	if err != nil {
		t.Fatalf("upload bound: %v", err)
	}
	if err := attRepo.BindToMessage(ctx, []string{delBoundAtt.ID}, delMsg.ID); err != nil {
		t.Fatalf("bind att: %v", err)
	}
	delShotAtt, err := fileSvc.Upload(ctx, "del_shot.png", "image/png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 5, 6, 7}))
	if err != nil {
		t.Fatalf("upload del shot: %v", err)
	}
	if err := toolExecRepo.Create(ctx, &domain.ToolExecution{
		ID:             "texec_del_shot",
		ConversationID: delConv.ID,
		ToolName:       "take_screenshot",
		Status:         "completed",
		AttachmentID:   delShotAtt.ID,
		CreatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("create del tool exec: %v", err)
	}
	if err := convRepo.Delete(ctx, delConv.ID); err != nil {
		t.Fatalf("soft-delete conv: %v", err)
	}

	// 4. QA sandboxes: one expired, one fresh, one active-running.
	expiredSB := filepath.Join(sbDir, "qarun_expired")
	freshSB := filepath.Join(sbDir, "qarun_fresh")
	activeSB := filepath.Join(sbDir, "qarun_active")
	for _, d := range []string{expiredSB, freshSB, activeSB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
		if err := os.WriteFile(filepath.Join(d, "trace.log"), bytes.Repeat([]byte("a"), 2048), 0o644); err != nil {
			t.Fatalf("write trace: %v", err)
		}
	}
	oldTime := time.Now().Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(expiredSB, oldTime, oldTime)
	_ = os.Chtimes(activeSB, oldTime, oldTime)
	(*activeRuns)["qarun_active"] = true

	// 5. Stale .upload-* temp file & empty date directory inside attachments/.
	emptyDateDir := filepath.Join(attDir, "2020-01-01")
	if err := os.MkdirAll(emptyDateDir, 0o755); err != nil {
		t.Fatalf("mkdir empty date dir: %v", err)
	}
	staleTempFile := filepath.Join(emptyDateDir, ".upload-crashed-123")
	if err := os.WriteFile(staleTempFile, bytes.Repeat([]byte("x"), 512), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	staleTime := time.Now().Add(-3 * time.Hour)
	_ = os.Chtimes(staleTempFile, staleTime, staleTime)

	// Inspect usage before cleanup.
	beforeUsage := gcSvc.InspectUsage(ctx)
	if beforeUsage.SandboxDirCount != 3 {
		t.Fatalf("expected 3 sandbox dirs, got %d", beforeUsage.SandboxDirCount)
	}
	if beforeUsage.UnboundAttachmentCount != 1 {
		t.Fatalf("expected 1 unbound attachment (excluding active screenshot), got %d", beforeUsage.UnboundAttachmentCount)
	}
	if beforeUsage.DeletedConvAttachCount != 2 {
		t.Fatalf("expected 2 deleted-conversation attachments, got %d", beforeUsage.DeletedConvAttachCount)
	}
	if beforeUsage.OrphanTempFileCount != 1 {
		t.Fatalf("expected 1 orphan temp file, got %d", beforeUsage.OrphanTempFileCount)
	}

	// Pass 1: Policy-respecting manual run (fresh sandbox + fresh orphan remain; expired sandbox, deleted conv attachments, stale temp + empty dir removed).
	stats1, usage1, err := gcSvc.RunNow(ctx, service.StorageGCRunRequest{})
	if err != nil {
		t.Fatalf("RunNow pass 1 failed: %v", err)
	}
	if stats1.SandboxDirsRemoved != 1 {
		t.Fatalf("expected 1 expired sandbox removed, got %d", stats1.SandboxDirsRemoved)
	}
	if stats1.DeletedConvAttachments != 2 {
		t.Fatalf("expected 2 deleted-conv attachments removed, got %d", stats1.DeletedConvAttachments)
	}
	if stats1.UnboundAttachments != 0 {
		t.Fatalf("expected 0 fresh unbound attachments removed under 24h policy, got %d", stats1.UnboundAttachments)
	}
	if stats1.OrphanTempFilesRemoved != 1 || stats1.EmptyDirsRemoved < 1 {
		t.Fatalf("expected stale temp & empty dir cleaned, got %+v", stats1)
	}
	if stats1.BytesFreed < 2048+512 {
		t.Fatalf("expected bytes_freed to include sandbox + temp bytes, got %d", stats1.BytesFreed)
	}
	if usage1.SandboxDirCount != 2 {
		t.Fatalf("expected 2 remaining sandboxes (fresh + active), got %d", usage1.SandboxDirCount)
	}

	// Active screenshot must still exist!
	if _, err := attRepo.GetByID(ctx, shotAtt.ID); err != nil {
		t.Fatalf("active tool screenshot attachment should be preserved: %v", err)
	}
	if _, err := os.Stat(activeSB); err != nil {
		t.Fatalf("active sandbox dir should be preserved: %v", err)
	}

	// Pass 2: ForceAll removes fresh sandbox + fresh orphan, still protects active sandbox & active screenshot!
	stats2, usage2, err := gcSvc.RunNow(ctx, service.StorageGCRunRequest{ForceAll: true})
	if err != nil {
		t.Fatalf("RunNow force pass failed: %v", err)
	}
	if stats2.SandboxDirsRemoved != 1 {
		t.Fatalf("expected 1 fresh sandbox removed on force_all, got %d", stats2.SandboxDirsRemoved)
	}
	if stats2.UnboundAttachments != 1 {
		t.Fatalf("expected 1 unbound attachment removed on force_all, got %d", stats2.UnboundAttachments)
	}
	if usage2.SandboxDirCount != 1 {
		t.Fatalf("expected active sandbox to remain protected, got %d", usage2.SandboxDirCount)
	}
	if _, err := attRepo.GetByID(ctx, shotAtt.ID); err != nil {
		t.Fatalf("active screenshot must remain after force_all: %v", err)
	}
	if _, err := attRepo.GetByID(ctx, orphanAtt.ID); err == nil {
		t.Fatalf("orphan attachment should have been deleted on force_all")
	}
}

func TestStorageGCService_StartLoopDynamicReload(t *testing.T) {
	gcSvc, _, _, _, _, _, _, _, _ := setupStorageGCEnv(t)

	ctx, cancel := context.WithCancel(context.Background())
	done := gcSvc.StartLoop(ctx)

	// Wait briefly for startup pass and next_run_at scheduling.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := gcSvc.Status(ctx)
		if st.LastRun != nil && st.NextRunAt != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	st := gcSvc.Status(ctx)
	if st.LastRun == nil || st.LastRun.Trigger != "startup" {
		t.Fatalf("expected startup GC run, got %+v", st.LastRun)
	}
	if st.NextRunAt == nil {
		t.Fatalf("expected next_run_at when enabled")
	}

	// Disable policy dynamically -> next_run_at should clear without restart.
	disabled := st.Policy
	disabled.Enabled = false
	if _, err := gcSvc.UpdatePolicy(ctx, disabled); err != nil {
		t.Fatalf("disable policy: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if gcSvc.Status(ctx).NextRunAt == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if gcSvc.Status(ctx).NextRunAt != nil {
		t.Fatalf("expected next_run_at to be nil after disabling policy")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("StartLoop did not exit cleanly after context cancel")
	}
}
