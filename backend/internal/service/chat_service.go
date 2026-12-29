package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	a2acli "github.com/a2a-think-tank/backend/internal/a2a/client"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/repository"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/google/uuid"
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
	agentSvc  *AgentService
	convRepo  *repository.ConversationRepo
	msgRepo   *repository.MessageRepo
	runRepo   *repository.TaskRunRepo
	fileSvc   *FileService
	memorySvc *MemoryService
	client    *a2acli.Client
	pub       domain.EventPublisher

	mu          sync.Mutex
	activeTasks map[string]*activeTask // key: taskRunID
}

func NewChatService(
	agentSvc *AgentService,
	convRepo *repository.ConversationRepo,
	msgRepo *repository.MessageRepo,
	runRepo *repository.TaskRunRepo,
	fileSvc *FileService,
	memorySvc *MemoryService,
	client *a2acli.Client,
	pub domain.EventPublisher,
) *ChatService {
	return &ChatService{
		agentSvc:    agentSvc,
		convRepo:    convRepo,
		msgRepo:     msgRepo,
		runRepo:     runRepo,
		fileSvc:     fileSvc,
		memorySvc:   memorySvc,
		client:      client,
		pub:         pub,
		activeTasks: make(map[string]*activeTask),
	}
}

// GetOrCreateDirectConversation returns the existing 1-on-1 conversation for agentID or creates one.
func (s *ChatService) GetOrCreateDirectConversation(ctx context.Context, agentID string) (*domain.Conversation, error) {
	agent, err := s.agentSvc.GetByID(ctx, agentID)
	if err != nil {
		return nil, err
	}

	existing, err := s.convRepo.FindDirectByAgentID(ctx, agent.ID)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, repository.ErrNotFound) {
		return nil, err
	}

	conv := &domain.Conversation{
		ID:        "conv_" + uuid.NewString()[:8],
		Type:      domain.ConversationTypeDirect,
		Title:     agent.Name,
		GroupMode: domain.GroupModeBroadcast,
	}
	if err := s.convRepo.Create(ctx, conv); err != nil {
		return nil, err
	}

	member := &domain.ConversationMember{
		ID:             "mem_" + uuid.NewString()[:8],
		ConversationID: conv.ID,
		AgentID:        agent.ID,
		A2AContextID:   a2a.NewContextID(),
		SortOrder:      0,
		JoinedAt:       time.Now(),
	}
	if err := s.convRepo.AddMember(ctx, member); err != nil {
		return nil, err
	}
	conv.Members = []domain.ConversationMember{*member}
	return conv, nil
}

// BranchConversationInput configures creating a new conversation branched from a specific message.
type BranchConversationInput struct {
	MessageID     string `json:"message_id"`
	TargetAgentID string `json:"target_agent_id,omitempty"`
}

