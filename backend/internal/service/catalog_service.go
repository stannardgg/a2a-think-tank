package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2aproject/a2a-go/a2a"
)

const (
	catalogManifestMaxBytes  = 4 << 20
	catalogAgentCardMaxBytes = 2 << 20
	catalogFetchTimeout      = 15 * time.Second
	catalogMaxRedirects      = 3
)

// CreateCatalogSourceInput defines parameters for registering a catalog source.
type CreateCatalogSourceInput struct {
	Name                string `json:"name"`
	SourceType          string `json:"source_type"`
	URL                 string `json:"url"`
	AuthHeader          string `json:"auth_header"`
	TrustLevel          string `json:"trust_level"`
	Enabled             *bool  `json:"enabled,omitempty"`
	SyncIntervalMinutes int    `json:"sync_interval_minutes,omitempty"`
	WorkspaceID         string `json:"workspace_id,omitempty"`
	SyncNow             *bool  `json:"sync_now,omitempty"`
}

// ProbeEntryInput carries an optional credential for probing an auth-protected entry.
type ProbeEntryInput struct {
	AuthHeader string `json:"auth_header,omitempty"`
}

// InstallEntryInput defines one-click install parameters for a catalog entry.
type InstallEntryInput struct {
	AuthHeader          string `json:"auth_header"`
	CustomName          string `json:"custom_name"`
	DuplicatePolicy     string `json:"duplicate_policy"`
	AddToConversationID string `json:"add_to_conversation_id"`
}

// QuickConnectInput defines parameters for registering an arbitrary remote A2A URL.
type QuickConnectInput struct {
	EndpointURL         string `json:"endpoint_url"`
	AuthHeader          string `json:"auth_header"`
	CustomName          string `json:"custom_name"`
	DuplicatePolicy     string `json:"duplicate_policy"`
	AddToConversationID string `json:"add_to_conversation_id"`
}

// PublishCatalogInput defines parameters for publishing a hosted agent to a catalog source.
type PublishCatalogInput struct {
	SourceID   string   `json:"source_id"`
	Slug       string   `json:"slug"`
	Category   string   `json:"category"`
	Tags       []string `json:"tags"`
	Vendor     string   `json:"vendor"`
	TrustLevel string   `json:"trust_level"`
}

// CatalogService manages remote agent catalog sources, Manifest v1 synchronization,
// AgentCard health probing, one-click install, quick connect and reverse publishing.
type CatalogService struct {
	repo        domain.CatalogRepository
	agentRepo   domain.AgentRepository
	agentSvc    *AgentService
	chatSvc     *ChatService
	secrets     *security.SecretBox
	policy      security.RemoteURLPolicy
	httpClient  *http.Client
	workspaceID string
	now         func() time.Time
}

// NewCatalogService constructs a CatalogService with the env-derived SSRF URL policy.
func NewCatalogService(
	repo domain.CatalogRepository,
	agentRepo domain.AgentRepository,
	agentSvc *AgentService,
	chatSvc *ChatService,
	secrets *security.SecretBox,
) *CatalogService {
	if agentRepo == nil && agentSvc != nil {
		agentRepo = agentSvc.repo
	}
	policy := security.RemoteURLPolicyFromEnv()
	s := &CatalogService{
		repo:        repo,
		agentRepo:   agentRepo,
		agentSvc:    agentSvc,
		chatSvc:     chatSvc,
		secrets:     secrets,
		policy:      policy,
		workspaceID: domain.DefaultWorkspaceID,
		now:         time.Now,
	}
	s.httpClient = s.buildHTTPClient(policy)
	return s
}

// SetURLPolicy overrides the SSRF URL policy (used by tests and server mode wiring).
func (s *CatalogService) SetURLPolicy(policy security.RemoteURLPolicy) {
	s.policy = policy
	s.httpClient = s.buildHTTPClient(policy)
}

// SetChatService attaches the chat service used to add installed agents to conversations.
func (s *CatalogService) SetChatService(chat *ChatService) {
	s.chatSvc = chat
}

func (s *CatalogService) buildHTTPClient(policy security.RemoteURLPolicy) *http.Client {
	return &http.Client{
		Timeout:   catalogFetchTimeout,
		Transport: security.NewPolicyTransport(nil, policy),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > catalogMaxRedirects {
				return fmt.Errorf("重定向次数超过 %d 次", catalogMaxRedirects)
			}
			if err := policy.ValidateURL(req.URL.String()); err != nil {
				return fmt.Errorf("重定向目标不合规: %w", err)
			}
			return nil
		},
	}
}

func (s *CatalogService) resolveWorkspace(workspaceID string) string {
	if v := strings.TrimSpace(workspaceID); v != "" {
		return v
	}
	if s.workspaceID != "" {
		return s.workspaceID
	}
	return domain.DefaultWorkspaceID
}

func (s *CatalogService) decryptHeader(encrypted string) string {
	enc := strings.TrimSpace(encrypted)
	if enc == "" || s.secrets == nil {
		return ""
	}
	plain, err := s.secrets.Decrypt(enc)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(plain)
}

func (s *CatalogService) encryptHeader(plain string) (string, error) {
	trimmed := strings.TrimSpace(plain)
	if trimmed == "" {
		return "", nil
	}
	if s.secrets == nil {
		return "", fmt.Errorf("secret box not initialized")
	}
	return s.secrets.Encrypt(trimmed)
}

// ListSources lists catalog sources for a workspace with hydrated entry counts.
func (s *CatalogService) ListSources(ctx context.Context, workspaceID string) ([]domain.RemoteAgentCatalogSource, error) {
	sources, err := s.repo.ListSources(ctx, s.resolveWorkspace(workspaceID))
	if err != nil {
		return nil, domain.NewInternalError(err)
	}
	if sources == nil {
		sources = []domain.RemoteAgentCatalogSource{}
	}
	for i := range sources {
		s.hydrateSource(ctx, &sources[i])
	}
	return sources, nil
}

func (s *CatalogService) hydrateSource(ctx context.Context, src *domain.RemoteAgentCatalogSource) {
	src.HasAuthHeader = strings.TrimSpace(src.AuthHeaderEncrypted) != ""
	if count, err := s.repo.CountEntriesBySource(ctx, src.ID); err == nil {
		src.EntryCount = int(count)
	}
}

