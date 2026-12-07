package installer

import (
	"context"
	"fmt"
	"strings"
)

func startPlatformServices(ctx context.Context, request Request, journal *rollbackJournal) error {
	switch runtimeGOOS() {
	case "linux":
		return startLinuxServices(ctx, request, journal)
	case "darwin":
		return startDarwinServices(ctx, request, journal)
	case "windows":
		return startWindowsServices(ctx, request, journal)
	default:
		return nil
	}
}

func startTunnelServices(ctx context.Context, request Request, journal *rollbackJournal) error {
	if request.TunnelMode != "quick" && request.TunnelMode != "named" {
		return nil
	}
	switch runtimeGOOS() {
	case "linux":
		return startLinuxTunnel(ctx, request, journal)
	case "darwin":
		return startDarwinTunnel(ctx, request, journal)
	case "windows":
		return startWindowsTunnel(ctx, request, journal)
	default:
		return nil
	}
}

func runCmd(ctx context.Context, name string, args ...string) error {
	cmd := installerCommand(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
		}
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
	}
	return nil
}

func cmdOK(ctx context.Context, name string, args ...string) bool {
	return installerCommand(ctx, name, args...).Run() == nil
}

func cmdOutput(ctx context.Context, name string, args ...string) []byte {
	out, _ := installerCommand(ctx, name, args...).Output()
	return out
}
