package security

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecretBoxSecretPrefixRoundTrip(t *testing.T) {
	box, err := NewSecretBox(t.TempDir())
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	enc, err := box.EncryptSecret("sk-test-key")
	if err != nil {
		t.Fatalf("EncryptSecret: %v", err)
	}
	if enc == "sk-test-key" || !strings.HasPrefix(enc, encryptedSecretPrefix) {
		t.Fatalf("expected prefixed ciphertext, got %q", enc)
	}
	plain, err := box.DecryptSecret(enc)
	if err != nil || plain != "sk-test-key" {
		t.Fatalf("DecryptSecret mismatch: %q, %v", plain, err)
	}
	// Legacy plaintext values pass through unchanged for migration compatibility.
	legacy, err := box.DecryptSecret("sk-legacy")
	if err != nil || legacy != "sk-legacy" {
		t.Fatalf("expected legacy plaintext passthrough, got %q, %v", legacy, err)
	}
}

func TestDangerousIPRejected(t *testing.T) {
	for _, raw := range []string{"169.254.169.254", "fe80::1", "0.0.0.0", "224.0.0.1"} {
		ip := net.ParseIP(raw)
		if err := RejectDangerousIP(ip); err == nil {
			t.Fatalf("expected %s to be rejected", raw)
		}
	}
	if err := RejectDangerousIP(net.ParseIP("127.0.0.1")); err != nil {
		t.Fatalf("expected loopback to be allowed for local services, got %v", err)
	}
}

func TestSafeTransportDialsLoopbackAndBlocksMetadata(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	client := &http.Client{Transport: NewSafeTransport(nil, RejectDangerousIP)}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("safe transport failed to reach loopback test server: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://169.254.169.254/latest/meta-data", nil)
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected metadata IP request to be blocked")
	}
}