// CreateSource registers a catalog source, encrypts its credential and performs an initial sync.
func (s *CatalogService) CreateSource(ctx context.Context, in CreateCatalogSourceInput) (*domain.RemoteAgentCatalogSource, error) {
	name := strings.TrimSpace(in.Name)
	sourceType := strings.ToLower(strings.TrimSpace(in.SourceType))
	if sourceType == "" {
		sourceType = domain.CatalogSourceTypeRemoteURL
	}
	switch sourceType {
	case domain.CatalogSourceTypeBuiltin, domain.CatalogSourceTypeRemoteURL, domain.CatalogSourceTypeLocalFile:
	default:
		return nil, domain.NewValidationError("不支持的目录源类型: %s", in.SourceType)
	}
	if name == "" {
		switch sourceType {
		case domain.CatalogSourceTypeBuiltin:
			name = "内置精选 A2A 目录"
		case domain.CatalogSourceTypeLocalFile:
			name = "本地目录文件"
		default:
			name = "远程 A2A 目录源"
		}
	}
	urlValue := strings.TrimSpace(in.URL)
	switch sourceType {
	case domain.CatalogSourceTypeRemoteURL:
		if urlValue == "" {
			return nil, domain.NewValidationError("远程目录源必须提供 url")
		}
		if err := s.policy.ValidateURL(urlValue); err != nil {
			return nil, domain.NewValidationError("目录源 URL 不合规: %v", err)
		}
	case domain.CatalogSourceTypeLocalFile:
		if urlValue == "" {
			return nil, domain.NewValidationError("本地目录源必须提供 manifest 文件路径")
		}
		if !s.policy.AllowLoopback {
			return nil, domain.NewValidationError("服务端模式禁止使用本地文件目录源")
		}
	case domain.CatalogSourceTypeBuiltin:
		urlValue = ""
	}

	trust := catalogNormalizeTrust(in.TrustLevel, "")
	if trust == "" {
		switch sourceType {
		case domain.CatalogSourceTypeBuiltin, domain.CatalogSourceTypeLocalFile:
			trust = domain.CatalogTrustVerified
		default:
			trust = domain.CatalogTrustCommunity
		}
	}
	interval := in.SyncIntervalMinutes
	if interval <= 0 {
		interval = 60
	}
	if interval < 5 {
		interval = 5
	}
	if interval > 7*24*60 {
		interval = 7 * 24 * 60
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	encAuth, err := s.encryptHeader(in.AuthHeader)
	if err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("encrypt catalog source auth header: %w", err))
	}
	src := &domain.RemoteAgentCatalogSource{
		ID:                  domain.NewID("catsrc_"),
		WorkspaceID:         s.resolveWorkspace(in.WorkspaceID),
		Name:                name,
		SourceType:          sourceType,
		URL:                 urlValue,
		AuthHeaderEncrypted: encAuth,
		TrustLevel:          trust,
		Enabled:             enabled,
		SyncIntervalMinutes: interval,
		CreatedBy:           "usr_local_owner",
	}
	if err := s.repo.CreateSource(ctx, src); err != nil {
		return nil, domain.NewInternalError(err)
	}
	syncNow := true
	if in.SyncNow != nil {
		syncNow = *in.SyncNow
	}
	if syncNow {
		// Initial sync failures are recorded on the source (last_error) rather than failing creation.
		if _, err := s.SyncSource(ctx, src.ID); err != nil {
			obsWarnCatalog(ctx, "initial catalog source sync failed", "source_id", src.ID, "error", err)
		}
	}
	if refreshed, err := s.repo.GetSourceByID(ctx, src.ID); err == nil {
		src = refreshed
	}
	s.hydrateSource(ctx, src)
	return src, nil
}

// DeleteSource removes a catalog source and all of its entries.
func (s *CatalogService) DeleteSource(ctx context.Context, sourceID string) error {
	if _, err := s.repo.GetSourceByID(ctx, sourceID); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return domain.NewNotFoundError("目录源 %s 不存在", sourceID)
		}
		return domain.NewInternalError(err)
	}
	if err := s.repo.DeleteSource(ctx, sourceID); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return domain.NewNotFoundError("目录源 %s 不存在", sourceID)
		}
		return domain.NewInternalError(err)
	}
	return nil
}

// EnsureBuiltinSource creates the built-in curated catalog source when missing and seeds entries.
func (s *CatalogService) EnsureBuiltinSource(ctx context.Context) error {
	_, err := s.repo.GetSourceByID(ctx, domain.BuiltinCatalogSourceID)
	if errors.Is(err, repository.ErrNotFound) {
		src := &domain.RemoteAgentCatalogSource{
			ID:                  domain.BuiltinCatalogSourceID,
			WorkspaceID:         domain.DefaultWorkspaceID,
			Name:                "ThinkTank 内置精选 A2A 目录",
			SourceType:          domain.CatalogSourceTypeBuiltin,
			TrustLevel:          domain.CatalogTrustVerified,
			Enabled:             true,
			SyncIntervalMinutes: 60,
			CreatedBy:           "system",
		}
		if createErr := s.repo.CreateSource(ctx, src); createErr != nil {
			return domain.NewInternalError(createErr)
		}
	} else if err != nil {
		return domain.NewInternalError(err)
	}
	if _, err := s.SyncSource(ctx, domain.BuiltinCatalogSourceID); err != nil {
		return err
	}
	return nil
}

// SyncSource synchronizes entries from a single catalog source and records sync status.
func (s *CatalogService) SyncSource(ctx context.Context, sourceID string) (*domain.CatalogSyncResult, error) {
	src, err := s.repo.GetSourceByID(ctx, sourceID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, domain.NewNotFoundError("目录源 %s 不存在", sourceID)
		}
		return nil, domain.NewInternalError(err)
	}
	result, err := s.syncSource(ctx, src)
	if err != nil {
		src.LastError = err.Error()
		if updateErr := s.repo.UpdateSource(ctx, src); updateErr != nil {
			obsWarnCatalog(ctx, "persist catalog source sync error failed", "source_id", src.ID, "error", updateErr)
		}
		return nil, err
	}
	return result, nil
}

