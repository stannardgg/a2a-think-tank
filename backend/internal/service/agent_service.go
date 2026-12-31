package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2aproject/a2a-go/a2a"
)

// CreateAgentInput defines parameters for creating a hosted or remote agent.
type CreateAgentInput struct {
	Type          domain.AgentType        `json:"type"`
	Role          domain.AgentRole        `json:"role,omitempty"`
	PresetKey     string                  `json:"preset_key,omitempty"`
	Name          string                  `json:"name"`
	Avatar        string                  `json:"avatar"`
	Description   string                  `json:"description"`
	SystemPrompt  string                  `json:"system_prompt"`
	ModelProvider string                  `json:"model_provider"`
	ModelBaseURL  string                  `json:"model_base_url"`
	ModelAPIKey   string                  `json:"model_api_key"`
	ModelName     string                  `json:"model_name"`
	ModelParams   string                  `json:"model_params"`
	HarnessConfig *domain.HarnessConfig   `json:"harness_config,omitempty"`
	Skills        []domain.AgentSkillSpec `json:"skills,omitempty"`
	GlobalSkills  []string                `json:"global_skills,omitempty"`
	EndpointURL   string                  `json:"endpoint_url"`
	AuthHeader    string                  `json:"auth_header"`
	InputModes    []string                `json:"input_modes"`
	// CatalogEntryID links the created agent back to the catalog entry it was installed from.
	CatalogEntryID string `json:"catalog_entry_id,omitempty"`
}

// UpdateAgentInput defines editable fields for an agent.
type UpdateAgentInput struct {
	Name             *string                  `json:"name"`
	Role             *domain.AgentRole        `json:"role"`
	Avatar           *string                  `json:"avatar"`
	Description      *string                  `json:"description"`
	SystemPrompt     *string                  `json:"system_prompt"`
	ModelProvider    *string                  `json:"model_provider"`
	ModelBaseURL     *string                  `json:"model_base_url"`
	ModelAPIKey      *string                  `json:"model_api_key"`
	ClearModelAPIKey *bool                    `json:"clear_model_api_key"`
	ModelName        *string                  `json:"model_name"`
	ModelParams      *string                  `json:"model_params"`
	HarnessConfig    *domain.HarnessConfig    `json:"harness_config,omitempty"`
	Skills           *[]domain.AgentSkillSpec `json:"skills,omitempty"`
	GlobalSkills     *[]string                `json:"global_skills,omitempty"`
	AuthHeader       *string                  `json:"auth_header"`
	Status           *domain.AgentStatus      `json:"status"`
	InputModes       []string                 `json:"input_modes"`
}

// DiscoverResult returns parsed metadata from a remote A2A AgentCard.
type DiscoverResult struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	EndpointURL   string   `json:"endpoint_url"`
	Streaming     bool     `json:"streaming"`
	InputModes    []string `json:"input_modes"`
	OutputModes   []string `json:"output_modes"`
	AgentCardJSON string   `json:"agent_card_json"`
}

// AgentService manages Agent CRUD, remote A2A discovery, and AgentCard generation.
type AgentService struct {
	repo           domain.AgentRepository
	baseURLFn      func() string
	a2aClient      domain.A2AClient
	secrets        *security.SecretBox
	localAuthToken string
}

// SetLocalAuthToken configures the loopback auth token attached automatically when calling hosted agents.
func (s *AgentService) SetLocalAuthToken(token string) {
	s.localAuthToken = strings.TrimSpace(token)
}

func NewAgentService(repo domain.AgentRepository, baseURLFn func() string, a2aClient domain.A2AClient, secrets *security.SecretBox) *AgentService {
	return &AgentService{
		repo:      repo,
		baseURLFn: baseURLFn,
		a2aClient: a2aClient,
		secrets:   secrets,
	}
}

