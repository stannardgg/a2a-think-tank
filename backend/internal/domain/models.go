package domain

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	// MessageSearchIndexVersion is bumped whenever the search_text extraction / FTS indexing
	// pipeline changes; messages below this version are reindexed once at startup.
	MessageSearchIndexVersion = 1
	// MaxPageLimit caps all paginated list queries to prevent unbounded scans / DoS amplification.
	MaxPageLimit = 200
	// MaxMessageTextRunes caps user message text length (in Unicode characters).
	// Raised from 32000 to 200000 so 300K-token context windows can accept long prompts;
	// 200k CJK runes ≈ 600KB UTF-8, well within defaultJSONBodyLimit (8 MiB).
	MaxMessageTextRunes = 200000

	// Context budget constants (token-based, unified with llm.EstimateTextTokens).
	DefaultContextMaxTokens = 300000
	MinContextMaxTokens     = 16000
	MaxContextMaxTokens     = 2000000

	// DefaultAgentWaitTimeout is the default maximum wait duration for every agent execution
	// (direct, group, hosted, remote, harness, and approval waits) to prevent premature timeouts.
	DefaultAgentWaitTimeout    = 2 * time.Hour
	DefaultAgentWaitTimeoutSec = 7200
	MinAgentWaitTimeoutSec     = 60
	MaxAgentWaitTimeoutSec     = 24 * 3600
)

// AgentType distinguishes platform-hosted agents from external remote A2A agents.
type AgentType string

const (
	AgentTypeHosted AgentType = "hosted"
	AgentTypeRemote AgentType = "remote"
)

// AgentStatus tracks availability of an agent.
type AgentStatus string

const (
	AgentStatusActive      AgentStatus = "active"
	AgentStatusDisabled    AgentStatus = "disabled"
	AgentStatusUnreachable AgentStatus = "unreachable"
)

// HarnessApprovalPolicy defines how the agent harness confirms local machine actions.
type HarnessApprovalPolicy string

const (
	HarnessApprovalAskWrites HarnessApprovalPolicy = "ask_writes"
	HarnessApprovalAlwaysAsk HarnessApprovalPolicy = "always_ask"
	HarnessApprovalAuto      HarnessApprovalPolicy = "auto"
)

// HarnessConfig controls an agent's ability to operate the local macOS laptop.
type HarnessConfig struct {
	Enabled           bool                  `json:"enabled"`
	ApprovalPolicy    HarnessApprovalPolicy `json:"approval_policy"`
	WorkingDir        string                `json:"working_dir"`
	MaxSteps          int                   `json:"max_steps"`
	CommandTimeoutSec int                   `json:"command_timeout_sec"`
	ToolGroups        []string              `json:"tool_groups"`
}

// DefaultHarnessConfig returns the recommended tiered-confirmation full-control configuration.
func DefaultHarnessConfig() HarnessConfig {
	return HarnessConfig{
		Enabled:           false,
		ApprovalPolicy:    HarnessApprovalAskWrites,
		WorkingDir:        "",
		MaxSteps:          15,
		CommandTimeoutSec: 60,
		ToolGroups:        []string{"shell", "filesystem", "macos", "gui"},
	}
}

// Normalize clamps bounds and populates missing defaults on a HarnessConfig.
func (c HarnessConfig) Normalize() HarnessConfig {
	out := c
	switch out.ApprovalPolicy {
	case HarnessApprovalAskWrites, HarnessApprovalAlwaysAsk, HarnessApprovalAuto:
	default:
		out.ApprovalPolicy = HarnessApprovalAskWrites
	}
	if out.MaxSteps <= 0 {
		out.MaxSteps = 15
	}
	if out.MaxSteps > 40 {
		out.MaxSteps = 40
	}
	if out.CommandTimeoutSec <= 0 {
		out.CommandTimeoutSec = 60
	}
	if out.CommandTimeoutSec < 5 {
		out.CommandTimeoutSec = 5
	}
	if out.CommandTimeoutSec > DefaultAgentWaitTimeoutSec {
		out.CommandTimeoutSec = DefaultAgentWaitTimeoutSec
	}
	if len(out.ToolGroups) == 0 {
		out.ToolGroups = []string{"shell", "filesystem", "macos", "gui"}
	}
	return out
}