func (s *CatalogService) syncSource(ctx context.Context, src *domain.RemoteAgentCatalogSource) (*domain.CatalogSyncResult, error) {
	now := s.now().UTC()
	var manifest *domain.CatalogManifest
	switch src.SourceType {
	case domain.CatalogSourceTypeBuiltin:
		m := BuiltinCatalogManifest()
		manifest = &m
	case domain.CatalogSourceTypeRemoteURL:
		m, err := s.fetchManifest(ctx, src)
		if err != nil {
			return nil, domain.NewValidationError("同步目录源失败: %v", err)
		}
		manifest = m
	case domain.CatalogSourceTypeLocalFile:
		m, err := s.readLocalManifest(src.URL)
		if err != nil {
			return nil, domain.NewValidationError("读取本地目录清单失败: %v", err)
		}
		manifest = m
	default:
		return nil, domain.NewValidationError("不支持的目录源类型: %s", src.SourceType)
	}

	entries := s.manifestToEntries(src, manifest, now)
	if _, _, err := s.repo.UpsertEntries(ctx, entries); err != nil {
		return nil, domain.NewInternalError(err)
	}
	count, err := s.repo.CountEntriesBySource(ctx, src.ID)
	if err != nil {
		return nil, domain.NewInternalError(err)
	}
	syncedAt := now
	src.LastSyncedAt = &syncedAt
	src.LastError = ""
	if err := s.repo.UpdateSource(ctx, src); err != nil {
		return nil, domain.NewInternalError(err)
	}
	return &domain.CatalogSyncResult{
		SourceID:   src.ID,
		Synced:     len(entries),
		EntryCount: int(count),
		SyncedAt:   now.Format(time.RFC3339),
	}, nil
}

// StartSyncLoop periodically synchronizes enabled catalog sources that are due.
func (s *CatalogService) StartSyncLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.syncDueSources(ctx)
			}
		}
	}()
}

func (s *CatalogService) syncDueSources(ctx context.Context) {
	sources, err := s.repo.ListSources(ctx, "")
	if err != nil {
		obsWarnCatalog(ctx, "list catalog sources for scheduled sync failed", "error", err)
		return
	}
	now := s.now()
	for _, src := range sources {
		if !src.Enabled || src.SourceType == domain.CatalogSourceTypeLocalFile {
			continue
		}
		intervalMinutes := src.SyncIntervalMinutes
		if intervalMinutes <= 0 {
			if src.SourceType == domain.CatalogSourceTypeBuiltin && src.LastSyncedAt == nil {
				intervalMinutes = 1
			} else {
				continue
			}
		}
		if src.LastSyncedAt != nil && now.Sub(*src.LastSyncedAt) < time.Duration(intervalMinutes)*time.Minute {
			continue
		}
		if _, err := s.SyncSource(ctx, src.ID); err != nil {
			obsWarnCatalog(ctx, "scheduled catalog sync failed", "source_id", src.ID, "error", err)
		}
	}
}

