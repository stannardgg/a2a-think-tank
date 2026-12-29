package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// SecretBox provides AES-256-GCM encryption for locally stored remote agent credentials.
type SecretBox struct {
	key []byte
}

// NewSecretBox loads or generates a 32-byte local key in dataDir/.secret.key.
func NewSecretBox(dataDir string) (*SecretBox, error) {
	if dataDir == "" {
		k := make([]byte, 32)
		_, _ = io.ReadFull(rand.Reader, k)
		return &SecretBox{key: k}, nil
	}
	keyPath := filepath.Join(dataDir, ".secret.key")
	if raw, err := os.ReadFile(keyPath); err == nil && len(raw) == 32 {
		return &SecretBox{key: raw}, nil
	}
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		return nil, err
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

// ValidateRemoteURL ensures only http/https endpoints with non-empty host are accepted.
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
	return nil
}
