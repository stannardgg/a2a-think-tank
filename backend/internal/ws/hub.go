package ws

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/obs"
	"github.com/gorilla/websocket"
)

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = 30 * time.Second
	// maxClientMessageBytes bounds inbound WebSocket frames to prevent memory exhaustion.
	maxClientMessageBytes = 64 * 1024
	// defaultEventRingSize is the number of most recent events retained per conversation
	// so reconnecting clients can replay everything published after their last_seq.
	defaultEventRingSize = 256
	// streamIdleTTL bounds how long an idle conversation event buffer stays in memory.
	// Exceeds DefaultAgentWaitTimeout (2h) so long quiet runs keep their replay buffer intact.
	streamIdleTTL = 3 * time.Hour
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     isAllowedWSOrigin,
}

func isAllowedWSOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		// Native desktop / CLI clients do not send an Origin header.
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

type clientMsg struct {
	Action         string `json:"action"` // subscribe | unsubscribe | ping
	ConversationID string `json:"conversation_id,omitempty"`
	// LastSeq requests replay of events with seq > last_seq for ConversationID.
	// A nil pointer means the client did not ask for replay.
	LastSeq *int64 `json:"last_seq,omitempty"`
}

type client struct {
	hub           *Hub
	conn          *websocket.Conn
	send          chan []byte
	subscriptions map[string]struct{}
	mu            sync.RWMutex
}

type bufferedEvent struct {
	seq     int64
	payload []byte
}

// streamBuffer is a fixed-size ring buffer of published events for one conversation.
// The backing slice is allocated once at stream creation and never reallocated.
type streamBuffer struct {
	seq        int64
	events     []bufferedEvent
	head       int // index of the oldest retained event
	count      int // number of retained events, <= len(events)
	lastAccess time.Time
}

func newStreamBuffer(size int) *streamBuffer {
	if size <= 0 {
		size = defaultEventRingSize
	}
	return &streamBuffer{events: make([]bufferedEvent, size)}
}

func (s *streamBuffer) append(seq int64, payload []byte) {
	n := len(s.events)
	if n == 0 {
		s.events = make([]bufferedEvent, defaultEventRingSize)
		n = len(s.events)
	}
	ev := bufferedEvent{seq: seq, payload: payload}
	if s.count < n {
		s.events[(s.head+s.count)%n] = ev
		s.count++
		return
	}
	// Full: overwrite the oldest slot and advance head.
	s.events[s.head] = ev
	s.head = (s.head + 1) % n
}

func (s *streamBuffer) oldestSeq() int64 {
	if s.count == 0 {
		return 0
	}
	return s.events[s.head].seq
}

// iterate walks retained events oldest-first. fn returns false to stop early.
func (s *streamBuffer) iterate(fn func(bufferedEvent) bool) {
	n := len(s.events)
	for i := 0; i < s.count; i++ {
		if !fn(s.events[(s.head+i)%n]) {
			return
		}
	}
}

// Hub manages active WebSocket connections and broadcasts StreamEnvelope events.
// Every event published for a conversation receives a monotonically increasing Seq and is
// retained in a bounded ring buffer so reconnecting clients can resume from last_seq.
type Hub struct {
	mu      sync.RWMutex
	clients map[*client]struct{}
	streams map[string]*streamBuffer

	// pubMu serializes Publish calls so per-conversation sequence numbers are assigned and
	// appended in the same order even though JSON marshaling happens outside h.mu.
	pubMu sync.Mutex

	ringSize  int
	closed    bool
	lastPrune time.Time
}

// NewHub creates a ready-to-use WebSocket Hub.
func NewHub() *Hub {
	return &Hub{
		clients:  make(map[*client]struct{}),
		streams:  make(map[string]*streamBuffer),
		ringSize: defaultEventRingSize,
	}
}

// ServeHTTP upgrades an HTTP request to a WebSocket connection and registers the client.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		obs.Logger(r.Context()).Warn("ws upgrade error", "error", err)
		return
	}

	c := &client{
		hub:           h,
		conn:          conn,
		send:          make(chan []byte, 256),
		subscriptions: make(map[string]struct{}),
	}

	q := r.URL.Query()
	convID := strings.TrimSpace(q.Get("conversation_id"))
	var lastSeq *int64
	if raw := strings.TrimSpace(q.Get("last_seq")); raw != "" {
		if parsed, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && parsed >= 0 {
			lastSeq = &parsed
		}
	}

	h.addClient(c, convID, lastSeq)
	go c.writePump()
	go c.readPump()
}