// BranchConversation creates a new direct conversation containing all messages from the source
// conversation up to and including in.MessageID. When branching from a group chat, it opens a
// 1-on-1 direct conversation with the message's agent (or requested TargetAgentID / moderator).
func (s *ChatService) BranchConversation(ctx context.Context, conversationID string, in BranchConversationInput) (*domain.Conversation, error) {
	msgID := strings.TrimSpace(in.MessageID)
	if msgID == "" {
		return nil, fmt.Errorf("message_id is required")
	}

	sourceConv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}

	targetMsg, err := s.msgRepo.GetByID(ctx, msgID)
	if err != nil {
		return nil, err
	}
	if targetMsg.ConversationID != conversationID {
		return nil, repository.ErrNotFound
	}

	// Resolve target agent for the new direct conversation.
	targetAgentID := strings.TrimSpace(in.TargetAgentID)
	if targetAgentID == "" && targetMsg.SenderAgentID != nil && strings.TrimSpace(*targetMsg.SenderAgentID) != "" {
		targetAgentID = strings.TrimSpace(*targetMsg.SenderAgentID)
	}
	if targetAgentID == "" && sourceConv.ModeratorAgentID != nil && strings.TrimSpace(*sourceConv.ModeratorAgentID) != "" {
		targetAgentID = strings.TrimSpace(*sourceConv.ModeratorAgentID)
	}
	if targetAgentID == "" && len(sourceConv.Members) > 0 {
		targetAgentID = sourceConv.Members[0].AgentID
	}
	if targetAgentID == "" {
		return nil, fmt.Errorf("cannot determine target agent for branch")
	}

	agent, err := s.agentSvc.GetByID(ctx, targetAgentID)
	if err != nil {
		return nil, err
	}

	// Load source messages up to and including targetMsg.
	sourceMsgs, err := s.msgRepo.ListByConversation(ctx, conversationID, domain.MaxPageLimit, 0)
	if err != nil {
		return nil, err
	}
	var prefix []domain.Message
	found := false
	for _, m := range sourceMsgs {
		prefix = append(prefix, m)
		if m.ID == targetMsg.ID {
			found = true
			break
		}
	}
	if !found {
		prefix = append(prefix, *targetMsg)
	}

	title := agent.Name + " · 分支"
	if sourceConv.Type == domain.ConversationTypeGroup {
		title = fmt.Sprintf("%s · 来自「%s」", agent.Name, sourceConv.Title)
	}

	newConv := &domain.Conversation{
		ID:         "conv_" + uuid.NewString()[:8],
		Type:       domain.ConversationTypeDirect,
		Title:      title,
		WorkingDir: sourceConv.WorkingDir,
		GroupMode:  domain.GroupModeBroadcast,
	}
	if err := s.convRepo.Create(ctx, newConv); err != nil {
		return nil, err
	}

	member := &domain.ConversationMember{
		ID:             "mem_" + uuid.NewString()[:8],
		ConversationID: newConv.ID,
		AgentID:        agent.ID,
		A2AContextID:   a2a.NewContextID(),
		SortOrder:      0,
		JoinedAt:       time.Now(),
	}
	if err := s.convRepo.AddMember(ctx, member); err != nil {
		return nil, err
	}

	baseTime := time.Now().Add(-time.Duration(len(prefix)) * time.Millisecond)
	for i, src := range prefix {
		status := src.Status
		if status == domain.MessageStatusStreaming || status == domain.MessageStatusPending {
			status = domain.MessageStatusCompleted
		}
		cloned := &domain.Message{
			ID:             "msg_" + uuid.NewString()[:8],
			ConversationID: newConv.ID,
			SenderType:     src.SenderType,
			SenderAgentID:  src.SenderAgentID,
			PartsJSON:      src.PartsJSON,
			Status:         status,
			ErrorMessage:   src.ErrorMessage,
			CreatedAt:      baseTime.Add(time.Duration(i) * time.Millisecond),
		}
		if err := s.msgRepo.Create(ctx, cloned); err != nil {
			return nil, err
		}
	}

	return s.convRepo.GetByID(ctx, newConv.ID)
}

func (s *ChatService) ListConversations(ctx context.Context) ([]domain.Conversation, error) {
	return s.convRepo.List(ctx)
}

// EnsureConversationExists verifies that the given conversation exists in storage.
func (s *ChatService) EnsureConversationExists(ctx context.Context, conversationID string) error {
	if strings.TrimSpace(conversationID) == "" {
		return repository.ErrNotFound
	}
	_, err := s.convRepo.GetByID(ctx, conversationID)
	return err
}

func (s *ChatService) ListMessages(ctx context.Context, conversationID string, limit, offset int) ([]domain.Message, error) {
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return nil, err
	}
	return s.msgRepo.ListByConversation(ctx, conversationID, limit, offset)
}

func (s *ChatService) ListTaskRuns(ctx context.Context, conversationID string, limit int) ([]domain.TaskRun, error) {
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return nil, err
	}
	return s.runRepo.ListByConversation(ctx, conversationID, limit)
}

