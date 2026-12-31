package harness

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// ApprovalDecision represents a user's response to a pending laptop operation prompt.
type ApprovalDecision string

const (
	DecisionApprove        ApprovalDecision = "approve"
	DecisionApproveSession ApprovalDecision = "approve_session"
	DecisionReject         ApprovalDecision = "reject"
)

// ApprovalOutcome carries the resolved user decision back to the blocked harness goroutine.
type ApprovalOutcome struct {
	Decision ApprovalDecision
	Reason   string
}

// PendingApproval is exposed via API so the UI can inspect and act on waiting confirmations.
type PendingApproval struct {
	ID             string    `json:"id"`
	ExecutionID    string    `json:"execution_id"`
	ConversationID string    `json:"conversation_id"`
	MessageID      string    `json:"message_id"`
	AgentID        string    `json:"agent_id"`
	ToolCallID     string    `json:"tool_call_id"`
	ToolName       string    `json:"tool_name"`
	DisplayName    string    `json:"display_name"`
	ToolGroup      string    `json:"tool_group"`
	RiskLevel      string    `json:"risk_level"`
	Summary        string    `json:"summary"`
	ArgumentsJSON  string    `json:"arguments_json"`
	CreatedAt      time.Time `json:"created_at"`
}

type pendingEntry struct {
	info PendingApproval
	ch   chan ApprovalOutcome
}

// ApprovalManager coordinates Human-in-the-Loop approvals and per-session auto-allow toggles.
type ApprovalManager struct {
	mu               sync.Mutex
	pending          map[string]*pendingEntry
	sessionAutoAllow map[string]bool // conversationID -> auto allow non-critical tools
}

func NewApprovalManager() *ApprovalManager {
	return &ApprovalManager{
		pending:          make(map[string]*pendingEntry),
		sessionAutoAllow: make(map[string]bool),
	}
}

// SetSessionAutoApprove enables or disables auto-approving non-critical tool calls for a conversation.
func (m *ApprovalManager) SetSessionAutoApprove(conversationID string, enabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if enabled {
		m.sessionAutoAllow[conversationID] = true
	} else {
		delete(m.sessionAutoAllow, conversationID)
	}
}

// IsSessionAutoApprove reports whether non-critical actions are auto-approved for a conversation.
func (m *ApprovalManager) IsSessionAutoApprove(conversationID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessionAutoAllow[conversationID]
}

// Register creates a new pending approval entry and returns its ID and waiter channel.
func (m *ApprovalManager) Register(req PendingApproval) (string, <-chan ApprovalOutcome) {
	if req.ID == "" {
		req.ID = domain.NewID("appr_")
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = time.Now()
	}
	ch := make(chan ApprovalOutcome, 1)
	m.mu.Lock()
	m.pending[req.ID] = &pendingEntry{info: req, ch: ch}
	m.mu.Unlock()
	return req.ID, ch
}

// Wait blocks until the approval is resolved, ctx is canceled, or timeout expires.
func (m *ApprovalManager) Wait(ctx context.Context, approvalID string, ch <-chan ApprovalOutcome, timeout time.Duration) (ApprovalOutcome, error) {
	if timeout <= 0 {
		timeout = domain.DefaultAgentWaitTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	defer m.cleanup(approvalID)

	select {
	case outcome := <-ch:
		return outcome, nil
	case <-ctx.Done():
		return ApprovalOutcome{Decision: DecisionReject, Reason: "任务已取消"}, ctx.Err()
	case <-timer.C:
		return ApprovalOutcome{Decision: DecisionReject, Reason: "等待用户确认超时"}, errors.New("approval timed out")
	}
}

// Resolve delivers a user decision to a waiting tool invocation.
func (m *ApprovalManager) Resolve(approvalID string, decision ApprovalDecision, reason string) (*PendingApproval, error) {
	switch decision {
	case DecisionApprove, DecisionApproveSession, DecisionReject:
	default:
		return nil, domain.NewValidationError("invalid approval decision: %q", decision)
	}

	m.mu.Lock()
	entry, ok := m.pending[approvalID]
	if !ok {
		m.mu.Unlock()
		return nil, domain.NewNotFoundError("approval %s not found or already resolved", approvalID)
	}
	delete(m.pending, approvalID)
	if decision == DecisionApproveSession && entry.info.ConversationID != "" {
		m.sessionAutoAllow[entry.info.ConversationID] = true
	}
	m.mu.Unlock()

	select {
	case entry.ch <- ApprovalOutcome{Decision: decision, Reason: reason}:
	default:
	}
	infoCopy := entry.info
	return &infoCopy, nil
}

// ListPending returns all currently waiting approvals (optionally filtered by conversationID).
func (m *ApprovalManager) ListPending(conversationID string) []PendingApproval {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]PendingApproval, 0, len(m.pending))
	for _, entry := range m.pending {
		if conversationID == "" || entry.info.ConversationID == conversationID {
			out = append(out, entry.info)
		}
	}
	return out
}

func (m *ApprovalManager) cleanup(approvalID string) {
	m.mu.Lock()
	delete(m.pending, approvalID)
	m.mu.Unlock()
}
