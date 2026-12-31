package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2aproject/a2a-go/a2a"
)

type catalogNoopPub struct{}

func (p *catalogNoopPub) Publish(_ string, _ domain.StreamEnvelope) {}

type catalogTestEnv struct {
	repo       *repository.CatalogRepo
	agentRepo  *repository.AgentRepo
	agentSvc   *AgentService
	chatSvc    *ChatService
	catalogSvc *CatalogService
	secrets    *security.SecretBox
}

func setupCatalogTestEnv(t *testing.T) *catalogTestEnv {
	t.Helper()
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "catalog_service_test.db"), false)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() {
		_ = repository.CloseSQLite(db)
	})
	agentRepo := repository.NewAgentRepo(db)
	convRepo := repository.NewConversationRepo(db)
	msgRepo := repository.NewMessageRepo(db)
	runRepo := repository.NewTaskRunRepo(db)
	catalogRepo := repository.NewCatalogRepo(db)
	secrets, err := security.NewSecretBox(t.TempDir())
	if err != nil {
		t.Fatalf("new secret box: %v", err)
	}
	a2aClient := a2acli.New()
	agentSvc := NewAgentService(agentRepo, func() string { return "http://127.0.0.1:1" }, a2aClient, secrets)
	chatSvc := NewChatService(agentSvc, convRepo, msgRepo, runRepo, nil, nil, a2aClient, &catalogNoopPub{})
	catalogSvc := NewCatalogService(catalogRepo, agentRepo, agentSvc, chatSvc, secrets)
	// Explicit local policy keeps tests independent from THINKTANK_DEPLOY_MODE.
	catalogSvc.SetURLPolicy(security.RemoteURLPolicy{AllowLoopback: true})
	return &catalogTestEnv{
		repo:       catalogRepo,
		agentRepo:  agentRepo,
		agentSvc:   agentSvc,
		chatSvc:    chatSvc,
		catalogSvc: catalogSvc,
		secrets:    secrets,
	}
}

type catalogMockAgentCfg struct {
	Name            string
	RequireAuth     string
	ProtocolVersion string
	Version         string
	Streaming       bool
	Skills          []a2a.AgentSkill
}

func newCatalogMockAgentServer(t *testing.T, cfg catalogMockAgentCfg) *httptest.Server {
	t.Helper()
	if cfg.Version == "" {
		cfg.Version = "1.0.0"
	}
	if cfg.ProtocolVersion == "" {
		cfg.ProtocolVersion = "0.3.0"
	}
	var serverURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.RequireAuth != "" && r.Header.Get("Authorization") != cfg.RequireAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/.well-known/agent.json" && r.URL.Path != "/.well-known/agent-card.json" {
			http.NotFound(w, r)
			return
		}
		card := a2a.AgentCard{
			Name:               cfg.Name,
			Description:        cfg.Name + " 远程 A2A Agent",
			URL:                serverURL,
			Version:            cfg.Version,
			ProtocolVersion:    cfg.ProtocolVersion,
			PreferredTransport: a2a.TransportProtocolJSONRPC,
			Capabilities:       a2a.AgentCapabilities{Streaming: cfg.Streaming},
			DefaultInputModes:  []string{"text/plain"},
			DefaultOutputModes: []string{"text/plain"},
			Skills:             cfg.Skills,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(card)
	}))
	serverURL = srv.URL
	t.Cleanup(srv.Close)
	return srv
}