// SendMessage persists the user's message (text + optional attachments), recalls memory, and triggers A2A streaming
// for either a 1-on-1 direct conversation or a multi-agent group conversation.
func (s *ChatService) SendMessage(ctx context.Context, conversationID string, text string, attachmentIDs []string, mentionAgentIDs []string) (*SendMessageResult, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(attachmentIDs) == 0 {
		return nil, fmt.Errorf("message text or attachments required")
	}
	if utf8.RuneCountInString(trimmed) > domain.MaxMessageTextRunes {
		return nil, fmt.Errorf("message text exceeds maximum length of %d characters", domain.MaxMessageTextRunes)
	}

	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if len(conv.Members) == 0 {
		return nil, fmt.Errorf("conversation has no agent members")
	}

	// Resolve targets first (for group @mention mode, fail fast before persisting if nobody is mentioned).
	var targets []memberTarget
	if conv.Type == domain.ConversationTypeGroup {
		targets, err = s.resolveGroupTargets(ctx, conv, trimmed, mentionAgentIDs)
		if err != nil {
			return nil, err
		}
	} else {
		member := conv.Members[0]
		agent, err := s.agentSvc.GetByID(ctx, member.AgentID)
		if err != nil {
			return nil, fmt.Errorf("load member agent: %w", err)
		}
		targets = []memberTarget{{member: member, agent: agent}}
	}

	// Load attachments. For direct chat, enforce strict upfront modality check;
	// for group chat, individual agents handle modality check independently in dispatchGroupConcurrent.
	var attachments []domain.Attachment
	if len(attachmentIDs) > 0 && s.fileSvc != nil {
		attachments, err = s.fileSvc.LoadAttachments(ctx, attachmentIDs)
		if err != nil {
			return nil, fmt.Errorf("load attachments: %w", err)
		}
		if conv.Type == domain.ConversationTypeDirect {
			if err := s.fileSvc.ValidateAgentInputModes(targets[0].agent, attachments); err != nil {
				return nil, err
			}
		}
	}

	// Build stored parts (lightweight URI references) and transport parts (inline bytes for A2A).
	storedParts := make([]domain.Part, 0, 1+len(attachments))
	transportParts := make([]domain.Part, 0, 1+len(attachments))
	if trimmed != "" {
		tp := domain.Part{Kind: "text", Text: trimmed}
		storedParts = append(storedParts, tp)
		transportParts = append(transportParts, tp)
	}
	if len(attachments) > 0 && s.fileSvc != nil {
		storedParts = append(storedParts, s.fileSvc.BuildStoredFileParts(attachments)...)
		wireFiles, err := s.fileSvc.BuildTransportFileParts(ctx, attachments)
		if err != nil {
			return nil, err
		}
		transportParts = append(transportParts, wireFiles...)
	}

	userPartsJSON, _ := json.Marshal(storedParts)
	userMsg := &domain.Message{
		ID:             "msg_" + uuid.NewString()[:8],
		ConversationID: conv.ID,
		SenderType:     domain.SenderTypeUser,
		PartsJSON:      string(userPartsJSON),
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      time.Now(),
	}
	if err := s.msgRepo.Create(ctx, userMsg); err != nil {
		return nil, err
	}
	if len(attachmentIDs) > 0 && s.fileSvc != nil {
		_ = s.fileSvc.BindToMessage(ctx, attachmentIDs, userMsg.ID)
	}
	_ = s.convRepo.Touch(ctx, conv.ID)

	// Group chat path: dispatch concurrently or sequentially (round-robin).
	if conv.Type == domain.ConversationTypeGroup {
		refs := make([]AgentRunRef, 0, len(targets))
		runs := make([]*domain.TaskRun, 0, len(targets))
		for i, t := range targets {
			agentMsg, run, err := s.createAgentPlaceholder(ctx, conv.ID, t.agent, t.member.A2AContextID, time.Duration(i+1)*time.Millisecond)
			if err != nil {
				return nil, err
			}
			refs = append(refs, AgentRunRef{Message: agentMsg, TaskRunID: run.ID})
			runs = append(runs, run)
		}

		if conv.GroupMode == domain.GroupModeRoundRobin {
			go s.dispatchGroupRoundRobin(conv, userMsg.ID, trimmed, attachments, transportParts, targets, refs, runs)
		} else {
			sharedHistory := s.buildGroupSharedHistory(ctx, conv.ID, userMsg.ID, 24)
			go s.dispatchGroupConcurrent(conv, userMsg.ID, trimmed, attachments, transportParts, sharedHistory, targets, refs, runs)
		}

		return &SendMessageResult{
			UserMessage:   userMsg,
			AgentMessages: refs,
		}, nil
	}

	// Direct 1-on-1 chat path
	target := targets[0]
	var recalled []domain.Memory
	metadata := map[string]any{}
	if s.memorySvc != nil {
		var memBlock string
		recalled, memBlock = s.memorySvc.BuildMemoryContext(ctx, target.agent.ID, conv.ID, trimmed)
		if memBlock != "" {
			metadata["memory_context"] = memBlock
		}
	}
	if wd := strings.TrimSpace(conv.WorkingDir); wd != "" {
		metadata["working_dir"] = wd
	}
	if len(metadata) == 0 {
		metadata = nil
	}

	agentMsg, run, err := s.createAgentPlaceholder(ctx, conv.ID, target.agent, target.member.A2AContextID, time.Millisecond)
	if err != nil {
		return nil, err
	}

	go s.runAgentStream(conv.ID, target.agent, target.member.A2AContextID, userMsg.ID, trimmed, agentMsg, run, transportParts, metadata)

	return &SendMessageResult{
		UserMessage: userMsg,
		AgentMessages: []AgentRunRef{
			{
				Message:   agentMsg,
				TaskRunID: run.ID,
			},
		},
		RecalledMemories: recalled,
	}, nil
}