// addClient registers the client and (optionally) subscribes it to convID atomically, replaying
// buffered events after lastSeq before any new publish can be delivered out of order.
func (h *Hub) addClient(c *client, convID string, lastSeq *int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		close(c.send)
		return
	}
	h.clients[c] = struct{}{}
	if convID != "" {
		c.mu.Lock()
		c.subscriptions[convID] = struct{}{}
		c.mu.Unlock()
		if lastSeq != nil {
			h.replayLocked(c, convID, *lastSeq)
		}
	}
}

// Publish implements domain.EventPublisher by fanning out env to subscribed clients.
// If a client has no explicit subscriptions, it receives all conversation events.
// Slow consumers whose send buffer is full are disconnected instead of silently dropping frames;
// they can reconnect with last_seq to replay missed events from the ring buffer.
func (h *Hub) Publish(conversationID string, env domain.StreamEnvelope) {
	if env.Timestamp == 0 {
		env.Timestamp = time.Now().UnixMilli()
	}
	h.pubMu.Lock()
	defer h.pubMu.Unlock()
	now := time.Now()

	// Reserve the next sequence number under the hub lock, then release it so JSON
	// marshaling does not block subscribe/replay/close for all conversations.
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	stream := h.streamLocked(conversationID, now)
	nextSeq := stream.seq + 1
	h.mu.Unlock()

	env.Seq = nextSeq
	payload, err := json.Marshal(env)
	if err != nil {
		obs.Logger(context.Background()).Error("ws marshal error", "conversation_id", conversationID, "event", env.Event, "error", err)
		return
	}

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	stream.lastAccess = now
	stream.seq = nextSeq
	stream.append(nextSeq, payload)
	if now.Sub(h.lastPrune) > time.Minute {
		h.pruneStreamsLocked(now)
	}

	var slow []*client
	for c := range h.clients {
		if !c.matches(conversationID) {
			continue
		}
		select {
		case c.send <- payload:
		default:
			slow = append(slow, c)
		}
	}
	for _, c := range slow {
		h.removeClientLocked(c)
	}
	h.mu.Unlock()

	if len(slow) > 0 {
		obs.Logger(context.Background()).Warn("ws slow consumers disconnected for replay",
			"conversation_id", conversationID, "event", env.Event, "seq", env.Seq, "clients", len(slow))
	}
}

// removeClientLocked unregisters c and closes its send channel exactly once.
// Caller must hold h.mu.
func (h *Hub) removeClientLocked(c *client) {
	if _, ok := h.clients[c]; !ok {
		return
	}
	delete(h.clients, c)
	close(c.send)
}

// isRegisteredLocked reports whether c is still an active client. Caller must hold h.mu.
func (h *Hub) isRegisteredLocked(c *client) bool {
	_, ok := h.clients[c]
	return ok
}

func (h *Hub) streamLocked(conversationID string, now time.Time) *streamBuffer {
	stream, ok := h.streams[conversationID]
	if !ok || stream == nil {
		stream = newStreamBuffer(h.ringSize)
		h.streams[conversationID] = stream
	}
	stream.lastAccess = now
	return stream
}

func (h *Hub) pruneStreamsLocked(now time.Time) {
	h.lastPrune = now
	cutoff := now.Add(-streamIdleTTL)
	for key, stream := range h.streams {
		if stream.lastAccess.Before(cutoff) {
			delete(h.streams, key)
		}
	}
}

