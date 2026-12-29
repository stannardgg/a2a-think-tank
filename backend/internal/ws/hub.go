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
	streamIdleTTL = 30 * time.Minute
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

type streamBuffer struct {
	seq        int64
	events     []bufferedEvent
	lastAccess time.Time
}

func (s *streamBuffer) append(seq int64, payload []byte, maxSize int) {
	if maxSize <= 0 {
		maxSize = defaultEventRingSize
	}
	s.events = append(s.events, bufferedEvent{seq: seq, payload: payload})
	if len(s.events) > maxSize {
		s.events = append([]bufferedEvent(nil), s.events[len(s.events)-maxSize:]...)
	}
}

// Hub manages active WebSocket connections and broadcasts StreamEnvelope events.
// Every event published for a conversation receives a monotonically increasing Seq and is
// retained in a bounded ring buffer so reconnecting clients can resume from last_seq.
type Hub struct {
	mu        sync.RWMutex
	clients   map[*client]struct{}
	streams   map[string]*streamBuffer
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
	now := time.Now()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	stream := h.streamLocked(conversationID, now)
	stream.seq++
	env.Seq = stream.seq
	payload, err := json.Marshal(env)
	if err != nil {
		h.mu.Unlock()
		obs.Logger(context.Background()).Error("ws marshal error", "conversation_id", conversationID, "event", env.Event, "error", err)
		return
	}
	stream.append(stream.seq, payload, h.ringSize)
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
		if _, ok := h.clients[c]; ok {
			delete(h.clients, c)
			close(c.send)
		}
	}
	h.mu.Unlock()

	if len(slow) > 0 {
		obs.Logger(context.Background()).Warn("ws slow consumers disconnected for replay",
			"conversation_id", conversationID, "event", env.Event, "seq", env.Seq, "clients", len(slow))
	}
}

func (h *Hub) streamLocked(conversationID string, now time.Time) *streamBuffer {
	stream, ok := h.streams[conversationID]
	if !ok {
		stream = &streamBuffer{}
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
	case stream == nil || len(stream.events) == 0:
		h.enqueueResyncLocked(c, convID, current, "buffer_unavailable")
		return
	}

	oldest := stream.events[0].seq
	if lastSeq+1 < oldest {
		h.enqueueResyncLocked(c, convID, current, "buffer_overflow")
		return
	}
	replayed := 0
	for _, ev := range stream.events {
		if ev.seq <= lastSeq {
			continue
		}
		select {
		case c.send <- ev.payload:
			replayed++
		default:
			// Cannot enqueue replay into a saturated buffer: drop the connection so the client
			// retries instead of silently missing events.
			delete(h.clients, c)
			close(c.send)
			obs.Logger(context.Background()).Warn("ws replay buffer saturated; closing client",
				"conversation_id", convID, "last_seq", lastSeq, "current_seq", current)
			return
		}
	}
	_ = replayed
}

func (h *Hub) enqueueResyncLocked(c *client, convID string, latestSeq int64, reason string) {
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
		delete(h.clients, c)
		close(c.send)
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
	}
	h.mu.Unlock()

	for _, c := range clients {
		// Deleting from h.clients first guarantees unregister() will not close c.send again.
		close(c.send)
		_ = c.conn.Close()
	}
}

func (h *Hub) unregister(c *client) {
	h.mu.Lock()
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.send)
	}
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
	if h.closed {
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

func (c *client) enqueue(payload []byte) bool {
	h := c.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	select {
	case c.send <- payload:
		return true
	default:
		if _, ok := h.clients[c]; ok {
			delete(h.clients, c)
			close(c.send)
		}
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
