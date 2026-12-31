package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/a2a/hosted"
	"github.com/a2a-think-tank/backend/internal/config"
	"github.com/a2a-think-tank/backend/internal/harness"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
)

const appVersion = "1.2.0"

func main() {
	obs.Init(false)
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config failed", "error", err)
		os.Exit(1)
	}
	obs.Init(cfg.Debug)

	db, err := repository.OpenSQLite(cfg.DBPath(), cfg.Debug)
	if err != nil {
		slog.Error("init database failed", "error", err)
		os.Exit(1)
	}

	diskStorage := storage.NewLocalDiskStorage(cfg.AttachmentsDir())
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	checkpointRepo := repository.NewTaskCheckpointRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	toolExecRepo := repository.NewToolExecutionRepo(db)
	qaRunRepo := repository.NewQARunRepo(db)
	tokenUsageRepo := repository.NewTokenUsageRepo(db)
	scheduledRepo := repository.NewScheduledAgentRepo(db)

	hub := ws.NewHub()
	tokenUsageSvc := service.NewTokenUsageService(tokenUsageRepo, runRepo, hub)

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("listen failed", "addr", addr, "error", err)
		os.Exit(1)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	selfBaseURL := fmt.Sprintf("http://%s:%d", cfg.Host, actualPort)

	secretBox, err := security.NewSecretBoxWithKeychain(cfg.DataDir, cfg.UseKeychain)
	if err != nil {
		slog.Error("init secret box failed", "error", err)
		os.Exit(1)
	}
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return selfBaseURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	llmProvider.SetSecretBox(secretBox)
	llmProvider.SetUsageRecorder(tokenUsageSvc)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	memorySvc.SetSettingRepo(settingRepo)
	harnessRegistry := harness.NewRegistry()
	harness.WarmShellEnvAsync()
	approvalMgr := harness.NewApprovalManager()
	harnessRunner := harness.NewRunner(harnessRegistry, approvalMgr, toolExecRepo, llmProvider, fileSvc.Upload)
	globalSkillSvc := service.NewGlobalSkillService(cfg.SkillsDir, settingRepo)
	harnessRunner.SetSkillProvider(globalSkillSvc)
	qaGovernance := service.NewQAGovernanceService(settingRepo, qaRunRepo, toolExecRepo, agentSvc, a2aClient, hub, cfg.QASandboxesDir())
	harnessRunner.SetA2ABridge(service.NewA2AHarnessBridge(agentSvc, a2aClient, qaGovernance))
	hostedSrv := hosted.NewServer(agentSvc, llmProvider, harnessRunner)
	hostedSrv.SetSkillProvider(globalSkillSvc)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)
	chatSvc.SetCheckpointRepo(checkpointRepo)
	chatSvc.SetSettingRepo(settingRepo)
	hostedSrv.SetHistoryLoader(chatSvc.BuildConversationContextWithBudget)
	hostedSrv.SetContextBudgetProvider(func(ctx context.Context) int {
		return memorySvc.EffectiveContextPolicy(ctx).MaxContextTokens
	})
	conclusionCardRepo := repository.NewConclusionCardRepo(db)
	conclusionCardSvc := service.NewConclusionCardService(
		conclusionCardRepo, convRepo, msgRepo, runRepo, toolExecRepo, attRepo, qaRunRepo,
		agentSvc, memorySvc, llmProvider, hub,
	)
	replaySvc := service.NewConversationReplayService(convRepo, msgRepo, runRepo, toolExecRepo, qaRunRepo, conclusionCardRepo, agentSvc)
	catalogRepo := repository.NewCatalogRepo(db)
	catalogSvc := service.NewCatalogService(catalogRepo, agentRepo, agentSvc, chatSvc, secretBox)
	if err := catalogSvc.EnsureBuiltinSource(context.Background()); err != nil {
		slog.Warn("seed builtin agent catalog failed", "error", err)
	}
	chatSvc.SetConclusionCardService(conclusionCardSvc)
	chatSvc.SetUsageRecorder(tokenUsageSvc)
	chatSvc.SetOnCancelConversation(func(conversationID string) {
		hostedSrv.CancelConversation(conversationID)
	})

	if recoveredMsgs, recoveredRuns, err := chatSvc.RecoverStaleRuns(context.Background()); err != nil {
		slog.Warn("recover stale streaming runs failed", "error", err)
	} else if recoveredMsgs > 0 || recoveredRuns > 0 {
		slog.Info("recovered stale runs on startup", "messages", recoveredMsgs, "task_runs", recoveredRuns)
	}
	// Also reset QA runs and tool executions that were left in non-terminal states by a crash.
	if recoveredQARuns, recoveredTools, err := qaGovernance.RecoverStaleRuns(context.Background()); err != nil {
		slog.Warn("recover stale QA/tool runs failed", "error", err)
	} else if recoveredQARuns > 0 || recoveredTools > 0 {
		slog.Info("recovered stale runs on startup", "qa_runs", recoveredQARuns, "tool_executions", recoveredTools)
	}

	// Configurable periodic & manual garbage collection for unbound attachments,
	// deleted-conversation attachments, stale upload temp files, and historical QA sandboxes.
	storageGCSvc := service.NewStorageGCService(
		settingRepo,
		attRepo,
		diskStorage,
		cfg.DataDir,
		cfg.DBPath(),
		cfg.AttachmentsDir(),
		cfg.QASandboxesDir(),
		qaGovernance.ActiveRunIDs,
	)
	harnessRunner.SetSandboxCleaner(service.NewSandboxCleanerBridge(storageGCSvc))
	scheduledSvc := service.NewScheduledAgentService(scheduledRepo, settingRepo, agentSvc, chatSvc, storageGCSvc, hub)

	bgCtx, bgCancel := context.WithCancel(context.Background())
	gcDone := storageGCSvc.StartLoop(bgCtx)

	if err := service.SeedDefaultQASuiteOnStartup(context.Background(), settingRepo, agentSvc, chatSvc); err != nil {
		slog.Warn("seed default QA agent suite failed", "error", err)
	}
	if err := scheduledSvc.SeedDefaultSandboxCleanupAgent(context.Background()); err != nil {
		slog.Warn("seed default scheduled sandbox cleanup agent failed", "error", err)
	}
	schedDone := scheduledSvc.StartLoop(bgCtx)
	// Periodic catalog manifest sync for enabled sources (interval checked per source).
	catalogSvc.StartSyncLoop(bgCtx, time.Minute)

	authToken := strings.TrimSpace(os.Getenv("THINKTANK_AUTH_TOKEN"))
	if authToken == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			slog.Error("generate auth token failed", "error", err)
			os.Exit(1)
		}
		authToken = hex.EncodeToString(raw)
	}

	// Internal calls to hosted A2A endpoints and the endpoints themselves share the local auth token.
	agentSvc.SetLocalAuthToken(authToken)
	hostedSrv.SetAuthToken(authToken)

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:                db,
		Hub:               hub,
		AgentSvc:          agentSvc,
		ChatSvc:           chatSvc,
		FileSvc:           fileSvc,
		MemorySvc:         memorySvc,
		HarnessRunner:     harnessRunner,
		QAGovernance:      qaGovernance,
		StorageGCSvc:      storageGCSvc,
		ScheduledAgentSvc: scheduledSvc,
		TokenUsageSvc:     tokenUsageSvc,
		GlobalSkillSvc:    globalSkillSvc,
		ConclusionCardSvc: conclusionCardSvc,
		ReplaySvc:         replaySvc,
		CatalogSvc:        catalogSvc,
		SettingRepo:       settingRepo,
		SecretBox:         secretBox,
		AuthToken:         authToken,
		Debug:             cfg.Debug,
		Version:           appVersion,
	})
	hostedSrv.RegisterRoutes(router)

	srv := &http.Server{
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		// Structured readiness line parsed by macOS SidecarManager.
		fmt.Printf("THINKTANK_READY port=%d data_dir=%s\n", actualPort, cfg.DataDir)
		_ = os.Stdout.Sync()
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		slog.Info("shutdown signal received", "signal", sig.String())
	case serveErr := <-errCh:
		slog.Error("server error", "error", serveErr)
		os.Exit(1)
	}

	// Ordered graceful shutdown: stop accepting HTTP requests, cancel active streaming /
	// QA / background memory work, close WebSocket clients, stop GC, then close SQLite pools.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown error", "error", err)
	}
	chatSvc.Shutdown(shutdownCtx)
	scheduledSvc.Shutdown(shutdownCtx)
	qaGovernance.Shutdown(shutdownCtx)
	hub.Close()
	bgCancel()
	select {
	case <-gcDone:
	case <-shutdownCtx.Done():
	}
	select {
	case <-schedDone:
	case <-shutdownCtx.Done():
	}
	memRepo.Close(shutdownCtx)
	if err := repository.CloseSQLite(db); err != nil {
		slog.Error("sqlite close error", "error", err)
	}
}
