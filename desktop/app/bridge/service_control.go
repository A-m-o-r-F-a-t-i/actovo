package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ServiceStatus 描述本机 ACTOVO Core 服务运行与开机自启动状态。
type ServiceStatus struct {
	Running        bool   `json:"running"`
	Healthy        bool   `json:"healthy"`
	StartupEnabled bool   `json:"startup_enabled"`
	Supported      bool   `json:"supported"`
	Error          string `json:"error,omitempty"`
}

func runServiceCLI(ctx context.Context, state RuntimeState, timeout time.Duration, args ...string) ([]byte, error) {
	binary, err := runtimeCLI(state)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	fullArgs := append(append([]string{"service"}, args...), "--runtime-root", state.RuntimeRoot)
	cmd := exec.CommandContext(reqCtx, binary, fullArgs...)
	hideTunnelWindow(cmd)
	out, err := cmd.Output()
	if reqCtx.Err() != nil {
		return nil, reqCtx.Err()
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return nil, fmt.Errorf("%s", strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, err
	}
	return out, nil
}

/**
 * GetServiceStatus 读取本机 Core 服务及开机自启动状态。
 * 参数 ctx：取消上下文。
 * 参数 state：运行时连接信息。
 * 返回值：结构化服务状态；未找到 CLI 或 runtime.json 时 Supported 为 false。
 */
func GetServiceStatus(ctx context.Context, state RuntimeState) ServiceStatus {
	if state.RuntimeRoot == "" || !fileExists(filepath.Join(state.RuntimeRoot, "runtime.json")) {
		return ServiceStatus{Supported: false, Error: "未检测到已安装的 ACTOVO 运行时"}
	}
	if _, err := runtimeCLI(state); err != nil {
		return ServiceStatus{Supported: false, Error: err.Error()}
	}
	out, err := runServiceCLI(ctx, state, 8*time.Second, "status")
	if err != nil {
		return ServiceStatus{
			Supported: state.Platform == "windows" || state.Platform == "linux",
			Error:     err.Error(),
		}
	}
	var parsed struct {
		Running        bool `json:"running"`
		Healthy        bool `json:"healthy"`
		StartupEnabled bool `json:"startup_enabled"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return ServiceStatus{
			Supported: state.Platform == "windows" || state.Platform == "linux",
			Error:     err.Error(),
		}
	}
	return ServiceStatus{
		Running:        parsed.Running,
		Healthy:        parsed.Healthy,
		StartupEnabled: parsed.StartupEnabled,
		Supported:      state.Platform == "windows" || state.Platform == "linux",
	}
}

/**
 * ControlService 调用本地 CLI 启动、停止或重启 Core 服务。
 * 参数 ctx：取消上下文。
 * 参数 state：运行时连接信息。
 * 参数 action：允许 start、stop 或 restart。
 * 返回值：失败时返回错误详情。
 */
func ControlService(ctx context.Context, state RuntimeState, action string) error {
	timeout := 45 * time.Second
	switch action {
	case "start", "restart":
	case "stop":
		timeout = 20 * time.Second
	default:
		return errors.New("不支持的服务操作")
	}
	_, err := runServiceCLI(ctx, state, timeout, action)
	return err
}

/**
 * SetAutostart 更新本机开机自启动开关并返回最新服务状态。
 * 参数 ctx：取消上下文。
 * 参数 state：运行时连接信息。
 * 参数 enabled：是否启用开机自启动。
 * 返回值：更新后的服务状态与可能出现的错误。
 */
func SetAutostart(ctx context.Context, state RuntimeState, enabled bool) (ServiceStatus, error) {
	value := strconv.FormatBool(enabled)
	switch state.Platform {
	case "windows":
		if _, err := runServiceCLI(ctx, state, 15*time.Second, "autostart", "--component", "core", "--enabled", value); err != nil {
			return GetServiceStatus(ctx, state), err
		}
		if _, err := runServiceCLI(ctx, state, 15*time.Second, "autostart", "--component", "tray", "--enabled", value); err != nil {
			return GetServiceStatus(ctx, state), err
		}
	case "linux":
		if _, err := runServiceCLI(ctx, state, 15*time.Second, "autostart", "--component", "core", "--enabled", value); err != nil {
			return GetServiceStatus(ctx, state), err
		}
	default:
		return GetServiceStatus(ctx, state), errors.New("当前平台请在系统设置中管理登录启动项")
	}
	return GetServiceStatus(ctx, state), nil
}