// AgentRole distinguishes master orchestrator agents from specialist agents.
type AgentRole string

const (
	AgentRoleSpecialist   AgentRole = "specialist"
	AgentRoleOrchestrator AgentRole = "orchestrator"
)

// AgentSkillSpec declares a structured A2A skill published in AgentCard.Skills.
type AgentSkillSpec struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	Examples    []string `json:"examples,omitempty"`
}

// Agent represents either a platform-hosted or remote A2A-compliant agent.
type Agent struct {
	ID                   string           `gorm:"primaryKey;type:text" json:"id"`
	Type                 AgentType        `gorm:"type:text;not null;index" json:"type"`
	Role                 AgentRole        `gorm:"type:text;not null;default:specialist;index" json:"role"`
	PresetKey            string           `gorm:"type:text;index" json:"preset_key,omitempty"`
	Name                 string           `gorm:"type:text;not null" json:"name"`
	Avatar               string           `gorm:"type:text" json:"avatar"`
	Description          string           `gorm:"type:text" json:"description"`
	EndpointURL          string           `gorm:"type:text" json:"endpoint_url"`
	AuthConfigEncrypted  string           `gorm:"type:text" json:"-"`
	SystemPrompt         string           `gorm:"type:text" json:"system_prompt"`
	ModelProvider        string           `gorm:"type:text" json:"model_provider"`
	ModelBaseURL         string           `gorm:"type:text" json:"model_base_url"`
	ModelAPIKeyEncrypted string           `gorm:"type:text" json:"-"`
	HasModelAPIKey       bool             `gorm:"-" json:"has_model_api_key"`
	ModelName            string           `gorm:"type:text" json:"model_name"`
	ModelParams          string           `gorm:"type:text" json:"model_params"`
	HarnessConfigJSON    string           `gorm:"type:text" json:"harness_config_json,omitempty"`
	HarnessConfig        *HarnessConfig   `gorm:"-" json:"harness_config,omitempty"`
	SkillsJSON           string           `gorm:"type:text" json:"skills_json,omitempty"`
	Skills               []AgentSkillSpec `gorm:"-" json:"skills,omitempty"`
	GlobalSkillsJSON     string           `gorm:"type:text" json:"global_skills_json,omitempty"`
	GlobalSkills         []string         `gorm:"-" json:"global_skills,omitempty"`
	AgentCardJSON        string           `gorm:"type:text" json:"agent_card_json"`
	CatalogEntryID       string           `gorm:"type:text;index" json:"catalog_entry_id,omitempty"`
	Status               AgentStatus      `gorm:"type:text;not null;default:active;index" json:"status"`
	CreatedAt            time.Time        `json:"created_at"`
	UpdatedAt            time.Time        `json:"updated_at"`
	DeletedAt            gorm.DeletedAt   `gorm:"index" json:"-"`
}

// ConversationType distinguishes 1-on-1 chats from multi-agent group chats.
type ConversationType string

const (
	ConversationTypeDirect ConversationType = "direct"
	ConversationTypeGroup  ConversationType = "group"
)

// GroupMode defines how the group scheduler dispatches messages.
type GroupMode string

const (
	GroupModeBroadcast  GroupMode = "broadcast"
	GroupModeMention    GroupMode = "mention"
	GroupModeModerator  GroupMode = "moderator"
	GroupModeRoundRobin GroupMode = "round_robin"
)

// Conversation represents a direct or group chat session.
type Conversation struct {
	ID               string           `gorm:"primaryKey;type:text" json:"id"`
	Type             ConversationType `gorm:"type:text;not null;index" json:"type"`
	Title            string           `gorm:"type:text;not null" json:"title"`
	WorkingDir       string           `gorm:"type:text;default:''" json:"working_dir"`
	GroupMode        GroupMode        `gorm:"type:text;default:broadcast" json:"group_mode"`
	ModeratorAgentID *string          `gorm:"type:text" json:"moderator_agent_id,omitempty"`
	GroupPolicy      string           `gorm:"type:text" json:"group_policy"`
	RollingSummary   string           `gorm:"type:text" json:"rolling_summary"`
	SummaryUptoMsgID *string          `gorm:"type:text" json:"summary_upto_msg_id,omitempty"`
	// ParentConversationID links a branched conversation back to its source conversation.
	ParentConversationID *string        `gorm:"type:text;index" json:"parent_conversation_id,omitempty"`
	CreatedAt            time.Time      `json:"created_at"`
	UpdatedAt            time.Time      `json:"updated_at"`
	DeletedAt            gorm.DeletedAt `gorm:"index" json:"-"`

	Members []ConversationMember `gorm:"foreignKey:ConversationID" json:"members,omitempty"`
}