func newCatalogMockManifestServer(t *testing.T, body []byte, requiredAuth string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requiredAuth != "" && r.Header.Get("Authorization") != requiredAuth {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func buildCatalogManifestJSON(t *testing.T, agents []map[string]any) []byte {
	t.Helper()
	payload := map[string]any{
		"schema_version": "1.0",
		"catalog_name":   "Test Enterprise Registry",
		"updated_at":     "2026-12-31T12:00:00Z",
		"agents":         agents,
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	return b
}

func catalogFindEntry(t *testing.T, entries []domain.RemoteAgentCatalogEntry, slug string) domain.RemoteAgentCatalogEntry {
	t.Helper()
	for _, e := range entries {
		if e.Slug == slug {
			return e
		}
	}
	t.Fatalf("entry slug %s not found in %+v", slug, entries)
	return domain.RemoteAgentCatalogEntry{}
}

func TestCatalogSyncManifestAndFiltering(t *testing.T) {
	env := setupCatalogTestEnv(t)
	ctx := context.Background()

	dataAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{
		Name: "远程数据专家", Streaming: true,
		Skills: []a2a.AgentSkill{{ID: "sql_analysis", Name: "SQL 分析", Description: "生成并优化 SQL"}},
	})
	legalAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{
		Name: "鉴权法务专家", RequireAuth: "Bearer legal-token", Streaming: true,
	})
	manifest := buildCatalogManifestJSON(t, []map[string]any{
		{
			"slug": "data-expert", "name": "远程数据专家", "vendor": "DataCo", "category": "data",
			"tags": []string{"a2a", "data", "streaming"}, "summary": "数据分析与报表洞察",
			"endpoint_url": dataAgent.URL, "auth_scheme": "none", "trust_level": "community",
			"skills": []map[string]any{{"id": "sql_analysis", "name": "SQL 分析"}},
		},
		{
			"slug": "secure-legal", "name": "鉴权法务专家", "vendor": "LegalCo", "category": "legal",
			"tags": []string{"legal", "compliance"}, "summary": "合同审查与合规评估",
			"endpoint_url": legalAgent.URL, "auth_scheme": "bearer",
			"auth_hint": "申请企业令牌", "capabilities": []string{"streaming"}, "trust_level": "verified",
		},
		{
			// Unsafe metadata endpoint must be rejected during manifest sync precheck.
			"slug": "metadata-evil", "name": "恶意条目", "endpoint_url": "http://169.254.169.254/latest/meta-data",
			"auth_scheme": "none",
		},
	})
	manifestSrv := newCatalogMockManifestServer(t, manifest, "")

	src, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{
		Name: "企业 A2A 目录", SourceType: "remote_url", URL: manifestSrv.URL + "/catalog.json",
	})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	if !strings.HasPrefix(src.ID, "catsrc_") {
		t.Fatalf("expected catsrc_ id, got %q", src.ID)
	}
	if src.LastSyncedAt == nil || src.LastError != "" {
		t.Fatalf("expected successful initial auto-sync, got last_synced=%v last_error=%q", src.LastSyncedAt, src.LastError)
	}
	if src.EntryCount != 2 {
		t.Fatalf("expected 2 valid entries (unsafe metadata entry skipped), got %d", src.EntryCount)
	}

	entries, err := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID})
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	dataEntry := catalogFindEntry(t, entries, "data-expert")
	if dataEntry.Name != "远程数据专家" || dataEntry.Vendor != "DataCo" || dataEntry.Category != "data" {
		t.Fatalf("unexpected data entry metadata: %+v", dataEntry)
	}
	if dataEntry.AuthScheme != domain.CatalogAuthSchemeNone || dataEntry.TrustLevel != domain.CatalogTrustCommunity {
		t.Fatalf("unexpected auth/trust for data entry: %+v", dataEntry)
	}
	if len(dataEntry.Tags) != 3 || dataEntry.Tags[0] != "a2a" || len(dataEntry.Skills) != 1 || dataEntry.Skills[0].ID != "sql_analysis" {
		t.Fatalf("tags/skills not hydrated: %+v", dataEntry)
	}
	if dataEntry.HealthStatus != domain.CatalogHealthUnknown || dataEntry.InstalledAgentID != "" {
		t.Fatalf("new entry should be unknown health and not installed: %+v", dataEntry)
	}
	legalEntry := catalogFindEntry(t, entries, "secure-legal")
	if legalEntry.AuthScheme != domain.CatalogAuthSchemeBearer || legalEntry.AuthHint != "申请企业令牌" {
		t.Fatalf("unexpected legal entry auth metadata: %+v", legalEntry)
	}
	if len(legalEntry.Capabilities) != 1 || legalEntry.Capabilities[0] != "streaming" {
		t.Fatalf("capabilities not hydrated: %+v", legalEntry)
	}

	// Re-sync must be idempotent (no duplicate rows, same IDs).
	beforeID := dataEntry.ID
	res, err := env.catalogSvc.SyncSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("SyncSource: %v", err)
	}
	if res.Synced != 2 || res.EntryCount != 2 || res.SyncedAt == "" {
		t.Fatalf("unexpected sync result: %+v", res)
	}
	entriesAfter, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID})
	if len(entriesAfter) != 2 || catalogFindEntry(t, entriesAfter, "data-expert").ID != beforeID {
		t.Fatalf("re-sync was not idempotent: %+v", entriesAfter)
	}

	// Multidimensional filters.
	filters := []struct {
		name   string
		filter domain.CatalogEntryFilter
		want   []string
	}{
		{"keyword-summary", domain.CatalogEntryFilter{SourceID: src.ID, Q: "报表洞察"}, []string{"data-expert"}},
		{"keyword-name", domain.CatalogEntryFilter{SourceID: src.ID, Q: "法务"}, []string{"secure-legal"}},
		{"keyword-tag", domain.CatalogEntryFilter{SourceID: src.ID, Q: "compliance"}, []string{"secure-legal"}},
		{"category", domain.CatalogEntryFilter{SourceID: src.ID, Category: "data"}, []string{"data-expert"}},
		{"category-case-insensitive", domain.CatalogEntryFilter{SourceID: src.ID, Category: "LEGAL"}, []string{"secure-legal"}},
		{"tag", domain.CatalogEntryFilter{SourceID: src.ID, Tag: "Compliance"}, []string{"secure-legal"}},
		{"trust", domain.CatalogEntryFilter{SourceID: src.ID, TrustLevel: domain.CatalogTrustVerified}, []string{"secure-legal"}},
		{"health-unknown", domain.CatalogEntryFilter{SourceID: src.ID, Health: domain.CatalogHealthUnknown}, []string{"data-expert", "secure-legal"}},
	}
	for _, tc := range filters {
		got, err := env.catalogSvc.ListEntries(ctx, tc.filter)
		if err != nil {
			t.Fatalf("%s: ListEntries error: %v", tc.name, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%s: expected %v, got %+v", tc.name, tc.want, got)
		}
		for i, wantSlug := range tc.want {
			if got[i].Slug != wantSlug {
				t.Fatalf("%s: expected [%d]=%s, got %s", tc.name, i, wantSlug, got[i].Slug)
			}
		}
	}
	limited, err := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID, Limit: 1})
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit filter failed: len=%d err=%v", len(limited), err)
	}
}

