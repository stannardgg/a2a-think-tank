package domain

import (
	"context"
	"io"
)

// AgentRepository abstracts persistence for hosted and remote agents.
type AgentRepository interface {
	Create(ctx context.Context, agent *Agent) error
	GetByID(ctx context.Context, id string) (*Agent, error)
	List(ctx context.Context, agentType *AgentType, status *AgentStatus) ([]Agent, error)
	Update(ctx context.Context, agent *Agent) error
	SoftDelete(ctx context.Context, id string) error
}

// ConversationRepository abstracts persistence for direct and group conversations.
type ConversationRepository interface {
	Create(ctx context.Context, conv *Conversation) error
	GetByID(ctx context.Context, id string) (*Conversation, error)
	List(ctx context.Context) ([]Conversation, error)
	Update(ctx context.Context, conv *Conversation) error
	Delete(ctx context.Context, id string) error
	AddMember(ctx context.Context, member *ConversationMember) error
	RemoveMember(ctx context.Context, conversationID, agentID string) error
}

// MessageRepository abstracts persistence for chat messages.
type MessageRepository interface {
	Create(ctx context.Context, msg *Message) error
	GetByID(ctx context.Context, id string) (*Message, error)
	ListByConversation(ctx context.Context, conversationID string, limit, offset int) ([]Message, error)
	UpdateStatus(ctx context.Context, id string, status MessageStatus, partsJSON, errMsg string) error
}

// MemoryRepository abstracts persistence and hybrid search for long-term memories.
type MemoryRepository interface {
	Create(ctx context.Context, mem *Memory) error
	List(ctx context.Context, scope *MemoryScope, agentID *string, query string, limit int) ([]Memory, error)
	Update(ctx context.Context, mem *Memory) error
	Delete(ctx context.Context, id string) error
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
	Err   error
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

// A2AClient abstracts outbound calls to both hosted and remote A2A agents.
type A2AClient interface {
	DiscoverCard(ctx context.Context, baseURL string, authHeader string) (string, error)
	SendStreamingMessage(ctx context.Context, agent *Agent, contextID string, parts []Part) (<-chan StreamEnvelope, error)
	CancelTask(ctx context.Context, agent *Agent, taskID string) error
}

// EventPublisher broadcasts real-time StreamEnvelope events to connected clients.
type EventPublisher interface {
	Publish(conversationID string, env StreamEnvelope)
}
