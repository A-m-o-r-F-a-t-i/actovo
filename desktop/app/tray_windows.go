//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/A-m-o-r-F-a-t-i/actovo-desktop/bridge"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

const (
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmCommand       = 0x0111
	wmTimer         = 0x0113
	wmNull          = 0x0000
	wmUser          = 0x0400
	wmTrayIcon      = wmUser + 1
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo  = 0x00000001
	niifError = 0x00000003

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100

	idiApplication = 32512
	idcArrow       = 32512
	imageIcon      = 1
	lrLoadFromFile = 0x0010
	lrDefaultSize  = 0x0040

	trayMenuEmergencyStop = 1001
	trayMenuStatus        = 1002
	trayMenuOpenWorkbench = 1003
	trayMenuOpenStatus    = 1004
	trayMenuCopyLocal     = 1005
	trayMenuStartCore     = 1006
	trayMenuRestartCore   = 1007
	trayMenuOpenFolder    = 1008
	trayMenuQuit          = 1009

	localeNameMaxLength = 85
)

var (
	trayUser32   = windows.NewLazySystemDLL("user32.dll")
	trayShell32  = windows.NewLazySystemDLL("shell32.dll")
	trayKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW        = trayUser32.NewProc("RegisterClassExW")
	procCreateWindowExW         = trayUser32.NewProc("CreateWindowExW")
	procDefWindowProcW          = trayUser32.NewProc("DefWindowProcW")
	procDestroyWindow           = trayUser32.NewProc("DestroyWindow")
	procGetMessageW             = trayUser32.NewProc("GetMessageW")
	procTranslateMessage        = trayUser32.NewProc("TranslateMessage")
	procDispatchMessageW        = trayUser32.NewProc("DispatchMessageW")
	procPostQuitMessage         = trayUser32.NewProc("PostQuitMessage")
	procLoadIconW               = trayUser32.NewProc("LoadIconW")
	procLoadImageW              = trayUser32.NewProc("LoadImageW")
	procLoadCursorW             = trayUser32.NewProc("LoadCursorW")
	procCreatePopupMenu         = trayUser32.NewProc("CreatePopupMenu")
	procAppendMenuW             = trayUser32.NewProc("AppendMenuW")
	procDestroyMenu             = trayUser32.NewProc("DestroyMenu")
	procTrackPopupMenu          = trayUser32.NewProc("TrackPopupMenu")
	procGetCursorPos            = trayUser32.NewProc("GetCursorPos")
	procSetForegroundWindow     = trayUser32.NewProc("SetForegroundWindow")
	procPostMessageW            = trayUser32.NewProc("PostMessageW")
	procSetTimer                = trayUser32.NewProc("SetTimer")
	procKillTimer               = trayUser32.NewProc("KillTimer")
	procRegisterWindowMsgW      = trayUser32.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW        = trayShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW        = trayKernel32.NewProc("GetModuleHandleW")
	procGetUserDefaultLocaleName = trayKernel32.NewProc("GetUserDefaultLocaleName")

	trayMu          sync.Mutex
	activeTrayState *trayInstance
	trayAppRef      atomic.Pointer[App]
	trayTaskbarMsg  uint32
	trayWndProcPtr  = syscall.NewCallback(trayWindowProcedure)
)

type trayPoint struct {
	X int32
	Y int32
}

type trayMessage struct {
	Window  windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   trayPoint
	Private uint32
}

type trayWndClassEx struct {
	Size            uint32
	Style           uint32
	WindowProcedure uintptr
	ClassExtra      int32
	WindowExtra     int32
	Instance        windows.Handle
	Icon            windows.Handle
	Cursor          windows.Handle
	Background      windows.Handle
	MenuName        *uint16
	ClassName       *uint16
	SmallIcon       windows.Handle
}

type trayNotifyIconData struct {
	Size             uint32
	Window           windows.Handle
	ID               uint32
	Flags            uint32
	CallbackMessage  uint32
	Icon             windows.Handle
	Tip              [128]uint16
	State            uint32
	StateMask        uint32
	Info             [256]uint16
	VersionOrTimeout uint32
	InfoTitle        [64]uint16
	InfoFlags        uint32
	ItemGUID         windows.GUID
	BalloonIcon      windows.Handle
}

type trayInstance struct {
	app    *App
	window windows.Handle
	icon   windows.Handle
	ready  chan struct{}
	done   chan struct{}
}

type trayLabels struct {
	TooltipStopped     string
	TooltipRunning     string
	StatusStopped      string
	StatusRunning      string
	EmergencyStop      string
	EmergencyStopOK    string
	EmergencyStopFail  string
	OpenWorkbench      string
	OpenStatus         string
	CopyLocalMCP       string
	CopyLocalOK        string
	StartCore          string
	RestartCore        string
	CoreActionOK       string
	CoreActionFail     string
	OpenRuntimeFolder  string
	QuitApp            string
}