func TestCatalogProbeHealthStates(t *testing.T) {
	env := setupCatalogTestEnv(t)
	ctx := context.Background()

	healthyAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "健康专家", Streaming: true})
	secureAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "鉴权专家", RequireAuth: "Bearer sec-token", Streaming: true})
	badVersionAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "旧协议专家", ProtocolVersion: "9.9.9"})

	manifest := buildCatalogManifestJSON(t, []map[string]any{
		{"slug": "healthy", "name": "健康专家", "endpoint_url": healthyAgent.URL, "auth_scheme": "none", "trust_level": "verified"},
		{"slug": "secure", "name": "鉴权专家", "endpoint_url": secureAgent.URL, "auth_scheme": "bearer", "trust_level": "verified"},
		{"slug": "old-proto", "name": "旧协议专家", "endpoint_url": badVersionAgent.URL, "auth_scheme": "none", "trust_level": "community"},
	})
	manifestSrv := newCatalogMockManifestServer(t, manifest, "")
	src, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{Name: "探活测试目录", SourceType: "remote_url", URL: manifestSrv.URL + "/catalog.json"})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	entries, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID})
	healthyEntry := catalogFindEntry(t, entries, "healthy")
	secureEntry := catalogFindEntry(t, entries, "secure")
	oldEntry := catalogFindEntry(t, entries, "old-proto")

	// 1. Healthy probe.
	probe, err := env.catalogSvc.ProbeEntry(ctx, healthyEntry.ID, ProbeEntryInput{})
	if err != nil {
		t.Fatalf("ProbeEntry healthy: %v", err)
	}
	if !probe.Healthy || probe.HealthStatus != domain.CatalogHealthHealthy || probe.Error != "" {
		t.Fatalf("expected healthy probe, got %+v", probe)
	}
	if probe.ProtocolVersion != "0.3.0" || probe.CardName != "健康专家" || !probe.Streaming {
		t.Fatalf("probe card fields mismatch: %+v", probe)
	}
	if probe.LatencyMS < 0 || probe.CardURL == "" || probe.CheckedAt == "" {
		t.Fatalf("probe metrics missing: %+v", probe)
	}
	if len(probe.InputModes) == 0 || len(probe.OutputModes) == 0 {
		t.Fatalf("probe modalities missing: %+v", probe)
	}
	stored, err := env.repo.GetEntryByID(ctx, healthyEntry.ID)
	if err != nil {
		t.Fatalf("GetEntryByID: %v", err)
	}
	if stored.HealthStatus != domain.CatalogHealthHealthy || stored.LastCheckedAt == nil || stored.CardURL == "" {
		t.Fatalf("probe result was not persisted: %+v", stored)
	}
	if stored.ProtocolVersion != "0.3.0" || stored.AgentCardJSON == "" {
		t.Fatalf("probe card metadata was not persisted: %+v", stored)
	}

	// 2. Auth-protected entry without credentials -> unreachable.
	probeDenied, err := env.catalogSvc.ProbeEntry(ctx, secureEntry.ID, ProbeEntryInput{})
	if err != nil {
		t.Fatalf("ProbeEntry secure (no auth): %v", err)
	}
	if probeDenied.Healthy || probeDenied.HealthStatus != domain.CatalogHealthUnreachable || !strings.Contains(probeDenied.Error, "401") {
		t.Fatalf("expected unreachable 401 probe, got %+v", probeDenied)
	}
	// With provided auth header -> healthy.
	probeAuthed, err := env.catalogSvc.ProbeEntry(ctx, secureEntry.ID, ProbeEntryInput{AuthHeader: "Bearer sec-token"})
	if err != nil {
		t.Fatalf("ProbeEntry secure (auth): %v", err)
	}
	if !probeAuthed.Healthy || probeAuthed.HealthStatus != domain.CatalogHealthHealthy {
		t.Fatalf("expected healthy probe with auth, got %+v", probeAuthed)
	}

	// 3. Unsupported protocol version -> degraded.
	probeDegraded, err := env.catalogSvc.ProbeEntry(ctx, oldEntry.ID, ProbeEntryInput{})
	if err != nil {
		t.Fatalf("ProbeEntry old proto: %v", err)
	}
	if probeDegraded.Healthy || probeDegraded.HealthStatus != domain.CatalogHealthDegraded || !strings.Contains(probeDegraded.Error, "协议版本") {
		t.Fatalf("expected degraded probe, got %+v", probeDegraded)
	}

	// 4. Health filter reflects persisted states.
	healthyList, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID, Health: domain.CatalogHealthHealthy})
	if len(healthyList) != 2 {
		t.Fatalf("expected 2 healthy entries, got %d", len(healthyList))
	}
	degradedList, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID, Health: domain.CatalogHealthDegraded})
	if len(degradedList) != 1 || degradedList[0].Slug != "old-proto" {
		t.Fatalf("expected degraded old-proto, got %+v", degradedList)
	}

	// 5. Unknown entry id returns NotFound AppError.
	_, err = env.catalogSvc.ProbeEntry(ctx, "cat_missing", ProbeEntryInput{})
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindNotFound {
		t.Fatalf("expected not found AppError, got %v", err)
	}
}

