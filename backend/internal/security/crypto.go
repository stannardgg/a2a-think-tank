package security

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const encryptedSecretPrefix = "enc:v1:"

// SecretBox provides AES-256-GCM encryption for locally stored remote agent credentials
// and sensitive application settings (such as the global LLM API key).
type SecretBox struct {
	key []byte
}

// NewSecretBox loads or generates a 32-byte local key in dataDir/.secret.key.
func NewSecretBox(dataDir string) (*SecretBox, error) {
	return NewSecretBoxWithKeychain(dataDir, false)
}

// NewSecretBoxWithKeychain loads/generates the master key, preferring macOS Keychain when
// useKeychain is enabled and falling back to dataDir/.secret.key on unsupported/failed keychain access.
func NewSecretBoxWithKeychain(dataDir string, useKeychain bool) (*SecretBox, error) {
	if dataDir == "" {
		k := make([]byte, 32)
		_, _ = io.ReadFull(rand.Reader, k)
		return &SecretBox{key: k}, nil
	}
	if useKeychain {
		if key, ok := loadKeychainKey(dataDir); ok {
			return &SecretBox{key: key}, nil
		}
	}
	keyPath := filepath.Join(dataDir, ".secret.key")
	if raw, err := os.ReadFile(keyPath); err == nil && len(raw) == 32 {
		if useKeychain && storeKeychainKey(dataDir, raw) {
			// Migration complete: the key now lives in Keychain, so remove the plaintext file.
			if rmErr := os.Remove(keyPath); rmErr == nil || os.IsNotExist(rmErr) {
				return &SecretBox{key: raw}, nil
			}
		}
		return &SecretBox{key: raw}, nil
	}
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, err
	}
	if useKeychain && storeKeychainKey(dataDir, k) {
		return &SecretBox{key: k}, nil
	}
	_ = os.MkdirAll(dataDir, 0o755)
	if err := os.WriteFile(keyPath, k, 0o600); err != nil {
		return nil, err
	}
	return &SecretBox{key: k}, nil
}

func (b *SecretBox) Encrypt(plaintext string) (string, error) {
	if strings.TrimSpace(plaintext) == "" {
		return "", nil
	}
	if b == nil {
		return "", fmt.Errorf("secret box not initialized")
	}
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (b *SecretBox) Decrypt(encoded string) (string, error) {
	if strings.TrimSpace(encoded) == "" {
		return "", nil
	}
	if b == nil {
		return "", fmt.Errorf("secret box not initialized")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", fmt.Errorf("ciphertext too short")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// EncryptSecret encrypts a sensitive setting value and prefixes it with a version marker so legacy
// plaintext values can be migrated transparently on read.
func (b *SecretBox) EncryptSecret(plaintext string) (string, error) {
	if strings.TrimSpace(plaintext) == "" {
		return "", nil
	}
	enc, err := b.Encrypt(plaintext)
	if err != nil {
		return "", err
	}
	return encryptedSecretPrefix + enc, nil
}

// DecryptSecret decrypts a value produced by EncryptSecret. Legacy plaintext values are returned as-is.
func (b *SecretBox) DecryptSecret(stored string) (string, error) {
	trimmed := strings.TrimSpace(stored)
	if trimmed == "" {
		return "", nil
	}
	if !strings.HasPrefix(trimmed, encryptedSecretPrefix) {
		return trimmed, nil
	}
	if b == nil {
		return "", fmt.Errorf("secret box not initialized")
	}
	return b.Decrypt(strings.TrimPrefix(trimmed, encryptedSecretPrefix))
}

// ValidateRemoteURL ensures only http/https endpoints with non-empty host are accepted
// and rejects literal link-local / metadata / multicast IP targets.
func ValidateRemoteURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("无效的 URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("仅支持 http 或 https 协议的远程 A2A 端点")
	}
	if u.Host == "" {
		return fmt.Errorf("远程 URL 缺少主机名")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		if err := RejectDangerousIP(ip); err != nil {
			return fmt.Errorf("远程 URL 主机地址不安全: %w", err)
		}
	}
	return nil
}

// IsDangerousIP reports whether ip is link-local (cloud metadata), multicast, unspecified or broadcast.
func IsDangerousIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	if v4 := ip.To4(); v4 != nil && v4.Equal(net.IPv4bcast) {
		return true
	}
	return false
}

// IPPolicy validates a resolved dial address before a connection is established.
type IPPolicy func(ip net.IP) error

// RejectDangerousIP blocks link-local/metadata, multicast, broadcast and unspecified addresses.
func RejectDangerousIP(ip net.IP) error {
	if IsDangerousIP(ip) {
		return fmt.Errorf("目标解析地址 %s 属于禁止访问的保留/链路本地网段", ip.String())
	}
	return nil
}

// RemoteURLPolicy controls which remote A2A / catalog endpoints may be contacted.
// Local mode (default) permits loopback addresses for local debugging. Server mode
// (THINKTANK_DEPLOY_MODE=server) rejects loopback, cloud metadata and link-local
// addresses unless the resolved IP matches an explicit AllowedCIDRs entry.
type RemoteURLPolicy struct {
	AllowLoopback bool
	AllowedCIDRs  []string
	DeniedCIDRs   []string
}

// DefaultRemoteURLPolicy returns the local-mode policy (loopback allowed).
func DefaultRemoteURLPolicy() RemoteURLPolicy {
	return RemoteURLPolicy{AllowLoopback: true}
}

// RemoteURLPolicyFromEnv builds a policy from THINKTANK_DEPLOY_MODE,
// THINKTANK_REMOTE_AGENT_ALLOWED_CIDRS and THINKTANK_REMOTE_AGENT_DENIED_CIDRS.
func RemoteURLPolicyFromEnv() RemoteURLPolicy {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("THINKTANK_DEPLOY_MODE")))
	return RemoteURLPolicy{
		AllowLoopback: mode != "server",
		AllowedCIDRs:  splitCIDRList(os.Getenv("THINKTANK_REMOTE_AGENT_ALLOWED_CIDRS")),
		DeniedCIDRs:   splitCIDRList(os.Getenv("THINKTANK_REMOTE_AGENT_DENIED_CIDRS")),
	}
}

