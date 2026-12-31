package domain

import (
	"context"
	"io"
	"time"

	"github.com/a2aproject/a2a-go/a2a"
	"gorm.io/gorm"
)

// AgentRepository abstracts persistence for hosted and remote agents.
type AgentRepository interface {
	Create(ctx context.Context, agent *Agent) error
	GetByID(ctx context.Context, id string) (*Agent, error)
	GetByIDs(ctx context.Context, ids []string) ([]Agent, error)
	List(ctx context.Context, agentType *AgentType, status *AgentStatus) ([]Agent, error)
	Update(ctx context.Context, agent *Agent) error
	SoftDelete(ctx context.Context, id string) error
	// FindByCatalogEntryID returns the active agent installed from the given catalog entry, if any.
	FindByCatalogEntryID(ctx context.Context, catalogEntryID string) (*Agent, error)
	// ListByCatalogEntryIDs batch-loads agents mapped to the given catalog entry IDs.
	ListByCatalogEntryIDs(ctx context.Context, catalogEntryIDs []string) ([]Agent, error)
}

// CatalogRepository abstracts persistence for remote A2A agent catalog sources and entries.
type CatalogRepository interface {
	CreateSource(ctx context.Context, src *RemoteAgentCatalogSource) error
	UpdateSource(ctx context.Context, src *RemoteAgentCatalogSource) error
	GetSourceByID(ctx context.Context, id string) (*RemoteAgentCatalogSource, error)
	ListSources(ctx context.Context, workspaceID string) ([]RemoteAgentCatalogSource, error)
	DeleteSource(ctx context.Context, id string) error

	CountEntriesBySource(ctx context.Context, sourceID string) (int64, error)
	UpsertEntries(ctx context.Context, entries []*RemoteAgentCatalogEntry) (created int, updated int, err error)
	ListEntries(ctx context.Context, filter CatalogEntryFilter) ([]RemoteAgentCatalogEntry, error)
	GetEntryByID(ctx context.Context, id string) (*RemoteAgentCatalogEntry, error)
	GetEntryBySourceSlug(ctx context.Context, workspaceID, sourceID, slug string) (*RemoteAgentCatalogEntry, error)
	UpdateEntryProbe(ctx context.Context, id, healthStatus string, latencyMS int64, checkedAt time.Time, protocolVersion, cardURL, agentCardJSON string) error
	DeleteEntriesBySource(ctx context.Context, sourceID string) (int64, error)
}