func TestCatalogInstallIdempotencyAndCredentials(t *testing.T) {
	env := setupCatalogTestEnv(t)
	ctx := context.Background()

	openAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{
		Name: "零凭证数据专家", Streaming: true,
		Skills: []a2a.AgentSkill{{ID: "insight", Name: "洞察生成", Description: "从数据生成洞察"}},
	})
	secretAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "需鉴权专家", RequireAuth: "Bearer install-token", Streaming: true})
	manifest := buildCatalogManifestJSON(t, []map[string]any{
		{"slug": "open-data", "name": "零凭证数据专家", "vendor": "DataCo", "category": "data", "summary": "零凭证直连", "endpoint_url": openAgent.URL, "auth_scheme": "none", "trust_level": "verified"},
		{"slug": "secured", "name": "需鉴权专家", "endpoint_url": secretAgent.URL, "auth_scheme": "bearer", "auth_hint": "需要企业令牌", "trust_level": "verified"},
	})
	manifestSrv := newCatalogMockManifestServer(t, manifest, "")
	src, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{Name: "接入测试目录", SourceType: "remote_url", URL: manifestSrv.URL + "/catalog.json"})
	if err != nil {
		t.Fatalf("CreateSource: %v", err)
	}
	entries, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID})
	openEntry := catalogFindEntry(t, entries, "open-data")
	secretEntry := catalogFindEntry(t, entries, "secured")

	// 1. Zero-credential one-click install.
	installed, err := env.catalogSvc.InstallEntry(ctx, openEntry.ID, InstallEntryInput{})
	if err != nil {
		t.Fatalf("InstallEntry open-data: %v", err)
	}
	if installed.Reused || installed.Agent == nil || installed.InstalledAgentID != installed.Agent.ID {
		t.Fatalf("unexpected install result: %+v", installed)
	}
	if installed.Agent.Type != domain.AgentTypeRemote || installed.Agent.CatalogEntryID != openEntry.ID {
		t.Fatalf("installed agent linkage mismatch: %+v", installed.Agent)
	}
	if installed.Agent.EndpointURL != openAgent.URL {
		t.Fatalf("installed endpoint mismatch: %q vs %q", installed.Agent.EndpointURL, openAgent.URL)
	}
	if installed.Agent.AuthConfigEncrypted != "" {
		t.Fatalf("auth_scheme=none install must not store credentials")
	}
	if len(installed.Agent.Skills) == 0 || installed.Agent.Skills[0].ID != "insight" {
		t.Fatalf("installed agent skills not derived from card: %+v", installed.Agent.Skills)
	}
	if installed.Entry == nil || installed.Entry.InstalledAgentID != installed.Agent.ID {
		t.Fatalf("install result entry missing installed_agent_id: %+v", installed.Entry)
	}
	// The entry health should be refreshed to healthy by the pre-install probe.
	storedOpen, _ := env.repo.GetEntryByID(ctx, openEntry.ID)
	if storedOpen.HealthStatus != domain.CatalogHealthHealthy {
		t.Fatalf("expected healthy after install probe, got %s", storedOpen.HealthStatus)
	}
	// Listing entries must expose installed_agent_id.
	listed, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: src.ID})
	if catalogFindEntry(t, listed, "open-data").InstalledAgentID != installed.Agent.ID {
		t.Fatalf("installed_agent_id missing in list response")
	}

	// 2. Duplicate install with default reuse policy must be idempotent.
	reused, err := env.catalogSvc.InstallEntry(ctx, openEntry.ID, InstallEntryInput{})
	if err != nil {
		t.Fatalf("re-install open-data: %v", err)
	}
	if !reused.Reused || reused.InstalledAgentID != installed.Agent.ID {
		t.Fatalf("expected reused install, got %+v", reused)
	}
	openAgents, _ := env.agentRepo.ListByCatalogEntryIDs(ctx, []string{openEntry.ID})
	if len(openAgents) != 1 {
		t.Fatalf("expected exactly 1 agent mapped to entry, got %d", len(openAgents))
	}

	// 3. create_copy policy creates a second agent with custom name.
	copied, err := env.catalogSvc.InstallEntry(ctx, openEntry.ID, InstallEntryInput{
		DuplicatePolicy: domain.CatalogDuplicateCreateCopy, CustomName: "数据专家副本",
	})
	if err != nil {
		t.Fatalf("create_copy install: %v", err)
	}
	if copied.Reused || copied.Agent.ID == installed.Agent.ID || copied.Agent.Name != "数据专家副本" {
		t.Fatalf("expected new copy agent, got %+v", copied)
	}
	openAgents, _ = env.agentRepo.ListByCatalogEntryIDs(ctx, []string{openEntry.ID})
	if len(openAgents) != 2 {
		t.Fatalf("expected 2 agents after create_copy, got %d", len(openAgents))
	}

	// 4. Auth-protected entry requires credentials.
	_, err = env.catalogSvc.InstallEntry(ctx, secretEntry.ID, InstallEntryInput{})
	if err == nil {
		t.Fatalf("expected missing-credential install to fail")
	}
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindValidation {
		t.Fatalf("expected validation error, got %v", err)
	}
	// 5. Wrong credentials fail during probe with validation error.
	_, err = env.catalogSvc.InstallEntry(ctx, secretEntry.ID, InstallEntryInput{AuthHeader: "Bearer wrong-token"})
	if err == nil {
		t.Fatalf("expected install with wrong credentials to fail")
	}
	// 6. Valid credentials succeed and are stored encrypted.
	withAuth, err := env.catalogSvc.InstallEntry(ctx, secretEntry.ID, InstallEntryInput{AuthHeader: "Bearer install-token"})
	if err != nil {
		t.Fatalf("install secured entry: %v", err)
	}
	if withAuth.Agent.AuthConfigEncrypted == "" || withAuth.Agent.AuthConfigEncrypted == "Bearer install-token" {
		t.Fatalf("expected encrypted auth header, got %q", withAuth.Agent.AuthConfigEncrypted)
	}
	if got := env.agentSvc.DecryptAuthHeader(withAuth.Agent); got != "Bearer install-token" {
		t.Fatalf("decrypted auth header mismatch: %q", got)
	}
	// Re-opening an already installed auth-protected entry must not require the token again.
	reopened, err := env.catalogSvc.InstallEntry(ctx, secretEntry.ID, InstallEntryInput{})
	if err != nil {
		t.Fatalf("reuse install for secured entry: %v", err)
	}
	if !reopened.Reused || reopened.InstalledAgentID != withAuth.Agent.ID {
		t.Fatalf("expected secured entry reuse without credentials, got %+v", reopened)
	}

	// 7. Unknown policies and entry IDs are rejected.
	_, err = env.catalogSvc.InstallEntry(ctx, openEntry.ID, InstallEntryInput{DuplicatePolicy: "bogus"})
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindValidation {
		t.Fatalf("expected validation error for bogus duplicate policy, got %v", err)
	}
	_, err = env.catalogSvc.InstallEntry(ctx, "cat_missing", InstallEntryInput{})
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindNotFound {
		t.Fatalf("expected not found error for missing entry, got %v", err)
	}
}

