package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

// TestMemoryMaintainerSerializesAndCoalescesCompaction verifies that concurrent group-chat
// completions for the same conversation never run extraction/compaction concurrently and
// trigger at most one compaction pass once the burst settles.
func TestMemoryMaintainerSerializesAndCoalescesCompaction(t *testing.T) {
	m := newMemoryMaintainer()
	defer m.stop(context.Background())

	var activeExtract int32
	var maxActiveExtract int32
	var extractCount int32
	var compactCount int32
	var activeCompact int32
	var maxActiveCompact int32

	extract := func(ctx context.Context, turn pendingMemoryTurn) {
		cur := atomic.AddInt32(&activeExtract, 1)
		for {
			prev := atomic.LoadInt32(&maxActiveExtract)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxActiveExtract, prev, cur) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&extractCount, 1)
		atomic.AddInt32(&activeExtract, -1)
	}
	compact := func(ctx context.Context, turn pendingMemoryTurn) *CompactResult {
		cur := atomic.AddInt32(&activeCompact, 1)
		for {
			prev := atomic.LoadInt32(&maxActiveCompact)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxActiveCompact, prev, cur) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		atomic.AddInt32(&compactCount, 1)
		atomic.AddInt32(&activeCompact, -1)
		return &CompactResult{Compressed: false}
	}

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m.enqueue(pendingMemoryTurn{
				agentID:        "agent_" + string(rune('a'+i)),
				conversationID: "conv_group",
				userMsgID:      "msg_user",
				userText:       "hello",
				replyText:      "world",
			}, extract, compact, nil)
		}(i)
	}
	wg.Wait()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if atomic.LoadInt32(&extractCount) == 5 && atomic.LoadInt32(&compactCount) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Allow any (incorrect) second compaction to surface.
	time.Sleep(150 * time.Millisecond)

	if got := atomic.LoadInt32(&extractCount); got != 5 {
		t.Fatalf("expected 5 extraction turns, got %d", got)
	}
	if got := atomic.LoadInt32(&maxActiveExtract); got > 1 {
		t.Fatalf("expected extraction to be serialized per conversation, max concurrency=%d", got)
	}
	if got := atomic.LoadInt32(&maxActiveCompact); got > 1 {
		t.Fatalf("expected compaction to be serialized per conversation, max concurrency=%d", got)
	}
	if got := atomic.LoadInt32(&compactCount); got != 1 {
		t.Fatalf("expected exactly 1 coalesced compaction pass, got %d", got)
	}
}

func TestSameMemoryScopeIsolatesAgentAndGroupOwnership(t *testing.T) {
	agentA := "agent_a"
	agentB := "agent_b"
	conv1 := "conv_1"
	conv2 := "conv_2"

	globalMem := &domain.Memory{Scope: domain.MemoryScopeGlobal}
	agentAMem := &domain.Memory{Scope: domain.MemoryScopeAgent, AgentID: &agentA}
	group1Mem := &domain.Memory{Scope: domain.MemoryScopeGroup, ConversationID: &conv1}

	if !sameMemoryScope(globalMem, domain.MemoryScopeGlobal, agentA, conv1) {
		t.Fatal("global memory should match global scope for any agent")
	}
	if sameMemoryScope(globalMem, domain.MemoryScopeAgent, agentA, conv1) {
		t.Fatal("global memory must not match agent scope")
	}
	if !sameMemoryScope(agentAMem, domain.MemoryScopeAgent, agentA, conv1) {
		t.Fatal("agent A memory should match agent A scope")
	}
	if sameMemoryScope(agentAMem, domain.MemoryScopeAgent, agentB, conv1) {
		t.Fatal("agent A private memory must never match agent B scope")
	}
	if !sameMemoryScope(group1Mem, domain.MemoryScopeGroup, agentA, conv1) {
		t.Fatal("group 1 memory should match group 1 scope")
	}
	if sameMemoryScope(group1Mem, domain.MemoryScopeGroup, agentA, conv2) {
		t.Fatal("group 1 memory must not match a different conversation")
	}
	if sameMemoryScope(&domain.Memory{Scope: domain.MemoryScopeAgent}, domain.MemoryScopeAgent, agentA, conv1) {
		t.Fatal("agent memory without owner must not match")
	}
}
