package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/updateengine"
)

func activateWindows(ctx context.Context, request Request, staged stagedInstall) (activatedInstall, error) {
	_ = ctx
	if staged.WindowsLayout == nil {
		return activatedInstall{}, fmt.Errorf("Windows generation 尚未准备")
	}
	layout := *staged.WindowsLayout
	if err := layout.EnsureBase(); err != nil {
		return activatedInstall{}, err
	}
	if err := staged.Journal.Snapshot(filepath.Join(request.InstallRoot, "runtime.json")); err != nil {
		return activatedInstall{}, err
	}

	host := request.Host
	port := request.Port
	tunnelMode := request.TunnelMode
	publicURL := strings.TrimSpace(request.ServerURL)
	privilege := request.PrivilegeMode
	home := request.AgentDockHome
	defaultDir := request.AgentDockDefaultDir
	taskName := request.TaskName
	startupValueName := request.StartupValueName
	trayStartupValueName := request.TrayStartupValueName
	cloudflaredStartupValueName := request.CloudflaredStartupValueName
	channel := request.Channel
	var preservedAccess *desktopruntime.Manifest
	// repair / 省略标志时必须保留已有 runtime.json，不能把 host/port/tunnel 重置成默认值。
	if existing, err := desktopruntime.Load(filepath.Join(request.InstallRoot, "runtime.json")); err == nil {
		if existing.EffectivePublicAccess().Provider == desktopruntime.PublicAccessProviderTailscale {
			if err := validateTailscaleInstallRequest(request, existing); err != nil {
				return activatedInstall{}, err
			}
			preservedAccess = &existing
		}
		if host == "" {
			host = existing.Host
		}
		if port == 0 {
			port = existing.Port
		}
		if tunnelMode == "" {
			tunnelMode = existing.TunnelMode
		}
		if publicURL == "" && (tunnelMode == "named" || tunnelMode == "quick") {
			publicURL = existing.PublicURL
		}
		if privilege == "" {
			privilege = existing.PrivilegeMode
		}
		if home == "" {
			home = existing.AgentDockHome
		}
		if defaultDir == "" {
			defaultDir = existing.AgentDockDefaultDir
		}
		if taskName == "" {
			taskName = existing.AgentDockTaskName
		}
		if startupValueName == "" {
			startupValueName = existing.StartupValueName
		}
		if trayStartupValueName == "" {
			trayStartupValueName = existing.TrayStartupValueName
		}
		if cloudflaredStartupValueName == "" {
			cloudflaredStartupValueName = existing.CloudflaredStartupValueName
		}
		if channel == "" {
			channel = existing.InstallChannel
		}
	}
	if privilege == "" {
		privilege = "standard"
	}
	if privilege == "elevated" {
		taskName = defaultString(taskName, "ACTOVO")
	} else {
		// standard 模式由 HKCU Run 管理生命周期，不能留下一个看似有效的默认 Task 名称。
		taskName = ""
	}
	startupValueName = defaultString(startupValueName, desktopruntime.DefaultCoreStartupValueName)
	trayStartupValueName = defaultString(trayStartupValueName, desktopruntime.DefaultTrayStartupValueName)
	cloudflaredStartupValueName = defaultString(cloudflaredStartupValueName, desktopruntime.DefaultCloudflaredStartupValueName)
	if host == "" {
		host = "127.0.0.1"
	}
	if port == 0 {
		port = 8765
	}
	if tunnelMode == "" {
		tunnelMode = "none"
	}
	binDir := layout.BinDir()
	if request.PayloadDir != "" {
		stableFiles := []struct {
			source string
			target string
			mode   os.FileMode
		}{
			{source: filepath.Join(request.PayloadDir, "actovo-shim.exe"), target: layout.CoreShim(), mode: 0o755},
			{source: filepath.Join(request.PayloadDir, "actovo-tray-shim.exe"), target: layout.TrayShim(), mode: 0o755},
			{source: filepath.Join(request.PayloadDir, "actovo.ico"), target: filepath.Join(binDir, "actovo.ico"), mode: 0o644},
		}
		for _, file := range stableFiles {
			if !fileExists(file.source) {
				return activatedInstall{}, fmt.Errorf("payload 缺少 %s", filepath.Base(file.source))
			}
			if err := staged.Journal.Snapshot(file.target); err != nil {
				return activatedInstall{}, err
			}
			if err := copyTree(file.source, file.target, file.mode); err != nil {
				return activatedInstall{}, err
			}
		}
	}

	activeVersion := request.Version
	if store, err := updateengine.NewStore(request.InstallRoot); err == nil {
		if active, err := store.ReadActive(); err == nil && strings.TrimSpace(active.ActiveVersion) != "" {
			// generation pointer 由 Update Engine / 首次 bootstrap 拥有。
			// Installer trial 不得改写成 target committed，否则 shim 恢复只认识 update/transaction.json。
			activeVersion = active.ActiveVersion
		}
	}

	adminPort := 8766
	if port > 0 && port < 65535 {
		adminPort = port + 1
	}
	manifest := desktopruntime.Manifest{
		SchemaVersion:               1,
		InstallRoot:                 request.InstallRoot,
		AgentDockHome:               home,
		AgentDockDefaultDir:         defaultDir,
		AgentDockBinary:             layout.CoreShim(),
		TrayBinary:                  layout.TrayShim(),
		AgentDockLauncher:           filepath.Join(request.InstallRoot, "start-agentdock.ps1"),
		AgentDockTaskName:           taskName,
		PrivilegeMode:               privilege,
		CloudflaredBinary:           filepath.Join(binDir, "cloudflared.exe"),
		CloudflaredLauncher:         filepath.Join(request.InstallRoot, "start-cloudflared.ps1"),
		StartupValueName:            startupValueName,
		TrayStartupValueName:        trayStartupValueName,
		CloudflaredStartupValueName: cloudflaredStartupValueName,
		Host:                        host,
		Port:                        port,
		AdminPort:                   adminPort,
		LocalMCPURL:                 localMCPURL(host, port),
		TunnelMode:                  tunnelMode,
		PublicURL:                   publicURL,
		InstallChannel:              channel,
	}
	if preservedAccess != nil {
		preserveTailscaleManifest(&manifest, *preservedAccess)
	}
	if err := desktopruntime.Save(filepath.Join(request.InstallRoot, "runtime.json"), manifest); err != nil {
		return activatedInstall{}, err
	}

	// desktop-version.txt 是 selfupdate 与 Tray 的版本投影。engine-ready 时 payload 版本
	// 已在 preflight 验证过，由引擎统一写入并纳入 journal；脚本只在非 engine-ready 兜底
	// 路径自己写。unknown/dev 版本不能落盘，否则会污染 selfupdate 的版本判断。
	if version := updateengine.NormalizeVersion(request.Version); version != "" && version != "vunknown" && version != "vdev" {
		versionPath := filepath.Join(request.InstallRoot, "desktop-version.txt")
		if err := staged.Journal.Snapshot(versionPath); err != nil {
			return activatedInstall{}, err
		}
		if err := atomicfile.Write(versionPath, []byte(version), 0o644); err != nil {
			return activatedInstall{}, err
		}
	}

	return activatedInstall{
		LocalMCPURL:   localMCPURL(host, port),
		PublicURL:     manifest.EffectivePublicAccess().URL,
		PrivilegeMode: privilege,
		ActiveVersion: activeVersion,
	}, nil
}