func TestCatalogQuickConnectDedupeAndPolicy(t *testing.T) {
	env := setupCatalogTestEnv(t)
	ctx := context.Background()

	openAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "快捷直连专家", Streaming: true})
	secureAgent := newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "快捷鉴权专家", RequireAuth: "Bearer quick-token"})

	// 1. Quick connect creates a remote agent from any compliant A2A URL.
	first, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: openAgent.URL})
	if err != nil {
		t.Fatalf("QuickConnect: %v", err)
	}
	if first.Reused || first.Agent == nil || first.Agent.Type != domain.AgentTypeRemote || first.Agent.Name != "快捷直连专家" {
		t.Fatalf("unexpected quick connect result: %+v", first)
	}
	if first.Agent.EndpointURL != openAgent.URL {
		t.Fatalf("unexpected endpoint: %q", first.Agent.EndpointURL)
	}
	if len(first.Agent.Skills) != 0 && first.Agent.Skills[0].ID == "" {
		t.Fatalf("unexpected skills: %+v", first.Agent.Skills)
	}

	// 2. Same URL with default reuse policy returns the existing agent.
	second, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: openAgent.URL + "/"})
	if err != nil {
		t.Fatalf("second QuickConnect: %v", err)
	}
	if !second.Reused || second.InstalledAgentID != first.Agent.ID {
		t.Fatalf("expected reused quick connect, got %+v", second)
	}
	// 3. create_copy creates another agent with custom name.
	copied, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: openAgent.URL, DuplicatePolicy: domain.CatalogDuplicateCreateCopy, CustomName: "直连专家二号"})
	if err != nil {
		t.Fatalf("create_copy QuickConnect: %v", err)
	}
	if copied.Reused || copied.Agent.ID == first.Agent.ID || copied.Agent.Name != "直连专家二号" {
		t.Fatalf("expected new quick-connected copy, got %+v", copied)
	}

	// 4. Auth-protected endpoint requires credentials.
	_, err = env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: secureAgent.URL})
	if err == nil {
		t.Fatalf("expected quick connect without credentials to fail")
	}
	authed, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: secureAgent.URL, AuthHeader: "Bearer quick-token"})
	if err != nil {
		t.Fatalf("quick connect with credentials: %v", err)
	}
	if got := env.agentSvc.DecryptAuthHeader(authed.Agent); got != "Bearer quick-token" {
		t.Fatalf("quick connect credential not decrypted correctly: %q", got)
	}

	// 5. Unsafe SSRF targets are always rejected.
	for _, target := range []string{
		"http://169.254.169.254/latest/meta-data",
		"http://0.0.0.0:8080/agents",
		"file:///etc/passwd",
		"",
	} {
		if _, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: target}); err == nil {
			t.Fatalf("expected QuickConnect to reject %q", target)
		}
	}
	// 6. Non-A2A service (404 everywhere) is rejected.
	notFoundSrv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(notFoundSrv.Close)
	if _, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: notFoundSrv.URL}); err == nil {
		t.Fatalf("expected non-A2A endpoint to fail quick connect")
	}

	// 7. Server-mode policy rejects loopback sources and quick connects.
	env.catalogSvc.SetURLPolicy(security.RemoteURLPolicy{AllowLoopback: false})
	if _, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: openAgent.URL}); err == nil {
		t.Fatalf("server-mode policy must reject loopback quick connect")
	}
	if _, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{
		Name: "loopback-source", SourceType: "remote_url", URL: openAgent.URL + "/catalog.json",
	}); err == nil {
		t.Fatalf("server-mode policy must reject loopback catalog source")
	}
	// Explicit whitelist restores access for an internal registry.
	env.catalogSvc.SetURLPolicy(security.RemoteURLPolicy{AllowLoopback: false, AllowedCIDRs: []string{"127.0.0.0/8"}})
	if _, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: openAgent.URL, DuplicatePolicy: domain.CatalogDuplicateCreateCopy}); err != nil {
		t.Fatalf("whitelisted loopback quick connect should succeed: %v", err)
	}
}

