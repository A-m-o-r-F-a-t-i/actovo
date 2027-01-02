package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	goruntime "runtime"
	"sync"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo-desktop/bridge"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App 为前端暴露统一的 Go 桌面绑定接口。
type App struct {
	ctx          context.Context
	stateMu      sync.RWMutex
	state        bridge.RuntimeState
	prefsStore   *bridge.UIPrefsStore
	core         *bridge.CoreClient
	goal         *bridge.GoalMode
	tunnelMu     sync.Mutex
	frp          *bridge.FRPTunnel
	statusWindow bool
}

func (a *App) reloadRuntimeState() bridge.RuntimeState {
	latest := bridge.DiscoverRuntimeState()
	a.stateMu.Lock()
	if latest.ListenPort != a.state.ListenPort ||
		latest.AdminPort != a.state.AdminPort ||
		latest.LocalOrigin != a.state.LocalOrigin ||
		latest.RuntimeRoot != a.state.RuntimeRoot {
		a.state = latest
		a.core = bridge.NewCoreClient(latest)
	}
	state := a.state
	a.stateMu.Unlock()
	return state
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
	startTray(a)
	go a.ensureCoreRunning(ctx)
}

func (a *App) ensureCoreRunning(ctx context.Context) {
	health := a.core.CheckHealth(ctx)
	if health.Reachable {
		return
	}
	startCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if err := bridge.ControlService(startCtx, a.state, "start"); err != nil {
		log.Printf("自动启动 ACTOVO Core 失败：%v", err)
	}
	a.reloadRuntimeState()
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "core:health-changed")
	}
}

func (a *App) shutdown(context.Context) {
	if !a.statusWindow {
		stopMenuBar()
		stopTray()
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
	runtime.WindowShow(a.ctx)
	runtime.Show(a.ctx)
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
	return a.reloadRuntimeState()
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
		case "start", "regenerate":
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

// ConfigureNamedCloudflareTunnel 配置并启动 Cloudflare 固定域名隧道。
func (a *App) ConfigureNamedCloudflareTunnel(serverURL, token string) (bridge.TunnelStatus, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	a.tunnelMu.Lock()
	defer a.tunnelMu.Unlock()
	if a.frp != nil && a.frp.Status(ctx).Running {
		return bridge.TunnelStatus{}, fmt.Errorf("请先停止当前运行的 FRP 隧道")
	}
	return bridge.ConfigureNamedCloudflareTunnel(ctx, a.state, serverURL, token)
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

// GetServiceStatus 查询本机 Core 服务及开机自启动状态。
func (a *App) GetServiceStatus() bridge.ServiceStatus {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return bridge.GetServiceStatus(ctx, a.state)
}

// ControlService 启动、停止或重启本机 Core，并通知前端刷新健康状态。
func (a *App) ControlService(action string) (bridge.HealthSnapshot, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	err := bridge.ControlService(ctx, a.state, action)
	a.reloadRuntimeState()
	health := a.core.CheckHealth(ctx)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "core:health-changed")
	}
	return health, err
}

// SetAutostart 更新系统开机自启动设置并返回最新服务状态。
func (a *App) SetAutostart(enabled bool) (bridge.ServiceStatus, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return bridge.SetAutostart(ctx, a.state, enabled)
}

// SelectExtensionArchive 打开系统文件选择器，选择本地插件或 Skill 压缩包。
func (a *App) SelectExtensionArchive() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未就绪")
	}
	return runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择扩展压缩包",
		Filters: []runtime.FileFilter{
			{DisplayName: "扩展压缩包 (*.zip;*.tar.gz;*.tgz)", Pattern: "*.zip;*.tar.gz;*.tgz"},
		},
	})
}

// SelectExtensionDirectory 打开系统目录选择器，选择本地插件或 Skill 目录。
func (a *App) SelectExtensionDirectory() (string, error) {
	if a.ctx == nil {
		return "", fmt.Errorf("应用尚未就绪")
	}
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择扩展目录",
	})
}

// DetectLocalToolchains 探测本机 git、uvx、npx、node、python、codex、claude 的可用性。
func (a *App) DetectLocalToolchains() bridge.ToolchainStatus {
	return bridge.DetectLocalToolchains()
}

// InstallLocalToolchain 执行内嵌脚本自动安装 CUA 所需的本机运行依赖。
func (a *App) InstallLocalToolchain(tool string) bridge.ToolchainInstallResult {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return bridge.InstallLocalToolchain(ctx, tool)
}

// QuitApp 完全退出 ACTOVO 桌面进程及其内置托盘。
func (a *App) QuitApp() {
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// WindowClose 关闭主窗口；在桌面主窗口下隐藏到托盘/菜单栏而非直接退出。
func (a *App) WindowClose() {
	if a.ctx != nil {
		if (goruntime.GOOS == "darwin" || goruntime.GOOS == "windows") && !a.statusWindow {
			runtime.WindowHide(a.ctx)
			return
		}
		runtime.Quit(a.ctx)
	}
}
