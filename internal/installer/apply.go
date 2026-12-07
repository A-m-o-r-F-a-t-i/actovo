package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type activatedInstall struct {
	LocalMCPURL   string
	PublicURL     string
	PrivilegeMode string
	ActiveVersion string
	Warnings      []string
}

func activateInstall(ctx context.Context, request Request, staged stagedInstall) (activatedInstall, error) {
	switch runtime.GOOS {
	case "windows":
		return activateWindows(ctx, request, staged)
	case "darwin":
		return activateDarwin(ctx, request, staged)
	default:
		return activateLinux(ctx, request, staged)
	}
}

func rollbackInstall(ctx context.Context, request Request, staged stagedInstall) error {
	if staged.Journal == nil {
		return errors.New("rollback journal is missing")
	}
	recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
	defer cancel()
	return staged.Journal.Restore(recovery, request)
}

func switchLiveBinary(staged stagedInstall) error {
	if staged.Binary == "" || staged.LiveBinary == "" {
		return nil
	}
	if filepath.Clean(staged.Binary) == filepath.Clean(staged.LiveBinary) {
		return nil
	}
	if err := staged.Journal.Snapshot(staged.LiveBinary); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(staged.LiveBinary), 0o755); err != nil {
		return err
	}
	tmp := staged.LiveBinary + ".new"
	if err := copyTree(staged.Binary, tmp, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, staged.LiveBinary); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
