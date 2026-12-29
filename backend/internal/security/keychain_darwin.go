//go:build darwin && cgo

package security

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

static CFStringRef tt_cfstring(const char *s) {
	return CFStringCreateWithCString(NULL, s, kCFStringEncodingUTF8);
}

// tt_keychain_store replaces the generic-password item using SecItem* APIs directly so the
// secret never appears in a process argument list (visible via ps / sysctl to other users).
static int tt_keychain_store(const char *service, const char *account, const void *data, long len) {
	CFStringRef svc = tt_cfstring(service);
	CFStringRef acct = tt_cfstring(account);
	CFDataRef value = CFDataCreate(NULL, (const UInt8 *)data, (CFIndex)len);
	if (!svc || !acct || !value) {
		if (svc) CFRelease(svc);
		if (acct) CFRelease(acct);
		if (value) CFRelease(value);
		return 1;
	}

	const void *qkeys[3] = { (const void *)kSecClass, (const void *)kSecAttrService, (const void *)kSecAttrAccount };
	const void *qvals[3] = { (const void *)kSecClassGenericPassword, (const void *)svc, (const void *)acct };
	CFDictionaryRef query = CFDictionaryCreate(NULL, qkeys, qvals, 3,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (query) {
		// Delete any existing item first (SecItemAdd fails with errSecDuplicateItem otherwise).
		(void)SecItemDelete(query);
		CFRelease(query);
	}

	const void *akeys[4] = { (const void *)kSecClass, (const void *)kSecAttrService, (const void *)kSecAttrAccount, (const void *)kSecValueData };
	const void *avals[4] = { (const void *)kSecClassGenericPassword, (const void *)svc, (const void *)acct, (const void *)value };
	CFDictionaryRef attrs = CFDictionaryCreate(NULL, akeys, avals, 4,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	OSStatus status = errSecParam;
	if (attrs) {
		status = SecItemAdd(attrs, NULL);
		CFRelease(attrs);
	}
	CFRelease(value);
	CFRelease(acct);
	CFRelease(svc);
	return status == errSecSuccess ? 0 : 1;
}

static int tt_keychain_load(const char *service, const char *account, void **outData, long *outLen) {
	CFStringRef svc = tt_cfstring(service);
	CFStringRef acct = tt_cfstring(account);
	if (!svc || !acct) {
		if (svc) CFRelease(svc);
		if (acct) CFRelease(acct);
		return 1;
	}
	const void *keys[5] = {
		(const void *)kSecClass, (const void *)kSecAttrService, (const void *)kSecAttrAccount,
		(const void *)kSecReturnData, (const void *)kSecMatchLimit
	};
	const void *vals[5] = {
		(const void *)kSecClassGenericPassword, (const void *)svc, (const void *)acct,
		(const void *)kCFBooleanTrue, (const void *)kSecMatchLimitOne
	};
	CFDictionaryRef query = CFDictionaryCreate(NULL, keys, vals, 5,
		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFRelease(acct);
	CFRelease(svc);
	if (!query) {
		return 1;
	}
	CFTypeRef result = NULL;
	OSStatus status = SecItemCopyMatching(query, &result);
	CFRelease(query);
	if (status != errSecSuccess || result == NULL) {
		if (result) CFRelease(result);
		return 1;
	}
	if (CFGetTypeID(result) != CFDataGetTypeID()) {
		CFRelease(result);
		return 1;
	}
	CFDataRef data = (CFDataRef)result;
	CFIndex len = CFDataGetLength(data);
	void *buf = malloc((size_t)len);
	if (!buf) {
		CFRelease(result);
		return 1;
	}
	CFDataGetBytes(data, CFRangeMake(0, len), (UInt8 *)buf);
	CFRelease(result);
	*outData = buf;
	*outLen = (long)len;
	return 0;
}
*/
import "C"

import (
	"crypto/sha256"
	"encoding/hex"
	"unsafe"
)

const keychainService = "ThinkTank.MasterKey"

func keychainAccount(dataDir string) string {
	sum := sha256.Sum256([]byte(dataDir))
	return hex.EncodeToString(sum[:8])
}

func loadKeychainKey(dataDir string) ([]byte, bool) {
	cService := C.CString(keychainService)
	defer C.free(unsafe.Pointer(cService))
	cAccount := C.CString(keychainAccount(dataDir))
	defer C.free(unsafe.Pointer(cAccount))

	var ptr unsafe.Pointer
	var length C.long
	if C.tt_keychain_load(cService, cAccount, &ptr, &length) != 0 || ptr == nil {
		return nil, false
	}
	defer C.free(ptr)
	if length != 32 {
		return nil, false
	}
	return C.GoBytes(ptr, C.int(length)), true
}

func storeKeychainKey(dataDir string, key []byte) bool {
	if len(key) != 32 {
		return false
	}
	cService := C.CString(keychainService)
	defer C.free(unsafe.Pointer(cService))
	cAccount := C.CString(keychainAccount(dataDir))
	defer C.free(unsafe.Pointer(cAccount))

	rc := C.tt_keychain_store(cService, cAccount, unsafe.Pointer(&key[0]), C.long(len(key)))
	return rc == 0
}