// ConversationMember associates an agent with a conversation and its A2A contextId.
type ConversationMember struct {
	ID             string    `gorm:"primaryKey;type:text" json:"id"`
	ConversationID string    `gorm:"type:text;not null;index" json:"conversation_id"`
	AgentID        string    `gorm:"type:text;not null;index" json:"agent_id"`
	A2AContextID   string    `gorm:"type:text;not null" json:"a2a_context_id"`
	SortOrder      int       `gorm:"not null;default:0" json:"sort_order"`
	JoinedAt       time.Time `json:"joined_at"`
}

// SenderType identifies who produced a message.
type SenderType string

const (
	SenderTypeUser   SenderType = "user"
	SenderTypeAgent  SenderType = "agent"
	SenderTypeSystem SenderType = "system"
)

// MessageStatus tracks the lifecycle of a message.
type MessageStatus string

const (
	MessageStatusPending       MessageStatus = "pending"
	MessageStatusStreaming     MessageStatus = "streaming"
	MessageStatusInputRequired MessageStatus = "input_required"
	MessageStatusCompleted     MessageStatus = "completed"
	MessageStatusTimedOut      MessageStatus = "timed_out"
	MessageStatusFailed        MessageStatus = "failed"
	MessageStatusCanceled      MessageStatus = "canceled"
)

// Message stores a single turn in a conversation using A2A Part JSON.
type Message struct {
	ID             string     `gorm:"primaryKey;type:text" json:"id"`
	ConversationID string     `gorm:"type:text;not null;index" json:"conversation_id"`
	SenderType     SenderType `gorm:"type:text;not null" json:"sender_type"`
	SenderAgentID  *string    `gorm:"type:text;index" json:"sender_agent_id,omitempty"`
	PartsJSON      string     `gorm:"type:text;not null" json:"parts_json"`
	SearchText     string     `gorm:"type:text;not null;default:''" json:"-"`
	// SearchIndexVersion records the indexing pipeline version applied to this row so
	// backfill only visits rows that have not been indexed yet.
	SearchIndexVersion int           `gorm:"not null;default:0" json:"-"`
	Status             MessageStatus `gorm:"type:text;not null;default:completed" json:"status"`
	ErrorMessage       string        `gorm:"type:text" json:"error_message,omitempty"`
	CreatedAt          time.Time     `gorm:"index" json:"created_at"`
}

// MessageSearchHit represents a matched message returned by global or in-conversation search.
type MessageSearchHit struct {
	MessageID         string           `json:"message_id"`
	ConversationID    string           `json:"conversation_id"`
	ConversationTitle string           `json:"conversation_title"`
	ConversationType  ConversationType `json:"conversation_type"`
	SenderType        SenderType       `json:"sender_type"`
	SenderAgentID     *string          `json:"sender_agent_id,omitempty"`
	Snippet           string           `json:"snippet"`
	CreatedAt         time.Time        `json:"created_at"`
}

// ExtractPartsSearchText extracts plain searchable text from A2A PartsJSON
// (text parts and attachment file names), excluding JSON keys and binary payloads.
func ExtractPartsSearchText(partsJSON string) string {
	if strings.TrimSpace(partsJSON) == "" {
		return ""
	}
	var parts []Part
	if err := json.Unmarshal([]byte(partsJSON), &parts); err != nil {
		return ""
	}
	var sb strings.Builder
	for _, p := range parts {
		switch p.Kind {
		case "text":
			if t := strings.TrimSpace(p.Text); t != "" {
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString(t)
			}
		case "file":
			if p.File != nil {
				if name := strings.TrimSpace(p.File.Name); name != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(name)
				}
			}
		}
	}
	return sb.String()
}