func (s *ChatService) runAgentStream(
	conversationID string,
	agent *domain.Agent,
	contextID string,
	userMsgID string,
	userText string,
	agentMsg *domain.Message,
	run *domain.TaskRun,
	transportParts []domain.Part,
	metadata map[string]any,
) {
	timeout := 3 * time.Minute
	if agent.HarnessConfig != nil && agent.HarnessConfig.Enabled {
		timeout = 10 * time.Minute
	}
	taskCtx, cancel := context.WithTimeout(context.Background(), timeout)
	active := &activeTask{
		cancel:         cancel,
		conversationID: conversationID,
		agent:          agent,
	}
	s.mu.Lock()
	s.activeTasks[run.ID] = active
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.activeTasks, run.ID)
		s.mu.Unlock()
	}()

	s.publish(conversationID, domain.StreamEnvelope{
		Event:          "message.start",
		ConversationID: conversationID,
		MessageID:      agentMsg.ID,
		AgentID:        agent.ID,
		TaskRunID:      run.ID,
	})

	reqMeta := make(map[string]any, len(metadata)+3)
	for k, v := range metadata {
		reqMeta[k] = v
	}
	reqMeta["conversation_id"] = conversationID
	reqMeta["message_id"] = agentMsg.ID
	reqMeta["task_run_id"] = run.ID

	authHeader := s.agentSvc.DecryptAuthHeader(agent)
	stream, err := s.client.SendStreamingMessage(taskCtx, agent, authHeader, contextID, transportParts, reqMeta)
	if err != nil {
		s.finishWithError(conversationID, agent.ID, agentMsg, run, err)
		return
	}

	var fullText strings.Builder
	var pendingDelta strings.Builder
	pendingDeltaChunks := 0
	var flushTimer *time.Timer
	var flushTimerCh <-chan time.Time

	stopFlushTimer := func() {
		if flushTimer != nil {
			if !flushTimer.Stop() {
				select {
				case <-flushTimer.C:
				default:
				}
			}
			flushTimer = nil
			flushTimerCh = nil
		}
	}
	defer stopFlushTimer()

	flushDelta := func() {
		if pendingDelta.Len() == 0 {
			return
		}
		s.publish(conversationID, domain.StreamEnvelope{
			Event:          "message.delta",
			ConversationID: conversationID,
			MessageID:      agentMsg.ID,
			AgentID:        agent.ID,
			TaskRunID:      run.ID,
			Data: map[string]any{
				"part_index": 0,
				"kind":       "text",
				"delta":      pendingDelta.String(),
			},
		})
		pendingDelta.Reset()
		pendingDeltaChunks = 0
		stopFlushTimer()
	}

	var toolEventOrder []string
	toolEventsByID := make(map[string]map[string]any)
	var qaFindingOrder []string
	qaFindingsByID := make(map[string]any)
	var qaGovEvents []map[string]any
	finalStatus := domain.MessageStatusCompleted
	var finalErr string

	for {
		var ev a2acli.StreamEvent
		var ok bool
		select {
		case ev, ok = <-stream:
			if !ok {
				flushDelta()
				goto streamDone
			}
		case <-flushTimerCh:
			flushTimer = nil
			flushTimerCh = nil
			flushDelta()
			continue
		}

		if ev.TaskID != "" {
			active.mu.Lock()
			active.a2aTaskID = ev.TaskID
			active.mu.Unlock()
			run.A2ATaskID = ev.TaskID
		}

		if ev.Err != nil {
			flushDelta()
			if errors.Is(ev.Err, context.Canceled) {
				finalStatus = domain.MessageStatusCanceled
			} else {
				finalStatus = domain.MessageStatusFailed
				finalErr = ev.Err.Error()
			}
			break
		}

		if len(ev.DataParts) > 0 {
			flushDelta()
		}

		for _, dp := range ev.DataParts {
			kind, _ := dp["kind"].(string)
			switch kind {
			case "harness_event":
				key, _ := dp["execution_id"].(string)
				if key == "" {
					key, _ = dp["tool_call_id"].(string)
				}
				if key != "" {
					if _, exists := toolEventsByID[key]; !exists {
						toolEventOrder = append(toolEventOrder, key)
					}
					toolEventsByID[key] = dp
				}
				s.publish(conversationID, domain.StreamEnvelope{
					Event:          "harness.tool_event",
					ConversationID: conversationID,
					MessageID:      agentMsg.ID,
					AgentID:        agent.ID,
					TaskRunID:      run.ID,
					Data:           dp,
				})
			case "qa_finding_artifact":
				if fObj, ok := dp["finding"]; ok && fObj != nil {
					fKey := ""
					if fm, ok := fObj.(map[string]any); ok {
						fKey, _ = fm["id"].(string)
					}
					if fKey == "" {
						fKey = fmt.Sprintf("f_%d", len(qaFindingOrder)+1)
					}
					if _, exists := qaFindingsByID[fKey]; !exists {
						qaFindingOrder = append(qaFindingOrder, fKey)
					}
					qaFindingsByID[fKey] = fObj
					s.publish(conversationID, domain.StreamEnvelope{
						Event:          "qa.finding",
						ConversationID: conversationID,
						MessageID:      agentMsg.ID,
						AgentID:        agent.ID,
						TaskRunID:      run.ID,
						Data:           dp,
					})
				}
			case "qa_governance_event":
				qaGovEvents = append(qaGovEvents, dp)
				s.publish(conversationID, domain.StreamEnvelope{
					Event:          "qa.governance",
					ConversationID: conversationID,
					MessageID:      agentMsg.ID,
					AgentID:        agent.ID,
					TaskRunID:      run.ID,
					Data:           dp,
				})
			case "context_compressed":
				s.publish(conversationID, domain.StreamEnvelope{
					Event:          "context.compressed",
					ConversationID: conversationID,
					MessageID:      agentMsg.ID,
					AgentID:        agent.ID,
					TaskRunID:      run.ID,
					Data:           dp,
				})
			}
		}

		if ev.Delta != "" {
			fullText.WriteString(ev.Delta)
			pendingDelta.WriteString(ev.Delta)
			pendingDeltaChunks++
			if pendingDeltaChunks >= streamDeltaBatchChunks {
				flushDelta()
			} else if flushTimer == nil {
				flushTimer = time.NewTimer(streamDeltaFlushDelay)
				flushTimerCh = flushTimer.C
			}
		}

		switch ev.State {
		case a2a.TaskStateCanceled:
			flushDelta()
			finalStatus = domain.MessageStatusCanceled
		case a2a.TaskStateInputRequired:
			flushDelta()
			finalStatus = domain.MessageStatusInputRequired
			s.publish(conversationID, domain.StreamEnvelope{
				Event:          "message.status",
				ConversationID: conversationID,
				MessageID:      agentMsg.ID,
				AgentID:        agent.ID,
				TaskRunID:      run.ID,
				Data:           map[string]any{"status": "input_required"},
			})
		case a2a.TaskStateFailed:
			flushDelta()
			finalStatus = domain.MessageStatusFailed
			if finalErr == "" {
				finalErr = "agent task failed"
			}
		}
	}

