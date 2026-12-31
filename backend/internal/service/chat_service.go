package service

import (
	"context"
	"errors"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
	"gorm.io/gorm"
	"sync"
	"time"
)

const (
	// Batch every 2 upstream streaming chunks into a single WebSocket delta so each output carries 2x tokens.
	streamDeltaBatchChunks = 2
	// Cap tail latency when the upstream model pauses between tokens.
	streamDeltaFlushDelay = 40 * time.Millisecond
)

type activeTask struct {
	cancel         context.CancelFunc
	conversationID string
	messageID      string
	agent          *domain.Agent
	a2aTaskID      string
	mu             sync.Mutex
}

// SendMessageResult returns the persisted user message and pending agent response placeholders.
type SendMessageResult struct {
	UserMessage      *domain.Message `json:"user_message"`
	AgentMessages    []AgentRunRef   `json:"agent_messages"`
	RecalledMemories []domain.Memory `json:"recalled_memories,omitempty"`
}

// AgentRunRef links a streaming agent placeholder message with its TaskRun ID.
type AgentRunRef struct {
	Message   *domain.Message `json:"message"`
	TaskRunID string          `json:"task_run_id"`
}

// ChatService coordinates direct conversations, multimodal attachments, memory, and A2A streaming.
type ChatService struct {
	agentSvc       *AgentService
	convRepo       domain.ConversationRepository
	msgRepo        domain.MessageRepository
	runRepo        domain.TaskRunRepository
	checkpointRepo domain.TaskCheckpointRepository
	settingRepo    domain.SettingRepository
	fileSvc        *FileService
	memorySvc      *MemoryService
	client         domain.A2AClient
	pub            domain.EventPublisher
	usageRecorder  domain.TokenUsageRecorder
	cache          *ConversationCache

	mu                   sync.Mutex
	activeTasks          map[string]*activeTask                   // key: taskRunID
	activeDispatches     map[string]map[string]context.CancelFunc // key: conversationID -> dispatchID -> cancel
	onCancelConversation func(conversationID string)
	conclusionCardSvc    *ConclusionCardService
	agentWaitTimeout     time.Duration
	fallbackGrace        time.Duration
	memCheckpoints       map[string]*domain.TaskCheckpoint

	runWG       sync.WaitGroup // tracks dispatch goroutines for graceful shutdown
	maint       *memoryMaintainer
	directLocks sync.Map // agentID -> *sync.Mutex, prevents concurrent duplicate direct conversations
}

func NewChatService(
	agentSvc *AgentService,
	convRepo domain.ConversationRepository,
	msgRepo domain.MessageRepository,
	runRepo domain.TaskRunRepository,
	fileSvc *FileService,
	memorySvc *MemoryService,
	client domain.A2AClient,
	pub domain.EventPublisher,
) *ChatService {
	cache := NewConversationCache(defaultMaxCachedConversations, defaultMaxCachedMessagesPerConv)
	if convRepo != nil {
		convRepo.SetObserver(cache.OnConversationMutated)
	}
	if msgRepo != nil {
		msgRepo.SetObserver(cache.OnMessageCreated, cache.OnMessageUpdated, cache.InvalidateAll)
	}
	return &ChatService{
		agentSvc:         agentSvc,
		convRepo:         convRepo,
		msgRepo:          msgRepo,
		runRepo:          runRepo,
		fileSvc:          fileSvc,
		memorySvc:        memorySvc,
		client:           client,
		pub:              pub,
		cache:            cache,
		activeTasks:      make(map[string]*activeTask),
		activeDispatches: make(map[string]map[string]context.CancelFunc),
		memCheckpoints:   make(map[string]*domain.TaskCheckpoint),
		maint:            newMemoryMaintainer(),
	}
}

func (s *ChatService) agentDirectLock(agentID string) *sync.Mutex {
	actual, _ := s.directLocks.LoadOrStore(agentID, &sync.Mutex{})
	return actual.(*sync.Mutex)
}

// Cache returns the in-memory conversation context cache.
func (s *ChatService) Cache() *ConversationCache {
	return s.cache
}

// SetOnCancelConversation registers an optional hook invoked whenever CancelAllInConversation runs
// (for example, to cancel in-process hosted A2A executions and pending approval waits immediately).
func (s *ChatService) SetOnCancelConversation(fn func(conversationID string)) {
	s.mu.Lock()
	s.onCancelConversation = fn
	s.mu.Unlock()
}