func TestCatalogPublishHostedAgent(t *testing.T) {
	env := setupCatalogTestEnv(t)
	ctx := context.Background()

	hosted, err := env.agentSvc.Create(ctx, CreateAgentInput{
		Type: domain.AgentTypeHosted, Name: "托管发布专家", Description: "用于目录发布测试",
		SystemPrompt: "你是一位专家", InputModes: []string{"text/plain"},
	})
	if err != nil {
		t.Fatalf("create hosted agent: %v", err)
	}
	published, err := env.catalogSvc.PublishAgentToCatalog(ctx, hosted.ID, PublishCatalogInput{
		Slug: "Hosted_Research_Expert", Category: "Research", Tags: []string{"internal", "internal"},
	})
	if err != nil {
		t.Fatalf("PublishAgentToCatalog: %v", err)
	}
	entry := published.Entry
	if entry == nil || entry.Slug != "hosted-research-expert" {
		t.Fatalf("expected normalized slug, got %+v", entry)
	}
	if entry.SourceID != domain.BuiltinCatalogSourceID || entry.Category != "research" {
		t.Fatalf("unexpected published entry source/category: %+v", entry)
	}
	if entry.EndpointURL != "http://127.0.0.1:1/a2a/agents/"+hosted.ID {
		t.Fatalf("unexpected published endpoint: %q", entry.EndpointURL)
	}
	if entry.CardURL != entry.EndpointURL+"/.well-known/agent.json" {
		t.Fatalf("unexpected published card url: %q", entry.CardURL)
	}
	if entry.AuthScheme != domain.CatalogAuthSchemeBearer || entry.TrustLevel != domain.CatalogTrustVerified {
		t.Fatalf("unexpected auth/trust: %+v", entry)
	}
	if len(entry.Tags) != 3 || entry.Tags[0] != "a2a" || entry.Tags[1] != "hosted" || entry.Tags[2] != "internal" {
		t.Fatalf("tags not normalized/deduped: %v", entry.Tags)
	}
	if published.Manifest == nil || published.Manifest.SchemaVersion != "1.0" || published.Manifest.CatalogName == "" {
		t.Fatalf("manifest missing: %+v", published.Manifest)
	}
	manifestHasEntry := false
	for _, ma := range published.Manifest.Agents {
		if ma.Slug == "hosted-research-expert" && ma.EndpointURL == entry.EndpointURL {
			manifestHasEntry = true
		}
	}
	if !manifestHasEntry {
		t.Fatalf("manifest agents missing published entry: %+v", published.Manifest.Agents)
	}

	// Republishing same agent updates the existing entry instead of duplicating.
	republished, err := env.catalogSvc.PublishAgentToCatalog(ctx, hosted.ID, PublishCatalogInput{
		Slug: "hosted-research-expert", Category: "research", Vendor: "ThinkTank Labs",
	})
	if err != nil {
		t.Fatalf("republish: %v", err)
	}
	if republished.Entry.ID != entry.ID {
		t.Fatalf("expected publish to update existing entry %s, got %s", entry.ID, republished.Entry.ID)
	}
	if republished.Entry.Vendor != "ThinkTank Labs" {
		t.Fatalf("expected vendor updated, got %q", republished.Entry.Vendor)
	}
	entries, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: domain.BuiltinCatalogSourceID, Limit: domain.MaxPageLimit})
	matches := 0
	for _, e := range entries {
		if e.Slug == "hosted-research-expert" {
			matches++
		}
	}
	if matches != 1 {
		t.Fatalf("expected exactly 1 published entry, got %d", matches)
	}

	// Only hosted agents can be published.
	remote, err := env.catalogSvc.QuickConnect(ctx, QuickConnectInput{EndpointURL: newCatalogMockAgentServer(t, catalogMockAgentCfg{Name: "远程专家"}).URL})
	if err != nil {
		t.Fatalf("quick connect for publish rejection test: %v", err)
	}
	_, err = env.catalogSvc.PublishAgentToCatalog(ctx, remote.Agent.ID, PublishCatalogInput{})
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindValidation {
		t.Fatalf("expected validation error when publishing remote agent, got %v", err)
	}
	// Unknown source and unknown agent produce clear errors.
	_, err = env.catalogSvc.PublishAgentToCatalog(ctx, hosted.ID, PublishCatalogInput{SourceID: "catsrc_missing"})
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindNotFound {
		t.Fatalf("expected not found error for missing source, got %v", err)
	}
	_, err = env.catalogSvc.PublishAgentToCatalog(ctx, "agent_missing", PublishCatalogInput{})
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindNotFound {
		t.Fatalf("expected not found error for missing agent, got %v", err)
	}
}