// replayLocked enqueues events with seq > lastSeq for convID, or a resync_required signal when
// the requested range is unavailable. Caller must hold h.mu.
func (h *Hub) replayLocked(c *client, convID string, lastSeq int64) {
	if !h.isRegisteredLocked(c) {
		return
	}
	var stream *streamBuffer
	if s, ok := h.streams[convID]; ok && s != nil {
		stream = s
	}
	current := int64(0)
	if stream != nil {
		current = stream.seq
	}
	switch {
	case lastSeq > current:
		h.enqueueResyncLocked(c, convID, current, "seq_ahead_of_server")
		return
	case lastSeq == current:
		return
	case stream == nil || stream.count == 0:
		h.enqueueResyncLocked(c, convID, current, "buffer_unavailable")
		return
	}

	oldest := stream.oldestSeq()
	if lastSeq+1 < oldest {
		h.enqueueResyncLocked(c, convID, current, "buffer_overflow")
		return
	}
	overflowed := false
	stream.iterate(func(ev bufferedEvent) bool {
		if ev.seq <= lastSeq {
			return true
		}
		select {
		case c.send <- ev.payload:
			return true
		default:
			// Cannot enqueue replay into a saturated buffer: drop the connection so the client
			// retries instead of silently missing events.
			overflowed = true
			return false
		}
	})
	if overflowed {
		h.removeClientLocked(c)
		obs.Logger(context.Background()).Warn("ws replay buffer saturated; closing client",
			"conversation_id", convID, "last_seq", lastSeq, "current_seq", current)
	}
}

func (h *Hub) enqueueResyncLocked(c *client, convID string, latestSeq int64, reason string) {
	if !h.isRegisteredLocked(c) {
		return
	}
	payload, err := json.Marshal(domain.StreamEnvelope{
		Event:          "resync_required",
		ConversationID: convID,
		Timestamp:      time.Now().UnixMilli(),
		Seq:            latestSeq,
		Data: map[string]any{
			"latest_seq": latestSeq,
			"reason":     reason,
		},
	})
	if err != nil {
		return
	}
	select {
	case c.send <- payload:
	default:
		h.removeClientLocked(c)
	}
}

// Close terminates all client connections and stops the hub from broadcasting further events.
// Used during graceful shutdown so connection goroutines do not outlive the HTTP server.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	clients := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		delete(h.clients, c)
		clients = append(clients, c)
		// Close under the lock: no broadcaster can observe c after deletion, and senders
		// check h.clients membership before writing.
		close(c.send)
	}
	h.mu.Unlock()

	for _, c := range clients {
		_ = c.conn.Close()
	}
}

func (h *Hub) unregister(c *client) {
	h.mu.Lock()
	h.removeClientLocked(c)
	h.mu.Unlock()
}

func (c *client) matches(conversationID string) bool {
	if conversationID == "" {
		return true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.subscriptions) == 0 {
		return true
	}
	_, ok := c.subscriptions[conversationID]
	return ok
}

func (h *Hub) subscribe(c *client, convID string, lastSeq *int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !h.isRegisteredLocked(c) {
		return
	}
	c.mu.Lock()
	c.subscriptions[convID] = struct{}{}
	c.mu.Unlock()
	if lastSeq != nil {
		h.replayLocked(c, convID, *lastSeq)
	}
}

func (h *Hub) unsubscribe(c *client, convID string) {
	c.mu.Lock()
	delete(c.subscriptions, convID)
	c.mu.Unlock()
}

// replay enqueues buffered events with seq > lastSeq for a global subscriber without narrowing
// its subscription set. Clients that receive all conversations use this on reconnect.
func (h *Hub) replay(c *client, convID string, lastSeq int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !h.isRegisteredLocked(c) {
		return
	}
	h.replayLocked(c, convID, lastSeq)
}

func (c *client) enqueue(payload []byte) bool {
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || !h.isRegisteredLocked(c) {
		return false
	}
	select {
	case c.send <- payload:
		return true
	default:
		h.removeClientLocked(c)
		return false
	}
}

func (c *client) readPump() {
	defer func() {
		c.hub.unregister(c)
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(maxClientMessageBytes)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})

	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			break
		}
		var msg clientMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Action {
		case "subscribe":
			if msg.ConversationID != "" {
				c.hub.subscribe(c, msg.ConversationID, msg.LastSeq)
			}
		case "replay":
			if msg.ConversationID != "" && msg.LastSeq != nil && *msg.LastSeq >= 0 {
				c.hub.replay(c, msg.ConversationID, *msg.LastSeq)
			}
		case "unsubscribe":
			if msg.ConversationID != "" {
				c.hub.unsubscribe(c, msg.ConversationID)
			}
		case "ping":
			pong, _ := json.Marshal(domain.StreamEnvelope{
				Event:     "pong",
				Timestamp: time.Now().UnixMilli(),
			})
			if !c.enqueue(pong) {
				return
			}
		}
	}
}

func (c *client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