// Attachment represents an uploaded multimodal file.
type Attachment struct {
	ID         string    `gorm:"primaryKey;type:text" json:"id"`
	MessageID  *string   `gorm:"type:text;index" json:"message_id,omitempty"`
	FileName   string    `gorm:"type:text;not null" json:"file_name"`
	MimeType   string    `gorm:"type:text;not null" json:"mime_type"`
	SizeBytes  int64     `gorm:"not null" json:"size_bytes"`
	StorageKey string    `gorm:"type:text;not null" json:"storage_key"`
	SHA256     string    `gorm:"type:text;index" json:"sha256"`
	CreatedAt  time.Time `json:"created_at"`
}

// TaskRun records an individual A2A task invocation for observability and cancellation.
type TaskRun struct {
	ID           string     `gorm:"primaryKey;type:text" json:"id"`
	MessageID    string     `gorm:"type:text;not null;index" json:"message_id"`
	AgentID      string     `gorm:"type:text;not null;index" json:"agent_id"`
	A2ATaskID    string     `gorm:"type:text;index" json:"a2a_task_id"`
	A2AContextID string     `gorm:"type:text" json:"a2a_context_id"`
	Status       string     `gorm:"type:text;not null" json:"status"`
	LatencyMS    int64      `json:"latency_ms"`
	UsageJSON    string     `gorm:"type:text" json:"usage_json,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

// MemoryScope defines visibility boundaries for long-term memories.
type MemoryScope string

const (
	MemoryScopeGlobal MemoryScope = "global"
	MemoryScopeAgent  MemoryScope = "agent"
	MemoryScopeGroup  MemoryScope = "group"
)

// MemoryCategory classifies long-term memory entries.
type MemoryCategory string

const (
	MemoryCategoryFact       MemoryCategory = "fact"
	MemoryCategoryPreference MemoryCategory = "preference"
	MemoryCategoryDecision   MemoryCategory = "decision"
	MemoryCategoryExperience MemoryCategory = "experience"
)

// Memory stores a long-term memory entry for hybrid recall.
type Memory struct {
	ID              string         `gorm:"primaryKey;type:text" json:"id"`
	Scope           MemoryScope    `gorm:"type:text;not null;index" json:"scope"`
	AgentID         *string        `gorm:"type:text;index" json:"agent_id,omitempty"`
	ConversationID  *string        `gorm:"type:text;index" json:"conversation_id,omitempty"`
	Category        MemoryCategory `gorm:"type:text;not null;default:fact" json:"category"`
	Content         string         `gorm:"type:text;not null" json:"content"`
	Importance      float64        `gorm:"not null;default:0.5" json:"importance"`
	SourceMessageID *string        `gorm:"type:text" json:"source_message_id,omitempty"`
	EmbeddingRef    string         `gorm:"type:text" json:"embedding_ref,omitempty"`
	LastAccessedAt  time.Time      `json:"last_accessed_at"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
}

