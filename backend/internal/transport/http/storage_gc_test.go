package http_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
)

func TestStorageGCEndpoints(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "thinktank.db")
	attDir := filepath.Join(tmpDir, "attachments")
	sbDir := filepath.Join(tmpDir, "qa_sandboxes")
	_ = os.MkdirAll(attDir, 0o755)
	_ = os.MkdirAll(sbDir, 0o755)

	db, err := repository.OpenSQLite(dbPath, false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = repository.CloseSQLite(db) }()

	disk := storage.NewLocalDiskStorage(attDir)
	attRepo := repository.NewAttachmentRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	fileSvc := service.NewFileService(attRepo, disk)
	gcSvc := service.NewStorageGCService(settingRepo, attRepo, disk, tmpDir, dbPath, attDir, sbDir, nil)

	const token = "test-gc-auth-token"
	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:           db,
		FileSvc:      fileSvc,
		SettingRepo:  settingRepo,
		StorageGCSvc: gcSvc,
		AuthToken:    token,
		Version:      "test-gc",
	})

	doReq := func(method, path string, body any, withAuth bool) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		if withAuth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Auth required
	rec := doReq(http.MethodGet, "/api/v1/storage/gc/status", nil, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth token, got %d", rec.Code)
	}

	// 2. Seed a QA sandbox dir so usage reflects it.
	sampleSB := filepath.Join(sbDir, "qarun_http_sample")
	_ = os.MkdirAll(sampleSB, 0o755)
	_ = os.WriteFile(filepath.Join(sampleSB, "report.json"), []byte(`{"ok":true}`), 0o644)

	// 3. GET status
	rec = doReq(http.MethodGet, "/api/v1/storage/gc/status", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status failed: %d (%s)", rec.Code, rec.Body.String())
	}
	var st service.StorageGCStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.Policy.Enabled || st.Usage.SandboxDirCount != 1 {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// 4. PUT invalid policy -> 400
	badPolicy := st.Policy
	badPolicy.IntervalMinutes = 2
	rec = doReq(http.MethodPut, "/api/v1/storage/gc/policy", badPolicy, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid policy, got %d", rec.Code)
	}

	// 5. PUT valid policy -> 200 and persisted
	newPolicy := service.StorageGCPolicy{
		Enabled:                    true,
		IntervalMinutes:            30,
		UnboundAttachmentMaxAgeHrs: 12,
		SandboxMaxAgeDays:          5,
		CleanDeletedConvAttach:     true,
		CleanOrphanTempFiles:       true,
	}
	rec = doReq(http.MethodPut, "/api/v1/storage/gc/policy", newPolicy, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT policy failed: %d (%s)", rec.Code, rec.Body.String())
	}
	var updated service.StorageGCPolicy
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated policy: %v", err)
	}
	if updated != newPolicy {
		t.Fatalf("updated policy mismatch: got %+v want %+v", updated, newPolicy)
	}

	// 5b. GET policy returns persisted values
	rec = doReq(http.MethodGet, "/api/v1/storage/gc/policy", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET policy failed: %d", rec.Code)
	}
	var fetchedPolicy service.StorageGCPolicy
	_ = json.Unmarshal(rec.Body.Bytes(), &fetchedPolicy)
	if fetchedPolicy != newPolicy {
		t.Fatalf("fetched policy mismatch: got %+v want %+v", fetchedPolicy, newPolicy)
	}

	// 6. POST /storage/gc/run with empty body succeeds (returns 0 sandboxes removed since fresh)
	rec = doReq(http.MethodPost, "/api/v1/storage/gc/run", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST run empty body failed: %d (%s)", rec.Code, rec.Body.String())
	}
	var runResp struct {
		Stats service.StorageGCStats      `json:"stats"`
		Usage service.StorageUsageSummary `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runResp); err != nil {
		t.Fatalf("decode run resp: %v", err)
	}
	if runResp.Stats.SandboxDirsRemoved != 0 || runResp.Usage.SandboxDirCount != 1 {
		t.Fatalf("expected fresh sandbox retained on policy run, got %+v", runResp)
	}

	// 7. POST /storage/gc/run with all targets disabled -> 400
	falseVal := false
	rec = doReq(http.MethodPost, "/api/v1/storage/gc/run", service.StorageGCRunRequest{
		CleanUnboundAttachments:     &falseVal,
		CleanDeletedConvAttachments: &falseVal,
		CleanSandboxes:              &falseVal,
		CleanOrphanTempFiles:        &falseVal,
	}, true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when all cleanup targets are false, got %d", rec.Code)
	}

	// 8. POST /storage/gc/run with force_all: true removes fresh sandbox
	rec = doReq(http.MethodPost, "/api/v1/storage/gc/run", service.StorageGCRunRequest{
		ForceAll: true,
	}, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST run force_all failed: %d (%s)", rec.Code, rec.Body.String())
	}
	runResp = struct {
		Stats service.StorageGCStats      `json:"stats"`
		Usage service.StorageUsageSummary `json:"usage"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &runResp); err != nil {
		t.Fatalf("decode force run resp: %v", err)
	}
	if runResp.Stats.SandboxDirsRemoved != 1 || runResp.Usage.SandboxDirCount != 0 {
		t.Fatalf("expected fresh sandbox removed on force_all, got %+v", runResp)
	}
}