func (s *CatalogService) fetchManifest(ctx context.Context, src *domain.RemoteAgentCatalogSource) (*domain.CatalogManifest, error) {
	if err := s.policy.ValidateURL(src.URL); err != nil {
		return nil, fmt.Errorf("目录源 URL 不合规: %w", err)
	}
	reqCtx, cancel := context.WithTimeout(ctx, catalogFetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, src.URL, nil)
	if err != nil {
		return nil, fmt.Errorf("构造目录源请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if authHeader := s.decryptHeader(src.AuthHeaderEncrypted); authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求目录源失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("目录源返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, catalogManifestMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取目录索引失败: %w", err)
	}
	if len(body) > catalogManifestMaxBytes {
		return nil, fmt.Errorf("目录索引响应体超过 %d 字节限制", catalogManifestMaxBytes)
	}
	var manifest domain.CatalogManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("解析目录索引 JSON 失败: %w", err)
	}
	if err := validateCatalogManifest(&manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func (s *CatalogService) readLocalManifest(path string) (*domain.CatalogManifest, error) {
	if !s.policy.AllowLoopback {
		return nil, fmt.Errorf("服务端模式禁止读取本地目录文件")
	}
	cleaned := strings.TrimSpace(path)
	if cleaned == "" {
		return nil, fmt.Errorf("本地目录文件路径为空")
	}
	info, err := os.Stat(cleaned)
	if err != nil {
		return nil, fmt.Errorf("无法访问本地目录文件: %w", err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("目录源路径是文件夹而非 JSON 文件")
	}
	if info.Size() > catalogManifestMaxBytes {
		return nil, fmt.Errorf("目录索引文件超过 %d 字节限制", catalogManifestMaxBytes)
	}
	body, err := os.ReadFile(cleaned)
	if err != nil {
		return nil, fmt.Errorf("读取本地目录文件失败: %w", err)
	}
	var manifest domain.CatalogManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("解析目录索引 JSON 失败: %w", err)
	}
	if err := validateCatalogManifest(&manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func validateCatalogManifest(manifest *domain.CatalogManifest) error {
	if manifest == nil {
		return fmt.Errorf("目录索引为空")
	}
	version := strings.TrimSpace(manifest.SchemaVersion)
	if version != "1" && !strings.HasPrefix(version, "1.") {
		return fmt.Errorf("不支持的 Catalog Manifest schema_version: %q（仅支持 1.x）", manifest.SchemaVersion)
	}
	if len(manifest.Agents) == 0 {
		return fmt.Errorf("目录索引未包含任何 agents 条目")
	}
	return nil
}

func (s *CatalogService) manifestToEntries(src *domain.RemoteAgentCatalogSource, manifest *domain.CatalogManifest, now time.Time) []*domain.RemoteAgentCatalogEntry {
	workspaceID := src.WorkspaceID
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = s.resolveWorkspace("")
	}
	seen := make(map[string]bool, len(manifest.Agents))
	entries := make([]*domain.RemoteAgentCatalogEntry, 0, len(manifest.Agents))
	for _, agent := range manifest.Agents {
		slug := catalogNormalizeSlug(agent.Slug)
		if slug == "" {
			slug = catalogNormalizeSlug(agent.Name)
		}
		if slug == "" {
			continue
		}
		if seen[slug] {
			continue
		}
		name := strings.TrimSpace(agent.Name)
		if name == "" {
			name = slug
		}
		endpoint := strings.TrimSpace(agent.EndpointURL)
		if endpoint == "" {
			obsWarnCatalog(context.Background(), "catalog entry skipped: missing endpoint_url", "source_id", src.ID, "slug", slug)
			continue
		}
		if err := s.policy.ValidateURL(endpoint); err != nil {
			obsWarnCatalog(context.Background(), "catalog entry skipped: unsafe endpoint_url", "source_id", src.ID, "slug", slug, "error", err)
			continue
		}
		cardURL := strings.TrimSpace(agent.CardURL)
		if cardURL != "" {
			if err := s.policy.ValidateURL(cardURL); err != nil {
				obsWarnCatalog(context.Background(), "catalog entry card_url cleared: unsafe URL", "source_id", src.ID, "slug", slug, "error", err)
				cardURL = ""
			}
		}
		seen[slug] = true
		entries = append(entries, catalogEntryFromManifestAgent(workspaceID, src.ID, src.TrustLevel, agent, slug, name, endpoint, cardURL, now))
	}
	return entries
}

func catalogEntryFromManifestAgent(
	workspaceID, sourceID, sourceTrust string,
	agent domain.CatalogManifestAgent,
	slug, name, endpoint, cardURL string,
	now time.Time,
) *domain.RemoteAgentCatalogEntry {
	tags := catalogSanitizeTags(agent.Tags)
	capabilities := catalogSanitizeTags(agent.Capabilities)
	skills := catalogNormalizeSkills(agent.Skills)
	tagsJSON, _ := json.Marshal(tags)
	capabilitiesJSON, _ := json.Marshal(capabilities)
	skillsJSON, _ := json.Marshal(skills)
	trust := catalogNormalizeTrust(agent.TrustLevel, sourceTrust)
	if trust == "" {
		trust = domain.CatalogTrustUnverified
	}
	return &domain.RemoteAgentCatalogEntry{
		ID:               domain.NewID("cat_"),
		WorkspaceID:      workspaceID,
		SourceID:         sourceID,
		Slug:             slug,
		Name:             name,
		Vendor:           strings.TrimSpace(agent.Vendor),
		Category:         strings.ToLower(strings.TrimSpace(agent.Category)),
		TagsJSON:         string(tagsJSON),
		Avatar:           strings.TrimSpace(agent.Avatar),
		Summary:          strings.TrimSpace(agent.Summary),
		EndpointURL:      endpoint,
		CardURL:          cardURL,
		AuthScheme:       catalogNormalizeAuthScheme(agent.AuthScheme),
		AuthHint:         strings.TrimSpace(agent.AuthHint),
		CapabilitiesJSON: string(capabilitiesJSON),
		SkillsJSON:       string(skillsJSON),
		ProtocolVersion:  strings.TrimSpace(agent.ProtocolVersion),
		TrustLevel:       trust,
		HealthStatus:     domain.CatalogHealthUnknown,
		CreatedAt:        now,
		UpdatedAt:        now,
		Tags:             tags,
		Capabilities:     capabilities,
		Skills:           skills,
	}
}

// ListEntries lists catalog entries with multidimensional filtering and installed-agent mapping.
func (s *CatalogService) ListEntries(ctx context.Context, filter domain.CatalogEntryFilter) ([]domain.RemoteAgentCatalogEntry, error) {
	if strings.TrimSpace(filter.WorkspaceID) == "" {
		filter.WorkspaceID = s.resolveWorkspace("")
	}
	entries, err := s.repo.ListEntries(ctx, filter)
	if err != nil {
		return nil, domain.NewInternalError(err)
	}
	if entries == nil {
		entries = []domain.RemoteAgentCatalogEntry{}
	}
	s.attachInstalledAgents(ctx, entries)
	return entries, nil
}

func (s *CatalogService) attachInstalledAgents(ctx context.Context, entries []domain.RemoteAgentCatalogEntry) {
	if s.agentRepo == nil || len(entries) == 0 {
		return
	}
	ids := make([]string, 0, len(entries))
	for i := range entries {
		ids = append(ids, entries[i].ID)
	}
	agents, err := s.agentRepo.ListByCatalogEntryIDs(ctx, ids)
	if err != nil {
		obsWarnCatalog(ctx, "list installed agents for catalog entries failed", "error", err)
		return
	}
	// Keep the earliest installed agent per catalog entry when multiple copies exist.
	byEntry := make(map[string]domain.Agent, len(agents))
	for _, ag := range agents {
		entryID := strings.TrimSpace(ag.CatalogEntryID)
		if entryID == "" {
			continue
		}
		current, exists := byEntry[entryID]
		if !exists || ag.CreatedAt.Before(current.CreatedAt) {
			byEntry[entryID] = ag
		}
	}
	for i := range entries {
		if ag, ok := byEntry[entries[i].ID]; ok {
			entries[i].InstalledAgentID = ag.ID
		}
	}
}

// ProbeEntry probes the remote AgentCard of an entry, records latency/compliance, and updates health.
func (s *CatalogService) ProbeEntry(ctx context.Context, entryID string, in ProbeEntryInput) (*domain.CatalogProbeResult, error) {
	entry, err := s.repo.GetEntryByID(ctx, entryID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, domain.NewNotFoundError("目录条目 %s 不存在", entryID)
		}
		return nil, domain.NewInternalError(err)
	}
	authHeader := strings.TrimSpace(in.AuthHeader)
	if authHeader == "" {
		if src, srcErr := s.repo.GetSourceByID(ctx, entry.SourceID); srcErr == nil && src != nil {
			authHeader = s.decryptHeader(src.AuthHeaderEncrypted)
		}
	}
	checkedAt := s.now().UTC()
	result := &domain.CatalogProbeResult{
		EntryID:   entry.ID,
		CheckedAt: checkedAt.Format(time.RFC3339),
	}
	card, raw, latencyMS, fetchedURL, fetchErr := s.fetchAgentCard(ctx, entry.EndpointURL, entry.CardURL, authHeader)
	result.LatencyMS = latencyMS
	status := domain.CatalogHealthHealthy
	protocolVersion := ""
	cardJSON := ""
	if fetchErr != nil {
		status = domain.CatalogHealthUnreachable
		result.Error = fetchErr.Error()
	} else if verifyErr := s.validateCard(card, fetchedURL); verifyErr != nil {
		status = domain.CatalogHealthDegraded
		result.Error = verifyErr.Error()
		protocolVersion = strings.TrimSpace(card.ProtocolVersion)
		cardJSON = raw
	} else {
		protocolVersion = strings.TrimSpace(card.ProtocolVersion)
		cardJSON = raw
	}
	result.HealthStatus = status
	result.Healthy = status == domain.CatalogHealthHealthy
	if card != nil {
		result.CardName = card.Name
		result.CardURL = fetchedURL
		result.ProtocolVersion = strings.TrimSpace(card.ProtocolVersion)
		result.Streaming = card.Capabilities.Streaming
		result.InputModes = card.DefaultInputModes
		result.OutputModes = card.DefaultOutputModes
	}
	if err := s.repo.UpdateEntryProbe(ctx, entry.ID, status, latencyMS, checkedAt, protocolVersion, fetchedURL, cardJSON); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, domain.NewNotFoundError("目录条目 %s 不存在", entryID)
		}
		return nil, domain.NewInternalError(err)
	}
	return result, nil
}