func currentTrayLabels(app *App) trayLabels {
	zh := false
	pref := ""
	if app != nil && app.prefsStore != nil {
		pref = strings.TrimSpace(app.prefsStore.Load().Language)
	}
	switch pref {
	case "zh-CN":
		zh = true
	case "en":
		zh = false
	default:
		var localeBuf [localeNameMaxLength]uint16
		if n, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&localeBuf[0])), uintptr(len(localeBuf))); n != 0 {
			locale := strings.ToLower(strings.TrimSpace(windows.UTF16ToString(localeBuf[:])))
			zh = locale == "zh" || locale == "zh-cn" || locale == "zh-sg" || locale == "zh-hans" || strings.HasPrefix(locale, "zh-hans-")
		}
	}
	if zh {
		return trayLabels{
			TooltipStopped:    "ACTOVO：Core 未运行",
			TooltipRunning:    "ACTOVO：运行中",
			StatusStopped:     "状态：Core 未运行",
			StatusRunning:     "状态：Core 运行中",
			EmergencyStop:     "紧急停止写入并切只读",
			EmergencyStopOK:   "已启用全局只读。",
			EmergencyStopFail: "启用全局只读失败：%v",
			OpenWorkbench:     "打开 ACTOVO 工作台",
			OpenStatus:        "打开置顶状态窗",
			CopyLocalMCP:      "复制本地 MCP 地址",
			CopyLocalOK:       "已复制本地 MCP 地址。",
			StartCore:         "启动 Core",
			RestartCore:       "重启 Core",
			CoreActionOK:      "Core 操作已完成。",
			CoreActionFail:    "Core 操作失败：%v",
			OpenRuntimeFolder: "打开运行目录",
			QuitApp:           "退出 ACTOVO",
		}
	}
	return trayLabels{
		TooltipStopped:    "ACTOVO: Core stopped",
		TooltipRunning:    "ACTOVO: Running",
		StatusStopped:     "Status: Core stopped",
		StatusRunning:     "Status: Core running",
		EmergencyStop:     "Stop writes and enable read-only",
		EmergencyStopOK:   "Read-only enabled.",
		EmergencyStopFail: "Failed to enable read-only: %v",
		OpenWorkbench:     "Open ACTOVO Workbench",
		OpenStatus:        "Open always-on-top status",
		CopyLocalMCP:      "Copy local MCP URL",
		CopyLocalOK:       "Local MCP URL copied.",
		StartCore:         "Start Core",
		RestartCore:       "Restart Core",
		CoreActionOK:      "Core action completed.",
		CoreActionFail:    "Core action failed: %v",
		OpenRuntimeFolder: "Open runtime folder",
		QuitApp:           "Quit ACTOVO",
	}
}

func startTray(app *App) {
	trayMu.Lock()
	defer trayMu.Unlock()
	if activeTrayState != nil {
		return
	}
	inst := &trayInstance{
		app:   app,
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}
	activeTrayState = inst
	trayAppRef.Store(app)
	go inst.run()
	select {
	case <-inst.ready:
	case <-time.After(2 * time.Second):
	}
}

func stopTray() {
	trayMu.Lock()
	inst := activeTrayState
	activeTrayState = nil
	trayMu.Unlock()
	if inst == nil {
		return
	}
	trayAppRef.Store(nil)
	if inst.window != 0 {
		procPostMessageW.Call(uintptr(inst.window), wmClose, 0, 0)
	}
	select {
	case <-inst.done:
	case <-time.After(2 * time.Second):
	}
}

