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

func TestRemoteURLPolicyLocalModeAllowsLoopback(t *testing.T) {
	policy := DefaultRemoteURLPolicy()
	if err := ValidateRemoteURLWithPolicy("http://127.0.0.1:8080/agents/demo", policy); err != nil {
		t.Fatalf("local mode should allow loopback URL, got %v", err)
	}
	if err := ValidateRemoteURLWithPolicy("http://localhost:8080/agents/demo", policy); err != nil {
		t.Fatalf("local mode should allow localhost, got %v", err)
	}
	if err := ValidateRemoteURLWithPolicy("http://169.254.169.254/latest/meta-data", policy); err == nil {
		t.Fatalf("metadata IP must always be rejected")
	}
}

func TestRemoteURLPolicyServerModeRejectsLoopbackAndMetadata(t *testing.T) {
	policy := RemoteURLPolicy{AllowLoopback: false}
	for _, raw := range []string{
		"http://127.0.0.1:8080/agents/demo",
		"http://[::1]:8080/agents/demo",
		"http://localhost:9000/agents/demo",
		"http://169.254.169.254/latest/meta-data",
		"http://[fe80::1]/agents/demo",
		"http://0.0.0.0:8080/agents/demo",
	} {
		if err := ValidateRemoteURLWithPolicy(raw, policy); err == nil {
			t.Fatalf("server mode should reject %s", raw)
		}
	}
	// Public addresses remain accepted.
	if err := ValidateRemoteURLWithPolicy("https://a2a.example.com/agents/fin-analyst", policy); err != nil {
		t.Fatalf("server mode should allow public https endpoint, got %v", err)
	}
}

func TestRemoteURLPolicyAllowedCIDRsWhitelist(t *testing.T) {
	policy := RemoteURLPolicy{
		AllowLoopback: false,
		AllowedCIDRs:  []string{"127.0.0.0/8", "10.20.0.0/16"},
		DeniedCIDRs:   []string{"10.20.99.0/24"},
	}
	if err := ValidateRemoteURLWithPolicy("http://127.0.0.1:8080/agents/demo", policy); err != nil {
		t.Fatalf("allowed CIDR should permit loopback, got %v", err)
	}
	if err := ValidateRemoteURLWithPolicy("http://10.20.1.5:8080/agents/demo", policy); err != nil {
		t.Fatalf("allowed private CIDR should be permitted, got %v", err)
	}
	if err := ValidateRemoteURLWithPolicy("http://10.20.99.7:8080/agents/demo", policy); err == nil {
		t.Fatalf("denied CIDR must override allowed CIDR")
	}
	if err := ValidateRemoteURLWithPolicy("http://169.254.169.254/latest/meta-data", policy); err == nil {
		t.Fatalf("metadata IP must stay blocked even with unrelated allowed CIDRs")
	}
	// Explicit metadata whitelist must not bypass the hard metadata/link-local deny list.
	policy.AllowedCIDRs = append(policy.AllowedCIDRs, "169.254.169.254/32")
	if err := policy.CheckIP(net.ParseIP("169.254.169.254")); err == nil {
		t.Fatalf("metadata IP must never be allowed")
	}
}

func TestRemoteURLPolicyTransportEnforcesDialPolicy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	// Server-mode policy must block dialing a loopback server at connect time.
	serverPolicy := RemoteURLPolicy{AllowLoopback: false}
	blockedClient := &http.Client{
		Timeout:   2 * time.Second,
		Transport: NewPolicyTransport(nil, serverPolicy),
	}
	if resp, err := blockedClient.Get(srv.URL); err == nil {
		_ = resp.Body.Close()
		t.Fatalf("expected loopback dial to be blocked under server policy")
	}

	// Whitelisting the loopback range restores access for an enterprise/local registry.
	whitelisted := RemoteURLPolicy{AllowLoopback: false, AllowedCIDRs: []string{"127.0.0.0/8", "::1/128"}}
	allowedClient := &http.Client{
		Timeout:   2 * time.Second,
		Transport: NewPolicyTransport(nil, whitelisted),
	}
	resp, err := allowedClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("whitelisted loopback dial should succeed, got %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
}

func TestRemoteURLPolicyFromEnv(t *testing.T) {
	t.Setenv("THINKTANK_DEPLOY_MODE", "server")
	t.Setenv("THINKTANK_REMOTE_AGENT_ALLOWED_CIDRS", "10.0.0.0/8, 192.168.1.0/24")
	t.Setenv("THINKTANK_REMOTE_AGENT_DENIED_CIDRS", "10.1.2.3")
	policy := RemoteURLPolicyFromEnv()
	if policy.AllowLoopback {
		t.Fatalf("server deploy mode must disable loopback access")
	}
	if len(policy.AllowedCIDRs) != 2 || policy.AllowedCIDRs[1] != "192.168.1.0/24" {
		t.Fatalf("unexpected allowed CIDRs: %v", policy.AllowedCIDRs)
	}
	if len(policy.DeniedCIDRs) != 1 || policy.DeniedCIDRs[0] != "10.1.2.3" {
		t.Fatalf("unexpected denied CIDRs: %v", policy.DeniedCIDRs)
	}
	if err := ValidateRemoteURLWithPolicy("http://127.0.0.1:8080/agents/demo", policy); err == nil {
		t.Fatalf("server mode env policy must reject loopback")
	}
	if err := ValidateRemoteURLWithPolicy("http://10.1.2.3:8080/agents/demo", policy); err == nil {
		t.Fatalf("env denied CIDR must reject 10.1.2.3")
	}

	t.Setenv("THINKTANK_DEPLOY_MODE", "")
	prodPolicy := RemoteURLPolicyFromEnv()
	if !prodPolicy.AllowLoopback {
		t.Fatalf("default local deploy mode should allow loopback")
	}
}
