//go:build windows

package installer

import (
	"context"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
)

func cloudflaredProcessRunningAtPath(_ context.Context, path string) bool {
	running, err := desktopruntime.BinaryProcessRunning(path)
	return err == nil && running
}
