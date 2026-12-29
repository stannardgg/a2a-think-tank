package ws

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/gorilla/websocket"
)

func dialTestHub(t *testing.T, srv *httptest.Server, suffix string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws" + suffix
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	return conn
}

func readEnvelope(t *testing.T, conn *websocket.Conn) domain.StreamEnvelope {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read envelope: %v", err)
	}
	var env domain.StreamEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return env
}

func TestPublishAssignsMonotonicPerConversationSeq(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	srv := httptest.NewServer(hub)
	defer srv.Close()

	conn := dialTestHub(t, srv, "?conversation_id=conv-a")
	defer conn.Close()
	time.Sleep(20 * time.Millisecond)

	hub.Publish("conv-a", domain.StreamEnvelope{Event: "message.start", ConversationID: "conv-a"})
	hub.Publish("conv-a", domain.StreamEnvelope{Event: "message.done", ConversationID: "conv-a"})
	hub.Publish("conv-b", domain.StreamEnvelope{Event: "message.start", ConversationID: "conv-b"})

	first := readEnvelope(t, conn)
	second := readEnvelope(t, conn)
	if first.Seq != 1 || second.Seq != 2 {
		t.Fatalf("expected seq 1,2 for conv-a, got %d,%d", first.Seq, second.Seq)
	}
	if first.Event != "message.start" || second.Event != "message.done" {
		t.Fatalf("unexpected events: %+v %+v", first, second)
	}
}

func TestReconnectReplaysMissedEventsFromLastSeq(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	srv := httptest.NewServer(hub)
	defer srv.Close()

	conn := dialTestHub(t, srv, "?conversation_id=conv-r")
	time.Sleep(20 * time.Millisecond)
	hub.Publish("conv-r", domain.StreamEnvelope{Event: "e1", ConversationID: "conv-r"})
	got := readEnvelope(t, conn)
	if got.Seq != 1 {
		t.Fatalf("expected seq 1, got %d", got.Seq)
	}
	_ = conn.Close()
	time.Sleep(20 * time.Millisecond)

	// Published while the client is disconnected.
	hub.Publish("conv-r", domain.StreamEnvelope{Event: "e2", ConversationID: "conv-r"})
	hub.Publish("conv-r", domain.StreamEnvelope{Event: "e3", ConversationID: "conv-r"})

	reconn := dialTestHub(t, srv, "?conversation_id=conv-r&last_seq=1")
	defer reconn.Close()

	env2 := readEnvelope(t, reconn)
	env3 := readEnvelope(t, reconn)
	if env2.Event != "e2" || env2.Seq != 2 || env3.Event != "e3" || env3.Seq != 3 {
		t.Fatalf("expected replay e2(2), e3(3), got %+v %+v", env2, env3)
	}
}

func TestReplayRequestsResyncWhenRingBufferOverflowed(t *testing.T) {
	hub := NewHub()
	hub.ringSize = 2
	defer hub.Close()
	srv := httptest.NewServer(hub)
	defer srv.Close()

	for i := 0; i < 5; i++ {
		hub.Publish("conv-o", domain.StreamEnvelope{Event: "evt", ConversationID: "conv-o"})
	}
	conn := dialTestHub(t, srv, "?conversation_id=conv-o&last_seq=1")
	defer conn.Close()

	env := readEnvelope(t, conn)
	if env.Event != "resync_required" {
		t.Fatalf("expected resync_required, got %+v", env)
	}
	if env.Seq != 5 {
		t.Fatalf("expected latest_seq 5, got %d", env.Seq)
	}
	data, _ := env.Data.(map[string]any)
	if data["reason"] != "buffer_overflow" {
		t.Fatalf("expected buffer_overflow reason, got %v", data["reason"])
	}
}

func TestSubscribeActionWithLastSeqReplays(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	srv := httptest.NewServer(hub)
	defer srv.Close()

	conn := dialTestHub(t, srv, "")
	defer conn.Close()
	time.Sleep(20 * time.Millisecond)

	hub.Publish("conv-s", domain.StreamEnvelope{Event: "s1", ConversationID: "conv-s"})
	hub.Publish("conv-s", domain.StreamEnvelope{Event: "s2", ConversationID: "conv-s"})
	time.Sleep(20 * time.Millisecond)

	sub := map[string]any{"action": "subscribe", "conversation_id": "conv-s", "last_seq": 0}
	if err := conn.WriteJSON(sub); err != nil {
		t.Fatalf("write subscribe: %v", err)
	}
	e1 := readEnvelope(t, conn)
	e2 := readEnvelope(t, conn)
	if e1.Event != "s1" || e2.Event != "s2" || e1.Seq != 1 || e2.Seq != 2 {
		t.Fatalf("expected replay s1(1), s2(2), got %+v %+v", e1, e2)
	}
}
