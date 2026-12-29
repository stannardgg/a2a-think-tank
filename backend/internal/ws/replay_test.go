package ws

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/gorilla/websocket"
)

// TestReplayActionDoesNotRestrictGlobalSubscription verifies that a global subscriber can send
// the `replay` action after reconnecting to catch up on missed events without narrowing its
// subscription set (it must still receive live events for other conversations).
func TestReplayActionDoesNotRestrictGlobalSubscription(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	srv := httptest.NewServer(hub)
	defer srv.Close()

	conn := dialTestHub(t, srv, "")
	defer conn.Close()
	time.Sleep(20 * time.Millisecond)

	hub.Publish("conv-r", domain.StreamEnvelope{Event: "message.start", ConversationID: "conv-r", MessageID: "m1"})
	hub.Publish("conv-r", domain.StreamEnvelope{Event: "message.delta", ConversationID: "conv-r", MessageID: "m1"})
	hub.Publish("conv-r", domain.StreamEnvelope{Event: "message.done", ConversationID: "conv-r", MessageID: "m1"})
	// Drain live events.
	for i := 0; i < 3; i++ {
		_ = readEnvelope(t, conn)
	}

	// Simulate reconnect catch-up from seq 1: expect seq 2 and 3 replayed.
	cmd, _ := json.Marshal(map[string]any{
		"action":          "replay",
		"conversation_id": "conv-r",
		"last_seq":        1,
	})
	if err := conn.WriteMessage(websocket.TextMessage, cmd); err != nil {
		t.Fatalf("write replay: %v", err)
	}

	got := []int64{readEnvelope(t, conn).Seq, readEnvelope(t, conn).Seq}
	if got[0] != 2 || got[1] != 3 {
		t.Fatalf("expected replay seq [2 3], got %v", got)
	}

	// A live event for an unrelated conversation must still be delivered (global subscription intact).
	hub.Publish("conv-other", domain.StreamEnvelope{Event: "message.start", ConversationID: "conv-other", MessageID: "m2"})
	env := readEnvelope(t, conn)
	if env.ConversationID != "conv-other" || env.Event != "message.start" {
		t.Fatalf("expected live event for conv-other, got %+v", env)
	}
}