// DiscoverRemote validates and probes a remote A2A URL for its Agent Card.
func (s *AgentService) DiscoverRemote(ctx context.Context, rawURL, authHeader string) (*DiscoverResult, error) {
	if err := security.ValidateRemoteURL(rawURL); err != nil {
		return nil, err
	}
	if s.a2aClient == nil {
		return nil, domain.NewInternalError(fmt.Errorf("a2a client not initialized"))
	}
	card, rawJSON, err := s.a2aClient.DiscoverCard(ctx, rawURL, authHeader)
	if err != nil {
		return nil, domain.NewValidationError("探测远程 Agent Card 失败: %v", err)
	}
	endpoint := strings.TrimSpace(card.URL)
	if endpoint != "" {
		if err := security.ValidateRemoteURL(endpoint); err != nil {
			return nil, domain.NewValidationError("Agent Card 声明的端点 URL 不安全: %v", err)
		}
	} else {
		endpoint = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	}
	return &DiscoverResult{
		Name:          card.Name,
		Description:   card.Description,
		EndpointURL:   endpoint,
		Streaming:     card.Capabilities.Streaming,
		InputModes:    card.DefaultInputModes,
		OutputModes:   card.DefaultOutputModes,
		AgentCardJSON: rawJSON,
	}, nil
}

// DecryptAuthHeader returns the plaintext Authorization header for a remote agent.
// Hosted agents (served on the loopback A2A endpoint) receive the local auth token automatically.
func (s *AgentService) DecryptAuthHeader(agent *domain.Agent) string {
	if agent == nil {
		return ""
	}
	if agent.AuthConfigEncrypted == "" || s.secrets == nil {
		if agent.Type == domain.AgentTypeHosted && s.localAuthToken != "" {
			return "Bearer " + s.localAuthToken
		}
		return ""
	}
	plain, err := s.secrets.Decrypt(agent.AuthConfigEncrypted)
	if err != nil {
		return ""
	}
	return plain
}

// DecryptModelAPIKey returns the plaintext per-agent LLM API key for a hosted agent.
func (s *AgentService) DecryptModelAPIKey(agent *domain.Agent) string {
	if agent == nil || agent.ModelAPIKeyEncrypted == "" || s.secrets == nil {
		return ""
	}
	plain, err := s.secrets.Decrypt(agent.ModelAPIKeyEncrypted)
	if err != nil {
		return ""
	}
	return plain
}

func (s *AgentService) hydrateAgent(agent *domain.Agent) {
	if agent == nil {
		return
	}
	if agent.Role == "" {
		agent.Role = domain.AgentRoleSpecialist
	}
	if agent.Type == domain.AgentTypeHosted {
		agent.EndpointURL = s.hostedEndpointURL(agent.ID)
	}
	agent.HasModelAPIKey = agent.ModelAPIKeyEncrypted != ""
	if strings.TrimSpace(agent.HarnessConfigJSON) != "" {
		var hc domain.HarnessConfig
		if err := json.Unmarshal([]byte(agent.HarnessConfigJSON), &hc); err == nil {
			norm := hc.Normalize()
			agent.HarnessConfig = &norm
		}
	}
	if strings.TrimSpace(agent.SkillsJSON) != "" {
		var skills []domain.AgentSkillSpec
		if err := json.Unmarshal([]byte(agent.SkillsJSON), &skills); err == nil && len(skills) > 0 {
			agent.Skills = skills
		}
	} else if strings.TrimSpace(agent.AgentCardJSON) != "" {
		var card a2a.AgentCard
		if err := json.Unmarshal([]byte(agent.AgentCardJSON), &card); err == nil && len(card.Skills) > 0 {
			derived := make([]domain.AgentSkillSpec, 0, len(card.Skills))
			for _, sk := range card.Skills {
				if strings.HasSuffix(sk.ID, "_chat") && len(card.Skills) == 1 {
					continue
				}
				derived = append(derived, domain.AgentSkillSpec{
					ID:          sk.ID,
					Name:        sk.Name,
					Description: sk.Description,
					Tags:        sk.Tags,
					Examples:    sk.Examples,
				})
			}
			if len(derived) > 0 {
				agent.Skills = derived
			}
		}
	}
	if strings.TrimSpace(agent.GlobalSkillsJSON) != "" {
		var gs []string
		if err := json.Unmarshal([]byte(agent.GlobalSkillsJSON), &gs); err == nil {
			clean := sanitizeGlobalSkills(gs)
			if len(clean) > 0 {
				agent.GlobalSkills = clean
			}
		}
	}
}

