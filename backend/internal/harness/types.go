package harness

import (
	"context"
	"io"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/cloudwego/eino/schema"
)

// ToolGroup categorizes laptop operation and A2A orchestration capabilities.
type ToolGroup string

const (
	ToolGroupShell       ToolGroup = "shell"
	ToolGroupFilesystem  ToolGroup = "filesystem"
	ToolGroupMacOS       ToolGroup = "macos"
	ToolGroupGUI         ToolGroup = "gui"
	ToolGroupA2A         ToolGroup = "a2a"
	ToolGroupQA          ToolGroup = "qa"
	ToolGroupMaintenance ToolGroup = "maintenance"
	ToolGroupSkills      ToolGroup = "skills"
)

// RiskLevel drives tiered safety confirmation decisions.
type RiskLevel string

const (
	RiskRead     RiskLevel = "read"
	RiskWrite    RiskLevel = "write"
	RiskExec     RiskLevel = "exec"
	RiskGUI      RiskLevel = "gui"
	RiskCritical RiskLevel = "critical"
)

// AttachmentSaver allows tools (e.g. take_screenshot) to persist output files as chat attachments.
type AttachmentSaver func(ctx context.Context, fileName, mimeType string, r io.Reader) (*domain.Attachment, error)

// A2AInvokeResult holds the outcome of delegating a sub-task to another A2A agent.
type A2AInvokeResult struct {
	AgentID      string             `json:"agent_id"`
	AgentName    string             `json:"agent_name"`
	TaskID       string             `json:"task_id,omitempty"`
	Status       string             `json:"status"`
	Response     string             `json:"response"`
	Error        string             `json:"error,omitempty"`
	DurationMS   int64              `json:"duration_ms"`
	Findings     []domain.QAFinding `json:"findings,omitempty"`
	Observed5xx  int                `json:"observed_5xx,omitempty"`
	ObservedHTTP int                `json:"observed_http,omitempty"`
}

// A2AConformanceCheckItem represents a single check inside an A2A protocol conformance report.
type A2AConformanceCheckItem struct {
	Category string         `json:"category"` // agent_card | state_machine | sse_disconnect
	Name     string         `json:"name"`
	Passed   bool           `json:"passed"`
	Detail   string         `json:"detail"`
	Evidence map[string]any `json:"evidence,omitempty"`
}

// A2AConformanceReport summarizes Agent Card, state machine, and SSE disconnect checks.
type A2AConformanceReport struct {
	TargetURL       string                    `json:"target_url"`
	AgentName       string                    `json:"agent_name,omitempty"`
	ProtocolVersion string                    `json:"protocol_version,omitempty"`
	PassedCount     int                       `json:"passed_count"`
	FailedCount     int                       `json:"failed_count"`
	OverallPass     bool                      `json:"overall_pass"`
	Checks          []A2AConformanceCheckItem `json:"checks"`
	DurationMS      int64                     `json:"duration_ms"`
}

// QAPlanTaskInput specifies one specialist task inside a staged QA plan.
type QAPlanTaskInput struct {
	Agent string `json:"agent"`
	Task  string `json:"task"`
	Skill string `json:"skill,omitempty"`
}

// QAPlanStageInput defines an optional explicit stage when the orchestrator specifies custom stages.
type QAPlanStageInput struct {
	Name  string             `json:"name"`
	Kind  domain.QAStageKind `json:"kind"` // analysis | readonly_light | intrusive_heavy
	Mode  string             `json:"mode"` // parallel | sequential
	Tasks []QAPlanTaskInput  `json:"tasks"`
}