// SetUsageRecorder attaches a token usage recorder for remote A2A agent invocations.
func (s *ChatService) SetUsageRecorder(recorder domain.TokenUsageRecorder) {
	s.usageRecorder = recorder
}

// SetConclusionCardService wires optional automatic conclusion card generation on round completion.
func (s *ChatService) SetConclusionCardService(svc *ConclusionCardService) {
	s.mu.Lock()
	s.conclusionCardSvc = svc
	s.mu.Unlock()
}

// SetCheckpointRepo wires SQLite persistence for resumable timeout breakpoints.
func (s *ChatService) SetCheckpointRepo(repo domain.TaskCheckpointRepository) {
	s.mu.Lock()
	s.checkpointRepo = repo
	s.mu.Unlock()
}

// SetSettingRepo wires AppSetting lookup for runtime agent timeout configuration.
func (s *ChatService) SetSettingRepo(repo domain.SettingRepository) {
	s.mu.Lock()
	s.settingRepo = repo
	s.mu.Unlock()
}

// SetAgentWaitTimeout overrides the default 2-hour agent wait timeout (primarily for tests).
func (s *ChatService) SetAgentWaitTimeout(d time.Duration) {
	s.mu.Lock()
	s.agentWaitTimeout = d
	s.mu.Unlock()
}

// SetAgentTimeoutPolicy overrides both the agent wait timeout and hosted fallback grace window.
func (s *ChatService) SetAgentTimeoutPolicy(waitTimeout, fallbackGrace time.Duration) {
	s.mu.Lock()
	s.agentWaitTimeout = waitTimeout
	s.fallbackGrace = fallbackGrace
	s.mu.Unlock()
}

func (s *ChatService) registerDispatch(conversationID string) (string, context.Context, context.CancelFunc) {
	dispatchID := domain.NewID("disp_")
	ctx, cancel := context.WithCancel(obs.WithAttribution(context.Background(), obs.Attribution{ConversationID: conversationID}))
	s.mu.Lock()
	if s.activeDispatches[conversationID] == nil {
		s.activeDispatches[conversationID] = make(map[string]context.CancelFunc)
	}
	s.activeDispatches[conversationID][dispatchID] = cancel
	s.mu.Unlock()
	return dispatchID, ctx, cancel
}

func (s *ChatService) unregisterDispatch(conversationID, dispatchID string) {
	s.mu.Lock()
	if m := s.activeDispatches[conversationID]; m != nil {
		delete(m, dispatchID)
		if len(m) == 0 {
			delete(s.activeDispatches, conversationID)
		}
	}
	s.mu.Unlock()
}

// GetOrCreateDirectConversation returns the existing 1-on-1 conversation for agentID or creates one.
// A per-agent lock plus a transaction closes the check-then-create (TOCTOU) race that could
// otherwise create duplicate direct conversations under concurrent requests.
func (s *ChatService) GetOrCreateDirectConversation(ctx context.Context, agentID string) (*domain.Conversation, error) {
	agent, err := s.agentSvc.GetByID(ctx, agentID)
	if err != nil {
		return nil, err
	}

	lock := s.agentDirectLock(agent.ID)
	lock.Lock()
	defer lock.Unlock()

	existing, err := s.convRepo.FindDirectByAgentID(ctx, agent.ID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	conv := &domain.Conversation{
		ID:        domain.NewID("conv_"),
		Type:      domain.ConversationTypeDirect,
		Title:     agent.Name,
		GroupMode: domain.GroupModeBroadcast,
	}
	member := &domain.ConversationMember{
		ID:             domain.NewID("mem_"),
		ConversationID: conv.ID,
		AgentID:        agent.ID,
		A2AContextID:   a2a.NewContextID(),
		SortOrder:      0,
		JoinedAt:       time.Now(),
	}
	if err := s.convRepo.Transaction(ctx, func(tx *gorm.DB) error {
		txConv := s.convRepo.WithTx(tx)
		if err := txConv.Create(ctx, conv); err != nil {
			return err
		}
		return txConv.AddMember(ctx, member)
	}); err != nil {
		return nil, err
	}
	conv.Members = []domain.ConversationMember{*member}
	return conv, nil
}
