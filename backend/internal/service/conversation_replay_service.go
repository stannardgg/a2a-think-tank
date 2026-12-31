package service

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// ConversationReplayService aggregates messages, task runs, tool executions, QA findings and
// conclusion cards into a single chronologically ordered replay timeline.
type ConversationReplayService struct {
	convRepo domain.ConversationRepository
	msgRepo  domain.MessageRepository
	runRepo  domain.TaskRunRepository
	toolRepo domain.ToolExecutionRepository
	qaRepo   domain.QARunRepository
	cardRepo domain.ConclusionCardRepository
	agentSvc *AgentService
}

func NewConversationReplayService(
	convRepo domain.ConversationRepository,
	msgRepo domain.MessageRepository,
	runRepo domain.TaskRunRepository,
	toolRepo domain.ToolExecutionRepository,
	qaRepo domain.QARunRepository,
	cardRepo domain.ConclusionCardRepository,
	agentSvc *AgentService,
) *ConversationReplayService {
	return &ConversationReplayService{
		convRepo: convRepo,
		msgRepo:  msgRepo,
		runRepo:  runRepo,
		toolRepo: toolRepo,
		qaRepo:   qaRepo,
		cardRepo: cardRepo,
		agentSvc: agentSvc,
	}
}

type replayCandidate struct {
	step     domain.ReplayStep
	priority int
	seq      int
}