// StagedQAPlanRequest drives staged execution, tenant sandbox allocation, scope enforcement,
// evidence verification, and 5xx circuit breaking.
type StagedQAPlanRequest struct {
	ConversationID  string             `json:"conversation_id,omitempty"`
	MessageID       string             `json:"message_id,omitempty"`
	TaskRunID       string             `json:"task_run_id,omitempty"`
	CallerAgentID   string             `json:"caller_agent_id,omitempty"`
	DelegationDepth int                `json:"delegation_depth,omitempty"`
	WorkingDir      string             `json:"working_dir,omitempty"`
	TargetURL       string             `json:"target_url"`
	ProbeURL        string             `json:"probe_url,omitempty"`
	ScopeDomains    []string           `json:"scope_domains,omitempty"`
	ScopeCIDRs      []string           `json:"scope_cidrs,omitempty"`
	Max5xxRate      *float64           `json:"max_5xx_rate,omitempty"`
	Max5xxCount     *int               `json:"max_5xx_count,omitempty"`
	Tasks           []QAPlanTaskInput  `json:"tasks,omitempty"`
	Stages          []QAPlanStageInput `json:"stages,omitempty"`
}

// A2ABridge connects the "a2a" harness tool group to the platform's Agent registry, A2A client, and QA Orchestrator.
type A2ABridge interface {
	ListAgents(ctx context.Context) ([]domain.Agent, error)
	FindAgent(ctx context.Context, idOrName string) (*domain.Agent, error)
	FetchAgentCard(ctx context.Context, idOrName, endpointURL, authHeader string) (string, error)
	InvokeAgent(ctx context.Context, target *domain.Agent, prompt string, metadata map[string]any, onSubEvent func(ev ToolEvent), onFinding func(f domain.QAFinding)) (*A2AInvokeResult, error)
	CheckConformance(ctx context.Context, targetURL, authHeader, probeMessage string) (*A2AConformanceReport, error)
	RunStagedQAPlan(ctx context.Context, req StagedQAPlanRequest, onSubEvent func(ev ToolEvent), onFinding func(f domain.QAFinding), onGovernanceEvent func(data map[string]any)) (*domain.QARunRecord, error)
	GetGuardrailPolicy(ctx context.Context) domain.QAGuardrailPolicy
	ValidateScopeURL(ctx context.Context, rawURL string) error
	RecordRunHTTPStatus(runID string, statusCode int, source string)
}

// SandboxCleanupResult holds a structured inspection or cleanup summary from the sandbox cleaner bridge.
type SandboxCleanupResult struct {
	Summary string         `json:"summary"`
	Data    map[string]any `json:"data,omitempty"`
}

// SandboxCleaner connects maintenance harness tools to StorageGCService safely.
type SandboxCleaner interface {
	InspectSandboxCache(ctx context.Context) (SandboxCleanupResult, error)
	CleanSandboxCache(ctx context.Context, maxAgeHours int, forceAll bool, includeOrphanTemp bool, includeUnboundAttachments bool) (SandboxCleanupResult, error)
}

// SkillProvider supplies progressive-disclosure global skill prompts and authorized read-only skill access.
type SkillProvider interface {
	BuildProgressivePrompt(ctx context.Context, enabledSkillIDs []string) string
	ReadSkill(ctx context.Context, allowedSkillIDs []string, skillName string) (content string, dirPath string, files []string, err error)
	ReadSkillFile(ctx context.Context, allowedSkillIDs []string, skillName, relPath string, startLine, endLine int) (string, error)
}

// ExecContext supplies per-invocation configuration and services to tools.
type ExecContext struct {
	ConversationID         string
	MessageID              string
	AgentID                string
	AgentName              string
	TaskRunID              string
	WorkingDir             string
	ConversationWorkingDir string
	CommandTimeoutS        int
	DelegationDepth        int
	ImplicitPrep           bool
	TestContext            *domain.TestContext
	EnvVars                map[string]string
	SaveAttachment         AttachmentSaver
	A2A                    A2ABridge
	SandboxCleaner         SandboxCleaner
	Skills                 SkillProvider
	EnabledGlobalSkills    []string
	NotifyToolEvent        func(ev ToolEvent)
	EmitFinding            func(f domain.QAFinding)
	EmitGovernance         func(data map[string]any)
	OnHTTPStatus           func(statusCode int, source string)
	ExecutedTools          func() []domain.ToolExecution
}

