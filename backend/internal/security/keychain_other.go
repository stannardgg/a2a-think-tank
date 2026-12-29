//go:build !darwin

package security

func loadKeychainKey(string) ([]byte, bool) {
	return nil, false
}

func storeKeychainKey(string, []byte) bool {
	return false
}