func TestCatalogSourceErrorsLocalFileAndBuiltin(t *testing.T) {
	env := setupCatalogTestEnv(t)
	ctx := context.Background()

	// 1. Built-in curated catalog is seeded idempotently.
	if err := env.catalogSvc.EnsureBuiltinSource(ctx); err != nil {
		t.Fatalf("EnsureBuiltinSource: %v", err)
	}
	firstCount := len(BuiltinCatalogAgents())
	builtinEntries, err := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: domain.BuiltinCatalogSourceID})
	if err != nil {
		t.Fatalf("list builtin entries: %v", err)
	}
	if len(builtinEntries) != firstCount {
		t.Fatalf("expected %d builtin entries, got %d", firstCount, len(builtinEntries))
	}
	if err := env.catalogSvc.EnsureBuiltinSource(ctx); err != nil {
		t.Fatalf("second EnsureBuiltinSource: %v", err)
	}
	builtinEntries, _ = env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: domain.BuiltinCatalogSourceID})
	if len(builtinEntries) != firstCount {
		t.Fatalf("builtin seed must be idempotent, got %d entries", len(builtinEntries))
	}
	financeEntries, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: domain.BuiltinCatalogSourceID, Category: "finance"})
	if len(financeEntries) != 1 || financeEntries[0].Slug != "fin-analyst-v1" {
		t.Fatalf("expected finance builtin entry, got %+v", financeEntries)
	}

	// 2. Local file manifest source works in local mode.
	localManifest := buildCatalogManifestJSON(t, []map[string]any{
		{"slug": "local-a2a", "name": "本地文件条目", "category": "general", "endpoint_url": "https://a2a.example.com/agents/local", "auth_scheme": "none", "trust_level": "community"},
	})
	manifestPath := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(manifestPath, localManifest, 0o600); err != nil {
		t.Fatalf("write local manifest: %v", err)
	}
	localSrc, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{
		Name: "本地清单", SourceType: domain.CatalogSourceTypeLocalFile, URL: manifestPath,
	})
	if err != nil {
		t.Fatalf("CreateSource local_file: %v", err)
	}
	if localSrc.EntryCount != 1 || localSrc.SourceType != domain.CatalogSourceTypeLocalFile {
		t.Fatalf("unexpected local source: %+v", localSrc)
	}
	// Server mode forbids local file sources.
	env.catalogSvc.SetURLPolicy(security.RemoteURLPolicy{AllowLoopback: false})
	if _, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{
		Name: "server-local", SourceType: domain.CatalogSourceTypeLocalFile, URL: manifestPath,
	}); err == nil {
		t.Fatalf("server mode must reject local_file catalog sources")
	}
	env.catalogSvc.SetURLPolicy(security.RemoteURLPolicy{AllowLoopback: true})

	// 3. Delete source cascades entries and returns NotFound afterwards.
	entriesBefore, _ := env.catalogSvc.ListEntries(ctx, domain.CatalogEntryFilter{SourceID: localSrc.ID})
	if len(entriesBefore) != 1 {
		t.Fatalf("expected 1 local entry before delete, got %d", len(entriesBefore))
	}
	if err := env.catalogSvc.DeleteSource(ctx, localSrc.ID); err != nil {
		t.Fatalf("DeleteSource: %v", err)
	}
	if _, err := env.repo.GetEntryByID(ctx, entriesBefore[0].ID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("expected entry removed with source, got %v", err)
	}
	err = env.catalogSvc.DeleteSource(ctx, localSrc.ID)
	if kind, ok := domain.AppErrorKind(err); !ok || kind != domain.ErrorKindNotFound {
		t.Fatalf("expected not found on second delete, got %v", err)
	}

	// 4. Invalid manifest schema version is rejected and persisted as last_error.
	badManifest := []byte(`{"schema_version":"2.0","catalog_name":"Bad","agents":[{"slug":"x","name":"X","endpoint_url":"https://a2a.example.com/x"}]}`)
	badSrv := newCatalogMockManifestServer(t, badManifest, "")
	badSrc, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{Name: "坏清单源", SourceType: "remote_url", URL: badSrv.URL})
	if err != nil {
		t.Fatalf("CreateSource bad manifest should still create source: %v", err)
	}
	if badSrc.LastError == "" {
		t.Fatalf("expected initial sync error recorded on source, got empty last_error")
	}
	if _, err := env.catalogSvc.SyncSource(ctx, badSrc.ID); err == nil {
		t.Fatalf("expected sync of schema_version 2.0 manifest to fail")
	}
	reloaded, _ := env.repo.GetSourceByID(ctx, badSrc.ID)
	if reloaded.LastError == "" || reloaded.EntryCount != 0 {
		t.Fatalf("expected persisted sync error and zero entries, got %+v", reloaded)
	}

	// 5. Manifest larger than 4MB is rejected.
	oversizeBody := append([]byte(`{"schema_version":"1.0","catalog_name":"Huge","agents":[],"padding":"`), []byte(strings.Repeat("a", (4<<20)+64))...)
	oversizeBody = append(oversizeBody, []byte(`"}`)...)
	oversizeSrv := newCatalogMockManifestServer(t, oversizeBody, "")
	oversizeSrc, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{Name: "超大清单源", SourceType: "remote_url", URL: oversizeSrv.URL})
	if err != nil {
		t.Fatalf("CreateSource oversize: %v", err)
	}
	if !strings.Contains(oversizeSrc.LastError, "超过") {
		t.Fatalf("expected oversize manifest error, got %q", oversizeSrc.LastError)
	}

	// 6. Authenticated registry source sends its stored auth header.
	authManifest := buildCatalogManifestJSON(t, []map[string]any{
		{"slug": "registry-entry", "name": "企业注册表条目", "endpoint_url": "https://a2a.example.com/agents/registry", "trust_level": "verified"},
	})
	authSrv := newCatalogMockManifestServer(t, authManifest, "Bearer registry-token")
	unauthSrc, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{
		Name: "需鉴权注册表", SourceType: "remote_url", URL: authSrv.URL,
	})
	if err != nil {
		t.Fatalf("CreateSource auth registry: %v", err)
	}
	if unauthSrc.LastError == "" || unauthSrc.EntryCount != 0 {
		t.Fatalf("expected auth failure without header, got %+v", unauthSrc)
	}
	authSrc, err := env.catalogSvc.CreateSource(ctx, CreateCatalogSourceInput{
		Name: "带凭证注册表", SourceType: "remote_url", URL: authSrv.URL, AuthHeader: "Bearer registry-token",
	})
	if err != nil {
		t.Fatalf("CreateSource with auth: %v", err)
	}
	if authSrc.EntryCount != 1 || authSrc.LastError != "" {
		t.Fatalf("expected synced authenticated source, got %+v", authSrc)
	}
	if !authSrc.HasAuthHeader {
		t.Fatalf("expected has_auth_header=true")
	}
}