// AppSetting stores key-value application configuration (e.g. default LLM provider).
type AppSetting struct {
	Key       string    `gorm:"primaryKey;type:text" json:"key"`
	Value     string    `gorm:"type:text;not null" json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ToolExecution stores an audit record for every local laptop action invoked by the agent harness.
type ToolExecution struct {
	ID             string     `gorm:"primaryKey;type:text" json:"id"`
	ConversationID string     `gorm:"type:text;index" json:"conversation_id"`
	MessageID      string     `gorm:"type:text;index" json:"message_id"`
	AgentID        string     `gorm:"type:text;index" json:"agent_id"`
	TaskRunID      string     `gorm:"type:text;index" json:"task_run_id"`
	StepIndex      int        `json:"step_index"`
	ToolCallID     string     `gorm:"type:text" json:"tool_call_id"`
	ToolName       string     `gorm:"type:text;index" json:"tool_name"`
	ToolGroup      string     `gorm:"type:text" json:"tool_group"`
	RiskLevel      string     `gorm:"type:text" json:"risk_level"`
	Summary        string     `gorm:"type:text" json:"summary"`
	ArgumentsJSON  string     `gorm:"type:text" json:"arguments_json"`
	Status         string     `gorm:"type:text;index" json:"status"` // awaiting_approval | running | completed | failed | rejected | blocked | canceled
	ApprovalID     string     `gorm:"type:text;index" json:"approval_id,omitempty"`
	Output         string     `gorm:"type:text" json:"output"`
	ErrorMessage   string     `gorm:"type:text" json:"error_message,omitempty"`
	AttachmentID   string     `gorm:"type:text" json:"attachment_id,omitempty"`
	DurationMS     int64      `json:"duration_ms"`
	CreatedAt      time.Time  `gorm:"index" json:"created_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

// Part mirrors the A2A protocol message Part structure.
type Part struct {
	Kind string    `json:"kind"` // text | file | data
	Text string    `json:"text,omitempty"`
	File *FilePart `json:"file,omitempty"`
	Data any       `json:"data,omitempty"`
}

// FilePart represents an A2A file payload (either URI or inline bytes).
type FilePart struct {
	Name     string `json:"name,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	URI      string `json:"uri,omitempty"`
	Bytes    string `json:"bytes,omitempty"`
}

// StreamEnvelope is the unified WebSocket event payload pushed to clients.
type StreamEnvelope struct {
	Event          string `json:"event"`
	ConversationID string `json:"conversation_id,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
	AgentID        string `json:"agent_id,omitempty"`
	TaskRunID      string `json:"task_run_id,omitempty"`
	Timestamp      int64  `json:"timestamp"`
	// Seq is a per-conversation monotonically increasing sequence number assigned by the
	// WebSocket hub, used by clients to resume after reconnect via last_seq.
	Seq  int64 `json:"seq,omitempty"`
	Data any   `json:"data,omitempty"`
}

// TokenUsage represents token consumption for a single LLM invocation or aggregate.
type TokenUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
	Estimated    bool  `json:"estimated,omitempty"`
}

// TokenUsageRecord persists one LLM call's token consumption for real-time conversation and daily analytics.
type TokenUsageRecord struct {
	ID             string    `gorm:"primaryKey;type:text" json:"id"`
	ConversationID string    `gorm:"type:text;index" json:"conversation_id"`
	MessageID      string    `gorm:"type:text;index" json:"message_id,omitempty"`
	TaskRunID      string    `gorm:"type:text;index" json:"task_run_id,omitempty"`
	AgentID        string    `gorm:"type:text;index" json:"agent_id,omitempty"`
	Source         string    `gorm:"type:text;not null;default:chat;index" json:"source"` // chat | harness | summary | memory_extract | moderator_route | remote_a2a
	Provider       string    `gorm:"type:text" json:"provider,omitempty"`
	Model          string    `gorm:"type:text" json:"model,omitempty"`
	InputTokens    int64     `gorm:"not null;default:0" json:"input_tokens"`
	OutputTokens   int64     `gorm:"not null;default:0" json:"output_tokens"`
	TotalTokens    int64     `gorm:"not null;default:0" json:"total_tokens"`
	Estimated      bool      `gorm:"not null;default:false" json:"estimated"`
	DayKey         string    `gorm:"type:text;not null;index" json:"day_key"` // YYYY-MM-DD in local timezone
	CreatedAt      time.Time `gorm:"index" json:"created_at"`
}

// TokenUsageTotals aggregates input/output/total tokens across any scope.
type TokenUsageTotals struct {
	InputTokens    int64 `json:"input_tokens"`
	OutputTokens   int64 `json:"output_tokens"`
	TotalTokens    int64 `json:"total_tokens"`
	CallCount      int64 `json:"call_count"`
	EstimatedCalls int64 `json:"estimated_calls"`
}

// ConversationTokenStats aggregates real-time token consumption for a single conversation.
type ConversationTokenStats struct {
	ConversationID    string           `json:"conversation_id"`
	ConversationTitle string           `json:"conversation_title"`
	ConversationType  ConversationType `json:"conversation_type"`
	InputTokens       int64            `json:"input_tokens"`
	OutputTokens      int64            `json:"output_tokens"`
	TotalTokens       int64            `json:"total_tokens"`
	CallCount         int64            `json:"call_count"`
	EstimatedCalls    int64            `json:"estimated_calls"`
	LastUsedAt        *time.Time       `json:"last_used_at,omitempty"`
}

// DailyTokenStats aggregates total token consumption for a calendar day (local YYYY-MM-DD).
type DailyTokenStats struct {
	Date           string `json:"date"`
	InputTokens    int64  `json:"input_tokens"`
	OutputTokens   int64  `json:"output_tokens"`
	TotalTokens    int64  `json:"total_tokens"`
	CallCount      int64  `json:"call_count"`
	EstimatedCalls int64  `json:"estimated_calls"`
}

