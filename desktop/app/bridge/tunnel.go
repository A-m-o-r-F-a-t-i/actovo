package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// TunnelStatus 是本机隧道命令返回的连接状态。
type TunnelStatus struct {
	Provider   string `json:"provider"`
	Mode       string `json:"mode"`
	Running    bool   `json:"running"`
	Ready      bool   `json:"ready"`
	PublicURL  string `json:"public_url,omitempty"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

// ControlTunnel 通过安装包自带的 CLI 管理隧道，允许 Core 在配置变更时重启。
func ControlTunnel(ctx context.Context, state RuntimeState, action, provider string) (TunnelStatus, error) {
	binary, err := runtimeCLI(state)
	if err != nil {
		return TunnelStatus{}, err
	}
	timeout := 2 * time.Minute
	if action == "status" {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	run := func(command string, options ...string) ([]byte, error) {
		args := append([]string{"tunnel", command, "--runtime-root", state.RuntimeRoot}, options...)
		cmd := exec.CommandContext(ctx, binary, args...)
		hideTunnelWindow(cmd)
		out, err := cmd.Output()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("%s", strings.TrimSpace(string(exit.Stderr)))
		}
		return out, err
	}
	return controlTunnel(state.Platform, action, provider, run)
}

func runtimeCLI(state RuntimeState) (string, error) {
	binary := filepath.Join(state.RuntimeRoot, "bin", "actovo-cli.exe")
	switch state.Platform {
	case "windows":
	case "darwin":
		executable, err := os.Executable()
		if err != nil {
			return "", err
		}
		binary = filepath.Join(filepath.Dir(executable), "..", "Helpers", "actovo")
	case "linux":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		binary = filepath.Join(home, ".local", "bin", "actovo")
	default:
		return "", fmt.Errorf("当前平台不支持管理本机隧道")
	}
	if state.RuntimeRoot == "" || !filepath.IsAbs(binary) || !fileExists(binary) {
		return "", fmt.Errorf("找不到 ACTOVO 安装包自带的隧道管理程序")
	}

	return binary, nil
}

func controlTunnel(platform, action, provider string, run func(string, ...string) ([]byte, error)) (TunnelStatus, error) {
	status := func() (TunnelStatus, error) {
		var current TunnelStatus
		out, err := run("status")
		if err == nil {
			err = json.Unmarshal(out, &current)
		}
		return current, err
	}
	switch action {
	case "status":
		return status()
	case "start":
		var mode string
		switch {
		case provider == "cloudflare":
			mode = "quick"
		case provider == "tailscale" && platform == "windows":
			mode = "funnel"
		default:
			return TunnelStatus{}, fmt.Errorf("当前平台不支持选中的隧道服务")
		}
		current, err := status()
		if err != nil {
			return TunnelStatus{}, err
		}
		if current.Running && current.Provider != provider {
			return current, fmt.Errorf("请先停止当前运行的隧道")
		}
		if current.Provider == provider {
			if current.Running {
				return current, nil
			}
			_, err = run("start")
		} else {
			_, err = run("configure", "--provider", provider, "--mode", mode)
		}
		if err != nil {
			return TunnelStatus{}, err
		}
	case "stop":
		if _, err := run("stop"); err != nil {
			return TunnelStatus{}, err
		}
	default:
		return TunnelStatus{}, fmt.Errorf("未知的隧道操作")
	}
	return status()
}