// ConversationRepository abstracts persistence for direct and group conversations.
type ConversationRepository interface {
	Create(ctx context.Context, conv *Conversation) error
	GetByID(ctx context.Context, id string) (*Conversation, error)
	FindDirectByAgentID(ctx context.Context, agentID string) (*Conversation, error)
	List(ctx context.Context) ([]Conversation, error)
	Update(ctx context.Context, conv *Conversation) error
	Touch(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
	AddMember(ctx context.Context, member *ConversationMember) error
	RemoveMember(ctx context.Context, conversationID, agentID string) error
	UpdateMemberContextID(ctx context.Context, memberID, contextID string) error
	WithTx(tx *gorm.DB) ConversationRepository
	Transaction(ctx context.Context, fn func(tx *gorm.DB) error) error
	SetObserver(fn func(event string, conversationID string, conv *Conversation))
}

// MessageRepository abstracts persistence and search for chat messages.
type MessageRepository interface {
	Create(ctx context.Context, msg *Message) error
	GetByID(ctx context.Context, id string) (*Message, error)
	CountByConversation(ctx context.Context, conversationID string) (int64, error)
	ListByConversation(ctx context.Context, conversationID string, limit, offset int) ([]Message, error)
	ListLatestByConversation(ctx context.Context, conversationID string, limit int) ([]Message, bool, error)
	ListBeforeMessage(ctx context.Context, conversationID, beforeMessageID string, limit int) ([]Message, bool, error)
	ListAfterMessage(ctx context.Context, conversationID, afterMessageID string, limit int) ([]Message, bool, error)
	ListTailForCache(ctx context.Context, conversationID string, maxCount int) ([]Message, bool, error)
	ListAroundMessage(ctx context.Context, conversationID, targetMessageID string, limit int) ([]Message, error)
	ListAroundMessageWindow(ctx context.Context, conversationID, targetMessageID string, limit int) ([]Message, bool, bool, error)
	UpdateStatus(ctx context.Context, id string, status MessageStatus, partsJSON, errMsg string) error
	Search(ctx context.Context, query string, conversationID string, limit, offset int) ([]MessageSearchHit, int64, error)
	ListProcessingByConversation(ctx context.Context, conversationID string) ([]Message, error)
	RecoverStaleProcessing(ctx context.Context) (int64, error)
	DeleteByConversation(ctx context.Context, conversationID string) (int64, error)
	WithTx(tx *gorm.DB) MessageRepository
	SetObserver(onCreated func(msg *Message), onUpdated func(id string, status MessageStatus, partsJSON, errMsg string), onInvalidated func())
}

// MemoryRepository abstracts persistence and hybrid search for long-term memories.
type MemoryRepository interface {
	Create(ctx context.Context, mem *Memory) error
	GetByID(ctx context.Context, id string) (*Memory, error)
	List(ctx context.Context, scope *MemoryScope, agentID *string, query string, limit int) ([]Memory, error)
	ListForDedupe(ctx context.Context, agentID, conversationID string, limit int) ([]Memory, error)
	Recall(ctx context.Context, agentID, conversationID, query string, topK int) ([]Memory, error)
	Update(ctx context.Context, mem *Memory) error
	Delete(ctx context.Context, id string) error
	FlushAccessTouches(ctx context.Context) error
}

// SettingRepository abstracts key-value application settings.
type SettingRepository interface {
	GetAll(ctx context.Context) (map[string]string, error)
	SetMany(ctx context.Context, kv map[string]string) error
	InvalidateCache()
}

// TaskRunRepository abstracts persistence for agent task runs.
type TaskRunRepository interface {
	Create(ctx context.Context, run *TaskRun) error
	GetByID(ctx context.Context, id string) (*TaskRun, error)
	Update(ctx context.Context, run *TaskRun) error
	UpdateUsageJSON(ctx context.Context, id, usageJSON string) error
	CancelProcessingByConversation(ctx context.Context, conversationID string) error
	RecoverStaleProcessing(ctx context.Context) (int64, error)
	ListByConversation(ctx context.Context, conversationID string, limit int) ([]TaskRun, error)
	DeleteByConversation(ctx context.Context, conversationID string) error
	WithTx(tx *gorm.DB) TaskRunRepository
}

// TaskCheckpointRepository abstracts persistence for resumable agent execution checkpoints.
type TaskCheckpointRepository interface {
	Create(ctx context.Context, cp *TaskCheckpoint) error
	Update(ctx context.Context, cp *TaskCheckpoint) error
	GetByID(ctx context.Context, id string) (*TaskCheckpoint, error)
	ListActiveByConversation(ctx context.Context, conversationID string) ([]TaskCheckpoint, error)
	MarkStatus(ctx context.Context, id string, status TaskCheckpointStatus) error
	SupersedeByConversation(ctx context.Context, conversationID string) error
	SupersedeByConversationAgent(ctx context.Context, conversationID, agentID string) error
	DeleteByConversation(ctx context.Context, conversationID string) error
	RecoverStaleResuming(ctx context.Context) (int64, error)
}

// AttachmentRepository abstracts persistence for uploaded message attachments.
type AttachmentRepository interface {
	Create(ctx context.Context, att *Attachment) error
	GetByID(ctx context.Context, id string) (*Attachment, error)
	GetByIDs(ctx context.Context, ids []string) ([]Attachment, error)
	ListByMessageIDs(ctx context.Context, messageIDs []string) ([]Attachment, error)
	BindToMessage(ctx context.Context, attachmentIDs []string, messageID string) error
	ListUnboundBefore(ctx context.Context, cutoff time.Time, limit int) ([]Attachment, error)
	CountUnbound(ctx context.Context) (int64, error)
	ListOfDeletedConversations(ctx context.Context, limit int) ([]Attachment, error)
	CountOfDeletedConversations(ctx context.Context) (int64, error)
	DeleteByIDs(ctx context.Context, ids []string) error
	WithTx(tx *gorm.DB) AttachmentRepository
}

// QARunRepository abstracts persistence for staged QA governance runs.
type QARunRepository interface {
	Create(ctx context.Context, run *QARunRecord) error
	Update(ctx context.Context, run *QARunRecord) error
	GetByID(ctx context.Context, id string) (*QARunRecord, error)
	List(ctx context.Context, conversationID string, limit int) ([]QARunRecord, error)
	RecoverStaleRunning(ctx context.Context) (int64, error)
}

// ToolExecutionRepository abstracts persistence for harness tool execution audit logs.
type ToolExecutionRepository interface {
	Create(ctx context.Context, exec *ToolExecution) error
	Update(ctx context.Context, exec *ToolExecution) error
	GetByID(ctx context.Context, id string) (*ToolExecution, error)
	List(ctx context.Context, conversationID string, limit int) ([]ToolExecution, error)
	RecoverStaleProcessing(ctx context.Context) (int64, error)
}

// ConclusionCardRepository abstracts persistence for structured group-chat conclusion cards.
type ConclusionCardRepository interface {
	Create(ctx context.Context, card *ConclusionCard) error
	Update(ctx context.Context, card *ConclusionCard) error
	GetByID(ctx context.Context, id string) (*ConclusionCard, error)
	ListByConversation(ctx context.Context, conversationID string, limit int) ([]ConclusionCard, error)
	Delete(ctx context.Context, id string) error
}

// TokenUsageRepository abstracts persistence for LLM token usage records and rollups.
type TokenUsageRepository interface {
	Create(ctx context.Context, rec *TokenUsageRecord) error
	GetAllTimeTotals(ctx context.Context) (*TokenUsageTotals, error)
	GetTaskRunTotals(ctx context.Context, taskRunID string) (*TokenUsageTotals, error)
	GetDayStats(ctx context.Context, dayKey string) (*DailyTokenStats, error)
	ListDailyStats(ctx context.Context, days int) ([]DailyTokenStats, error)
	GetConversationStats(ctx context.Context, conversationID string) (*ConversationTokenStats, error)
	ListConversationStats(ctx context.Context) ([]ConversationTokenStats, error)
	ListRecords(ctx context.Context, conversationID string, limit int) ([]TokenUsageRecord, error)
}

// FileStorage abstracts binary attachment storage (local disk / S3 / MinIO).
type FileStorage interface {
	Save(ctx context.Context, key string, r io.Reader) (int64, string, error)
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// LLMMessage is a provider-agnostic chat message passed to an LLMProvider.
type LLMMessage struct {
	Role  string
	Parts []Part
}

// LLMChunk represents a streaming token delta or completion event from an LLM.
type LLMChunk struct {
	Delta string
	Done  bool
	Usage *TokenUsage
	Err   error
}

// TokenUsageAttribution carries conversation/message/source context through ctx into LLM calls.
type TokenUsageAttribution struct {
	ConversationID string
	MessageID      string
	TaskRunID      string
	AgentID        string
	Source         string // chat | harness | summary | memory_extract | moderator_route | remote_a2a
	CallID         string // optional per-LLM-call correlation ID to reconcile live streaming updates
}

type tokenUsageAttrKey struct{}

// WithTokenUsageAttribution attaches token attribution metadata to ctx.
func WithTokenUsageAttribution(ctx context.Context, attr TokenUsageAttribution) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, tokenUsageAttrKey{}, attr)
}

