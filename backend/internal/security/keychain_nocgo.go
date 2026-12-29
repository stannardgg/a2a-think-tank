//go:build !cgo

package security

import "crypto/sha256"

const keychainService = "ThinkTank.MasterKey"

func keychainAccount(dataDir string) string {
	sum := sha256.Sum256([]byte(dataDir))
	raw := sum[:8]
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, len(raw)*2)
	for _, b := range raw {
		out = append(out, hexDigits[b>>4], hexDigits[b&0x0f])
	}
	return string(out)
}

func loadKeychainKey(string) ([]byte, bool) { return nil, false }
func storeKeychainKey(string, []byte) bool  { return false }
