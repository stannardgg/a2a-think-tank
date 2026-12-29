package hosted

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
)

func TestLoadHistoryUsesShortTTLCachePerTurnKey(t *testing.T) {
	var calls int32
	srv := &Server{
		historyCache:    make(map[string]hostedHistoryCacheEntry),
		historyCacheTTL: 200 * time.Millisecond,
	}
	srv.SetHistoryLoader(func(ctx context.Context, conversationID, excludeMessageID string, maxMessages int) ([]domain.LLMMessage, error) {
		atomic.AddInt32(&calls, 1)
		return []domain.LLMMessage{
			{Role: "user", Parts: []domain.Part{{Kind: "text", Text: excludeMessageID}}},
		}, nil
	})

	ctx := context.Background()
	first := srv.loadHistory(ctx, "agent:ctx:turn1", "conv", "turn1")
	second := srv.loadHistory(ctx, "agent:ctx:turn1", "conv", "turn1")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("unexpected history: %+v %+v", first, second)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected repeated load within TTL to hit cache, loader calls=%d", got)
	}

	// A new turn uses a distinct key and must read fresh persisted history.
	third := srv.loadHistory(ctx, "agent:ctx:turn2", "conv", "turn2")
	if len(third) != 1 || third[0].Parts[0].Text != "turn2" {
		t.Fatalf("expected fresh history for new turn, got %+v", third)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected loader to be called again for new turn, calls=%d", got)
	}

	// After TTL expiry the same key reloads from the source of truth.
	time.Sleep(250 * time.Millisecond)
	_ = srv.loadHistory(ctx, "agent:ctx:turn1", "conv", "turn1")
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Fatalf("expected loader call after TTL expiry, calls=%d", got)
	}
}

func TestLoadHistorySanitizesInlineFileBytes(t *testing.T) {
	srv := &Server{
		historyCache:    make(map[string]hostedHistoryCacheEntry),
		historyCacheTTL: time.Minute,
	}
	srv.SetHistoryLoader(func(ctx context.Context, conversationID, excludeMessageID string, maxMessages int) ([]domain.LLMMessage, error) {
		return []domain.LLMMessage{{
			Role: "user",
			Parts: []domain.Part{{
				Kind: "file",
				File: &domain.FilePart{Name: "a.png", MimeType: "image/png", Bytes: "QUJD"},
			}},
		}}, nil
	})
	got := srv.loadHistory(context.Background(), "k", "conv", "")
	if len(got) != 1 || got[0].Parts[0].File == nil {
		t.Fatalf("unexpected history: %+v", got)
	}
	if got[0].Parts[0].File.Bytes != "" {
		t.Fatalf("expected inline bytes stripped, got %q", got[0].Parts[0].File.Bytes)
	}
	if got[0].Parts[0].File.Name != "a.png" {
		t.Fatalf("expected metadata preserved, got %+v", got[0].Parts[0].File)
	}
}