// TokenUsageOverview bundles today's total, all-time total, daily history, and per-conversation breakdown.
type TokenUsageOverview struct {
	Today         DailyTokenStats          `json:"today"`
	AllTime       TokenUsageTotals         `json:"all_time"`
	Daily         []DailyTokenStats        `json:"daily"`
	Conversations []ConversationTokenStats `json:"conversations"`
}

// TokenUsageRollup is a materialized incremental aggregate over token_usage_records.
// Scope is one of "global" (ScopeKey ""), "day" (YYYY-MM-DD), "conversation" (conversation ID)
// or "task_run" (task run ID). Rows are UPSERT-incremented in the same transaction as the raw record.
type TokenUsageRollup struct {
	Scope          string    `gorm:"primaryKey;type:text" json:"scope"`
	ScopeKey       string    `gorm:"primaryKey;type:text" json:"scope_key"`
	InputTokens    int64     `gorm:"not null;default:0" json:"input_tokens"`
	OutputTokens   int64     `gorm:"not null;default:0" json:"output_tokens"`
	TotalTokens    int64     `gorm:"not null;default:0" json:"total_tokens"`
	CallCount      int64     `gorm:"not null;default:0" json:"call_count"`
	EstimatedCalls int64     `gorm:"not null;default:0" json:"estimated_calls"`
	LastUsedAt     time.Time `json:"last_used_at"`
}

// TokenUsage rollup scopes.
const (
	TokenUsageScopeGlobal       = "global"
	TokenUsageScopeDay          = "day"
	TokenUsageScopeConversation = "conversation"
	TokenUsageScopeTaskRun      = "task_run"
)

// ScheduledTaskKind classifies what a scheduled agent executes when triggered.
type ScheduledTaskKind string

const (
	ScheduledTaskKindSandboxCleanup ScheduledTaskKind = "sandbox_cache_cleanup"
	ScheduledTaskKindAgentPrompt    ScheduledTaskKind = "agent_prompt"
)

// ScheduledScheduleType defines how a scheduled agent calculates its next run time.
type ScheduledScheduleType string

const (
	ScheduledScheduleInterval ScheduledScheduleType = "interval"
	ScheduledScheduleDaily    ScheduledScheduleType = "daily"
)

// SandboxCleanupTaskConfig configures the retention window and cleanup targets for a
// sandbox_cache_cleanup scheduled agent task.
type SandboxCleanupTaskConfig struct {
	SandboxMaxAgeHours          int  `json:"sandbox_max_age_hours"`
	CleanTempSandboxes          bool `json:"clean_temp_sandboxes"`
	CleanOrphanTempFiles        bool `json:"clean_orphan_temp_files"`
	CleanUnboundAttachments     bool `json:"clean_unbound_attachments"`
	CleanDeletedConvAttachments bool `json:"clean_deleted_conversation_attachments"`
	UnboundAttachmentMaxAgeHrs  int  `json:"unbound_attachment_max_age_hours"`
	ForceAll                    bool `json:"force_all"`
}

// DefaultSandboxCleanupTaskConfig returns conservative defaults for scheduled sandbox cache cleanup.
func DefaultSandboxCleanupTaskConfig() SandboxCleanupTaskConfig {
	return SandboxCleanupTaskConfig{
		SandboxMaxAgeHours:          24,
		CleanTempSandboxes:          true,
		CleanOrphanTempFiles:        true,
		CleanUnboundAttachments:     true,
		CleanDeletedConvAttachments: true,
		UnboundAttachmentMaxAgeHrs:  24,
		ForceAll:                    false,
	}
}

// Normalize clamps out-of-range values to safe bounds.
func (c SandboxCleanupTaskConfig) Normalize() SandboxCleanupTaskConfig {
	out := c
	if out.SandboxMaxAgeHours < 0 {
		out.SandboxMaxAgeHours = 24
	}
	if out.SandboxMaxAgeHours > 365*24 {
		out.SandboxMaxAgeHours = 365 * 24
	}
	if out.UnboundAttachmentMaxAgeHrs <= 0 {
		out.UnboundAttachmentMaxAgeHrs = 24
	}
	if out.UnboundAttachmentMaxAgeHrs > 720 {
		out.UnboundAttachmentMaxAgeHrs = 720
	}
	return out
}