func (s *CatalogService) fetchAgentCard(ctx context.Context, endpointURL, cardURL, authHeader string) (*a2a.AgentCard, string, int64, string, error) {
	endpoint := strings.TrimSpace(endpointURL)
	candidates := make([]string, 0, 3)
	if explicit := strings.TrimSpace(cardURL); explicit != "" {
		candidates = append(candidates, explicit)
	}
	if endpoint != "" {
		base := strings.TrimRight(endpoint, "/")
		for _, wellKnown := range []string{"/.well-known/agent.json", "/.well-known/agent-card.json"} {
			candidate := base + wellKnown
			duplicate := false
			for _, existing := range candidates {
				if existing == candidate {
					duplicate = true
					break
				}
			}
			if !duplicate {
				candidates = append(candidates, candidate)
			}
		}
	}
	if len(candidates) == 0 {
		return nil, "", 0, "", fmt.Errorf("目录条目缺少可探测的端点 URL")
	}
	var lastErr error
	var lastLatency int64
	for _, candidate := range candidates {
		if err := s.policy.ValidateURL(candidate); err != nil {
			lastErr = fmt.Errorf("探测地址不合规: %w", err)
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Accept", "application/json")
		if authHeader != "" {
			req.Header.Set("Authorization", authHeader)
		}
		start := time.Now()
		resp, err := s.httpClient.Do(req)
		lastLatency = time.Since(start).Milliseconds()
		if err != nil {
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, catalogAgentCardMaxBytes+1))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("AgentCard 端点 %s 返回 HTTP %d", candidate, resp.StatusCode)
			continue
		}
		if readErr != nil {
			lastErr = fmt.Errorf("读取 AgentCard 失败: %w", readErr)
			continue
		}
		if len(body) > catalogAgentCardMaxBytes {
			lastErr = fmt.Errorf("AgentCard 响应体超过 %d 字节限制", catalogAgentCardMaxBytes)
			continue
		}
		var card a2a.AgentCard
		if err := json.Unmarshal(body, &card); err != nil {
			lastErr = fmt.Errorf("解析 AgentCard JSON 失败: %w", err)
			continue
		}
		canonical, _ := json.Marshal(&card)
		return &card, string(canonical), lastLatency, candidate, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("无法获取远程 AgentCard")
	}
	return nil, "", lastLatency, "", lastErr
}

func (s *CatalogService) validateCard(card *a2a.AgentCard, fetchedURL string) error {
	if card == nil {
		return fmt.Errorf("AgentCard 为空")
	}
	if strings.TrimSpace(card.Name) == "" {
		return fmt.Errorf("AgentCard 缺少必填字段 name")
	}
	cardEndpoint := strings.TrimSpace(card.URL)
	if cardEndpoint == "" {
		return fmt.Errorf("AgentCard 缺少必填字段 url")
	}
	if err := s.policy.ValidateURL(cardEndpoint); err != nil {
		return fmt.Errorf("AgentCard 声明的端点 URL 不合规: %w", err)
	}
	if strings.TrimSpace(card.Version) == "" {
		return fmt.Errorf("AgentCard 缺少必填字段 version")
	}
	protocolVersion := strings.TrimSpace(card.ProtocolVersion)
	if protocolVersion == "" {
		return fmt.Errorf("AgentCard 缺少必填字段 protocolVersion")
	}
	if !isSupportedA2AProtocolVersion(protocolVersion) {
		return fmt.Errorf("不支持的 A2A 协议版本: %s", protocolVersion)
	}
	_ = fetchedURL
	return nil
}

func isSupportedA2AProtocolVersion(version string) bool {
	v := strings.TrimSpace(version)
	return strings.HasPrefix(v, "0.3") || strings.HasPrefix(v, "0.2")
}