// RefreshRemoteCard re-fetches a remote agent's AgentCard and updates status.
func (s *AgentService) RefreshRemoteCard(ctx context.Context, id string) (*domain.Agent, error) {
	agent, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if agent.Type != domain.AgentTypeRemote {
		return agent, nil
	}
	authHeader := s.DecryptAuthHeader(agent)
	res, err := s.DiscoverRemote(ctx, agent.EndpointURL, authHeader)
	if err != nil {
		agent.Status = domain.AgentStatusUnreachable
		if updateErr := s.repo.Update(ctx, agent); updateErr != nil {
			obs.Logger(ctx).Error("persist unreachable agent status failed", "error", updateErr)
		}
		return nil, err
	}
	agent.AgentCardJSON = res.AgentCardJSON
	if res.EndpointURL != "" {
		agent.EndpointURL = res.EndpointURL
	}
	agent.Status = domain.AgentStatusActive
	if err := s.repo.Update(ctx, agent); err != nil {
		return nil, err
	}
	return agent, nil
}

func (s *AgentService) Create(ctx context.Context, in CreateAgentInput) (*domain.Agent, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, domain.NewValidationError("agent name is required")
	}
	agentType := in.Type
	if agentType == "" {
		agentType = domain.AgentTypeHosted
	}

	id := domain.NewID("agent_")
	avatar := strings.TrimSpace(in.Avatar)
	if avatar == "" {
		avatar = "brain.head.profile"
	}

	role := in.Role
	if role != domain.AgentRoleOrchestrator {
		role = domain.AgentRoleSpecialist
	}

	agent := &domain.Agent{
		ID:             id,
		Type:           agentType,
		Role:           role,
		PresetKey:      strings.TrimSpace(in.PresetKey),
		Name:           name,
		Avatar:         avatar,
		Description:    strings.TrimSpace(in.Description),
		SystemPrompt:   in.SystemPrompt,
		ModelProvider:  strings.TrimSpace(in.ModelProvider),
		ModelBaseURL:   strings.TrimSpace(in.ModelBaseURL),
		ModelName:      strings.TrimSpace(in.ModelName),
		ModelParams:    in.ModelParams,
		EndpointURL:    strings.TrimSpace(in.EndpointURL),
		CatalogEntryID: strings.TrimSpace(in.CatalogEntryID),
		Status:         domain.AgentStatusActive,
	}

	if len(in.Skills) > 0 {
		cleanSkills := sanitizeSkills(in.Skills)
		if len(cleanSkills) > 0 {
			if b, err := json.Marshal(cleanSkills); err == nil {
				agent.SkillsJSON = string(b)
				agent.Skills = cleanSkills
			}
		}
	}
	if len(in.GlobalSkills) > 0 {
		cleanGS := sanitizeGlobalSkills(in.GlobalSkills)
		if len(cleanGS) > 0 {
			if b, err := json.Marshal(cleanGS); err == nil {
				agent.GlobalSkillsJSON = string(b)
				agent.GlobalSkills = cleanGS
			}
		}
	}

	if agent.Type == domain.AgentTypeHosted {
		if in.HarnessConfig != nil {
			norm := in.HarnessConfig.Normalize()
			if b, err := json.Marshal(norm); err == nil {
				agent.HarnessConfigJSON = string(b)
				agent.HarnessConfig = &norm
			}
		}
		if strings.TrimSpace(in.ModelAPIKey) != "" && s.secrets != nil {
			enc, err := s.secrets.Encrypt(strings.TrimSpace(in.ModelAPIKey))
			if err != nil {
				return nil, domain.NewInternalError(fmt.Errorf("encrypt model api key: %w", err))
			}
			agent.ModelAPIKeyEncrypted = enc
		}
		agent.EndpointURL = s.hostedEndpointURL(agent.ID)
		card := s.BuildHostedCard(agent, in.InputModes)
		cardBytes, err := json.Marshal(card)
		if err != nil {
			return nil, domain.NewInternalError(fmt.Errorf("marshal agent card: %w", err))
		}
		agent.AgentCardJSON = string(cardBytes)
	} else if agent.Type == domain.AgentTypeRemote {
		if err := security.ValidateRemoteURL(agent.EndpointURL); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.AuthHeader) != "" && s.secrets != nil {
			enc, err := s.secrets.Encrypt(strings.TrimSpace(in.AuthHeader))
			if err != nil {
				return nil, domain.NewInternalError(fmt.Errorf("encrypt auth header: %w", err))
			}
			agent.AuthConfigEncrypted = enc
		}
		// Best-effort discovery to populate AgentCardJSON & canonical URL on creation.
		if res, err := s.DiscoverRemote(ctx, agent.EndpointURL, in.AuthHeader); err == nil {
			agent.AgentCardJSON = res.AgentCardJSON
			if res.EndpointURL != "" {
				agent.EndpointURL = res.EndpointURL
			}
			if agent.Description == "" {
				agent.Description = res.Description
			}
		}
	}

	if err := s.repo.Create(ctx, agent); err != nil {
		return nil, err
	}
	s.hydrateAgent(agent)
	return agent, nil
}