// ScheduledAgentTask persists a recurring scheduled agent job (such as scheduled sandbox cache cleanup).
type ScheduledAgentTask struct {
	ID              string                `gorm:"primaryKey;type:text" json:"id"`
	PresetKey       string                `gorm:"type:text;index" json:"preset_key,omitempty"`
	Name            string                `gorm:"type:text;not null" json:"name"`
	Description     string                `gorm:"type:text" json:"description"`
	AgentID         string                `gorm:"type:text;index" json:"agent_id"`
	ConversationID  string                `gorm:"type:text;index" json:"conversation_id,omitempty"`
	TaskKind        ScheduledTaskKind     `gorm:"type:text;not null;default:sandbox_cache_cleanup" json:"task_kind"`
	Enabled         bool                  `gorm:"not null;default:true" json:"enabled"`
	ScheduleType    ScheduledScheduleType `gorm:"type:text;not null;default:interval" json:"schedule_type"`
	IntervalMinutes int                   `gorm:"not null;default:60" json:"interval_minutes"`
	DailyTime       string                `gorm:"type:text;default:'03:00'" json:"daily_time"`
	Prompt          string                `gorm:"type:text" json:"prompt,omitempty"`
	ConfigJSON      string                `gorm:"type:text" json:"config_json,omitempty"`
	PostToChat      bool                  `gorm:"not null;default:true" json:"post_to_chat"`
	LastRunAt       *time.Time            `json:"last_run_at,omitempty"`
	NextRunAt       *time.Time            `json:"next_run_at,omitempty"`
	LastStatus      string                `gorm:"type:text" json:"last_status,omitempty"`
	LastSummary     string                `gorm:"type:text" json:"last_summary,omitempty"`
	LastError       string                `gorm:"type:text" json:"last_error,omitempty"`
	LastBytesFreed  int64                 `gorm:"not null;default:0" json:"last_bytes_freed"`
	TotalRuns       int64                 `gorm:"not null;default:0" json:"total_runs"`
	TotalBytesFreed int64                 `gorm:"not null;default:0" json:"total_bytes_freed"`
	CreatedAt       time.Time             `json:"created_at"`
	UpdatedAt       time.Time             `json:"updated_at"`
}

// ScheduledAgentRun records one execution (scheduled or manual) of a ScheduledAgentTask.
type ScheduledAgentRun struct {
	ID             string     `gorm:"primaryKey;type:text" json:"id"`
	TaskID         string     `gorm:"type:text;not null;index" json:"task_id"`
	AgentID        string     `gorm:"type:text;index" json:"agent_id"`
	ConversationID string     `gorm:"type:text;index" json:"conversation_id,omitempty"`
	Trigger        string     `gorm:"type:text;not null" json:"trigger"` // scheduled | manual
	Status         string     `gorm:"type:text;not null" json:"status"`  // running | completed | failed
	Summary        string     `gorm:"type:text" json:"summary"`
	DetailJSON     string     `gorm:"type:text" json:"detail_json,omitempty"`
	ErrorMessage   string     `gorm:"type:text" json:"error_message,omitempty"`
	BytesFreed     int64      `gorm:"not null;default:0" json:"bytes_freed"`
	ItemsRemoved   int        `gorm:"not null;default:0" json:"items_removed"`
	DurationMS     int64      `gorm:"not null;default:0" json:"duration_ms"`
	StartedAt      time.Time  `gorm:"index" json:"started_at"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
}

// TaskCheckpointStatus tracks the lifecycle of a persisted agent execution breakpoint.
type TaskCheckpointStatus string

const (
	CheckpointStatusActive     TaskCheckpointStatus = "active"
	CheckpointStatusResuming   TaskCheckpointStatus = "resuming"
	CheckpointStatusCompleted  TaskCheckpointStatus = "completed"
	CheckpointStatusSuperseded TaskCheckpointStatus = "superseded"
)

// CheckpointToolStep records one completed or interrupted tool execution for breakpoint recovery.
type CheckpointToolStep struct {
	StepIndex    int    `json:"step_index"`
	ToolCallID   string `json:"tool_call_id,omitempty"`
	ToolName     string `json:"tool_name"`
	Summary      string `json:"summary,omitempty"`
	Arguments    string `json:"arguments,omitempty"`
	Status       string `json:"status"`
	Output       string `json:"output,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// CheckpointToolCall records an uncompleted tool invocation requested before timeout.
type CheckpointToolCall struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Arguments string `json:"arguments,omitempty"`
}

