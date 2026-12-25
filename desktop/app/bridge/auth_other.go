//go:build !windows

package bridge

import (
	"os"
	"path/filepath"
	"strings"
)

func readPlatformBearerToken(runtimeRoot string) string {
	for _, name := range []string{"auth-token", "auth.token"} {
		if raw, err := os.ReadFile(filepath.Join(runtimeRoot, name)); err == nil {
			if token := strings.TrimSpace(string(raw)); token != "" {
				return token
			}
		}
	}
	return ""
}
