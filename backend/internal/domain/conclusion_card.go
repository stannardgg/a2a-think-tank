package domain

import "time"

// Conclusion card lifecycle statuses.
const (
	ConclusionCardStatusGenerating = "generating"
	ConclusionCardStatusCompleted  = "completed"
	ConclusionCardStatusFailed     = "failed"
)

// Citation source types.
const (
	CitationSourceMessage       = "message"
	CitationSourceToolExecution = "tool_execution"
	CitationSourceAttachment    = "attachment"
	CitationSourceQAFinding     = "qa_finding"
)

// CitationRef is a single grounded reference produced by the conclusion card engine.
// Every citation is deterministically verified against persisted conversation data on the server.
type CitationRef struct {
	CiteID          string `json:"cite_id"`
	SourceType      string `json:"source_type"`
	MessageID       string `json:"message_id,omitempty"`
	AgentID         string `json:"agent_id,omitempty"`
	AgentName       string `json:"agent_name,omitempty"`
	ToolExecutionID string `json:"tool_execution_id,omitempty"`
	AttachmentID    string `json:"attachment_id,omitempty"`
	QAFindingID     string `json:"qa_finding_id,omitempty"`
	Quote           string `json:"quote,omitempty"`
	CharStart       int    `json:"char_start"`
	CharEnd         int    `json:"char_end"`
	Verified        bool   `json:"verified"`
	VerifyNote      string `json:"verify_note,omitempty"`
}

// ConclusionItem is one structured consensus conclusion.
type ConclusionItem struct {
	ID              string   `json:"id"`
	Statement       string   `json:"statement"`
	Rationale       string   `json:"rationale,omitempty"`
	ConsensusAgents []string `json:"consensus_agents,omitempty"`
	Confidence      string   `json:"confidence,omitempty"`
	CitationIDs     []string `json:"citation_ids,omitempty"`
}

// DivergencePosition captures one agent's stance in a divergence topic.
type DivergencePosition struct {
	AgentID     string   `json:"agent_id,omitempty"`
	AgentName   string   `json:"agent_name,omitempty"`
	Stance      string   `json:"stance"`
	Argument    string   `json:"argument,omitempty"`
	CitationIDs []string `json:"citation_ids,omitempty"`
}

// DivergenceItem records an unresolved disagreement between agents.
type DivergenceItem struct {
	ID                  string               `json:"id"`
	Topic               string               `json:"topic"`
	Positions           []DivergencePosition `json:"positions,omitempty"`
	ResolutionStatus    string               `json:"resolution_status"` // unresolved | deferred | conditional
	SuggestedTiebreaker string               `json:"suggested_tiebreaker,omitempty"`
}

// EvidenceEntry is a supporting evidence claim with server-side verification status.
type EvidenceEntry struct {
	ID               string   `json:"id"`
	Claim            string   `json:"claim"`
	Kind             string   `json:"kind,omitempty"`
	Strength         string   `json:"strength"` // verified | observed | inferred
	CitationIDs      []string `json:"citation_ids,omitempty"`
	VerifiedByServer bool     `json:"verified_by_server"`
}

// HypothesisItem is a pending assumption requiring verification.
type HypothesisItem struct {
	ID                 string   `json:"id"`
	Hypothesis         string   `json:"hypothesis"`
	RiskIfFalse        string   `json:"risk_if_false"` // high | medium | low
	VerificationMethod string   `json:"verification_method,omitempty"`
	OwnerSuggestion    string   `json:"owner_suggestion,omitempty"`
	Status             string   `json:"status"` // open | verified | falsified
	CitationIDs        []string `json:"citation_ids,omitempty"`
}

// ActionItem is a concrete follow-up action derived from the discussion.
type ActionItem struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Priority    string   `json:"priority"` // P0 | P1 | P2
	Owner       string   `json:"owner,omitempty"`
	DueHint     string   `json:"due_hint,omitempty"`
	Status      string   `json:"status"` // todo | in_progress | done
	CitationIDs []string `json:"citation_ids,omitempty"`
}

// ConclusionMetrics summarizes the source conversation scope that produced the card.
type ConclusionMetrics struct {
	ParticipatingAgents int   `json:"participating_agents"`
	MessageCount        int   `json:"message_count"`
	ToolCallCount       int   `json:"tool_call_count"`
	TotalDurationMS     int64 `json:"total_duration_ms"`
	TotalTokens         int64 `json:"total_tokens"`
}