func (t *trayInstance) run() {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	defer close(t.done)

	instance, _, _ := procGetModuleHandleW.Call(0)
	if instance == 0 {
		close(t.ready)
		return
	}
	t.icon = loadEmbeddedTrayIcon(t.app.state.RuntimeRoot)
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)

	className := windows.StringToUTF16Ptr("ACTOVOIntegratedTrayWindow")
	class := trayWndClassEx{
		Size:            uint32(unsafe.Sizeof(trayWndClassEx{})),
		WindowProcedure: trayWndProcPtr,
		Instance:        windows.Handle(instance),
		Icon:            t.icon,
		Cursor:          windows.Handle(cursor),
		ClassName:       className,
		SmallIcon:       t.icon,
	}
	// 同一进程内可能仅注册一次类，忽略已存在错误继续创建窗口。
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class)))

	windowName := windows.StringToUTF16Ptr("ACTOVO Tray")
	window, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(windowName)),
		0, 0, 0, 0, 0, 0, 0,
		instance, 0,
	)
	if window == 0 {
		close(t.ready)
		return
	}
	t.window = windows.Handle(window)
	taskbarName := windows.StringToUTF16Ptr("TaskbarCreated")
	reg, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(taskbarName)))
	trayTaskbarMsg = uint32(reg)

	_ = t.addIcon()
	procSetTimer.Call(window, 1, 30000, 0)
	t.refreshTooltip()
	close(t.ready)

	var msg trayMessage
	for {
		res, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(res) == -1 || res == 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func loadEmbeddedTrayIcon(runtimeRoot string) windows.Handle {
	candidates := []string{
		filepath.Join(runtimeRoot, "bin", "actovo.ico"),
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "actovo.ico"))
	}
	for _, iconPath := range candidates {
		if ptr, err := windows.UTF16PtrFromString(iconPath); err == nil {
			icon, _, _ := procLoadImageW.Call(0, uintptr(unsafe.Pointer(ptr)), imageIcon, 0, 0, lrLoadFromFile|lrDefaultSize)
			if icon != 0 {
				return windows.Handle(icon)
			}
		}
	}
	icon, _, _ := procLoadIconW.Call(0, idiApplication)
	return windows.Handle(icon)
}

func trayWindowProcedure(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
	trayMu.Lock()
	inst := activeTrayState
	trayMu.Unlock()
	if trayTaskbarMsg != 0 && message == trayTaskbarMsg && inst != nil {
		_ = inst.addIcon()
		inst.refreshTooltip()
		return 0
	}
	switch message {
	case wmTrayIcon:
		if inst != nil {
			switch uint32(lParam) {
			case wmLButtonUp, wmLButtonDblClk:
				if app := trayAppRef.Load(); app != nil {
					go app.showWindow()
				}
			case wmRButtonUp:
				inst.showMenu()
			}
		}
		return 0
	case wmCommand:
		if inst != nil {
			inst.handleMenu(uint16(wParam & 0xffff))
		}
		return 0
	case wmTimer:
		if inst != nil {
			go inst.refreshTooltip()
		}
		return 0
	case wmClose:
		procDestroyWindow.Call(window)
		return 0
	case wmDestroy:
		procKillTimer.Call(window, 1)
		if inst != nil {
			inst.removeIcon()
		} else {
			data := trayNotifyIconData{Size: uint32(unsafe.Sizeof(trayNotifyIconData{})), Window: windows.Handle(window), ID: 1}
			procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	res, _, _ := procDefWindowProcW.Call(window, uintptr(message), wParam, lParam)
	return res
}

func (t *trayInstance) addIcon() error {
	data := trayNotifyIconData{
		Size:            uint32(unsafe.Sizeof(trayNotifyIconData{})),
		Window:          t.window,
		ID:              1,
		Flags:           nifMessage | nifIcon | nifTip,
		CallbackMessage: wmTrayIcon,
		Icon:            t.icon,
	}
	copyTrayUTF16(data.Tip[:], "ACTOVO")
	res, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&data)))
	if res == 0 {
		return err
	}
	return nil
}

func (t *trayInstance) removeIcon() {
	data := trayNotifyIconData{Size: uint32(unsafe.Sizeof(trayNotifyIconData{})), Window: t.window, ID: 1}
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&data)))
}

func (t *trayInstance) refreshTooltip() {
	app := trayAppRef.Load()
	if app == nil || t.window == 0 {
		return
	}
	labels := currentTrayLabels(app)
	health := app.CheckCoreHealth()
	text := labels.TooltipStopped
	if health.Reachable {
		text = labels.TooltipRunning
		if health.Version != "" {
			text += " v" + strings.TrimPrefix(health.Version, "v")
		}
	}
	data := trayNotifyIconData{
		Size:   uint32(unsafe.Sizeof(trayNotifyIconData{})),
		Window: t.window,
		ID:     1,
		Flags:  nifTip,
	}
	copyTrayUTF16(data.Tip[:], text)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&data)))
}

func (t *trayInstance) notify(title, body string, failed bool) {
	if t.window == 0 {
		return
	}
	data := trayNotifyIconData{
		Size:   uint32(unsafe.Sizeof(trayNotifyIconData{})),
		Window: t.window,
		ID:     1,
		Flags:  nifInfo,
	}
	copyTrayUTF16(data.InfoTitle[:], title)
	copyTrayUTF16(data.Info[:], body)
	data.InfoFlags = niifInfo
	if failed {
		data.InfoFlags = niifError
	}
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&data)))
}

