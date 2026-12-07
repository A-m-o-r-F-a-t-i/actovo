package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/envstore"
)

func waitTunnelReady(ctx context.Context, request Request, timeout time.Duration) error {
	switch request.TunnelMode {
	case "named":
		return waitNamedTunnelReady(ctx, request, timeout)
	case "quick":
		if runtimeGOOS() == "windows" {
			return waitWindowsQuickTunnelReady(ctx, request, timeout)
		}
		return waitUnixQuickTunnelReady(ctx, request, timeout)
	default:
		return nil
	}
}

func waitNamedTunnelReady(ctx context.Context, request Request, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		if err := namedTunnelRunning(ctx, request); err != nil {
			last = err
		} else {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if last == nil {
		last = fmt.Errorf("Named Tunnel 未在超时前 ready")
	}
	return last
}

func namedTunnelRunning(ctx context.Context, request Request) error {
	switch runtimeGOOS() {
	case "linux":
		manager := request.ServiceManager
		if manager == "auto" {
			manager = detectLinuxServiceManager(request)
		}
		name := request.ServiceName + "-cloudflared"
		switch manager {
		case "systemd":
			if !cmdOK(ctx, "systemctl", "is-active", "--quiet", name) {
				return fmt.Errorf("Named Tunnel 服务 %s 未在运行", name)
			}
			pid := strings.TrimSpace(string(cmdOutput(ctx, "systemctl", "show", "-p", "MainPID", "--value", name)))
			if pid == "" || pid == "0" {
				return fmt.Errorf("Named Tunnel 服务 %s 没有活动进程", name)
			}
		case "openrc":
			if !cmdOK(ctx, "rc-service", name, "status") {
				return fmt.Errorf("Named Tunnel 服务 %s 未在运行", name)
			}
		default:
			return fmt.Errorf("Named Tunnel 没有可用的 Linux 服务管理器")
		}
	case "darwin":
		domain := "gui/" + strconv.Itoa(currentUnixUID())
		label := darwinCLITunnelLabel
		if !cmdOK(ctx, "launchctl", "print", domain+"/"+label) {
			return fmt.Errorf("Named Tunnel LaunchAgent %s 未加载", label)
		}
	case "windows":
		return windowsNamedTunnelRunning(ctx, request)
	default:
		return fmt.Errorf("Named Tunnel 不支持当前平台")
	}
	if !cloudflaredProcessRunning(ctx, request) {
		return fmt.Errorf("Named Tunnel cloudflared 进程未在运行")
	}
	return nil
}

func windowsNamedTunnelRunning(ctx context.Context, request Request) error {
	binary := windowsServiceBinary(request)
	if binary == "" {
		return fmt.Errorf("Windows Named Tunnel 找不到 agentdock 二进制")
	}
	cmd := installerCommand(ctx, binary, "tunnel", "status", "--runtime-root", request.RuntimeRoot)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("读取 Windows Named Tunnel 状态失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	var status desktopruntime.TunnelStatus
	if err := json.Unmarshal(out, &status); err != nil {
		return fmt.Errorf("解析 Windows Named Tunnel 状态失败: %w", err)
	}
	if !strings.EqualFold(status.Mode, "named") || !status.Running || !status.Ready {
		return fmt.Errorf("Windows Named Tunnel 尚未 ready: mode=%s running=%t ready=%t", status.Mode, status.Running, status.Ready)
	}
	if want := strings.TrimSpace(request.ServerURL); want != "" && !strings.EqualFold(strings.TrimSpace(status.PublicURL), want) {
		return fmt.Errorf("Windows Named Tunnel 公网地址不一致: got=%s want=%s", status.PublicURL, want)
	}
	return nil
}

func cloudflaredProcessRunning(ctx context.Context, request Request) bool {
	path := strings.TrimSpace(request.CloudflaredPath)
	if path == "" {
		if runtimeGOOS() == "windows" {
			path = filepath.Join(request.InstallRoot, "bin", "cloudflared.exe")
		} else {
			path = filepath.Join(request.InstallRoot, "bin", "cloudflared")
			if !fileExists(path) {
				path = "cloudflared"
			}
		}
	}
	return cloudflaredProcessRunningAtPath(ctx, path)
}

func waitUnixQuickTunnelReady(ctx context.Context, request Request, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		url := readQuickTunnelURL(request.RuntimeRoot)
		values, err := envstore.ParseFile(filepath.Join(request.RuntimeRoot, "actovo.env"))
		if err != nil {
			last = err
		} else if url == "" {
			last = fmt.Errorf("Quick Tunnel 尚未写入公网地址")
		} else if strings.TrimSpace(values["ACTOVO_SERVER_URL"]) != url {
			last = fmt.Errorf("Quick Tunnel 公网地址尚未回写 Core env")
		} else if !strings.EqualFold(strings.TrimSpace(values["ACTOVO_OAUTH_ENABLED"]), "true") {
			last = fmt.Errorf("Quick Tunnel 尚未启用 OAuth")
		} else {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if last == nil {
		last = fmt.Errorf("Quick Tunnel 未在超时前 ready")
	}
	return last
}

func waitWindowsQuickTunnelReady(ctx context.Context, request Request, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	manifestPath := filepath.Join(request.RuntimeRoot, "runtime.json")
	serverURLPath := filepath.Join(request.RuntimeRoot, "server-url.txt")
	for time.Now().Before(deadline) {
		url := readQuickTunnelURL(request.RuntimeRoot)
		serverURL := strings.TrimSpace(readTextFile(serverURLPath))
		manifest, err := desktopruntime.Load(manifestPath)
		switch {
		case url == "":
			last = fmt.Errorf("Quick Tunnel 尚未写入公网地址")
		case serverURL != url:
			last = fmt.Errorf("Quick Tunnel 公网地址尚未回写 server-url.txt")
		case err != nil:
			last = err
		case !strings.EqualFold(manifest.TunnelMode, "quick"):
			last = fmt.Errorf("runtime.json tunnel_mode=%s, want quick", manifest.TunnelMode)
		case strings.TrimSpace(manifest.PublicURL) != url:
			last = fmt.Errorf("runtime.json public_url 尚未回写 Quick Tunnel 地址")
		default:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if last == nil {
		last = fmt.Errorf("Quick Tunnel 未在超时前 ready")
	}
	return last
}

func readTextFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

func readQuickTunnelURL(runtimeRoot string) string {
	data, err := os.ReadFile(filepath.Join(runtimeRoot, "quick-tunnel-url.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
