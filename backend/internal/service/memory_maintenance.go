package service

import (
	"context"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

const (
	// memoryCompactDebounce coalesces near-simultaneous agent completions (e.g. a 5-agent
	// broadcast group turn) into a single context-compaction pass per conversation.
	memoryCompactDebounce = 60 * time.Millisecond
	// memoryJobTimeout bounds one background extraction / compaction LLM call.
	memoryJobTimeout = 45 * time.Second
)

// pendingMemoryTurn carries the data needed to extract long-term memories from one completed turn.
type pendingMemoryTurn struct {
	agentID        string
	conversationID string
	userMsgID      string
	userText       string
	replyText      string
	agentMsgID     string
	taskRunID      string
}

// memoryMaintainer serializes and debounces background memory work per conversation.
// At most one extraction/compaction worker runs per conversationID at any time, so
// concurrent group-chat completions can neither trigger parallel LLM compactions nor
// overwrite each other's rolling summary.
type memoryMaintainer struct {
	mu            sync.Mutex
	pending       map[string][]pendingMemoryTurn
	lastTurn      map[string]pendingMemoryTurn
	running       map[string]bool
	compactTimers map[string]*time.Timer
	stopped       bool
	wg            sync.WaitGroup

	// baseCtx is canceled by stop() so in-flight extraction/compaction jobs abort promptly
	// instead of lingering for up to memoryJobTimeout after shutdown begins.
	baseCtx    context.Context
	baseCancel context.CancelFunc
}

func newMemoryMaintainer() *memoryMaintainer {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &memoryMaintainer{
		pending:       make(map[string][]pendingMemoryTurn),
		lastTurn:      make(map[string]pendingMemoryTurn),
		running:       make(map[string]bool),
		compactTimers: make(map[string]*time.Timer),
		baseCtx:       baseCtx,
		baseCancel:    cancel,
	}
}

// jobContext returns a timeout-bounded context derived from the maintainer's lifecycle context.
func (m *memoryMaintainer) jobContext() (context.Context, context.CancelFunc) {
	parent := m.baseCtx
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, memoryJobTimeout)
}

type extractTurnFn func(ctx context.Context, turn pendingMemoryTurn)
type compactTurnFn func(ctx context.Context, turn pendingMemoryTurn) *CompactResult
type publishCompactedFn func(turn pendingMemoryTurn, res *CompactResult)

func (m *memoryMaintainer) enqueue(turn pendingMemoryTurn, extract extractTurnFn, compact compactTurnFn, publish publishCompactedFn) {
	if m == nil {
		return
	}
	convID := turn.conversationID
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.pending[convID] = append(m.pending[convID], turn)
	m.lastTurn[convID] = turn
	if t := m.compactTimers[convID]; t != nil {
		t.Stop()
		delete(m.compactTimers, convID)
	}
	if !m.running[convID] {
		m.running[convID] = true
		m.wg.Add(1)
		go m.worker(convID, extract, compact, publish)
	}
	m.mu.Unlock()
}

func (m *memoryMaintainer) isStopped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopped
}

func (m *memoryMaintainer) worker(convID string, extract extractTurnFn, compact compactTurnFn, publish publishCompactedFn) {
	defer m.wg.Done()
	for {
		m.mu.Lock()
		q := m.pending[convID]
		if len(q) == 0 {
			m.running[convID] = false
			if m.stopped {
				m.mu.Unlock()
				return
			}
			last := m.lastTurn[convID]
			m.compactTimers[convID] = time.AfterFunc(memoryCompactDebounce, func() {
				m.runCompaction(convID, last, compact, publish)
			})
			m.mu.Unlock()
			return
		}
		m.pending[convID] = nil
		m.mu.Unlock()

		for _, turn := range q {
			if m.isStopped() {
				return
			}
			ctx, cancel := m.jobContext()
			extract(ctx, turn)
			cancel()
		}
	}
}

func (m *memoryMaintainer) runCompaction(convID string, turn pendingMemoryTurn, compact compactTurnFn, publish publishCompactedFn) {
	m.mu.Lock()
	delete(m.compactTimers, convID)
	if m.stopped || m.running[convID] || len(m.pending[convID]) > 0 {
		m.mu.Unlock()
		return
	}
	m.running[convID] = true
	m.wg.Add(1)
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.running[convID] = false
		m.mu.Unlock()
		m.wg.Done()
	}()

	ctx, cancel := m.jobContext()
	defer cancel()
	if res := compact(ctx, turn); res != nil && res.Compressed && publish != nil {
		publish(turn, res)
	}
}

// stop drops pending debounce timers and waits (bounded by ctx) for in-flight jobs to finish.
func (m *memoryMaintainer) stop(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.stopped = true
	if m.baseCancel != nil {
		m.baseCancel()
	}
	for k, t := range m.compactTimers {
		t.Stop()
		delete(m.compactTimers, k)
	}
	m.mu.Unlock()

	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// scheduleMemoryMaintenance queues long-term memory extraction for a completed turn and
// schedules a debounced single compaction pass for the conversation.
func (s *ChatService) scheduleMemoryMaintenance(turn pendingMemoryTurn) {
	if s == nil || s.maint == nil || s.memorySvc == nil {
		return
	}
	svc := s.memorySvc
	s.maint.enqueue(turn,
		func(ctx context.Context, t pendingMemoryTurn) {
			svc.ExtractAndStoreFromTurn(ctx, t.agentID, t.conversationID, t.userMsgID, t.userText, t.replyText)
		},
		func(ctx context.Context, t pendingMemoryTurn) *CompactResult {
			res, err := svc.MaybeCompactContext(ctx, t.conversationID)
			if err != nil {
				return nil
			}
			return res
		},
		func(t pendingMemoryTurn, res *CompactResult) {
			s.publish(t.conversationID, domain.StreamEnvelope{
				Event:          "context.compressed",
				ConversationID: t.conversationID,
				MessageID:      t.agentMsgID,
				AgentID:        t.agentID,
				TaskRunID:      t.taskRunID,
				Data: map[string]any{
					"kind":                "context_compressed",
					"compressed_count":    res.CompressedCount,
					"before_runes":        res.BeforeRunes,
					"after_runes":         res.AfterRunes,
					"summary":             res.RollingSummary,
					"summary_upto_msg_id": res.SummaryUptoMsgID,
				},
			})
		},
	)
}
