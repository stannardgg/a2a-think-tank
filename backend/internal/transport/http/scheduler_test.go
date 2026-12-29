package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
)

func TestScheduledAgentHTTPAPI(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "sched_http.db")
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
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, nil, client, nil)
	gcSvc := service.NewStorageGCService(settingRepo, attRepo, disk, tmpDir, dbPath, attDir, sbDir, nil)
	schedSvc := service.NewScheduledAgentService(schedRepo, settingRepo, agentSvc, chatSvc, gcSvc, nil)

	router := NewRouter(Dependencies{
		DB:                db,
		AgentSvc:          agentSvc,
		ChatSvc:           chatSvc,
		StorageGCSvc:      gcSvc,
		ScheduledAgentSvc: schedSvc,
		SettingRepo:       settingRepo,
		Version:           "test",
	})

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Ensure built-in sandbox cleanup scheduled agent
	w := doReq(http.MethodPost, "/api/v1/scheduled-agents/ensure-sandbox-cleaner", nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST ensure-sandbox-cleaner expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var ensureResp service.EnsureSandboxCleanerResult
	if err := json.Unmarshal(w.Body.Bytes(), &ensureResp); err != nil || ensureResp.Task == nil || ensureResp.Agent == nil {
		t.Fatalf("decode ensure response failed: %v body=%s", err, w.Body.String())
	}

	// 2. List scheduled tasks
	w = doReq(http.MethodGet, "/api/v1/scheduled-agents", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET scheduled-agents expected 200, got %d", w.Code)
	}
	var listResp struct {
		Items []domain.ScheduledAgentTask `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil || len(listResp.Items) != 1 {
		t.Fatalf("expected 1 task, got %+v err=%v", listResp, err)
	}

	// 3. Seed an expired sandbox & trigger manual run via HTTP
	expiredSB := filepath.Join(sbDir, "qarun_http_expired")
	_ = os.MkdirAll(expiredSB, 0o755)
	_ = os.WriteFile(filepath.Join(expiredSB, "data.txt"), bytes.Repeat([]byte("x"), 2048), 0o644)
	old := time.Now().Add(-36 * time.Hour)
	_ = os.Chtimes(expiredSB, old, old)

	w = doReq(http.MethodPost, "/api/v1/scheduled-agents/"+ensureResp.Task.ID+"/run", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("POST run expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var runResp struct {
		Task domain.ScheduledAgentTask `json:"task"`
		Run  domain.ScheduledAgentRun  `json:"run"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &runResp); err != nil {
		t.Fatalf("decode run response: %v", err)
	}
	if runResp.Run.Status != "completed" || runResp.Run.BytesFreed < 2048 {
		t.Fatalf("expected sandbox freed in run response, got %+v", runResp.Run)
	}

	// 4. Update schedule validation (reject bad daily_time)
	w = doReq(http.MethodPut, "/api/v1/scheduled-agents/"+ensureResp.Task.ID, map[string]any{
		"schedule_type": "daily",
		"daily_time":    "99:99",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid daily_time, got %d: %s", w.Code, w.Body.String())
	}

	// 5. List runs
	w = doReq(http.MethodGet, "/api/v1/scheduled-agents/"+ensureResp.Task.ID+"/runs", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET runs expected 200, got %d", w.Code)
	}
	var runsResp struct {
		Items []domain.ScheduledAgentRun `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &runsResp); err != nil || len(runsResp.Items) != 1 {
		t.Fatalf("expected 1 run record, got %+v err=%v", runsResp, err)
	}

	// 6. Delete task
	w = doReq(http.MethodDelete, "/api/v1/scheduled-agents/"+ensureResp.Task.ID, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("DELETE expected 204, got %d: %s", w.Code, w.Body.String())
	}
}
