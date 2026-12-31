package service

import (
	"context"
	"encoding/json"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
	"time"
)

func (s *ChatService) cancelPendingPlaceholder(conversationID, agentID string, msg *domain.Message, run *domain.TaskRun) {
	now := time.Now()
	attr := obs.Attribution{ConversationID: conversationID, AgentID: agentID}
	if run != nil {
		attr.TaskRunID = run.ID
	}
	ctx := obs.WithAttribution(context.Background(), attr)
	logger := obs.Logger(ctx)
	if run != nil {
		run.FinishedAt = &now
		run.LatencyMS = now.Sub(run.StartedAt).Milliseconds()
		run.Status = string(domain.MessageStatusCanceled)
		if err := s.runRepo.Update(ctx, run); err != nil {
			logger.Error("persist canceled task run failed", "error", err)
		}
	}
	if msg != nil {
		if err := s.msgRepo.UpdateStatus(ctx, msg.ID, domain.MessageStatusCanceled, "", ""); err != nil {
			logger.Error("persist canceled message status failed", "message_id", msg.ID, "error", err)
		}
		taskRunID := ""
		var latencyMS int64
		if run != nil {
			taskRunID = run.ID
			latencyMS = run.LatencyMS
		}
		s.publish(conversationID, domain.StreamEnvelope{
			Event:          "message.done",
			ConversationID: conversationID,
			MessageID:      msg.ID,
			AgentID:        agentID,
			TaskRunID:      taskRunID,
			Data: map[string]any{
				"status":     domain.MessageStatusCanceled,
				"latency_ms": latencyMS,
			},
		})
	}
}

func (s *ChatService) finishWithError(conversationID, agentID string, msg *domain.Message, run *domain.TaskRun, err error) {
	now := time.Now()
	run.FinishedAt = &now
	run.LatencyMS = now.Sub(run.StartedAt).Milliseconds()
	run.Status = string(domain.MessageStatusFailed)
	ctx := obs.WithAttribution(context.Background(), obs.Attribution{ConversationID: conversationID, TaskRunID: run.ID, AgentID: agentID})
	logger := obs.Logger(ctx)
	if updateErr := s.runRepo.Update(ctx, run); updateErr != nil {
		logger.Error("persist failed task run failed", "error", updateErr)
	}
	if updateErr := s.msgRepo.UpdateStatus(ctx, msg.ID, domain.MessageStatusFailed, "", err.Error()); updateErr != nil {
		logger.Error("persist failed message status failed", "message_id", msg.ID, "error", updateErr)
	}

	s.publish(conversationID, domain.StreamEnvelope{
		Event:          "message.error",
		ConversationID: conversationID,
		MessageID:      msg.ID,
		AgentID:        agentID,
		TaskRunID:      run.ID,
		Data: map[string]any{
			"error":      err.Error(),
			"latency_ms": run.LatencyMS,
		},
	})
}

// RecoverStaleRuns marks any orphaned streaming/pending messages and task runs left behind
// by a previous process crash or restart as canceled so the UI never stays stuck spinning,
// and restores any mid-resume checkpoints back to active so users can still resume with "继续".
func (s *ChatService) RecoverStaleRuns(ctx context.Context) (int64, int64, error) {
	msgsCount, err := s.msgRepo.RecoverStaleProcessing(ctx)
	if err != nil {
		return 0, 0, err
	}
	runsCount, err := s.runRepo.RecoverStaleProcessing(ctx)
	if err != nil {
		return msgsCount, 0, err
	}
	s.mu.Lock()
	cpRepo := s.checkpointRepo
	s.mu.Unlock()
	if cpRepo != nil {
		_, _ = cpRepo.RecoverStaleResuming(ctx)
	}
	return msgsCount, runsCount, nil
}

// CancelTask cancels a single running task locally and sends A2A tasks/cancel.
func (s *ChatService) CancelTask(ctx context.Context, taskRunID string) error {
	s.mu.Lock()
	active, ok := s.activeTasks[taskRunID]
	s.mu.Unlock()
	if !ok {
		return nil
	}

	// Cancel local context immediately so runAgentStream unblocks without waiting on upstream HTTP.
	active.cancel()

	active.mu.Lock()
	a2aTaskID := active.a2aTaskID
	active.mu.Unlock()

	if a2aTaskID != "" {
		authHeader := s.agentSvc.DecryptAuthHeader(active.agent)
		go func() {
			cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = s.client.CancelTask(cancelCtx, active.agent, authHeader, a2aTaskID)
		}()
	}
	return nil
}

