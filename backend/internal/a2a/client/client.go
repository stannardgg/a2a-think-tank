package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/security"
	"github.com/a2aproject/a2a-go/a2a"
	"github.com/a2aproject/a2a-go/a2aclient"
)

// Client wraps the official a2a-go client to communicate with hosted and remote A2A agents.
type Client struct {
	httpClient *http.Client
}

func New() *Client {
	return NewWithHTTPClient(nil)
}

// NewWithHTTPClient constructs a Client backed by a custom *http.Client (e.g. for in-process testing).
func NewWithHTTPClient(hc *http.Client) *Client {
	if hc == nil {
		// No overall timeout for SSE streams; controlled via context.
		// Safe transport validates resolved dial IPs to block DNS rebinding / metadata SSRF.
		hc = &http.Client{
			Timeout:   0,
			Transport: security.NewSafeTransport(nil, security.RejectDangerousIP),
		}
	}
	return &Client{
		httpClient: hc,
	}
}

// authRoundTripper attaches the agent credential only to requests targeting the agent's own
// origin (scheme + host + port), so redirects or cross-origin URLs never receive the header.
type authRoundTripper struct {
	base       http.RoundTripper
	authHeader string
	origin     string
}

func requestOrigin(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	return scheme + "://" + host
}

func (rt *authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if rt.authHeader != "" && requestOrigin(req.URL) == rt.origin {
		clone.Header.Set("Authorization", rt.authHeader)
	} else {
		clone.Header.Del("Authorization")
	}
	return rt.base.RoundTrip(clone)
}

func (c *Client) httpClientWithAuth(authHeader, endpointURL string) *http.Client {
	auth := strings.TrimSpace(authHeader)
	if auth == "" {
		return c.httpClient
	}
	origin := ""
	if parsed, err := url.Parse(strings.TrimSpace(endpointURL)); err == nil {
		origin = requestOrigin(parsed)
	}
	base := c.httpClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{
		Timeout: c.httpClient.Timeout,
		Transport: &authRoundTripper{
			base:       base,
			authHeader: auth,
			origin:     origin,
		},
	}
}

func (c *Client) buildA2AClient(ctx context.Context, agent *domain.Agent, authHeader string) (*a2aclient.Client, error) {
	if agent.EndpointURL == "" {
		return nil, fmt.Errorf("agent %s has empty endpoint_url", agent.ID)
	}
	endpoints := []a2a.AgentInterface{
		{
			URL:       agent.EndpointURL,
			Transport: a2a.TransportProtocolJSONRPC,
		},
	}
	return a2aclient.NewFromEndpoints(ctx, endpoints, a2aclient.WithJSONRPCTransport(c.httpClientWithAuth(authHeader, agent.EndpointURL)))
}

// StreamEvent carries normalized A2A stream updates back to ChatService.
// It aliases domain.A2AStreamEvent so the domain.A2AClient interface matches this client exactly.
type StreamEvent = domain.A2AStreamEvent