func (t *trayInstance) showMenu() {
	app := trayAppRef.Load()
	if app == nil {
		return
	}
	labels := currentTrayLabels(app)
	health := app.CheckCoreHealth()

	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	status := labels.StatusStopped
	if health.Reachable {
		status = labels.StatusRunning
		if health.Version != "" {
			status += " v" + strings.TrimPrefix(health.Version, "v")
		}
	}
	appendTrayMenu(menu, trayMenuFlags(health.Reachable), trayMenuEmergencyStop, labels.EmergencyStop)
	appendTrayMenu(menu, mfString|mfDisabled|mfGrayed, trayMenuStatus, status)
	appendTrayMenu(menu, mfString, trayMenuOpenWorkbench, labels.OpenWorkbench)
	appendTrayMenu(menu, mfString, trayMenuOpenStatus, labels.OpenStatus)
	appendTrayMenu(menu, mfSeparator, 0, "")
	appendTrayMenu(menu, trayMenuFlags(app.state.LocalMCPURL != ""), trayMenuCopyLocal, labels.CopyLocalMCP)
	appendTrayMenu(menu, mfSeparator, 0, "")
	appendTrayMenu(menu, trayMenuFlags(!health.Reachable), trayMenuStartCore, labels.StartCore)
	appendTrayMenu(menu, mfString, trayMenuRestartCore, labels.RestartCore)
	appendTrayMenu(menu, mfSeparator, 0, "")
	appendTrayMenu(menu, mfString, trayMenuOpenFolder, labels.OpenRuntimeFolder)
	appendTrayMenu(menu, mfSeparator, 0, "")
	appendTrayMenu(menu, mfString, trayMenuQuit, labels.QuitApp)

	var cursor trayPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&cursor)))
	procSetForegroundWindow.Call(uintptr(t.window))
	cmd, _, _ := procTrackPopupMenu.Call(
		menu,
		tpmRightButton|tpmReturnCmd,
		uintptr(cursor.X),
		uintptr(cursor.Y),
		0,
		uintptr(t.window),
		0,
	)
	if cmd != 0 {
		t.handleMenu(uint16(cmd))
	}
	procPostMessageW.Call(uintptr(t.window), wmNull, 0, 0)
}

func (t *trayInstance) handleMenu(command uint16) {
	app := trayAppRef.Load()
	if app == nil {
		return
	}
	labels := currentTrayLabels(app)
	switch command {
	case trayMenuOpenWorkbench:
		go app.showWindow()
	case trayMenuOpenStatus:
		go func() {
			if err := app.OpenCompanionWindow(); err != nil {
				t.notify("ACTOVO", err.Error(), true)
			}
		}()
	case trayMenuEmergencyStop:
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := app.core.EnableReadOnly(ctx); err != nil {
				t.notify("ACTOVO", fmt.Sprintf(labels.EmergencyStopFail, err), true)
				return
			}
			t.notify("ACTOVO", labels.EmergencyStopOK, false)
			if app.ctx != nil {
				runtime.EventsEmit(app.ctx, "core:health-changed")
			}
		}()
	case trayMenuCopyLocal:
		go func() {
			if err := app.CopyText(app.state.LocalMCPURL); err != nil {
				t.notify("ACTOVO", err.Error(), true)
				return
			}
			t.notify("ACTOVO", labels.CopyLocalOK, false)
		}()
	case trayMenuStartCore, trayMenuRestartCore:
		action := "start"
		if command == trayMenuRestartCore {
			action = "restart"
		}
		go func() {
			if _, err := app.ControlService(action); err != nil {
				t.notify("ACTOVO", fmt.Sprintf(labels.CoreActionFail, err), true)
				return
			}
			t.notify("ACTOVO", labels.CoreActionOK, false)
			t.refreshTooltip()
		}()
	case trayMenuOpenFolder:
		go func() { _ = bridge.RevealInFileManager(app.state.RuntimeRoot) }()
	case trayMenuQuit:
		go app.QuitApp()
	}
}

func appendTrayMenu(menu uintptr, flags uintptr, id uint16, text string) {
	var ptr *uint16
	if text != "" {
		ptr = windows.StringToUTF16Ptr(text)
	}
	procAppendMenuW.Call(menu, flags, uintptr(id), uintptr(unsafe.Pointer(ptr)))
}

func trayMenuFlags(enabled bool) uintptr {
	if enabled {
		return mfString
	}
	return mfString | mfDisabled | mfGrayed
}

func copyTrayUTF16(dst []uint16, value string) {
	encoded := windows.StringToUTF16(value)
	if len(encoded) > len(dst) {
		encoded = encoded[:len(dst)]
		encoded[len(encoded)-1] = 0
	}
	copy(dst, encoded)
}