// ConclusionCard is the persisted structured conclusion card for a conversation scope.
type ConclusionCard struct {
	ID               string `gorm:"primaryKey;type:text" json:"id"`
	WorkspaceID      string `gorm:"type:text;not null;default:'ws_personal';index" json:"workspace_id"`
	ConversationID   string `gorm:"type:text;not null;index" json:"conversation_id"`
	RoundAnchorMsgID string `gorm:"type:text" json:"round_anchor_msg_id,omitempty"`
	FromMsgID        string `gorm:"type:text" json:"from_msg_id,omitempty"`
	ToMsgID          string `gorm:"type:text" json:"to_msg_id,omitempty"`
	Version          int    `gorm:"not null;default:1" json:"version"`
	Title            string `gorm:"type:text" json:"title"`
	ExecutiveSummary string `gorm:"type:text" json:"executive_summary"`
	Status           string `gorm:"type:text;not null;default:'generating';index" json:"status"`
	ConfidenceLevel  string `gorm:"type:text" json:"confidence_level"`
	// Raw JSON columns persisted in SQLite.
	ConclusionsJSON string    `gorm:"type:text" json:"-"`
	DivergencesJSON string    `gorm:"type:text" json:"-"`
	EvidencesJSON   string    `gorm:"type:text" json:"-"`
	HypothesesJSON  string    `gorm:"type:text" json:"-"`
	ActionItemsJSON string    `gorm:"type:text" json:"-"`
	CitationsJSON   string    `gorm:"type:text" json:"-"`
	MetricsJSON     string    `gorm:"type:text" json:"-"`
	ModelUsed       string    `gorm:"type:text" json:"model_used,omitempty"`
	ErrorMessage    string    `gorm:"type:text" json:"error_message,omitempty"`
	CreatedBy       string    `gorm:"type:text;not null;default:'usr_local_owner'" json:"created_by"`
	CreatedAt       time.Time `gorm:"index" json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`

	// Hydrated structured fields (not stored as columns).
	Conclusions []ConclusionItem  `gorm:"-" json:"conclusions"`
	Divergences []DivergenceItem  `gorm:"-" json:"divergences"`
	Evidences   []EvidenceEntry   `gorm:"-" json:"evidences"`
	Hypotheses  []HypothesisItem  `gorm:"-" json:"hypotheses"`
	ActionItems []ActionItem      `gorm:"-" json:"action_items"`
	Citations   []CitationRef     `gorm:"-" json:"citations"`
	Metrics     ConclusionMetrics `gorm:"-" json:"metrics"`
}

// ReplayStep is one normalized event on the conversation replay timeline.
type ReplayStep struct {
	StepIndex       int            `json:"step_index"`
	TimestampMS     int64          `json:"timestamp_ms"`
	OffsetMS        int64          `json:"offset_ms"`
	EventType       string         `json:"event_type"` // user_prompt | agent_turn_start | tool_call | agent_turn_complete | qa_finding | round_done | conclusion_card
	AgentID         string         `json:"agent_id,omitempty"`
	AgentName       string         `json:"agent_name,omitempty"`
	MessageID       string         `json:"message_id,omitempty"`
	TaskRunID       string         `json:"task_run_id,omitempty"`
	ToolExecutionID string         `json:"tool_execution_id,omitempty"`
	Title           string         `json:"title"`
	Summary         string         `json:"summary,omitempty"`
	Content         string         `json:"content,omitempty"`
	Status          string         `json:"status,omitempty"`
	DurationMS      int64          `json:"duration_ms,omitempty"`
	Tokens          int64          `json:"tokens,omitempty"`
	Metadata        map[string]any `json:"metadata,omitempty"`
}

// ReplayTimeline is an ordered process replay timeline for a conversation scope.
type ReplayTimeline struct {
	ConversationID  string       `json:"conversation_id"`
	CardID          string       `json:"card_id,omitempty"`
	FromMsgID       string       `json:"from_msg_id,omitempty"`
	ToMsgID         string       `json:"to_msg_id,omitempty"`
	Steps           []ReplayStep `json:"steps"`
	TotalDurationMS int64        `json:"total_duration_ms"`
}
