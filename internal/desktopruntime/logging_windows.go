//go:build windows

package desktopruntime

import (
	"io"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/logfile"
)

func platformOpenCoreLog(runtimeRoot string) (io.WriteCloser, error) {
	_, root, err := loadDesktopManifest(runtimeRoot)
	if err != nil {
		return nil, err
	}
	return logfile.OpenDefault(filepath.Join(root, "logs", "agentdock.err.log"))
}