// InstallEntry installs a catalog entry as a local remote Agent with idempotent duplicate handling.
func (s *CatalogService) InstallEntry(ctx context.Context, entryID string, in InstallEntryInput) (*domain.CatalogInstallResult, error) {
	if s.agentSvc == nil {
		return nil, domain.NewInternalError(fmt.Errorf("agent service not initialized"))
	}
	entry, err := s.repo.GetEntryByID(ctx, entryID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, domain.NewNotFoundError("目录条目 %s 不存在", entryID)
		}
		return nil, domain.NewInternalError(err)
	}
	duplicatePolicy, err := catalogValidateDuplicatePolicy(in.DuplicatePolicy)
	if err != nil {
		return nil, err
	}

	// Duplicate reuse is resolved before credential checks so an already installed
	// auth-protected entry can be re-opened without re-entering its token.
	if duplicatePolicy == domain.CatalogDuplicateReuse && s.agentRepo != nil {
		existing, findErr := s.agentRepo.FindByCatalogEntryID(ctx, entry.ID)
		if findErr == nil && existing != nil {
			convID, attachErr := s.attachToConversation(ctx, existing.ID, in.AddToConversationID)
			if attachErr != nil {
				return nil, attachErr
			}
			s.agentSvc.hydrateAgent(existing)
			entry.InstalledAgentID = existing.ID
			return &domain.CatalogInstallResult{
				Agent:                 existing,
				Entry:                 entry,
				Reused:                true,
				InstalledAgentID:      existing.ID,
				AddedToConversationID: convID,
			}, nil
		}
		if findErr != nil && !errors.Is(findErr, repository.ErrNotFound) {
			return nil, domain.NewInternalError(findErr)
		}
	}

	authHeader := strings.TrimSpace(in.AuthHeader)
	if authHeader == "" && entry.AuthScheme != "" && entry.AuthScheme != domain.CatalogAuthSchemeNone {
		return nil, domain.NewValidationError("该目录条目需要 %s 鉴权凭证，请提供 auth_header", entry.AuthScheme)
	}

	checkedAt := s.now().UTC()
	card, raw, latencyMS, fetchedURL, fetchErr := s.fetchAgentCard(ctx, entry.EndpointURL, entry.CardURL, authHeader)
	if fetchErr != nil {
		_ = s.repo.UpdateEntryProbe(ctx, entry.ID, domain.CatalogHealthUnreachable, latencyMS, checkedAt, "", "", "")
		return nil, domain.NewValidationError("探测远程 Agent 失败: %v", fetchErr)
	}
	if verifyErr := s.validateCard(card, fetchedURL); verifyErr != nil {
		_ = s.repo.UpdateEntryProbe(ctx, entry.ID, domain.CatalogHealthDegraded, latencyMS, checkedAt, "", fetchedURL, raw)
		return nil, domain.NewValidationError("远程 AgentCard 不合规: %v", verifyErr)
	}
	if probeErr := s.repo.UpdateEntryProbe(ctx, entry.ID, domain.CatalogHealthHealthy, latencyMS, checkedAt, card.ProtocolVersion, fetchedURL, raw); probeErr != nil {
		obsWarnCatalog(ctx, "update catalog entry probe result failed", "entry_id", entry.ID, "error", probeErr)
	}

	name := strings.TrimSpace(in.CustomName)
	if name == "" {
		name = entry.Name
	}
	endpoint := strings.TrimSpace(card.URL)
	if endpoint == "" {
		endpoint = entry.EndpointURL
	}
	created, err := s.agentSvc.Create(ctx, CreateAgentInput{
		Type:           domain.AgentTypeRemote,
		Name:           name,
		Avatar:         entry.Avatar,
		Description:    catalogFirstNonEmpty(entry.Summary, card.Description),
		EndpointURL:    endpoint,
		AuthHeader:     authHeader,
		CatalogEntryID: entry.ID,
		Skills:         catalogSkillsFromCard(card, entry),
	})
	if err != nil {
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return nil, err
		}
		return nil, domain.NewValidationError("%v", err)
	}
	convID, attachErr := s.attachToConversation(ctx, created.ID, in.AddToConversationID)
	if attachErr != nil {
		if delErr := s.agentSvc.Delete(ctx, created.ID); delErr != nil {
			obsWarnCatalog(ctx, "rollback installed agent after attach failure failed", "agent_id", created.ID, "error", delErr)
		}
		return nil, attachErr
	}
	entry.InstalledAgentID = created.ID
	return &domain.CatalogInstallResult{
		Agent:                 created,
		Entry:                 entry,
		Reused:                false,
		InstalledAgentID:      created.ID,
		AddedToConversationID: convID,
	}, nil
}

// QuickConnect probes an arbitrary remote A2A URL and registers it as a local agent.
func (s *CatalogService) QuickConnect(ctx context.Context, in QuickConnectInput) (*domain.CatalogInstallResult, error) {
	if s.agentSvc == nil {
		return nil, domain.NewInternalError(fmt.Errorf("agent service not initialized"))
	}
	endpoint := strings.TrimSpace(in.EndpointURL)
	if endpoint == "" {
		return nil, domain.NewValidationError("endpoint_url is required")
	}
	if err := s.policy.ValidateURL(endpoint); err != nil {
		return nil, domain.NewValidationError("远程 URL 不合规: %v", err)
	}
	duplicatePolicy, err := catalogValidateDuplicatePolicy(in.DuplicatePolicy)
	if err != nil {
		return nil, err
	}
	authHeader := strings.TrimSpace(in.AuthHeader)
	card, _, _, fetchedURL, fetchErr := s.fetchAgentCard(ctx, endpoint, "", authHeader)
	if fetchErr != nil {
		return nil, domain.NewValidationError("探测远程 Agent 失败: %v", fetchErr)
	}
	if verifyErr := s.validateCard(card, fetchedURL); verifyErr != nil {
		return nil, domain.NewValidationError("远程 AgentCard 不合规: %v", verifyErr)
	}
	canonicalEndpoint := strings.TrimRight(catalogFirstNonEmpty(card.URL, endpoint), "/")

	if duplicatePolicy == domain.CatalogDuplicateReuse {
		existing, findErr := s.findRemoteAgentByEndpoint(ctx, canonicalEndpoint)
		if findErr != nil {
			return nil, domain.NewInternalError(findErr)
		}
		if existing != nil {
			convID, attachErr := s.attachToConversation(ctx, existing.ID, in.AddToConversationID)
			if attachErr != nil {
				return nil, attachErr
			}
			return &domain.CatalogInstallResult{
				Agent:                 existing,
				Reused:                true,
				InstalledAgentID:      existing.ID,
				AddedToConversationID: convID,
			}, nil
		}
	}

	name := strings.TrimSpace(in.CustomName)
	if name == "" {
		name = strings.TrimSpace(card.Name)
	}
	created, err := s.agentSvc.Create(ctx, CreateAgentInput{
		Type:        domain.AgentTypeRemote,
		Name:        name,
		Avatar:      "globe",
		Description: card.Description,
		EndpointURL: canonicalEndpoint,
		AuthHeader:  authHeader,
		Skills:      catalogSkillsFromCard(card, nil),
	})
	if err != nil {
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return nil, err
		}
		return nil, domain.NewValidationError("%v", err)
	}
	convID, attachErr := s.attachToConversation(ctx, created.ID, in.AddToConversationID)
	if attachErr != nil {
		if delErr := s.agentSvc.Delete(ctx, created.ID); delErr != nil {
			obsWarnCatalog(ctx, "rollback quick-connected agent after attach failure failed", "agent_id", created.ID, "error", delErr)
		}
		return nil, attachErr
	}
	return &domain.CatalogInstallResult{
		Agent:                 created,
		Reused:                false,
		InstalledAgentID:      created.ID,
		AddedToConversationID: convID,
	}, nil
}

func (s *CatalogService) findRemoteAgentByEndpoint(ctx context.Context, canonicalEndpoint string) (*domain.Agent, error) {
	if s.agentRepo == nil {
		return nil, nil
	}
	remoteType := domain.AgentTypeRemote
	agents, err := s.agentRepo.List(ctx, &remoteType, nil)
	if err != nil {
		return nil, err
	}
	target := strings.ToLower(strings.TrimRight(strings.TrimSpace(canonicalEndpoint), "/"))
	for i := range agents {
		if strings.ToLower(strings.TrimRight(strings.TrimSpace(agents[i].EndpointURL), "/")) == target {
			agent := agents[i]
			s.agentSvc.hydrateAgent(&agent)
			return &agent, nil
		}
	}
	return nil, nil
}

