package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/llm"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/a2aproject/a2a-go/a2a"
	"gorm.io/gorm"
	"strings"
	"time"
	"unicode/utf8"
)

// SendMessage persists the user's message (text + optional attachments), recalls memory, and triggers A2A streaming
// for either a 1-on-1 direct conversation or a multi-agent group conversation.
func (s *ChatService) SendMessage(ctx context.Context, conversationID string, text string, attachmentIDs []string, mentionAgentIDs []string) (*SendMessageResult, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(attachmentIDs) == 0 {
		return nil, domain.NewValidationError("message text or attachments required")
	}
	if utf8.RuneCountInString(trimmed) > domain.MaxMessageTextRunes {
		return nil, domain.NewValidationError("message text exceeds maximum length of %d characters", domain.MaxMessageTextRunes)
	}

	conv, err := s.convRepo.GetByID(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if len(conv.Members) == 0 {
		return nil, domain.NewValidationError("conversation has no agent members")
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
			return nil, domain.NewInternalError(fmt.Errorf("load member agent: %w", err))
		}
		targets = []memberTarget{{member: member, agent: agent}}
	}

	// Load attachments. For direct chat, enforce strict upfront modality check;
	// for group chat, individual agents handle modality check independently in dispatchGroupConcurrent.
	var attachments []domain.Attachment
	if len(attachmentIDs) > 0 && s.fileSvc != nil {
		attachments, err = s.fileSvc.LoadAttachments(ctx, attachmentIDs)
		if err != nil {
			return nil, domain.NewInternalError(fmt.Errorf("load attachments: %w", err))
		}
		if conv.Type == domain.ConversationTypeDirect {
			if err := s.fileSvc.ValidateAgentInputModes(targets[0].agent, attachments); err != nil {
				return nil, err
			}
		}
	}

	// Build stored parts (lightweight URI references). Transport parts (inline base64) are
	// materialized later inside the async dispatch goroutine so large attachments never block
	// the HTTP request that enqueues the turn.
	storedParts := make([]domain.Part, 0, 1+len(attachments))
	if trimmed != "" {
		storedParts = append(storedParts, domain.Part{Kind: "text", Text: trimmed})
	}
	if len(attachments) > 0 && s.fileSvc != nil {
		storedParts = append(storedParts, s.fileSvc.BuildStoredFileParts(attachments)...)
	}

	userPartsJSON, _ := json.Marshal(storedParts)
	userMsg := &domain.Message{
		ID:             domain.NewID("msg_"),
		ConversationID: conv.ID,
		SenderType:     domain.SenderTypeUser,
		PartsJSON:      string(userPartsJSON),
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      time.Now(),
	}

	// Persist the user message, attachment bindings, conversation touch, and all agent
	// placeholders/task runs atomically: a mid-way failure can no longer leave a user message
	// without its agent placeholders (or bindings without a message).
	var refs []AgentRunRef
	var runs []*domain.TaskRun
	var agentMsgs []*domain.Message
	if conv.Type == domain.ConversationTypeGroup {
		refs = make([]AgentRunRef, 0, len(targets))
		runs = make([]*domain.TaskRun, 0, len(targets))
		agentMsgs = make([]*domain.Message, 0, len(targets))
		for i, t := range targets {
			agentMsg, run := buildAgentPlaceholder(conv.ID, t.agent, t.member.A2AContextID, time.Duration(i+1)*time.Millisecond)
			if conv.GroupMode == domain.GroupModeRoundRobin && i > 0 {
				agentMsg.Status = domain.MessageStatusPending
			}
			agentMsgs = append(agentMsgs, agentMsg)
			runs = append(runs, run)
			refs = append(refs, AgentRunRef{Message: agentMsg, TaskRunID: run.ID})
		}
	} else {
		target := targets[0]
		agentMsg, run := buildAgentPlaceholder(conv.ID, target.agent, target.member.A2AContextID, time.Millisecond)
		agentMsgs = []*domain.Message{agentMsg}
		runs = []*domain.TaskRun{run}
	}

	if err := s.convRepo.Transaction(ctx, func(tx *gorm.DB) error {
		txConv := s.convRepo.WithTx(tx)
		txMsg := s.msgRepo.WithTx(tx)
		txRun := s.runRepo.WithTx(tx)
		if err := txMsg.Create(ctx, userMsg); err != nil {
			return err
		}
		if len(attachmentIDs) > 0 && s.fileSvc != nil {
			if err := s.fileSvc.BindToMessageTx(ctx, tx, attachmentIDs, userMsg.ID); err != nil {
				return err
			}
		}
		if err := txConv.Touch(ctx, conv.ID); err != nil {
			return err
		}
		for i := range agentMsgs {
			if err := txMsg.Create(ctx, agentMsgs[i]); err != nil {
				return err
			}
			if err := txRun.Create(ctx, runs[i]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	// Observers are intentionally skipped inside the transaction; drop any cached snapshot so
	// subsequent reads rebuild from committed state.
	if s.cache != nil {
		s.cache.InvalidateConversation(conv.ID)
	}

	// Group chat path: dispatch concurrently or sequentially (round-robin).
	if conv.Type == domain.ConversationTypeGroup {
		dispatchID, dispatchCtx, dispatchCancel := s.registerDispatch(conv.ID)
		s.runWG.Add(1)
		if conv.GroupMode == domain.GroupModeRoundRobin {
			go func() {
				defer func() {
					s.runWG.Done()
					dispatchCancel()
					s.unregisterDispatch(conv.ID, dispatchID)
				}()
				s.dispatchGroupRoundRobin(dispatchCtx, conv, userMsg.ID, trimmed, attachments, targets, refs, runs)
			}()
		} else {
			sharedHistory := s.buildGroupSharedHistory(ctx, conv.ID, userMsg.ID, 24)
			go func() {
				defer func() {
					s.runWG.Done()
					dispatchCancel()
					s.unregisterDispatch(conv.ID, dispatchID)
				}()
				s.dispatchGroupConcurrent(dispatchCtx, conv, userMsg.ID, trimmed, attachments, sharedHistory, targets, refs, runs)
			}()
		}

		return &SendMessageResult{
			UserMessage:   userMsg,
			AgentMessages: refs,
		}, nil
	}

	// Direct 1-on-1 chat path
	target := targets[0]
	agentMsg, run := agentMsgs[0], runs[0]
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

	dispatchID, dispatchCtx, dispatchCancel := s.registerDispatch(conv.ID)
	s.runWG.Add(1)
	go func() {
		defer func() {
			s.runWG.Done()
			dispatchCancel()
			s.unregisterDispatch(conv.ID, dispatchID)
		}()
		transportParts, err := s.buildTransportParts(dispatchCtx, trimmed, attachments)
		if err != nil {
			s.finishWithError(conv.ID, target.agent.ID, agentMsg, run, err)
			return
		}
		s.runAgentStream(dispatchCtx, conv.ID, target.agent, target.member.A2AContextID, userMsg.ID, trimmed, agentMsg, run, transportParts, metadata)
	}()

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

// buildTransportParts materializes A2A wire parts with inline base64 attachment bytes.
// Called from background dispatch goroutines, never from the HTTP request path.
func (s *ChatService) buildTransportParts(ctx context.Context, text string, attachments []domain.Attachment) ([]domain.Part, error) {
	parts := make([]domain.Part, 0, 1+len(attachments))
	if text != "" {
		parts = append(parts, domain.Part{Kind: "text", Text: text})
	}
	if len(attachments) > 0 && s.fileSvc != nil {
		wireFiles, err := s.fileSvc.BuildTransportFileParts(ctx, attachments)
		if err != nil {
			return nil, err
		}
		parts = append(parts, wireFiles...)
	}
	return parts, nil
}

func (s *ChatService) runAgentStream(
	parentCtx context.Context,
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
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if parentCtx.Err() != nil {
		s.cancelPendingPlaceholder(conversationID, agent.ID, agentMsg, run)
		return
	}
	runAttr := obs.Attribution{ConversationID: conversationID, TaskRunID: run.ID, AgentID: agent.ID}
	parentCtx = obs.WithAttribution(parentCtx, runAttr)
	bgCtx := obs.WithAttribution(context.Background(), runAttr)
	logger := obs.Logger(bgCtx)

	timeout := 3 * time.Minute
	if agent.HarnessConfig != nil && agent.HarnessConfig.Enabled {
		timeout = 10 * time.Minute
	}
	taskCtx, cancel := context.WithTimeout(parentCtx, timeout)
	active := &activeTask{
		cancel:         cancel,
		conversationID: conversationID,
		messageID:      agentMsg.ID,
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

	// Transition queued (pending) round-robin placeholders into active streaming right as their
	// visible turn begins, and anchor run.StartedAt to the turn start so elapsed latency is accurate.
	nowStart := time.Now()
	run.StartedAt = nowStart
	run.Status = string(domain.MessageStatusStreaming)
	if err := s.runRepo.Update(bgCtx, run); err != nil {
		logger.Warn("persist streaming task run start failed", "error", err)
	}
	if agentMsg.Status == domain.MessageStatusPending {
		agentMsg.Status = domain.MessageStatusStreaming
		if err := s.msgRepo.UpdateStatus(bgCtx, agentMsg.ID, domain.MessageStatusStreaming, "", ""); err != nil {
			logger.Warn("persist streaming message status transition failed", "message_id", agentMsg.ID, "error", err)
		}
	}

	s.publish(conversationID, domain.StreamEnvelope{
		Event:          "message.start",
		ConversationID: conversationID,
		MessageID:      agentMsg.ID,
		AgentID:        agent.ID,
		TaskRunID:      run.ID,
		Data: map[string]any{
			"started_at_ms": run.StartedAt.UnixMilli(),
		},
	})

	reqMeta := make(map[string]any, len(metadata)+4)
	for k, v := range metadata {
		reqMeta[k] = v
	}
	reqMeta["conversation_id"] = conversationID
	reqMeta["message_id"] = agentMsg.ID
	reqMeta["user_message_id"] = userMsgID
	reqMeta["task_run_id"] = run.ID

	authHeader := s.agentSvc.DecryptAuthHeader(agent)
	stream, err := s.client.SendStreamingMessage(taskCtx, agent, authHeader, contextID, transportParts, reqMeta)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(taskCtx.Err(), context.Canceled) || errors.Is(parentCtx.Err(), context.Canceled) {
			s.cancelPendingPlaceholder(conversationID, agent.ID, agentMsg, run)
			return
		}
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

	var toolEventOrder []string
	toolEventsByID := make(map[string]map[string]any)
	var qaFindingOrder []string
	qaFindingsByID := make(map[string]any)
	var qaGovEvents []map[string]any
	finalStatus := domain.MessageStatusCompleted
	var finalErr string

	syncInFlightCache := func() {
		if s.cache == nil {
			return
		}
		var orderedTools []map[string]any
		if len(toolEventOrder) > 0 {
			orderedTools = make([]map[string]any, 0, len(toolEventOrder))
			for _, k := range toolEventOrder {
				if item := toolEventsByID[k]; item != nil {
					orderedTools = append(orderedTools, item)
				}
			}
		}
		var orderedFindings []any
		if len(qaFindingOrder) > 0 {
			orderedFindings = make([]any, 0, len(qaFindingOrder))
			for _, k := range qaFindingOrder {
				if item := qaFindingsByID[k]; item != nil {
					orderedFindings = append(orderedFindings, item)
				}
			}
		}
		s.cache.UpdateInFlight(conversationID, agentMsg.ID, fullText.String(), orderedTools, orderedFindings, qaGovEvents)
	}
	defer func() {
		if s.cache != nil {
			s.cache.ClearInFlight(agentMsg.ID)
		}
	}()

	flushDelta := func() {
		if pendingDelta.Len() == 0 {
			return
		}
		syncInFlightCache()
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

	for {
		var ev domain.A2AStreamEvent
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
		case <-taskCtx.Done():
			flushDelta()
			if errors.Is(taskCtx.Err(), context.Canceled) {
				finalStatus = domain.MessageStatusCanceled
			} else {
				finalStatus = domain.MessageStatusFailed
				finalErr = "任务执行超时: " + taskCtx.Err().Error()
			}
			goto streamDone
		}

		if ev.TaskID != "" {
			active.mu.Lock()
			active.a2aTaskID = ev.TaskID
			active.mu.Unlock()
			run.A2ATaskID = ev.TaskID
		}

		if ev.Err != nil {
			flushDelta()
			if errors.Is(ev.Err, context.Canceled) || errors.Is(taskCtx.Err(), context.Canceled) || errors.Is(parentCtx.Err(), context.Canceled) {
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
				syncInFlightCache()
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
					syncInFlightCache()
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
				syncInFlightCache()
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

	if (errors.Is(taskCtx.Err(), context.Canceled) || errors.Is(parentCtx.Err(), context.Canceled)) &&
		(finalStatus == domain.MessageStatusCompleted || finalStatus == domain.MessageStatusFailed) {
		finalStatus = domain.MessageStatusCanceled
		finalErr = ""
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
				if finalStatus == domain.MessageStatusCanceled {
					if st, _ := item["status"].(string); st == "awaiting_approval" || st == "running" {
						updated := make(map[string]any, len(item)+2)
						for mk, mv := range item {
							updated[mk] = mv
						}
						updated["event_type"] = "tool_result"
						updated["status"] = "canceled"
						if errStr, _ := updated["error"].(string); strings.TrimSpace(errStr) == "" {
							updated["error"] = "用户已停止回复"
						}
						item = updated
						s.publish(conversationID, domain.StreamEnvelope{
							Event:          "harness.tool_event",
							ConversationID: conversationID,
							MessageID:      agentMsg.ID,
							AgentID:        agent.ID,
							TaskRunID:      run.ID,
							Data:           updated,
						})
					}
				}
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
	if err := s.msgRepo.UpdateStatus(bgCtx, agentMsg.ID, finalStatus, string(finalPartsJSON), finalErr); err != nil {
		logger.Error("persist final message status failed", "message_id", agentMsg.ID, "status", finalStatus, "error", err)
	}
	if s.cache != nil {
		s.cache.ClearInFlight(agentMsg.ID)
	}

	now := time.Now()
	run.FinishedAt = &now
	run.LatencyMS = now.Sub(run.StartedAt).Milliseconds()
	run.Status = string(finalStatus)
	if err := s.runRepo.Update(bgCtx, run); err != nil {
		logger.Error("persist task run completion failed", "error", err)
	}
	if err := s.convRepo.Touch(bgCtx, conversationID); err != nil {
		logger.Warn("touch conversation failed", "error", err)
	}

	// Remote A2A agents do not execute through our local EinoProvider; record estimated usage when text was exchanged.
	if agent.Type == domain.AgentTypeRemote && s.usageRecorder != nil && (strings.TrimSpace(userText) != "" || strings.TrimSpace(replyText) != "") {
		estIn := llm.EstimateTextTokens(userText)
		estOut := llm.EstimateTextTokens(replyText)
		if estIn > 0 || estOut > 0 {
			s.usageRecorder.RecordUsage(context.Background(), domain.TokenUsageAttribution{
				ConversationID: conversationID,
				MessageID:      agentMsg.ID,
				TaskRunID:      run.ID,
				AgentID:        agent.ID,
				Source:         "remote_a2a",
			}, "remote_a2a", agent.Name, llm.NormalizeTokenUsage(estIn, estOut, 0, true))
		}
	}

	if finalStatus == domain.MessageStatusFailed {
		s.publish(conversationID, domain.StreamEnvelope{
			Event:          "message.error",
			ConversationID: conversationID,
			MessageID:      agentMsg.ID,
			AgentID:        agent.ID,
			TaskRunID:      run.ID,
			Data: map[string]any{
				"error":      finalErr,
				"latency_ms": run.LatencyMS,
			},
		})
		return
	}

	// Background memory maintenance: long-term extraction + automatic short-term context
	// compression, serialized and debounced per conversation to prevent group-chat storms.
	if finalStatus == domain.MessageStatusCompleted && s.memorySvc != nil {
		s.scheduleMemoryMaintenance(pendingMemoryTurn{
			agentID:        agent.ID,
			conversationID: conversationID,
			userMsgID:      userMsgID,
			userText:       userText,
			replyText:      replyText,
			agentMsgID:     agentMsg.ID,
			taskRunID:      run.ID,
		})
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
