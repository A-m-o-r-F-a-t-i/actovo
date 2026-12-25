//go:build windows

package bridge

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const authTokenEntropy = "agentdock.startup.v1"

var (
	modCrypt32             = syscall.NewLazyDLL("crypt32.dll")
	procCryptUnprotectData = modCrypt32.NewProc("CryptUnprotectData")
	modKernel32            = syscall.NewLazyDLL("kernel32.dll")
	procLocalFree          = modKernel32.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func bytesToBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{
		cbData: uint32(len(b)),
		pbData: &b[0],
	}
}

func unprotectDPAPI(encoded string, entropy string) (string, error) {
	cipherBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", err
	}
	inBlob := bytesToBlob(cipherBytes)
	entBytes := []byte(entropy)
	entBlob := bytesToBlob(entBytes)
	var outBlob dataBlob

	r1, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		uintptr(unsafe.Pointer(&entBlob)),
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r1 == 0 {
		return "", callErr
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))

	plain := unsafe.Slice(outBlob.pbData, outBlob.cbData)
	return strings.TrimSpace(string(plain)), nil
}

func readPlatformBearerToken(runtimeRoot string) string {
	dpapiPath := filepath.Join(runtimeRoot, "auth-token.dpapi")
	if raw, err := os.ReadFile(dpapiPath); err == nil {
		if token, decErr := unprotectDPAPI(string(raw), authTokenEntropy); decErr == nil && token != "" {
			return token
		}
	}
	for _, name := range []string{"auth-token", "auth.token"} {
		if raw, err := os.ReadFile(filepath.Join(runtimeRoot, name)); err == nil {
			if token := strings.TrimSpace(string(raw)); token != "" {
				return token
			}
		}
	}
	return ""
}
