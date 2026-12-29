package service_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/service"
)

// TestRunStagedQAPlanAsyncSignalsBlockedRunImmediately verifies that the async entrypoint
// returns as soon as the run record is created (no waiting for downstream stages).
func TestRunStagedQAPlanAsyncSignalsBlockedRunImmediately(t *testing.T) {
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "qa_async.db"), false)
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer func() { _ = repository.CloseSQLite(db) }()

	ctx := context.Background()
	agentSvc := service.NewAgentService(repository.NewAgentRepo(db), func() string { return "http://127.0.0.1" }, a2acli.New(), nil)
	qaSvc := service.NewQAGovernanceService(
		repository.NewSettingRepo(db),
		repository.NewQARunRepo(db),
		repository.NewToolExecutionRepo(db),
		agentSvc,
		a2acli.New(),
		nil,
		filepath.Join(t.TempDir(), "sandboxes"),
	)

	start := time.Now()
	run, err := qaSvc.RunStagedQAPlanAsync(harness.StagedQAPlanRequest{
		TargetURL: "https://prod.unauthorized.example.com/admin",
		Tasks:     []harness.QAPlanTaskInput{{Agent: "功能与契约 Agent", Skill: "api_contract_test", Task: "echo hi"}},
	})
	if err != nil {
		t.Fatalf("RunStagedQAPlanAsync: %v", err)
	}
	if run == nil || run.ID == "" {
		t.Fatalf("expected a created run record, got %+v", run)
	}
	if run.Status != "blocked_scope" {
		t.Fatalf("expected blocked_scope run, got %s", run.Status)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("async entrypoint should return promptly, took %v", time.Since(start))
	}

	// The run record must already be persisted for polling clients.
	fetched, err := qaSvc.GetRun(ctx, run.ID)
	if err != nil || fetched == nil || fetched.Status != "blocked_scope" {
		t.Fatalf("expected persisted blocked run, got %+v err=%v", fetched, err)
	}
}