streamDone:
	flushDelta()

	if taskCtx.Err() == context.Canceled && finalStatus == domain.MessageStatusCompleted {
		finalStatus = domain.MessageStatusCanceled
	}

	replyText := fullText.String()
	finalParts := make([]domain.Part, 0, 4)
	if len(qaGovEvents) > 0 {
		finalParts = append(finalParts, domain.Part{
			Kind: "data",
			Data: map[string]any{
				"type":              "qa_governance",
				"governance_events": qaGovEvents,
			},
		})
	}
	if len(toolEventOrder) > 0 {
		ordered := make([]map[string]any, 0, len(toolEventOrder))
		for _, k := range toolEventOrder {
			if item := toolEventsByID[k]; item != nil {
				ordered = append(ordered, item)
			}
		}
		finalParts = append(finalParts, domain.Part{
			Kind: "data",
			Data: map[string]any{
				"type":   "tool_events",
				"events": ordered,
			},
		})
	}
	if len(qaFindingOrder) > 0 {
		orderedFindings := make([]any, 0, len(qaFindingOrder))
		for _, k := range qaFindingOrder {
			if item := qaFindingsByID[k]; item != nil {
				orderedFindings = append(orderedFindings, item)
			}
		}
		finalParts = append(finalParts, domain.Part{
			Kind: "data",
			Data: map[string]any{
				"type":     "qa_findings",
				"findings": orderedFindings,
			},
		})
	}
	finalParts = append(finalParts, domain.Part{Kind: "text", Text: replyText})
	finalPartsJSON, _ := json.Marshal(finalParts)
	_ = s.msgRepo.UpdateStatus(context.Background(), agentMsg.ID, finalStatus, string(finalPartsJSON), finalErr)

	now := time.Now()
	run.FinishedAt = &now
	run.LatencyMS = now.Sub(run.StartedAt).Milliseconds()
	run.Status = string(finalStatus)
	_ = s.runRepo.Update(context.Background(), run)
	_ = s.convRepo.Touch(context.Background(), conversationID)

	if finalStatus == domain.MessageStatusFailed {
		s.publish(conversationID, domain.StreamEnvelope{
			Event:          "message.error",
			ConversationID: conversationID,
			MessageID:      agentMsg.ID,
			AgentID:        agent.ID,
			TaskRunID:      run.ID,
			Data:           map[string]any{"error": finalErr},
		})
		return
	}

	// Background memory maintenance: long-term extraction + automatic short-term context compression.
	if finalStatus == domain.MessageStatusCompleted && s.memorySvc != nil {
		go func() {
			bgCtx, bgCancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer bgCancel()
			s.memorySvc.ExtractAndStoreFromTurn(bgCtx, agent.ID, conversationID, userMsgID, userText, replyText)
			if res, err := s.memorySvc.MaybeCompactContext(bgCtx, conversationID); err == nil && res != nil && res.Compressed {
				s.publish(conversationID, domain.StreamEnvelope{
					Event:          "context.compressed",
					ConversationID: conversationID,
					MessageID:      agentMsg.ID,
					AgentID:        agent.ID,
					TaskRunID:      run.ID,
					Data: map[string]any{
						"kind":                "context_compressed",
						"compressed_count":    res.CompressedCount,
						"before_runes":        res.BeforeRunes,
						"after_runes":         res.AfterRunes,
						"summary":             res.RollingSummary,
						"summary_upto_msg_id": res.SummaryUptoMsgID,
					},
				})
			}
		}()
	}

	s.publish(conversationID, domain.StreamEnvelope{
		Event:          "message.done",
		ConversationID: conversationID,
		MessageID:      agentMsg.ID,
		AgentID:        agent.ID,
		TaskRunID:      run.ID,
		Data: map[string]any{
			"status":     finalStatus,
			"latency_ms": run.LatencyMS,
		},
	})
}

