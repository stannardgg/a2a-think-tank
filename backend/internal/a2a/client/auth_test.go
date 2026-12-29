package client

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type captureTransport struct {
	lastAuth string
	hasAuth  bool
}

func (c *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.lastAuth = req.Header.Get("Authorization")
	_, c.hasAuth = req.Header["Authorization"]
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("")),
		Header:     make(http.Header),
		Request:    req,
	}, nil
}

func TestAuthRoundTripperOnlySendsCredentialsToSameOrigin(t *testing.T) {
	base := &captureTransport{}
	rt := &authRoundTripper{
		base:       base,
		authHeader: "Bearer secret",
		origin:     "https://agent.example.com:8443",
	}

	same, _ := http.NewRequest(http.MethodPost, "https://agent.example.com:8443/a2a", nil)
	if _, err := rt.RoundTrip(same); err != nil {
		t.Fatalf("same-origin round trip: %v", err)
	}
	if base.lastAuth != "Bearer secret" {
		t.Fatalf("expected Authorization on same origin, got %q", base.lastAuth)
	}

	for _, target := range []string{
		"https://evil.example.com:8443/a2a", // different host
		"http://agent.example.com:8443/a2a",  // scheme downgrade
		"https://agent.example.com:9443/a2a", // different port
	} {
		req, _ := http.NewRequest(http.MethodPost, target, nil)
		req.Header.Set("Authorization", "Bearer leaked")
		if _, err := rt.RoundTrip(req); err != nil {
			t.Fatalf("cross-origin round trip: %v", err)
		}
		if base.hasAuth {
			t.Fatalf("Authorization must be stripped for %s, got %q", target, base.lastAuth)
		}
	}
}
