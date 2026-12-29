//go:build darwin

package security

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os/exec"
	"strings"
	"time"
)

const keychainService = "ThinkTank.MasterKey"

func keychainAccount(dataDir string) string {
	sum := sha256.Sum256([]byte(dataDir))
	return hex.EncodeToString(sum[:8])
}

func loadKeychainKey(dataDir string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/security",
		"find-generic-password", "-s", keychainService, "-a", keychainAccount(dataDir), "-w").Output()
	if err != nil {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil || len(raw) != 32 {
		return nil, false
	}
	return raw, true
}

func storeKeychainKey(dataDir string, key []byte) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/security",
		"add-generic-password", "-U",
		"-s", keychainService,
		"-a", keychainAccount(dataDir),
		"-w", base64.StdEncoding.EncodeToString(key))
	return cmd.Run() == nil
}
