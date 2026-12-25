package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
)

func snapshotWindowsRuntimeState(request Request, journal *rollbackJournal) error {
	if !request.StartService || !fileExists(filepath.Join(request.RuntimeRoot, "runtime.json")) {
		return nil
	}
	binary := windowsServiceBinary(request)
	if binary == "" {
		return fmt.Errorf("Windows 状态快照找不到 agentdock 二进制")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	manifest, _ := desktopruntime.Load(filepath.Join(request.RuntimeRoot, "runtime.json"))
	for _, component := range []struct {
		command string
		name    string
	}{
		{command: "service", name: "agentdock"},
		{command: "tunnel", name: "agentdock-tunnel"},
	} {
		// Funnel belongs to the persistent Tailscale service. A Core upgrade
		// neither stops it nor adopts it as an AgentDock child process.
		if component.command == "tunnel" && manifest.EffectivePublicAccess().Provider == desktopruntime.PublicAccessProviderTailscale {
			continue
		}
		running, err := probeWindowsComponentRunning(ctx, binary, component.command, request.RuntimeRoot)
		if err != nil {
			return err
		}
		if err := journal.NoteService(journalService{Manager: "windows", Name: component.name, WasActive: running}); err != nil {
			return err
		}
	}
	return nil
}

func probeWindowsComponentRunning(ctx context.Context, binary, component, runtimeRoot string) (bool, error) {
	cmd := installerCommand(ctx, binary, component, "status", "--runtime-root", runtimeRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("读取 Windows %s 安装前状态失败: %w: %s", component, err, strings.TrimSpace(string(out)))
	}
	switch component {
	case "service":
		var status desktopruntime.ServiceStatus
		if err := json.Unmarshal(out, &status); err != nil {
			return false, fmt.Errorf("解析 Windows Core 状态失败: %w", err)
		}
		return status.Running, nil
	case "tunnel":
		var status desktopruntime.TunnelStatus
		if err := json.Unmarshal(out, &status); err != nil {
			return false, fmt.Errorf("解析 Windows Tunnel 状态失败: %w", err)
		}
		return status.Running, nil
	default:
		return false, fmt.Errorf("未知 Windows 运行组件: %s", component)
	}
}

func startWindowsServices(ctx context.Context, request Request, journal *rollbackJournal) error {
	binary := windowsServiceBinary(request)
	if binary == "" {
		return fmt.Errorf("Windows 启动找不到 agentdock 二进制")
	}
	if !journal.hasService("agentdock") {
		if err := journal.NoteService(journalService{Manager: "windows", Name: "agentdock"}); err != nil {
			return err
		}
	}
	if err := journal.updateService("agentdock", func(service *journalService) {
		service.StartAttempted = true
	}); err != nil {
		return err
	}
	if err := runCmd(ctx, binary, "service", "start", "--runtime-root", request.RuntimeRoot); err != nil {
		return err
	}
	return journal.updateService("agentdock", func(service *journalService) {
		service.StartedByUs = true
	})
}

func startWindowsTunnel(_ context.Context, request Request, journal *rollbackJournal) error {
	if !journal.hasService("agentdock-tunnel") {
		if err := journal.NoteService(journalService{Manager: "windows", Name: "agentdock-tunnel"}); err != nil {
			return err
		}
	}
	if err := journal.updateService("agentdock-tunnel", func(service *journalService) {
		service.StartAttempted = true
	}); err != nil {
		return err
	}
	// Windows Tunnel startup is intentionally detached. The WinExe proxy owns the potentially
	// slow Cloudflare readiness loop; Installer Engine must not block Core commit on it.
	if err := launchWindowsTunnelProxy(request.RuntimeRoot); err != nil {
		return err
	}
	return journal.updateService("agentdock-tunnel", func(service *journalService) {
		service.StartedByUs = true
	})
}

func windowsServiceBinary(request Request) string {
	// Installer-owned control commands must reach the selected Core directly:
	// the stable shim refuses ordinary commands during an uncommitted trial.
	// Resolve each call so rollback stops the target, then restarts the restored
	// source. Task/launch entries in runtime.json still use the stable shim.
	if binary := desktopruntime.ActiveCoreBinary(request.InstallRoot, desktopruntime.Manifest{}); binary != "" {
		return binary
	}
	candidates := []string{
		filepath.Join(request.InstallRoot, "actovo-core.exe"),
		filepath.Join(request.InstallRoot, "bin", "actovo-cli.exe"),
	}
	if request.PayloadDir != "" {
		// No usable selected generation exists yet. Preserve the legacy/stable
		// entry before falling back to the incoming fresh-install payload.
		candidates = append(candidates, filepath.Join(request.PayloadDir, "actovo-core.exe"))
	}
	for _, candidate := range candidates {
		if fileExists(candidate) {
			return candidate
		}
	}
	return ""
}

func windowsServiceMayNeedStop(service journalService) bool {
	return service.WasActive || service.StartAttempted || service.StartedByUs
}