// PublishAgentToCatalog publishes a platform-hosted agent as a catalog entry and returns a Manifest v1 view.
func (s *CatalogService) PublishAgentToCatalog(ctx context.Context, agentID string, in PublishCatalogInput) (*domain.PublishCatalogResult, error) {
	if s.agentSvc == nil {
		return nil, domain.NewInternalError(fmt.Errorf("agent service not initialized"))
	}
	agent, err := s.agentSvc.GetByID(ctx, agentID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, domain.NewNotFoundError("Agent %s 不存在", agentID)
		}
		return nil, err
	}
	if agent.Type != domain.AgentTypeHosted {
		return nil, domain.NewValidationError("仅支持将平台托管 Agent 发布到目录")
	}
	var card a2a.AgentCard
	if strings.TrimSpace(agent.AgentCardJSON) == "" {
		return nil, domain.NewValidationError("托管 Agent 缺少 AgentCard，无法发布")
	}
	if err := json.Unmarshal([]byte(agent.AgentCardJSON), &card); err != nil {
		return nil, domain.NewInternalError(fmt.Errorf("解析托管 AgentCard 失败: %w", err))
	}
	if strings.TrimSpace(card.URL) == "" {
		card.URL = s.agentSvc.hostedEndpointURL(agent.ID)
	}

	sourceID := strings.TrimSpace(in.SourceID)
	if sourceID == "" {
		if err := s.EnsureBuiltinSource(ctx); err != nil {
			return nil, err
		}
		sourceID = domain.BuiltinCatalogSourceID
	}
	src, err := s.repo.GetSourceByID(ctx, sourceID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return nil, domain.NewNotFoundError("目录源 %s 不存在", sourceID)
		}
		return nil, domain.NewInternalError(err)
	}
	workspaceID := src.WorkspaceID
	if strings.TrimSpace(workspaceID) == "" {
		workspaceID = s.resolveWorkspace("")
	}

	slugBase := catalogNormalizeSlug(in.Slug)
	if slugBase == "" {
		slugBase = catalogNormalizeSlug(agent.PresetKey)
	}
	if slugBase == "" {
		slugBase = catalogNormalizeSlug(agent.Name)
	}
	if slugBase == "" {
		slugBase = catalogNormalizeSlug(agent.ID)
	}
	endpoint := strings.TrimSpace(card.URL)
	targetSlug := slugBase
	if existing, lookupErr := s.repo.GetEntryBySourceSlug(ctx, workspaceID, src.ID, targetSlug); lookupErr == nil && existing != nil {
		if strings.TrimRight(strings.TrimSpace(existing.EndpointURL), "/") != strings.TrimRight(endpoint, "/") {
			suffix := catalogShortIDSuffix(agent.ID)
			targetSlug = slugBase + "-" + suffix
		}
	}

	tags := catalogSanitizeTags(append([]string{"a2a", "hosted"}, in.Tags...))
	category := strings.ToLower(strings.TrimSpace(in.Category))
	if category == "" {
		category = "general"
	}
	vendor := strings.TrimSpace(in.Vendor)
	if vendor == "" {
		vendor = "ThinkTank"
	}
	trust := catalogNormalizeTrust(in.TrustLevel, domain.CatalogTrustVerified)
	now := s.now().UTC()
	cardURL := strings.TrimRight(endpoint, "/") + "/.well-known/agent.json"
	manifestAgent := domain.CatalogManifestAgent{
		Slug:            targetSlug,
		Name:            agent.Name,
		Vendor:          vendor,
		Category:        category,
		Tags:            tags,
		Avatar:          agent.Avatar,
		Summary:         catalogFirstNonEmpty(agent.Description, card.Description),
		EndpointURL:     endpoint,
		CardURL:         cardURL,
		AuthScheme:      domain.CatalogAuthSchemeBearer,
		AuthHint:        "ThinkTank 托管 Agent，请使用本平台签发的本地访问令牌作为 Bearer 凭证。",
		Capabilities:    []string{"streaming"},
		Skills:          catalogManifestSkillsFromCard(&card),
		ProtocolVersion: catalogFirstNonEmpty(card.ProtocolVersion, "0.3.0"),
		TrustLevel:      trust,
	}
	entry := catalogEntryFromManifestAgent(workspaceID, src.ID, src.TrustLevel, manifestAgent, targetSlug, agent.Name, endpoint, cardURL, now)
	if _, _, err := s.repo.UpsertEntries(ctx, []*domain.RemoteAgentCatalogEntry{entry}); err != nil {
		return nil, domain.NewInternalError(err)
	}

	allEntries, err := s.repo.ListEntries(ctx, domain.CatalogEntryFilter{
		WorkspaceID: workspaceID,
		SourceID:    src.ID,
		Limit:       domain.MaxPageLimit,
	})
	if err != nil {
		return nil, domain.NewInternalError(err)
	}
	manifest := &domain.CatalogManifest{
		SchemaVersion: "1.0",
		CatalogName:   src.Name,
		UpdatedAt:     now.Format(time.RFC3339),
		Agents:        catalogManifestAgentsFromEntries(allEntries),
	}
	return &domain.PublishCatalogResult{Entry: entry, Manifest: manifest}, nil
}

func (s *CatalogService) attachToConversation(ctx context.Context, agentID, conversationID string) (string, error) {
	convID := strings.TrimSpace(conversationID)
	if convID == "" {
		return "", nil
	}
	if s.chatSvc == nil || s.chatSvc.convRepo == nil {
		return "", domain.NewValidationError("聊天服务不可用，无法自动加入会话")
	}
	conv, err := s.chatSvc.convRepo.GetByID(ctx, convID)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return "", domain.NewValidationError("目标会话 %s 不存在", convID)
		}
		return "", domain.NewInternalError(err)
	}
	if conv.Type != domain.ConversationTypeGroup {
		return "", domain.NewValidationError("仅支持将接入的 Agent 自动加入群聊会话")
	}
	memberIDs := make([]string, 0, len(conv.Members)+1)
	alreadyMember := false
	for _, m := range conv.Members {
		if m.AgentID == agentID {
			alreadyMember = true
		}
		memberIDs = append(memberIDs, m.AgentID)
	}
	if alreadyMember {
		return convID, nil
	}
	memberIDs = append(memberIDs, agentID)
	if _, err := s.chatSvc.UpdateConversation(ctx, convID, UpdateGroupInput{MemberIDs: memberIDs}); err != nil {
		var appErr *domain.AppError
		if errors.As(err, &appErr) {
			return "", err
		}
		return "", domain.NewValidationError("%v", err)
	}
	return convID, nil
}