func (s *AgentService) GetByID(ctx context.Context, id string) (*domain.Agent, error) {
	agent, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	s.hydrateAgent(agent)
	return agent, nil
}

// GetByIDs batch-loads agents by ID, returning a map keyed by agent ID. Missing IDs are omitted.
func (s *AgentService) GetByIDs(ctx context.Context, ids []string) (map[string]*domain.Agent, error) {
	unique := dedupeStrings(ids)
	out := make(map[string]*domain.Agent, len(unique))
	if len(unique) == 0 {
		return out, nil
	}
	rows, err := s.repo.GetByIDs(ctx, unique)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		a := rows[i]
		s.hydrateAgent(&a)
		out[a.ID] = &a
	}
	return out, nil
}

func (s *AgentService) List(ctx context.Context, agentType *domain.AgentType, status *domain.AgentStatus) ([]domain.Agent, error) {
	agents, err := s.repo.List(ctx, agentType, status)
	if err != nil {
		return nil, err
	}
	for i := range agents {
		s.hydrateAgent(&agents[i])
	}
	return agents, nil
}

func (s *AgentService) Update(ctx context.Context, id string, in UpdateAgentInput) (*domain.Agent, error) {
	agent, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		agent.Name = strings.TrimSpace(*in.Name)
	}
	if in.Role != nil && (*in.Role == domain.AgentRoleOrchestrator || *in.Role == domain.AgentRoleSpecialist) {
		agent.Role = *in.Role
	}
	if in.Avatar != nil {
		agent.Avatar = strings.TrimSpace(*in.Avatar)
	}
	if in.Description != nil {
		agent.Description = strings.TrimSpace(*in.Description)
	}
	if in.Status != nil && *in.Status != "" {
		agent.Status = *in.Status
	}
	if in.Skills != nil {
		cleanSkills := sanitizeSkills(*in.Skills)
		if len(cleanSkills) > 0 {
			if b, err := json.Marshal(cleanSkills); err == nil {
				agent.SkillsJSON = string(b)
				agent.Skills = cleanSkills
			}
		} else {
			agent.SkillsJSON = ""
			agent.Skills = nil
		}
	}
	if in.GlobalSkills != nil {
		cleanGS := sanitizeGlobalSkills(*in.GlobalSkills)
		if len(cleanGS) > 0 {
			if b, err := json.Marshal(cleanGS); err == nil {
				agent.GlobalSkillsJSON = string(b)
				agent.GlobalSkills = cleanGS
			}
		} else {
			agent.GlobalSkillsJSON = ""
			agent.GlobalSkills = nil
		}
	}

	if agent.Type == domain.AgentTypeHosted {
		if in.SystemPrompt != nil {
			agent.SystemPrompt = *in.SystemPrompt
		}
		if in.ModelProvider != nil {
			agent.ModelProvider = strings.TrimSpace(*in.ModelProvider)
		}
		if in.ModelBaseURL != nil {
			agent.ModelBaseURL = strings.TrimSpace(*in.ModelBaseURL)
		}
		if in.ClearModelAPIKey != nil && *in.ClearModelAPIKey {
			agent.ModelAPIKeyEncrypted = ""
		} else if in.ModelAPIKey != nil && strings.TrimSpace(*in.ModelAPIKey) != "" && s.secrets != nil {
			enc, err := s.secrets.Encrypt(strings.TrimSpace(*in.ModelAPIKey))
			if err != nil {
				return nil, domain.NewInternalError(fmt.Errorf("encrypt model api key: %w", err))
			}
			agent.ModelAPIKeyEncrypted = enc
		}
		if in.ModelName != nil {
			agent.ModelName = strings.TrimSpace(*in.ModelName)
		}
		if in.ModelParams != nil {
			agent.ModelParams = *in.ModelParams
		}
		if in.HarnessConfig != nil {
			norm := in.HarnessConfig.Normalize()
			if b, err := json.Marshal(norm); err == nil {
				agent.HarnessConfigJSON = string(b)
				agent.HarnessConfig = &norm
			}
		}
		agent.EndpointURL = s.hostedEndpointURL(agent.ID)
		card := s.BuildHostedCard(agent, in.InputModes)
		if cardBytes, err := json.Marshal(card); err == nil {
			agent.AgentCardJSON = string(cardBytes)
		}
	}

	if agent.Type == domain.AgentTypeRemote && in.AuthHeader != nil && strings.TrimSpace(*in.AuthHeader) != "" && s.secrets != nil {
		if enc, err := s.secrets.Encrypt(strings.TrimSpace(*in.AuthHeader)); err == nil {
			agent.AuthConfigEncrypted = enc
		}
	}

	if err := s.repo.Update(ctx, agent); err != nil {
		return nil, err
	}
	s.hydrateAgent(agent)
	return agent, nil
}

