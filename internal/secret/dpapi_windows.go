//go:build windows

package secret

import (
	"encoding/base64"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

const scheme = "dpapi"

var (
	crypt32           = windows.NewLazySystemDLL("crypt32.dll")
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procProtectData   = crypt32.NewProc("CryptProtectData")
	procUnprotectData = crypt32.NewProc("CryptUnprotectData")
	procLocalFree     = kernel32.NewProc("LocalFree")
)

// cryptoAPIBlob is DATA_BLOB from wincrypt.h.
type cryptoAPIBlob struct {
	cbData uint32
	pbData *byte
}

// cryptProtectUIForbidden stops DPAPI from ever showing a prompt: this runs in
// a server goroutine where a modal dialog would hang with nothing to dismiss it.
const cryptProtectUIForbidden = 0x1

// protect encrypts a value with DPAPI under the current user account, so the
// resulting blob cannot be read by another account or on another machine.
func protect(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	in := []byte(plain)
	inBlob := cryptoAPIBlob{cbData: uint32(len(in)), pbData: &in[0]}
	var outBlob cryptoAPIBlob

	ret, _, err := procProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, // description
		0, // no additional entropy: the user account is the whole secret
		0, // reserved
		0, // no prompt struct
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if ret == 0 {
		return "", fmt.Errorf("CryptProtectData: %w", err)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	encrypted := make([]byte, outBlob.cbData)
	copy(encrypted, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	return base64.StdEncoding.EncodeToString(encrypted), nil
}

// unprotect reverses protect. A value stored in plaintext by another platform is
// returned as-is, so a config directory synced from macOS still works.
func unprotect(stored, stateScheme string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if stateScheme == schemePlain {
		return stored, nil
	}

	encrypted, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "", fmt.Errorf("decoding secret: %w", err)
	}
	if len(encrypted) == 0 {
		return "", nil
	}

	inBlob := cryptoAPIBlob{cbData: uint32(len(encrypted)), pbData: &encrypted[0]}
	var outBlob cryptoAPIBlob

	ret, _, callErr := procUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, // description out
		0, // entropy
		0, // reserved
		0, // no prompt struct
		uintptr(cryptProtectUIForbidden),
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if ret == 0 {
		return "", fmt.Errorf("CryptUnprotectData: %w", callErr)
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	plain := make([]byte, outBlob.cbData)
	copy(plain, unsafe.Slice(outBlob.pbData, outBlob.cbData))
	return string(plain), nil
}