func (s *ChatService) finishWithError(conversationID, agentID string, msg *domain.Message, run *domain.TaskRun, err error) {
	now := time.Now()
	run.FinishedAt = &now
	run.LatencyMS = now.Sub(run.StartedAt).Milliseconds()
	run.Status = string(domain.MessageStatusFailed)
	_ = s.runRepo.Update(context.Background(), run)
	_ = s.msgRepo.UpdateStatus(context.Background(), msg.ID, domain.MessageStatusFailed, "", err.Error())

	s.publish(conversationID, domain.StreamEnvelope{
		Event:          "message.error",
		ConversationID: conversationID,
		MessageID:      msg.ID,
		AgentID:        agentID,
		TaskRunID:      run.ID,
		Data:           map[string]any{"error": err.Error()},
	})
}

// CancelTask cancels a single running task locally and sends A2A tasks/cancel.
func (s *ChatService) CancelTask(ctx context.Context, taskRunID string) error {
	s.mu.Lock()
	active, ok := s.activeTasks[taskRunID]
	s.mu.Unlock()
	if !ok {
		return nil
	}

	active.mu.Lock()
	a2aTaskID := active.a2aTaskID
	active.mu.Unlock()

	if a2aTaskID != "" {
		authHeader := s.agentSvc.DecryptAuthHeader(active.agent)
		_ = s.client.CancelTask(ctx, active.agent, authHeader, a2aTaskID)
	}
	active.cancel()
	return nil
}

// CancelAllInConversation cancels all active tasks belonging to a conversation.
func (s *ChatService) CancelAllInConversation(ctx context.Context, conversationID string) error {
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return err
	}
	s.mu.Lock()
	var ids []string
	for id, t := range s.activeTasks {
		if t.conversationID == conversationID {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()

	for _, id := range ids {
		_ = s.CancelTask(ctx, id)
	}
	return nil
}

func (s *ChatService) publish(conversationID string, env domain.StreamEnvelope) {
	if s.pub != nil {
		s.pub.Publish(conversationID, env)
	}
}
