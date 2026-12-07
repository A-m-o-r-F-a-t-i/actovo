package installer

import (
	"context"
	"fmt"
)

func stopJournalService(ctx context.Context, request Request, service journalService) error {
	switch service.Manager {
	case "systemd":
		return runCmd(ctx, "systemctl", "stop", service.Name)
	case "openrc":
		return runCmd(ctx, "rc-service", service.Name, "stop")
	case "launchd":
		if service.Domain == "" || (!service.LoadAttempted && !service.LoadedByUs && !service.StartedByUs) {
			return nil
		}
		spec := service.Domain + "/" + service.Name
		loaded, err := launchctlJobLoaded(ctx, spec)
		if err != nil {
			return err
		}
		if !loaded {
			return nil
		}
		return runCmd(ctx, "launchctl", "bootout", spec)
	case "windows":
		if !windowsServiceMayNeedStop(service) {
			return nil
		}
		binary := windowsServiceBinary(request)
		if binary == "" {
			return fmt.Errorf("Windows 停止找不到 agentdock 二进制")
		}
		if service.Name == "agentdock-tunnel" {
			return runCmd(ctx, binary, "tunnel", "stop", "--runtime-root", request.RuntimeRoot)
		}
		return runCmd(ctx, binary, "service", "stop", "--runtime-root", request.RuntimeRoot)
	}
	return nil
}

func reloadJournalServices(ctx context.Context, request Request, services []journalService) error {
	_ = request
	for _, service := range services {
		if service.Manager == "systemd" {
			return runCmd(ctx, "systemctl", "daemon-reload")
		}
	}
	return nil
}

func restoreJournalService(ctx context.Context, request Request, service journalService) error {
	_ = request
	switch service.Manager {
	case "systemd":
		_, action := linuxAutostartRestore("systemd", service.WasEnabled)
		if err := runCmd(ctx, "systemctl", action, service.Name); err != nil {
			return err
		}
		if service.WasActive {
			return runCmd(ctx, "systemctl", "start", service.Name)
		}
	case "openrc":
		_, action := linuxAutostartRestore("openrc", service.WasEnabled)
		if err := runCmd(ctx, "rc-update", action, service.Name, "default"); err != nil {
			return err
		}
		if service.WasActive {
			return runCmd(ctx, "rc-service", service.Name, "start")
		}
	case "launchd":
		if !service.WasActive || service.Plist == "" || service.Domain == "" || (!service.StopAttempted && !service.StoppedByUs) {
			return nil
		}
		spec := service.Domain + "/" + service.Name
		loaded, err := launchctlJobLoaded(ctx, spec)
		if err != nil {
			return err
		}
		if loaded {
			return nil
		}
		if err := runCmd(ctx, "launchctl", "bootstrap", service.Domain, service.Plist); err != nil {
			return err
		}
		return runCmd(ctx, "launchctl", "kickstart", "-k", spec)
	case "windows":
		if service.WasActive {
			if binary := windowsServiceBinary(request); binary != "" {
				if service.Name == "agentdock-tunnel" {
					return runCmd(ctx, binary, "tunnel", "start", "--runtime-root", request.RuntimeRoot)
				}
				return runCmd(ctx, binary, "service", "start", "--runtime-root", request.RuntimeRoot)
			}
		}
	}
	return nil
}
