package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"

	"github.com/A-m-o-r-F-a-t-i/actovo-desktop/bridge"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App 为前端暴露统一的 Go 桌面绑定接口。
type App struct {
	ctx          context.Context
	state        bridge.RuntimeState
	prefsStore   *bridge.UIPrefsStore
	core         *bridge.CoreClient
	goal         *bridge.GoalMode
	tunnelMu     sync.Mutex
	frp          *bridge.FRPTunnel
	statusWindow bool
}

/**
 * NewApp 初始化运行时状态、本地偏好存储与 Core 客户端。
 * 返回值：已装配完成的 App 实例。
 */
func NewApp() *App {
	state := bridge.DiscoverRuntimeState()
	core := bridge.NewCoreClient(state)
	return &App{
		state:      state,
		prefsStore: bridge.NewUIPrefsStore(state.RuntimeRoot),
		core:       core,
		goal:       bridge.NewGoalMode(core),
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if a.statusWindow {
		return
	}
	startMenuBar(a)
	if goruntime.GOOS != "windows" {
		return
	}
	tray := filepath.Join(a.state.RuntimeRoot, "bin", "ACTOVO.exe")
	if executable, err := os.Executable(); err == nil && strings.EqualFold(executable, tray) {
		return
	}
	if _, err := os.Stat(tray); err != nil {
		return
	}
	command := exec.Command(tray, "--notification-tray")
	if err := command.Start(); err != nil {
		log.Printf("无法启动 ACTOVO 托盘：%v", err)
		return
	}
	go func() { _ = command.Wait() }()
}

func (a *App) shutdown(context.Context) {
	if !a.statusWindow {
		stopMenuBar()
	}
	a.goal.Close()
	a.tunnelMu.Lock()
	defer a.tunnelMu.Unlock()
	if a.frp != nil {
		a.frp.Stop()
	}
}

func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	runtime.WindowUnminimise(a.ctx)
	runtime.Show(a.ctx)
	if goruntime.GOOS == "darwin" {
		runtime.WindowShow(a.ctx)
	}
}

// StartGoalMode 绑定指定的本机任务及已打开的 ChatGPT 标签页。
func (a *App) StartGoalMode(id string, port int, pageURL string) (bridge.GoalStatus, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.goal.Start(ctx, id, port, pageURL)
}

// GoalStatus 返回指定对话的绑定状态。
func (a *App) GoalStatus(id string) bridge.GoalStatus {
	return a.goal.Status(id)
}

// StopGoalMode 停止指定对话的自动续接。
func (a *App) StopGoalMode(id string) {
	a.goal.Stop(id)
}

// GetRuntimeState 返回本机 ACTOVO 运行时路径与连接信息。
func (a *App) GetRuntimeState() bridge.RuntimeState {
	return a.state
}

// IsStatusWindow 区分常驻状态窗口与主工作台。
func (a *App) IsStatusWindow() bool {
	return a.statusWindow
}

// OpenCompanionWindow 打开主工作台或独立状态窗口，由各自的单例锁复用已有窗口。
func (a *App) OpenCompanionWindow() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable)
	if !a.statusWindow {
		command.Args = append(command.Args, "--status-window")
	}
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

// GetUIPreferences 读取当前客户端的本地界面偏好。
func (a *App) GetUIPreferences() bridge.UIPreferences {
	return a.prefsStore.Load()
}

// SaveUIPreferences 持久化当前客户端的本地界面偏好。
func (a *App) SaveUIPreferences(prefs bridge.UIPreferences) (bridge.UIPreferences, error) {
	return a.prefsStore.Save(prefs)
}

// CheckCoreHealth 探测本机 ACTOVO Core 运行状态。
func (a *App) CheckCoreHealth() bridge.HealthSnapshot {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.core.CheckHealth(ctx)
}

// CoreRequest 代理前端发起的本机 Core API 请求。
func (a *App) CoreRequest(method, path, bodyJSON string) bridge.CoreResponse {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return a.core.Request(ctx, method, path, bodyJSON)
}

// CopyText 将文本写入系统剪贴板。
func (a *App) CopyText(text string) error {
	if a.ctx == nil {
		return nil
	}
	return runtime.ClipboardSetText(a.ctx, text)
}

// ControlTunnel 管理当前安装的公网隧道。
func (a *App) ControlTunnel(action, provider string, frp bridge.FRPOptions) (bridge.TunnelStatus, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	a.tunnelMu.Lock()
	defer a.tunnelMu.Unlock()
	if a.frp != nil {
		switch action {
		case "status":
			return a.frp.Status(ctx), nil
		case "stop":
			a.frp.Stop()
			a.frp = nil
			return bridge.TunnelStatus{Provider: "frp", Mode: "custom"}, nil
		case "start":
			current := a.frp.Status(ctx)
			if current.Running {
				return current, fmt.Errorf("请先停止当前运行的隧道")
			}
			a.frp = nil
		}
	}
	if action == "start" && provider == "frp" {
		current, err := bridge.ControlTunnel(ctx, a.state, "status", "")
		if err != nil {
			return current, err
		}
		if current.Running {
			return current, fmt.Errorf("请先停止当前运行的隧道")
		}
		a.frp, err = bridge.StartFRPTunnel(a.state, frp)
		if err != nil {
			return bridge.TunnelStatus{}, err
		}
		return a.frp.Status(ctx), nil
	}
	return bridge.ControlTunnel(ctx, a.state, action, provider)
}

// RevealInFileManager 在系统文件管理器中定位本机文件。
func (a *App) RevealInFileManager(path string) error {
	return bridge.RevealInFileManager(path)
}

// OpenURL 使用系统默认浏览器打开外部链接。
func (a *App) OpenURL(url string) {
	if a.ctx == nil || url == "" {
		return
	}
	runtime.BrowserOpenURL(a.ctx, url)
}

// WindowMinimise 最小化主窗口。
func (a *App) WindowMinimise() {
	if a.ctx != nil {
		runtime.WindowMinimise(a.ctx)
	}
}

// WindowToggleMaximise 切换主窗口最大化/还原状态。
func (a *App) WindowToggleMaximise() {
	if a.ctx != nil {
		runtime.WindowToggleMaximise(a.ctx)
	}
}

// WindowClose 关闭主窗口。
func (a *App) WindowClose() {
	if a.ctx != nil {
		if goruntime.GOOS == "darwin" && !a.statusWindow {
			runtime.WindowHide(a.ctx)
			return
		}
		runtime.Quit(a.ctx)
	}
}