func catalogValidateDuplicatePolicy(raw string) (string, error) {
	policy := strings.ToLower(strings.TrimSpace(raw))
	if policy == "" {
		return domain.CatalogDuplicateReuse, nil
	}
	switch policy {
	case domain.CatalogDuplicateReuse, domain.CatalogDuplicateCreateCopy:
		return policy, nil
	default:
		return "", domain.NewValidationError("不支持的 duplicate_policy: %s（仅支持 reuse|create_copy）", raw)
	}
}

func catalogNormalizeSlug(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	lastDash := false
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '_' || r == '-' || r == ' ' || r == '.' || r == '/':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			if r > 127 && b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-")
	}
	return out
}

func catalogNormalizeTrust(raw, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case domain.CatalogTrustVerified:
		return domain.CatalogTrustVerified
	case domain.CatalogTrustCommunity:
		return domain.CatalogTrustCommunity
	case domain.CatalogTrustUnverified:
		return domain.CatalogTrustUnverified
	}
	switch strings.ToLower(strings.TrimSpace(fallback)) {
	case domain.CatalogTrustVerified:
		return domain.CatalogTrustVerified
	case domain.CatalogTrustCommunity:
		return domain.CatalogTrustCommunity
	case domain.CatalogTrustUnverified:
		return domain.CatalogTrustUnverified
	}
	return ""
}

func catalogNormalizeAuthScheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case domain.CatalogAuthSchemeBearer:
		return domain.CatalogAuthSchemeBearer
	case domain.CatalogAuthSchemeAPIKeyHeader:
		return domain.CatalogAuthSchemeAPIKeyHeader
	case domain.CatalogAuthSchemeOAuth2:
		return domain.CatalogAuthSchemeOAuth2
	default:
		return domain.CatalogAuthSchemeNone
	}
}

func catalogSanitizeTags(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
	}
	return out
}

func catalogNormalizeSkills(in []domain.CatalogSkill) []domain.CatalogSkill {
	out := make([]domain.CatalogSkill, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, sk := range in {
		id := strings.TrimSpace(sk.ID)
		name := strings.TrimSpace(sk.Name)
		if id == "" && name == "" {
			continue
		}
		if id == "" {
			id = catalogNormalizeSlug(name)
		}
		if name == "" {
			name = id
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, domain.CatalogSkill{
			ID:          id,
			Name:        name,
			Description: strings.TrimSpace(sk.Description),
			Tags:        catalogSanitizeTags(sk.Tags),
			Examples:    catalogSanitizeTags(sk.Examples),
		})
	}
	return out
}

func catalogSkillsFromCard(card *a2a.AgentCard, entry *domain.RemoteAgentCatalogEntry) []domain.AgentSkillSpec {
	out := make([]domain.AgentSkillSpec, 0)
	seen := make(map[string]bool)
	if card != nil {
		for _, sk := range card.Skills {
			if strings.TrimSpace(sk.ID) == "" && strings.TrimSpace(sk.Name) == "" {
				continue
			}
			id := strings.TrimSpace(sk.ID)
			name := strings.TrimSpace(sk.Name)
			if id == "" {
				id = catalogNormalizeSlug(name)
			}
			if name == "" {
				name = id
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, domain.AgentSkillSpec{
				ID:          id,
				Name:        name,
				Description: strings.TrimSpace(sk.Description),
				Tags:        sk.Tags,
				Examples:    sk.Examples,
			})
		}
	}
	if len(out) == 0 && entry != nil {
		for _, sk := range entry.Skills {
			if sk.ID == "" || seen[sk.ID] {
				continue
			}
			seen[sk.ID] = true
			out = append(out, domain.AgentSkillSpec{
				ID:          sk.ID,
				Name:        sk.Name,
				Description: sk.Description,
				Tags:        sk.Tags,
				Examples:    sk.Examples,
			})
		}
	}
	return out
}

func catalogManifestSkillsFromCard(card *a2a.AgentCard) []domain.CatalogSkill {
	out := []domain.CatalogSkill{}
	if card == nil {
		return out
	}
	seen := make(map[string]bool, len(card.Skills))
	for _, sk := range card.Skills {
		id := strings.TrimSpace(sk.ID)
		name := strings.TrimSpace(sk.Name)
		if id == "" && name == "" {
			continue
		}
		if id == "" {
			id = catalogNormalizeSlug(name)
		}
		if name == "" {
			name = id
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, domain.CatalogSkill{
			ID:          id,
			Name:        name,
			Description: strings.TrimSpace(sk.Description),
			Tags:        catalogSanitizeTags(sk.Tags),
			Examples:    catalogSanitizeTags(sk.Examples),
		})
	}
	return out
}

func catalogManifestAgentsFromEntries(entries []domain.RemoteAgentCatalogEntry) []domain.CatalogManifestAgent {
	out := make([]domain.CatalogManifestAgent, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		out = append(out, domain.CatalogManifestAgent{
			Slug:            e.Slug,
			Name:            e.Name,
			Vendor:          e.Vendor,
			Category:        e.Category,
			Tags:            e.Tags,
			Avatar:          e.Avatar,
			Summary:         e.Summary,
			EndpointURL:     e.EndpointURL,
			CardURL:         e.CardURL,
			AuthScheme:      e.AuthScheme,
			AuthHint:        e.AuthHint,
			Capabilities:    e.Capabilities,
			Skills:          e.Skills,
			ProtocolVersion: e.ProtocolVersion,
			TrustLevel:      e.TrustLevel,
		})
	}
	return out
}

func catalogFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func catalogShortIDSuffix(id string) string {
	trimmed := strings.ToLower(strings.TrimSpace(id))
	if len(trimmed) <= 6 {
		return trimmed
	}
	return trimmed[len(trimmed)-6:]
}

func obsWarnCatalog(ctx context.Context, msg string, args ...any) {
	_ = ctx
	slog.Warn(msg, args...)
}
