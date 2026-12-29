package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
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
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2a-think-tank/backend/internal/service"
	"github.com/a2a-think-tank/backend/internal/storage"
	transporthttp "github.com/a2a-think-tank/backend/internal/transport/http"
	"github.com/a2a-think-tank/backend/internal/ws"
)

const appVersion = "1.1.0-harness"

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := repository.OpenSQLite(cfg.DBPath(), cfg.Debug)
	if err != nil {
		log.Fatalf("init database: %v", err)
	}

	diskStorage := storage.NewLocalDiskStorage(cfg.AttachmentsDir())
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	attRepo := repository.NewAttachmentRepo(db)
	memRepo := repository.NewMemoryRepo(db)
	settingRepo := repository.NewSettingRepo(db)
	toolExecRepo := repository.NewToolExecutionRepo(db)
	qaRunRepo := repository.NewQARunRepo(db)

	hub := ws.NewHub()

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	selfBaseURL := fmt.Sprintf("http://%s:%d", cfg.Host, actualPort)

	secretBox, err := security.NewSecretBox(cfg.DataDir)
	if err != nil {
		log.Fatalf("init secret box: %v", err)
	}
	a2aClient := a2acli.New()
	agentSvc := service.NewAgentService(agentRepo, func() string { return selfBaseURL }, a2aClient, secretBox)
	llmProvider := llm.NewEinoProvider(settingRepo)
	fileSvc := service.NewFileService(attRepo, diskStorage)
	memorySvc := service.NewMemoryService(memRepo, convRepo, msgRepo, llmProvider)
	memorySvc.SetSettingRepo(settingRepo)
	harnessRegistry := harness.NewRegistry()
	approvalMgr := harness.NewApprovalManager()
	harnessRunner := harness.NewRunner(harnessRegistry, approvalMgr, toolExecRepo, llmProvider, fileSvc.Upload)
	qaGovernance := service.NewQAGovernanceService(settingRepo, qaRunRepo, toolExecRepo, agentSvc, a2aClient, hub, cfg.QASandboxesDir())
	harnessRunner.SetA2ABridge(service.NewA2AHarnessBridge(agentSvc, a2aClient, qaGovernance))
	hostedSrv := hosted.NewServer(agentSvc, llmProvider, harnessRunner)
	chatSvc := service.NewChatService(agentSvc, convRepo, msgRepo, runRepo, fileSvc, memorySvc, a2aClient, hub)

	if err := service.SeedDefaultQASuiteOnStartup(context.Background(), settingRepo, agentSvc, chatSvc); err != nil {
		log.Printf("warning: seed default QA agent suite failed: %v", err)
	}

	authToken := strings.TrimSpace(os.Getenv("THINKTANK_AUTH_TOKEN"))
	if authToken == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			log.Fatalf("generate auth token: %v", err)
		}
		authToken = hex.EncodeToString(raw)
	}

	router := transporthttp.NewRouter(transporthttp.Dependencies{
		DB:            db,
		Hub:           hub,
		AgentSvc:      agentSvc,
		ChatSvc:       chatSvc,
		FileSvc:       fileSvc,
		MemorySvc:     memorySvc,
		HarnessRunner: harnessRunner,
		QAGovernance:  qaGovernance,
		SettingRepo:   settingRepo,
		AuthToken:     authToken,
		Debug:         cfg.Debug,
		Version:       appVersion,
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
		log.Printf("received signal %s, shutting down...", sig)
	case serveErr := <-errCh:
		log.Fatalf("server error: %v", serveErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}