// SendStreamingMessage sends a user message to an A2A agent and streams events.
func (c *Client) SendStreamingMessage(ctx context.Context, agent *domain.Agent, authHeader string, contextID string, parts []domain.Part, metadata map[string]any) (<-chan StreamEvent, error) {
	a2aCli, err := c.buildA2AClient(ctx, agent, authHeader)
	if err != nil {
		return nil, fmt.Errorf("create a2a client: %w", err)
	}

	a2aParts := make([]a2a.Part, 0, len(parts))
	for _, p := range parts {
		switch p.Kind {
		case "file":
			if p.File != nil {
				meta := a2a.FileMeta{
					Name:     p.File.Name,
					MimeType: p.File.MimeType,
				}
				if p.File.Bytes != "" {
					a2aParts = append(a2aParts, a2a.FilePart{
						File: a2a.FileBytes{FileMeta: meta, Bytes: p.File.Bytes},
					})
				} else if p.File.URI != "" {
					a2aParts = append(a2aParts, a2a.FilePart{
						File: a2a.FileURI{FileMeta: meta, URI: p.File.URI},
					})
				}
			}
		default:
			if p.Text != "" {
				a2aParts = append(a2aParts, a2a.TextPart{Text: p.Text})
			}
		}
	}

	msg := a2a.NewMessage(a2a.MessageRoleUser, a2aParts...)
	msg.ContextID = contextID

	params := &a2a.MessageSendParams{
		Message:  msg,
		Metadata: metadata,
	}

	out := make(chan StreamEvent, 32)
	sendEvent := func(se StreamEvent) bool {
		select {
		case out <- se:
			return true
		case <-ctx.Done():
			return false
		}
	}
	go func() {
		defer close(out)
		defer a2aCli.Destroy()

		for ev, err := range a2aCli.SendStreamingMessage(ctx, params) {
			if err != nil {
				sendEvent(StreamEvent{Err: err, Final: true})
				return
			}
			switch e := ev.(type) {
			case *a2a.TaskArtifactUpdateEvent:
				if e.Artifact != nil {
					text := extractA2AText(e.Artifact.Parts)
					dataParts := extractA2ADataParts(e.Artifact.Parts)
					if text != "" || len(dataParts) > 0 {
						if !sendEvent(StreamEvent{
							TaskID:    string(e.TaskID),
							Delta:     text,
							DataParts: dataParts,
						}) {
							return
						}
					}
				}
			case *a2a.TaskStatusUpdateEvent:
				se := StreamEvent{
					TaskID: string(e.TaskID),
					State:  e.Status.State,
					Final:  e.Final,
				}
				if e.Status.State == a2a.TaskStateFailed && e.Status.Message != nil {
					se.Err = fmt.Errorf("%s", extractA2AText(e.Status.Message.Parts))
				}
				if !sendEvent(se) {
					return
				}
			case *a2a.Message:
				text := extractA2AText(e.Parts)
				if text != "" {
					if !sendEvent(StreamEvent{
						TaskID: string(e.TaskID),
						Delta:  text,
						State:  a2a.TaskStateCompleted,
						Final:  true,
					}) {
						return
					}
				}
			}
		}
	}()

	return out, nil
}

// CancelTask sends an A2A tasks/cancel request to the target agent.
func (c *Client) CancelTask(ctx context.Context, agent *domain.Agent, authHeader string, taskID string) error {
	if taskID == "" {
		return nil
	}
	a2aCli, err := c.buildA2AClient(ctx, agent, authHeader)
	if err != nil {
		return err
	}
	defer a2aCli.Destroy()

	cancelCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err = a2aCli.CancelTask(cancelCtx, &a2a.TaskIDParams{ID: a2a.TaskID(taskID)})
	return err
}

// maxDiscoverCardBytes caps the Agent Card response body read during discovery.
const maxDiscoverCardBytes = 2 << 20

// discoverCardTimeout bounds discovery so an unresponsive endpoint cannot pin a handler goroutine.
const discoverCardTimeout = 15 * time.Second

// DiscoverCard fetches a remote agent's well-known AgentCard JSON.
func (c *Client) DiscoverCard(ctx context.Context, baseURL string, authHeader string) (*a2a.AgentCard, string, error) {
	if err := security.ValidateRemoteURL(baseURL); err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, discoverCardTimeout)
	defer cancel()
	base := strings.TrimRight(baseURL, "/")
	candidates := []string{
		base + "/.well-known/agent.json",
		base + "/.well-known/agent-card.json",
	}
	var lastErr error
	for _, u := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		if strings.TrimSpace(authHeader) != "" {
			req.Header.Set("Authorization", strings.TrimSpace(authHeader))
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var card a2a.AgentCard
			decErr := json.NewDecoder(io.LimitReader(resp.Body, maxDiscoverCardBytes)).Decode(&card)
			_ = resp.Body.Close()
			if decErr != nil {
				lastErr = decErr
				continue
			}
			b, _ := json.Marshal(card)
			return &card, string(b), nil
		}
		_ = resp.Body.Close()
		lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
	}
	return nil, "", lastErr
}

func extractA2ADataParts(parts a2a.ContentParts) []map[string]any {
	var out []map[string]any
	for _, p := range parts {
		switch v := p.(type) {
		case a2a.DataPart:
			if len(v.Data) > 0 {
				out = append(out, v.Data)
			}
		case *a2a.DataPart:
			if v != nil && len(v.Data) > 0 {
				out = append(out, v.Data)
			}
		}
	}
	return out
}

func extractA2AText(parts a2a.ContentParts) string {
	var b strings.Builder
	for _, p := range parts {
		switch v := p.(type) {
		case a2a.TextPart:
			b.WriteString(v.Text)
		case *a2a.TextPart:
			if v != nil {
				b.WriteString(v.Text)
			}
		}
	}
	return b.String()
}
