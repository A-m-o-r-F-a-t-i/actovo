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

func activateDarwin(ctx context.Context, request Request, staged stagedInstall) (activatedInstall, error) {
	_ = ctx
	if err := os.MkdirAll(request.RuntimeRoot, 0o700); err != nil {
		return activatedInstall{}, err
	}
	envFile := filepath.Join(request.RuntimeRoot, "actovo.env")
	if err := staged.Journal.Snapshot(envFile); err != nil {
		return activatedInstall{}, err
	}
	if err := switchLiveBinary(staged); err != nil {
		return activatedInstall{}, err
	}
	if err := writeCoreEnvironment(envFile, request); err != nil {
		return activatedInstall{}, err
	}
	if err := staged.Journal.Snapshot(filepath.Join(request.RuntimeRoot, "desktop-runtime.json")); err != nil {
		return activatedInstall{}, err
	}
	workDir := request.DataDir
	if workDir == "" {
		workDir = filepath.Join(request.RuntimeRoot, "ACTOVO")
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return activatedInstall{}, err
	}
	agentsDir := request.LaunchAgentsDir
	if agentsDir == "" && request.RegisterService {
		home, _ := os.UserHomeDir()
		agentsDir = filepath.Join(home, "Library", "LaunchAgents")
	}
	if request.RegisterService {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return activatedInstall{}, homeErr
		}
		logDir := filepath.Join(home, "Library", "Logs", "ACTOVO")
		if err := os.MkdirAll(logDir, 0o700); err != nil {
			return activatedInstall{}, err
		}
		for _, name := range []string{"agentdock.out.log", "agentdock.err.log"} {
			path := filepath.Join(logDir, name)
			file, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o600)
			if err != nil {
				return activatedInstall{}, err
			}
			_ = file.Close()
		}
		plistPath := filepath.Join(agentsDir, darwinCLICoreLabel+".plist")
		if err := staged.Journal.Snapshot(plistPath); err != nil {
			return activatedInstall{}, err
		}
		runtimeRoot := request.RuntimeRootLiteral
		if runtimeRoot == "" {
			runtimeRoot = request.RuntimeRoot
		}
		if err := writeLaunchAgent(
			plistPath,
			staged.LiveBinary,
			runtimeRoot,
			workDir,
		); err != nil {
			return activatedInstall{}, err
		}
	}
	cloudflared := strings.TrimSpace(request.CloudflaredPath)
	if cloudflared == "" {
		cloudflared = filepath.Join(filepath.Dir(staged.LiveBinary), "cloudflared")
	}
	if err := writeUnixManifest(filepath.Join(request.RuntimeRoot, "desktop-runtime.json"), unixRuntimeManifest{
		SchemaVersion:     1,
		ServiceManager:    "launchd",
		ServiceName:       darwinCLICoreLabel,
		TunnelServiceName: darwinCLITunnelLabel,
		AgentDockBinary:   staged.LiveBinary,
		CloudflaredBinary: cloudflared,
		EnvironmentFile:   envFile,
		TunnelEnvironment: filepath.Join(request.RuntimeRoot, "cloudflared.env"),
	}); err != nil {
		return activatedInstall{}, err
	}
	if err := applyDarwinTunnel(request, staged, envFile, agentsDir, workDir); err != nil {
		return activatedInstall{}, err
	}
	return resultFromEnv(envFile, request)
}

func applyDarwinTunnel(request Request, staged stagedInstall, envFile, agentsDir, workDir string) error {
	tunnelEnv := filepath.Join(request.RuntimeRoot, "cloudflared.env")
	legacyStart := filepath.Join(request.RuntimeRoot, "start-cloudflared.sh")
	tunnelPlist := ""
	if agentsDir != "" {
		tunnelPlist = filepath.Join(agentsDir, darwinCLITunnelLabel+".plist")
	}
	if request.TunnelMode == "none" {
		if err := staged.Journal.Snapshot(tunnelEnv); err != nil {
			return err
		}
		if tunnelPlist != "" {
			if err := staged.Journal.Snapshot(tunnelPlist); err != nil {
				return err
			}
			_ = os.Remove(tunnelPlist)
		}
		_ = os.Remove(tunnelEnv)
		_ = os.Remove(legacyStart)
		return nil
	}
	if request.TunnelMode != "quick" && request.TunnelMode != "named" {
		return nil
	}
	if err := staged.Journal.Snapshot(tunnelEnv); err != nil {
		return err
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
	token := strings.TrimSpace(request.TunnelToken)
	if token == "" && request.TunnelTokenFile != "" {
		data, err := os.ReadFile(request.TunnelTokenFile)
		if err != nil {
			return fmt.Errorf("read tunnel token: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}
	target := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := writeTunnelEnvironment(tunnelEnv, request.TunnelMode, target, token); err != nil {
		return err
	}
	if !request.RegisterService || tunnelPlist == "" {
		return nil
	}
	if err := staged.Journal.Snapshot(tunnelPlist); err != nil {
		return err
	}
	runtimeRoot := request.RuntimeRootLiteral
	if runtimeRoot == "" {
		runtimeRoot = request.RuntimeRoot
	}
	if err := writeTunnelLaunchAgent(tunnelPlist, staged.LiveBinary, runtimeRoot, workDir); err != nil {
		return err
	}
	_ = os.Remove(legacyStart)
	return nil
}