// ToolResult holds the structured result of a single tool invocation.
type ToolResult struct {
	Output            string         `json:"output"`
	IsError           bool           `json:"is_error,omitempty"`
	ImageAttachmentID string         `json:"image_attachment_id,omitempty"`
	ImageBase64       string         `json:"-"`
	ImageMimeType     string         `json:"-"`
	Meta              map[string]any `json:"meta,omitempty"`
}

// ToolSpec defines a single laptop-operation tool exposed to the LLM.
type ToolSpec struct {
	Name        string
	DisplayName string
	Group       ToolGroup
	BaseRisk    RiskLevel
	Description string
	Params      map[string]*schema.ParameterInfo
	Summarize   func(argsJSON string) string
	Execute     func(ctx context.Context, argsJSON string, execCtx ExecContext) (*ToolResult, error)
}

// ToEinoToolInfo converts a ToolSpec into Eino's schema.ToolInfo.
func (t *ToolSpec) ToEinoToolInfo() *schema.ToolInfo {
	var paramsOneOf *schema.ParamsOneOf
	if len(t.Params) > 0 {
		paramsOneOf = schema.NewParamsOneOfByParams(t.Params)
	}
	return &schema.ToolInfo{
		Name:        t.Name,
		Desc:        t.Description,
		ParamsOneOf: paramsOneOf,
	}
}

// ToolCatalogItem is a serializable summary returned by GET /api/v1/harness/status.
type ToolCatalogItem struct {
	Name        string    `json:"name"`
	DisplayName string    `json:"display_name"`
	Group       ToolGroup `json:"group"`
	BaseRisk    RiskLevel `json:"base_risk"`
	Description string    `json:"description"`
}

// PermissionStatus captures live macOS privacy permissions and main display metrics.
type PermissionStatus struct {
	Platform        string  `json:"platform"`
	Accessibility   bool    `json:"accessibility"`
	ScreenRecording bool    `json:"screen_recording"`
	ScreenWidth     int     `json:"screen_width"`
	ScreenHeight    int     `json:"screen_height"`
	ScaleFactor     float64 `json:"scale_factor"`
}

// ToolEvent is emitted live via A2A DataPart -> WebSocket and persisted inside Message.PartsJSON.
type ToolEvent struct {
	Kind          string `json:"kind"`       // always "harness_event"
	EventType     string `json:"event_type"` // tool_approval_required | tool_start | tool_result
	ExecutionID   string `json:"execution_id"`
	ApprovalID    string `json:"approval_id,omitempty"`
	ToolCallID    string `json:"tool_call_id"`
	StepIndex     int    `json:"step_index"`
	ToolName      string `json:"tool_name"`
	DisplayName   string `json:"display_name"`
	ToolGroup     string `json:"tool_group"`
	RiskLevel     string `json:"risk_level"`
	Summary       string `json:"summary"`
	ArgumentsJSON string `json:"arguments_json"`
	Status        string `json:"status"` // awaiting_approval | running | completed | failed | rejected | blocked | canceled
	Output        string `json:"output,omitempty"`
	Error         string `json:"error,omitempty"`
	AttachmentID  string `json:"attachment_id,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
}

// ToMap encodes a ToolEvent into a map suitable for a2a.DataPart.
func (e ToolEvent) ToMap() map[string]any {
	m := map[string]any{
		"kind":           "harness_event",
		"event_type":     e.EventType,
		"execution_id":   e.ExecutionID,
		"tool_call_id":   e.ToolCallID,
		"step_index":     e.StepIndex,
		"tool_name":      e.ToolName,
		"display_name":   e.DisplayName,
		"tool_group":     e.ToolGroup,
		"risk_level":     e.RiskLevel,
		"summary":        e.Summary,
		"arguments_json": e.ArgumentsJSON,
		"status":         e.Status,
	}
	if e.ApprovalID != "" {
		m["approval_id"] = e.ApprovalID
	}
	if e.Output != "" {
		m["output"] = e.Output
	}
	if e.Error != "" {
		m["error"] = e.Error
	}
	if e.AttachmentID != "" {
		m["attachment_id"] = e.AttachmentID
	}
	if e.DurationMS > 0 {
		m["duration_ms"] = e.DurationMS
	}
	return m
}