func splitCIDRList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func parseCIDRList(list []string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(list))
	for _, raw := range list {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if _, network, err := net.ParseCIDR(entry); err == nil {
			out = append(out, network)
			continue
		}
		if ip := net.ParseIP(entry); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				ip = v4
			}
			bits := 128
			if ip.To4() != nil {
				bits = 32
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

// CheckIP validates a resolved or literal IP against the policy.
func (p RemoteURLPolicy) CheckIP(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("目标地址无效")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return fmt.Errorf("目标解析地址 %s 属于禁止访问的保留网段", ip.String())
	}
	if v4 := ip.To4(); v4 != nil && v4.Equal(net.IPv4bcast) {
		return fmt.Errorf("目标解析地址 %s 属于禁止访问的广播地址", ip.String())
	}
	if isCloudMetadataIP(ip) {
		return fmt.Errorf("目标解析地址 %s 属于云元数据地址，禁止访问", ip.String())
	}
	for _, network := range parseCIDRList(p.DeniedCIDRs) {
		if network.Contains(ip) {
			return fmt.Errorf("目标解析地址 %s 命中拒绝访问网段 %s", ip.String(), network.String())
		}
	}
	for _, network := range parseCIDRList(p.AllowedCIDRs) {
		if network.Contains(ip) {
			return nil
		}
	}
	// Link-local / loopback are denied unless explicitly whitelisted above.
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("目标解析地址 %s 属于链路本地网段，未授权访问", ip.String())
	}
	if ip.IsLoopback() && !p.AllowLoopback {
		return fmt.Errorf("目标解析地址 %s 属于回环地址，服务端模式禁止访问", ip.String())
	}
	return nil
}

// isCloudMetadataIP matches well-known cloud instance metadata endpoints that must
// never be reachable through user supplied remote agent URLs, even with CIDR whitelists.
func isCloudMetadataIP(ip net.IP) bool {
	for _, raw := range []string{"169.254.169.254", "169.254.170.2", "fd00:ec2::254"} {
		if ip.Equal(net.ParseIP(raw)) {
			return true
		}
	}
	return false
}

// IPPolicy adapts the policy to the dial-time IPPolicy used by NewSafeTransport.
func (p RemoteURLPolicy) IPPolicy() IPPolicy {
	return func(ip net.IP) error { return p.CheckIP(ip) }
}

// ValidateURL checks scheme, host and literal IP / localhost hostname against the policy.
func (p RemoteURLPolicy) ValidateURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("无效的 URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("仅支持 http 或 https 协议的远程 A2A 端点")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return fmt.Errorf("远程 URL 缺少主机名")
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		if !p.AllowLoopback {
			return fmt.Errorf("远程 URL 主机 %s 属于回环地址，服务端模式禁止访问", host)
		}
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := p.CheckIP(ip); err != nil {
			return fmt.Errorf("远程 URL 主机地址不被允许: %w", err)
		}
	}
	return nil
}

// ValidateRemoteURLWithPolicy validates rawURL against an explicit RemoteURLPolicy.
func ValidateRemoteURLWithPolicy(rawURL string, policy RemoteURLPolicy) error {
	return policy.ValidateURL(rawURL)
}

// NewPolicyTransport builds a DNS-rebinding-safe transport that enforces the URL policy
// on every resolved dial address.
func NewPolicyTransport(base *http.Transport, policy RemoteURLPolicy) *http.Transport {
	return NewSafeTransport(base, policy.IPPolicy())
}

// NewSafeTransport clones base (or http.DefaultTransport) and installs a DialContext that
// validates every resolved IP before dialing that literal IP, preventing DNS rebinding / SSRF bypasses.
func NewSafeTransport(base *http.Transport, check IPPolicy) *http.Transport {
	if base == nil {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			base = dt.Clone()
		} else {
			base = &http.Transport{}
		}
	} else {
		base = base.Clone()
	}
	if check == nil {
		check = RejectDangerousIP
	}
	// Environment proxies would route dialing through a proxy IP and bypass the policy check
	// on the actual target, so the safe transport always dials targets directly.
	base.Proxy = nil
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, ip := range ips {
			if err := check(ip.IP); err != nil {
				lastErr = err
				continue
			}
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("无法解析目标主机 %q 的可用地址", host)
	}
	return base
}
