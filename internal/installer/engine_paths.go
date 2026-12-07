package installer

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func windowsCommittedGeneration(request Request) string {
	store, err := updateengine.NewStore(request.InstallRoot)
	if err != nil {
		return ""
	}
	active, err := store.ReadActive()
	if err != nil || active.State != updateengine.StateCommitted {
		return ""
	}
	return strings.TrimSpace(active.ActiveVersion)
}

func repairBinary(request Request) string {
	if runtimeGOOS() == "windows" {
		if layout, err := updateengine.NewWindowsLayout(request.InstallRoot); err == nil {
			if fileExists(layout.CoreShim()) {
				return layout.CoreShim()
			}
			if version := existingVersion(request); version != "" && fileExists(layout.GenerationCore(version)) {
				return layout.GenerationCore(version)
			}
		}
		for _, candidate := range []string{
			filepath.Join(request.InstallRoot, "bin", "actovo.exe"),
			filepath.Join(request.InstallRoot, "actovo.exe"),
		} {
			if fileExists(candidate) {
				return candidate
			}
		}
		return ""
	}
	live := unixLiveBinary(request)
	if fileExists(live) {
		return live
	}
	nested := filepath.Join(request.InstallRoot, "bin", "agentdock")
	if fileExists(nested) {
		return nested
	}
	direct := filepath.Join(request.InstallRoot, "agentdock")
	if fileExists(direct) {
		return direct
	}
	return ""
}

func randomHex(byteCount int) (string, error) {
	raw := make([]byte, byteCount)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