// CheckpointTrajectory holds the structured execution state captured at a timeout breakpoint.
type CheckpointTrajectory struct {
	Version            int                  `json:"version"`
	OriginalUserPrompt string               `json:"original_user_prompt"`
	CompletedSteps     int                  `json:"completed_steps"`
	MaxSteps           int                  `json:"max_steps"`
	LastStepIndex      int                  `json:"last_step_index"`
	PartialText        string               `json:"partial_text,omitempty"`
	ToolSteps          []CheckpointToolStep `json:"tool_steps,omitempty"`
	PendingToolCalls   []CheckpointToolCall `json:"pending_tool_calls,omitempty"`
	QAFindingsSummary  []string             `json:"qa_findings_summary,omitempty"`
	ElapsedMS          int64                `json:"elapsed_ms,omitempty"`
}

// GroupResumeState records unfinished group-chat continuation state (e.g. remaining round-robin speakers/rounds
// or pending moderator synthesis) so inputting "继续" resumes both the paused agent and the remaining group flow.
type GroupResumeState struct {
	GroupMode           GroupMode `json:"group_mode,omitempty"`
	RemainingSpeakerIDs []string  `json:"remaining_speaker_ids,omitempty"`
	CurrentRound        int       `json:"current_round,omitempty"`
	MaxRounds           int       `json:"max_rounds,omitempty"`
	AllSpeakerIDs       []string  `json:"all_speaker_ids,omitempty"`
	NeedsModeratorSynth bool      `json:"needs_moderator_synth,omitempty"`
	ModeratorAgentID    string    `json:"moderator_agent_id,omitempty"`
}

// TaskCheckpoint persists an agent's breakpoint state when a turn hits the wait timeout,
// allowing the user to input "继续" (continue) to resume from the exact saved progress.
type TaskCheckpoint struct {
	ID             string               `gorm:"primaryKey;type:text" json:"id"`
	ConversationID string               `gorm:"type:text;not null;index" json:"conversation_id"`
	AgentID        string               `gorm:"type:text;not null;index" json:"agent_id"`
	AgentName      string               `gorm:"type:text" json:"agent_name"`
	UserMessageID  string               `gorm:"type:text;index" json:"user_message_id"`
	MessageID      string               `gorm:"type:text;not null;index" json:"message_id"`
	TaskRunID      string               `gorm:"type:text;index" json:"task_run_id"`
	OriginalPrompt string               `gorm:"type:text;not null" json:"original_prompt"`
	PartialText    string               `gorm:"type:text" json:"partial_text"`
	ToolSummary    string               `gorm:"type:text" json:"tool_summary"`
	TrajectoryJSON string               `gorm:"type:text" json:"trajectory_json,omitempty"`
	GroupStateJSON string               `gorm:"type:text" json:"group_state_json,omitempty"`
	CompletedSteps int                  `gorm:"not null;default:0" json:"completed_steps"`
	MaxSteps       int                  `gorm:"not null;default:0" json:"max_steps"`
	ResumeCount    int                  `gorm:"not null;default:0" json:"resume_count"`
	Reason         string               `gorm:"type:text;not null;default:timeout" json:"reason"`
	Status         TaskCheckpointStatus `gorm:"type:text;not null;default:active;index" json:"status"`
	WorkingDir     string               `gorm:"type:text" json:"working_dir,omitempty"`
	CreatedAt      time.Time            `gorm:"index" json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

// NewID returns a prefixed, time-ordered UUIDv7 identifier. UUIDv7 keeps primary-key inserts
// sequential for SQLite B-tree locality while retaining full 128-bit uniqueness (unlike 8-char
// truncated UUIDv4 prefixes, which collide at ~2^16 rows).
func NewID(prefix string) string {
	if id, err := uuid.NewV7(); err == nil {
		return prefix + id.String()
	}
	return prefix + uuid.NewString()
}