func (s *AgentService) Delete(ctx context.Context, id string) error {
	return s.repo.SoftDelete(ctx, id)
}

// BuildHostedCard constructs a standard A2A AgentCard for a platform-hosted agent.
func (s *AgentService) BuildHostedCard(agent *domain.Agent, inputModes []string) *a2a.AgentCard {
	if len(inputModes) == 0 && agent.AgentCardJSON != "" {
		var existing a2a.AgentCard
		if err := json.Unmarshal([]byte(agent.AgentCardJSON), &existing); err == nil && len(existing.DefaultInputModes) > 0 {
			inputModes = existing.DefaultInputModes
		}
	}
	if len(inputModes) == 0 {
		inputModes = []string{"text/plain"}
	}
	desc := agent.Description
	if desc == "" {
		desc = "A2A ThinkTank hosted specialist agent"
	}
	tags := []string{"think-tank", "hosted"}
	if agent.Role == domain.AgentRoleOrchestrator {
		tags = append(tags, "orchestrator")
	}
	if agent.PresetKey != "" {
		tags = append(tags, "preset:"+agent.PresetKey)
	}
	if agent.HarnessConfig != nil && agent.HarnessConfig.Enabled {
		tags = append(tags, "harness", "macos-control")
		for _, g := range agent.HarnessConfig.ToolGroups {
			tags = append(tags, "tool:"+g)
		}
	}

	declaredSkills := agent.Skills
	if len(declaredSkills) == 0 && strings.TrimSpace(agent.SkillsJSON) != "" {
		_ = json.Unmarshal([]byte(agent.SkillsJSON), &declaredSkills)
	}

	var cardSkills []a2a.AgentSkill
	if len(declaredSkills) > 0 {
		cardSkills = make([]a2a.AgentSkill, 0, len(declaredSkills))
		for _, sk := range declaredSkills {
			skillTags := append([]string{}, sk.Tags...)
			if len(skillTags) == 0 {
				skillTags = tags
			}
			cardSkills = append(cardSkills, a2a.AgentSkill{
				ID:          sk.ID,
				Name:        sk.Name,
				Description: sk.Description,
				Tags:        skillTags,
				Examples:    sk.Examples,
			})
		}
	} else {
		cardSkills = []a2a.AgentSkill{
			{
				ID:          agent.ID + "_chat",
				Name:        agent.Name,
				Description: desc,
				Tags:        tags,
			},
		}
	}

	return &a2a.AgentCard{
		Name:               agent.Name,
		Description:        desc,
		URL:                s.hostedEndpointURL(agent.ID),
		Version:            "1.0.0",
		ProtocolVersion:    "0.3.0",
		PreferredTransport: a2a.TransportProtocolJSONRPC,
		Capabilities: a2a.AgentCapabilities{
			Streaming: true,
		},
		DefaultInputModes:  inputModes,
		DefaultOutputModes: []string{"text/plain"},
		Skills:             cardSkills,
	}
}