// BuildTimeline builds the ordered replay timeline for a conversation or a specific card scope.
func (s *ConversationReplayService) BuildTimeline(ctx context.Context, conversationID, cardID, fromMsgID, toMsgID string) (*domain.ReplayTimeline, error) {
	conversationID = strings.TrimSpace(conversationID)
	if s == nil || s.convRepo == nil || s.msgRepo == nil {
		return nil, domain.NewInternalError(nil)
	}
	if _, err := s.convRepo.GetByID(ctx, conversationID); err != nil {
		if isNotFound(err) {
			return nil, domain.NewNotFoundError("conversation not found")
		}
		return nil, domain.NewInternalError(err)
	}

	timeline := &domain.ReplayTimeline{ConversationID: conversationID}
	var targetCard *domain.ConclusionCard
	if cid := strings.TrimSpace(cardID); cid != "" && s.cardRepo != nil {
		card, err := s.cardRepo.GetByID(ctx, cid)
		if err != nil {
			if isNotFound(err) {
				return nil, domain.NewNotFoundError("conclusion card not found")
			}
			return nil, domain.NewInternalError(err)
		}
		if card.ConversationID != conversationID {
			return nil, domain.NewValidationError("conclusion card does not belong to this conversation")
		}
		targetCard = card
		timeline.CardID = card.ID
		if strings.TrimSpace(fromMsgID) == "" {
			fromMsgID = card.FromMsgID
		}
		if strings.TrimSpace(toMsgID) == "" {
			toMsgID = card.ToMsgID
		}
	}

	msgs, err := s.loadReplayMessages(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	msgs = sliceMessagesByRange(msgs, strings.TrimSpace(fromMsgID), strings.TrimSpace(toMsgID))
	if len(msgs) > 0 {
		timeline.FromMsgID = msgs[0].ID
		timeline.ToMsgID = msgs[len(msgs)-1].ID
	} else {
		timeline.FromMsgID = strings.TrimSpace(fromMsgID)
		timeline.ToMsgID = strings.TrimSpace(toMsgID)
	}

	msgIDSet := map[string]bool{}
	agentIDs := []string{}
	for i := range msgs {
		msgIDSet[msgs[i].ID] = true
		if msgs[i].SenderAgentID != nil && strings.TrimSpace(*msgs[i].SenderAgentID) != "" {
			agentIDs = append(agentIDs, *msgs[i].SenderAgentID)
		}
	}
	agentNames := map[string]string{}
	if s.agentSvc != nil && len(agentIDs) > 0 {
		if agents, err := s.agentSvc.GetByIDs(ctx, agentIDs); err == nil {
			for id, a := range agents {
				agentNames[id] = a.Name
			}
		}
	}

	var candidates []replayCandidate
	seq := 0
	add := func(step domain.ReplayStep, priority int) {
		seq++
		candidates = append(candidates, replayCandidate{step: step, priority: priority, seq: seq})
	}

	for _, m := range msgs {
		text := strings.TrimSpace(conclusionMessageText(m.PartsJSON))
		if text == "" {
			continue
		}
		if m.SenderType == domain.SenderTypeAgent {
			agentID := ""
			if m.SenderAgentID != nil {
				agentID = *m.SenderAgentID
			}
			name := agentNames[agentID]
			if name == "" {
				name = agentID
			}
			title := "专家回复"
			if name != "" {
				title += " · " + name
			}
			add(domain.ReplayStep{
				TimestampMS: m.CreatedAt.UnixMilli(),
				EventType:   "agent_turn_complete",
				AgentID:     agentID,
				AgentName:   name,
				MessageID:   m.ID,
				Title:       title,
				Summary:     prefixRunes(text, 160),
				Content:     prefixRunes(text, 4000),
				Status:      string(m.Status),
			}, 3)
		} else if m.SenderType == domain.SenderTypeUser {
			add(domain.ReplayStep{
				TimestampMS: m.CreatedAt.UnixMilli(),
				EventType:   "user_prompt",
				MessageID:   m.ID,
				Title:       "用户提问",
				Summary:     prefixRunes(text, 160),
				Content:     prefixRunes(text, 4000),
				Status:      string(m.Status),
			}, 0)
		}
	}

	var minTime, maxTime time.Time
	for _, m := range msgs {
		if m.CreatedAt.IsZero() {
			continue
		}
		if minTime.IsZero() || m.CreatedAt.Before(minTime) {
			minTime = m.CreatedAt
		}
		if maxTime.IsZero() || m.CreatedAt.After(maxTime) {
			maxTime = m.CreatedAt
		}
	}
	withinRange := func(t time.Time) bool {
		if len(msgs) == 0 || minTime.IsZero() || t.IsZero() {
			return true
		}
		return !t.Before(minTime.Add(-time.Minute)) && !t.After(maxTime.Add(time.Minute))
	}

	if s.runRepo != nil {
		if runs, err := s.runRepo.ListByConversation(ctx, conversationID, domain.MaxPageLimit); err == nil {
			for _, r := range runs {
				if len(msgs) > 0 && !msgIDSet[r.MessageID] && !withinRange(r.StartedAt) {
					continue
				}
				name := agentNames[r.AgentID]
				title := "开始执行"
				if name != "" {
					title += " · " + name
				}
				var dur int64
				if r.FinishedAt != nil && !r.StartedAt.IsZero() {
					dur = r.FinishedAt.Sub(r.StartedAt).Milliseconds()
				} else if r.LatencyMS > 0 {
					dur = r.LatencyMS
				}
				add(domain.ReplayStep{
					TimestampMS: r.StartedAt.UnixMilli(),
					EventType:   "agent_turn_start",
					AgentID:     r.AgentID,
					AgentName:   name,
					MessageID:   r.MessageID,
					TaskRunID:   r.ID,
					Title:       title,
					Status:      r.Status,
					DurationMS:  dur,
					Tokens:      usageJSONTotalTokens(r.UsageJSON),
				}, 1)
			}
		}
	}

	if s.toolRepo != nil {
		if tools, err := s.toolRepo.List(ctx, conversationID, domain.MaxPageLimit); err == nil {
			for _, t := range tools {
				if len(msgs) > 0 && !msgIDSet[t.MessageID] && !withinRange(t.CreatedAt) {
					continue
				}
				name := agentNames[t.AgentID]
				add(domain.ReplayStep{
					TimestampMS:     t.CreatedAt.UnixMilli(),
					EventType:       "tool_call",
					AgentID:         t.AgentID,
					AgentName:       name,
					MessageID:       t.MessageID,
					TaskRunID:       t.TaskRunID,
					ToolExecutionID: t.ID,
					Title:           t.ToolName,
					Summary:         t.Summary,
					Content:         prefixRunes(t.Output, 2000),
					Status:          t.Status,
					DurationMS:      t.DurationMS,
					Metadata: map[string]any{
						"risk_level": t.RiskLevel,
						"tool_group": t.ToolGroup,
					},
				}, 2)
			}
		}
	}

	if s.qaRepo != nil {
		if runs, err := s.qaRepo.List(ctx, conversationID, 100); err == nil {
			for _, run := range runs {
				for _, f := range run.Findings {
					ts := f.CreatedAt
					if ts.IsZero() {
						ts = run.StartedAt
					}
					if len(msgs) > 0 && !withinRange(ts) {
						continue
					}
					add(domain.ReplayStep{
						TimestampMS: ts.UnixMilli(),
						EventType:   "qa_finding",
						AgentID:     f.AgentID,
						AgentName:   f.AgentName,
						Title:       f.Title,
						Summary:     prefixRunes(f.Description, 200),
						Status:      string(f.Classification),
						Metadata: map[string]any{
							"qa_finding_id": f.ID,
							"run_id":        run.ID,
							"severity":      f.Severity,
						},
					}, 4)
				}
			}
		}
	}

	if s.cardRepo != nil {
		var cards []domain.ConclusionCard
		if targetCard != nil {
			cards = []domain.ConclusionCard{*targetCard}
		} else if list, err := s.cardRepo.ListByConversation(ctx, conversationID, 50); err == nil {
			cards = list
		}
		for _, c := range cards {
			add(domain.ReplayStep{
				TimestampMS: c.CreatedAt.UnixMilli(),
				EventType:   "conclusion_card",
				Title:       c.Title,
				Summary:     prefixRunes(c.ExecutiveSummary, 500),
				Status:      c.Status,
				Metadata: map[string]any{
					"card_id":          c.ID,
					"version":          c.Version,
					"confidence_level": c.ConfidenceLevel,
					"citation_count":   len(c.Citations),
				},
			}, 6)
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].step.TimestampMS == candidates[j].step.TimestampMS {
			if candidates[i].priority == candidates[j].priority {
				return candidates[i].seq < candidates[j].seq
			}
			return candidates[i].priority < candidates[j].priority
		}
		return candidates[i].step.TimestampMS < candidates[j].step.TimestampMS
	})

	steps := make([]domain.ReplayStep, 0, len(candidates))
	var earliest int64
	for i := range candidates {
		step := candidates[i].step
		if i == 0 {
			earliest = step.TimestampMS
		}
		step.StepIndex = i
		step.OffsetMS = step.TimestampMS - earliest
		steps = append(steps, step)
	}
	timeline.Steps = steps
	if len(steps) > 0 {
		timeline.TotalDurationMS = steps[len(steps)-1].OffsetMS
	}
	return timeline, nil
}

func (s *ConversationReplayService) loadReplayMessages(ctx context.Context, conversationID string) ([]domain.Message, error) {
	const maxMessages = 1000
	var all []domain.Message
	offset := 0
	for len(all) < maxMessages {
		page, err := s.msgRepo.ListByConversation(ctx, conversationID, domain.MaxPageLimit, offset)
		if err != nil {
			return nil, domain.NewInternalError(err)
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		if len(page) < domain.MaxPageLimit {
			break
		}
		offset += len(page)
	}
	if len(all) > maxMessages {
		all = all[len(all)-maxMessages:]
	}
	return all, nil
}

func sliceMessagesByRange(msgs []domain.Message, fromID, toID string) []domain.Message {
	if len(msgs) == 0 || (fromID == "" && toID == "") {
		return msgs
	}
	start, end := 0, len(msgs)-1
	if fromID != "" {
		for i := range msgs {
			if msgs[i].ID == fromID {
				start = i
				break
			}
		}
	}
	if toID != "" {
		for i := range msgs {
			if msgs[i].ID == toID {
				end = i
				break
			}
		}
	}
	if start > end {
		return nil
	}
	return msgs[start : end+1]
}

// Keep encoding/json imported for future metadata helpers.
var _ = json.Marshal
