package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/envstore"
)

func activateLinux(ctx context.Context, request Request, staged stagedInstall) (activatedInstall, error) {
	_ = ctx
	envFile := filepath.Join(request.RuntimeRoot, "actovo.env")
	manifestPath := filepath.Join(request.RuntimeRoot, "desktop-runtime.json")
	if err := os.MkdirAll(request.RuntimeRoot, 0o700); err != nil {
		return activatedInstall{}, err
	}
	if err := staged.Journal.Snapshot(envFile); err != nil {
		return activatedInstall{}, err
	}
	if err := staged.Journal.Snapshot(manifestPath); err != nil {
		return activatedInstall{}, err
	}
	if err := switchLiveBinary(staged); err != nil {
		return activatedInstall{}, err
	}
	if err := writeCoreEnvironment(envFile, request); err != nil {
		return activatedInstall{}, err
	}

	manager := request.ServiceManager
	if manager == "auto" {
		manager = detectLinuxServiceManager(request)
	}
	tunnelName := request.ServiceName + "-cloudflared"
	cloudflared := strings.TrimSpace(request.CloudflaredPath)
	if cloudflared == "" {
		cloudflared = filepath.Join(request.InstallRoot, "bin", "cloudflared")
	}
	tunnelEnv := filepath.Join(request.RuntimeRoot, "cloudflared.env")
	manifest := unixRuntimeManifest{
		SchemaVersion:     1,
		ServiceManager:    manager,
		ServiceName:       request.ServiceName,
		TunnelServiceName: tunnelName,
		AgentDockBinary:   staged.LiveBinary,
		CloudflaredBinary: cloudflared,
		EnvironmentFile:   envFile,
		TunnelEnvironment: tunnelEnv,
	}
	if err := writeUnixManifest(filepath.Join(request.RuntimeRoot, "desktop-runtime.json"), manifest); err != nil {
		return activatedInstall{}, err
	}

	serviceUser := request.ServiceUser
	if serviceUser == "" {
		serviceUser = "root"
	}
	serviceGroup := request.ServiceGroup
	if serviceGroup == "" {
		serviceGroup = serviceUser
	}

	switch manager {
	case "systemd":
		systemdDir := request.SystemdDir
		if systemdDir == "" {
			systemdDir = "/etc/systemd/system"
		}
		unitPath := filepath.Join(systemdDir, request.ServiceName+".service")
		if err := staged.Journal.Snapshot(unitPath); err != nil {
			return activatedInstall{}, err
		}
		if err := writeSystemdUnit(
			unitPath,
			request.ServiceName, serviceUser, serviceGroup,
			request.InstallRoot, envFile, request.RuntimeRoot,
		); err != nil {
			return activatedInstall{}, err
		}
	case "openrc":
		openRCDir := request.OpenRCDir
		if openRCDir == "" {
			openRCDir = "/etc/init.d"
		}
		initPath := filepath.Join(openRCDir, request.ServiceName)
		if err := staged.Journal.Snapshot(initPath); err != nil {
			return activatedInstall{}, err
		}
		if err := writeOpenRCService(
			initPath,
			request.ServiceName, serviceUser, serviceGroup,
			request.InstallRoot, envFile, request.RuntimeRoot,
		); err != nil {
			return activatedInstall{}, err
		}
	}

	if request.TunnelMode == "quick" || request.TunnelMode == "named" {
		if err := staged.Journal.Snapshot(tunnelEnv); err != nil {
			return activatedInstall{}, err
		}
		port := request.Port
		if port == 0 {
			if values, err := envstore.ParseFile(envFile); err == nil {
				port, _ = strconv.Atoi(values["ACTOVO_PORT"])
			}
		}
		if port == 0 {
			port = 8765
		}
		target := fmt.Sprintf("http://127.0.0.1:%d", port)
		token := strings.TrimSpace(request.TunnelToken)
		if token == "" && request.TunnelTokenFile != "" {
			data, err := os.ReadFile(request.TunnelTokenFile)
			if err != nil {
				return activatedInstall{}, fmt.Errorf("read tunnel token: %w", err)
			}
			token = strings.TrimSpace(string(data))
		}
		if err := writeTunnelEnvironment(tunnelEnv, request.TunnelMode, target, token); err != nil {
			return activatedInstall{}, err
		}
		binary := staged.LiveBinary
		if binary == "" {
			binary = staged.Binary
		}
		dataDir := request.DataDir
		if dataDir == "" {
			dataDir = request.InstallRoot
		}
		switch manager {
		case "systemd":
			systemdDir := request.SystemdDir
			if systemdDir == "" {
				systemdDir = "/etc/systemd/system"
			}
			unitPath := filepath.Join(systemdDir, tunnelName+".service")
			if err := staged.Journal.Snapshot(unitPath); err != nil {
				return activatedInstall{}, err
			}
			if err := writeSystemdTunnelUnit(
				unitPath,
				serviceUser, serviceGroup, dataDir, tunnelEnv, binary, request.RuntimeRoot,
			); err != nil {
				return activatedInstall{}, err
			}
		case "openrc":
			openRCDir := request.OpenRCDir
			if openRCDir == "" {
				openRCDir = "/etc/init.d"
			}
			initPath := filepath.Join(openRCDir, tunnelName)
			if err := staged.Journal.Snapshot(initPath); err != nil {
				return activatedInstall{}, err
			}
			if err := writeOpenRCTunnelService(
				initPath,
				tunnelName, serviceUser, serviceGroup, dataDir, tunnelEnv, binary, request.RuntimeRoot,
			); err != nil {
				return activatedInstall{}, err
			}
		}
	} else if request.TunnelMode == "none" {
		if err := staged.Journal.Snapshot(tunnelEnv); err != nil {
			return activatedInstall{}, err
		}
		_ = os.Remove(tunnelEnv)
		switch manager {
		case "systemd":
			systemdDir := request.SystemdDir
			if systemdDir == "" {
				systemdDir = "/etc/systemd/system"
			}
			unitPath := filepath.Join(systemdDir, tunnelName+".service")
			if err := staged.Journal.Snapshot(unitPath); err != nil {
				return activatedInstall{}, err
			}
			_ = os.Remove(unitPath)
		case "openrc":
			openRCDir := request.OpenRCDir
			if openRCDir == "" {
				openRCDir = "/etc/init.d"
			}
			initPath := filepath.Join(openRCDir, tunnelName)
			if err := staged.Journal.Snapshot(initPath); err != nil {
				return activatedInstall{}, err
			}
			_ = os.Remove(initPath)
		}
	}

	// systemd/OpenRC 以 service user 执行 live binary 并读取 runtime root 下的
	// manifest/env；quick 回写也要写 runtime root。Engine 常以 root 运行且调用方
	// 可能带 umask 077，共享产物的 mode/owner 必须在启动服务前显式收敛。
	if err := applyLinuxRuntimeOwnership(request, staged); err != nil {
		return activatedInstall{}, err
	}

	return resultFromEnv(envFile, request)
}

func detectLinuxServiceManager(request Request) string {
	if request.SystemdDir != "" {
		return "systemd"
	}
	if request.OpenRCDir != "" {
		return "openrc"
	}
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		return "systemd"
	}
	if _, err := os.Stat("/sbin/openrc-run"); err == nil {
		return "openrc"
	}
	return "none"
}