// TokenUsageAttributionFromContext retrieves token attribution metadata from ctx, if present.
func TokenUsageAttributionFromContext(ctx context.Context) (TokenUsageAttribution, bool) {
	if ctx == nil {
		return TokenUsageAttribution{}, false
	}
	v, ok := ctx.Value(tokenUsageAttrKey{}).(TokenUsageAttribution)
	return v, ok
}

// TokenUsageRecorder records committed LLM token usage and broadcasts live in-flight token updates.
type TokenUsageRecorder interface {
	RecordUsage(ctx context.Context, attr TokenUsageAttribution, provider, model string, usage TokenUsage)
	PublishLiveUsage(attr TokenUsageAttribution, callID, provider, model string, usage TokenUsage)
}

// LLMConfig holds per-invocation model and API overrides (empty fields fall back to global defaults).
type LLMConfig struct {
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
}

// LLMProvider abstracts the underlying model invocation engine (e.g., Eino).
type LLMProvider interface {
	StreamChat(ctx context.Context, cfg LLMConfig, systemPrompt string, messages []LLMMessage) (<-chan LLMChunk, error)
}

// A2AStreamEvent carries normalized A2A stream updates back to the service layer.
type A2AStreamEvent struct {
	TaskID    string
	Delta     string
	DataParts []map[string]any
	State     a2a.TaskState
	Final     bool
	Err       error
}

// A2AClient abstracts outbound calls to both hosted and remote A2A agents.
type A2AClient interface {
	DiscoverCard(ctx context.Context, baseURL string, authHeader string) (*a2a.AgentCard, string, error)
	SendStreamingMessage(ctx context.Context, agent *Agent, authHeader string, contextID string, parts []Part, metadata map[string]any) (<-chan A2AStreamEvent, error)
	CancelTask(ctx context.Context, agent *Agent, authHeader string, taskID string) error
}

// EventPublisher broadcasts real-time StreamEnvelope events to connected clients.
type EventPublisher interface {
	Publish(conversationID string, env StreamEnvelope)
}