// CancelAllInConversation cancels all active dispatch loops (including round-robin & moderator
// synthesis), all active streaming tasks, any in-process hosted executions/approvals, and cleans up
// any orphaned or not-yet-started streaming/pending messages persisted in SQLite.
func (s *ChatService) CancelAllInConversation(ctx context.Context, conversationID string) error {
	if err := s.EnsureConversationExists(ctx, conversationID); err != nil {
		return err
	}
	s.mu.Lock()
	var dispatchCancels []context.CancelFunc
	if dispatches := s.activeDispatches[conversationID]; len(dispatches) > 0 {
		dispatchCancels = make([]context.CancelFunc, 0, len(dispatches))
		for _, fn := range dispatches {
			dispatchCancels = append(dispatchCancels, fn)
		}
		delete(s.activeDispatches, conversationID)
	}
	var ids []string
	activeMsgIDs := make(map[string]struct{})
	for id, t := range s.activeTasks {
		if t.conversationID == conversationID {
			ids = append(ids, id)
			if t.messageID != "" {
				activeMsgIDs[t.messageID] = struct{}{}
			}
		}
	}
	onCancelConv := s.onCancelConversation
	s.mu.Unlock()

	// 1. Cancel all group/direct dispatch loops first so round-robin cannot advance to the next speaker/round
	//    and moderator mode cannot start a post-specialist synthesis turn.
	for _, cancelFn := range dispatchCancels {
		cancelFn()
	}

	logger := obs.Logger(obs.WithAttribution(ctx, obs.Attribution{ConversationID: conversationID}))
	// 2. Cancel all active streaming tasks and trigger A2A tasks/cancel.
	for _, id := range ids {
		if cancelErr := s.CancelTask(ctx, id); cancelErr != nil {
			logger.Warn("cancel active task failed", "task_run_id", id, "error", cancelErr)
		}
	}

	// 3. Cancel in-process hosted A2A executions & pending approval waits for this conversation immediately.
	if onCancelConv != nil {
		onCancelConv(conversationID)
	}

	// 4. Clean up any orphaned or not-yet-started streaming/pending messages not currently in activeTasks.
	if processingMsgs, err := s.msgRepo.ListProcessingByConversation(ctx, conversationID); err == nil {
		for _, m := range processingMsgs {
			if _, stillActive := activeMsgIDs[m.ID]; stillActive {
				continue
			}
			if updateErr := s.msgRepo.UpdateStatus(ctx, m.ID, domain.MessageStatusCanceled, "", ""); updateErr != nil {
				logger.Error("persist canceled orphan message failed", "message_id", m.ID, "error", updateErr)
			}
			agentID := ""
			if m.SenderAgentID != nil {
				agentID = *m.SenderAgentID
			}
			s.publish(conversationID, domain.StreamEnvelope{
				Event:          "message.done",
				ConversationID: conversationID,
				MessageID:      m.ID,
				AgentID:        agentID,
				Data: map[string]any{
					"status": domain.MessageStatusCanceled,
				},
			})
		}
	}
	if err := s.runRepo.CancelProcessingByConversation(ctx, conversationID); err != nil {
		logger.Error("cancel processing task runs failed", "error", err)
	}

	if len(dispatchCancels) == 0 {
		s.publish(conversationID, domain.StreamEnvelope{
			Event:          "round.done",
			ConversationID: conversationID,
			Data: map[string]any{
				"canceled":                     true,
				"can_generate_conclusion_card": false,
			},
		})
	}
	return nil
}

func (s *ChatService) publish(conversationID string, env domain.StreamEnvelope) {
	if s.pub != nil {
		s.pub.Publish(conversationID, env)
	}
}

// Shutdown cancels all active dispatches/streams, waits (bounded by ctx) for dispatch
// goroutines to unwind, and drains the background memory maintenance queue.
func (s *ChatService) Shutdown(ctx context.Context) {
	if s == nil {
		return
	}
	s.mu.Lock()
	var dispatchCancels []context.CancelFunc
	for convID, m := range s.activeDispatches {
		for _, fn := range m {
			dispatchCancels = append(dispatchCancels, fn)
		}
		delete(s.activeDispatches, convID)
	}
	var taskCancels []context.CancelFunc
	for _, t := range s.activeTasks {
		taskCancels = append(taskCancels, t.cancel)
	}
	onCancelConv := s.onCancelConversation
	s.mu.Unlock()

	for _, fn := range dispatchCancels {
		fn()
	}
	for _, fn := range taskCancels {
		fn()
	}
	if onCancelConv != nil {
		// Best-effort: cancel in-process hosted executions for every known conversation.
		if s.convRepo != nil {
			if convs, err := s.convRepo.List(ctx); err == nil {
				for _, c := range convs {
					onCancelConv(c.ID)
				}
			}
		}
	}

	done := make(chan struct{})
	go func() {
		s.runWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	if s.maint != nil {
		s.maint.stop(ctx)
	}
}

// PostScheduledAgentMessage persists a completed scheduled-agent report message into the
// target conversation so users can review scheduled cleanup logs directly in the chat timeline.
func (s *ChatService) PostScheduledAgentMessage(ctx context.Context, conversationID, agentID, markdownText string) (*domain.Message, error) {
	if s == nil || s.msgRepo == nil {
		return nil, domain.NewInternalError(nil)
	}
	partsJSON, err := json.Marshal([]domain.Part{{Kind: "text", Text: markdownText}})
	if err != nil {
		return nil, domain.NewInternalError(err)
	}
	agentIDCopy := agentID
	msg := &domain.Message{
		ID:             domain.NewID("msg_"),
		ConversationID: conversationID,
		SenderType:     domain.SenderTypeAgent,
		SenderAgentID:  &agentIDCopy,
		PartsJSON:      string(partsJSON),
		Status:         domain.MessageStatusCompleted,
		CreatedAt:      time.Now(),
	}
	if err := s.msgRepo.Create(ctx, msg); err != nil {
		return nil, err
	}
	if s.convRepo != nil {
		_ = s.convRepo.Touch(ctx, conversationID)
	}
	return msg, nil
}