// FindByIDOrName looks up an agent by exact ID, PresetKey, exact name, or case-insensitive substring match.
func (s *AgentService) FindByIDOrName(ctx context.Context, query string) (*domain.Agent, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, repository.ErrNotFound
	}
	if ag, err := s.GetByID(ctx, q); err == nil {
		return ag, nil
	}
	all, err := s.List(ctx, nil, nil)
	if err != nil {
		return nil, err
	}
	qLower := strings.ToLower(q)
	for i := range all {
		if strings.EqualFold(all[i].PresetKey, q) || strings.EqualFold(all[i].Name, q) {
			return &all[i], nil
		}
	}
	for i := range all {
		if strings.Contains(strings.ToLower(all[i].Name), qLower) {
			return &all[i], nil
		}
	}
	return nil, repository.ErrNotFound
}

func sanitizeSkills(in []domain.AgentSkillSpec) []domain.AgentSkillSpec {
	out := make([]domain.AgentSkillSpec, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, sk := range in {
		id := strings.TrimSpace(sk.ID)
		name := strings.TrimSpace(sk.Name)
		if id == "" && name == "" {
			continue
		}
		if id == "" {
			id = strings.ToLower(strings.ReplaceAll(name, " ", "_"))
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
	return out
}

func sanitizeGlobalSkills(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, id)
	}
	return out
}

// CreateMacOperatorPreset creates a ready-to-use hosted Agent configured with full macOS Harness capabilities.
func (s *AgentService) CreateMacOperatorPreset(ctx context.Context) (*domain.Agent, error) {
	baseName := "Mac 操作助手"
	name := baseName
	if existing, err := s.repo.List(ctx, nil, nil); err == nil {
		taken := map[string]bool{}
		for _, a := range existing {
			taken[a.Name] = true
		}
		for i := 2; taken[name]; i++ {
			name = fmt.Sprintf("%s %d", baseName, i)
		}
	}

	hc := domain.DefaultHarnessConfig()
	hc.Enabled = true
	return s.Create(ctx, CreateAgentInput{
		Type:        domain.AgentTypeHosted,
		Name:        name,
		Avatar:      "laptopcomputer",
		Description: "全能 macOS 笔记本操作专家：终端 Shell、本地文件、应用/AppleScript 自动化与截屏键鼠控制",
		SystemPrompt: `你是用户的专属 macOS 笔记本电脑智能操作助手，运行在 Agent Harness 环境中，拥有终端命令、本地文件读写、macOS 应用/AppleScript 控制以及截屏与键鼠 GUI 控制能力。
请用清晰、专业的中文与用户沟通：
1. 接到任务后先快速拆解计划，优先选用高效、准确、可复现的工具（终端/文件/AppleScript 优先于 GUI 点击）。
2. 执行可能修改系统或文件的操作前，向用户简明说明原因并等待确认。
3. 操作完成后，主动核查结果并以结构化方式向用户汇报。`,
		HarnessConfig: &hc,
		InputModes:    []string{"text/plain", "image/*", "text/*", "application/pdf", "application/json"},
	})
}

func (s *AgentService) hostedEndpointURL(agentID string) string {
	base := ""
	if s.baseURLFn != nil {
		base = strings.TrimRight(s.baseURLFn(), "/")
	}
	return fmt.Sprintf("%s/a2a/agents/%s", base, agentID)
}
