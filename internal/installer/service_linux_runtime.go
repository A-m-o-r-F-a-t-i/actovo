package installer

import (
	"bytes"
	"context"
	"fmt"
)

func startLinuxServices(ctx context.Context, request Request, journal *rollbackJournal) error {
	manager := request.ServiceManager
	if manager == "auto" {
		manager = detectLinuxServiceManager(request)
	}
	if manager != "systemd" && manager != "openrc" {
		return nil
	}
	name := request.ServiceName
	active, enabled := probeLinuxService(ctx, manager, name)
	if err := journal.NoteService(journalService{
		Manager:    manager,
		Name:       name,
		WasActive:  active,
		WasEnabled: enabled,
	}); err != nil {
		return err
	}
	if manager == "systemd" {
		if err := runCmd(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if active {
			if err := runCmd(ctx, "systemctl", "restart", name); err != nil {
				return err
			}
			if err := runCmd(ctx, "systemctl", "enable", name); err != nil {
				return err
			}
		} else {
			if err := runCmd(ctx, "systemctl", "enable", "--now", name); err != nil {
				return err
			}
		}
	} else {
		if err := runCmd(ctx, "rc-update", "add", name, "default"); err != nil {
			return err
		}
		if active {
			if err := runCmd(ctx, "rc-service", name, "restart"); err != nil {
				return err
			}
		} else if err := runCmd(ctx, "rc-service", name, "start"); err != nil {
			return err
		}
	}
	return journal.updateService(name, func(service *journalService) {
		service.StartedByUs = true
		if active {
			service.StoppedByUs = true
		}
	})
}

func startLinuxTunnel(ctx context.Context, request Request, journal *rollbackJournal) error {
	manager := request.ServiceManager
	if manager == "auto" {
		manager = detectLinuxServiceManager(request)
	}
	if manager != "systemd" && manager != "openrc" {
		return nil
	}
	name := request.ServiceName + "-cloudflared"
	active, enabled := probeLinuxService(ctx, manager, name)
	if err := journal.NoteService(journalService{
		Manager:    manager,
		Name:       name,
		WasActive:  active,
		WasEnabled: enabled,
	}); err != nil {
		return err
	}
	if manager == "systemd" {
		if err := runCmd(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if active {
			if err := runCmd(ctx, "systemctl", "restart", name); err != nil {
				return fmt.Errorf("systemctl restart %s: %w", name, err)
			}
			if err := runCmd(ctx, "systemctl", "enable", name); err != nil {
				return fmt.Errorf("systemctl enable %s: %w", name, err)
			}
		} else if err := runCmd(ctx, "systemctl", "enable", "--now", name); err != nil {
			return fmt.Errorf("systemctl enable --now %s: %w", name, err)
		}
	} else {
		if err := runCmd(ctx, "rc-update", "add", name, "default"); err != nil {
			return fmt.Errorf("rc-update add %s: %w", name, err)
		}
		if active {
			if err := runCmd(ctx, "rc-service", name, "restart"); err != nil {
				return fmt.Errorf("rc-service %s restart: %w", name, err)
			}
		} else if err := runCmd(ctx, "rc-service", name, "start"); err != nil {
			return fmt.Errorf("rc-service %s start: %w", name, err)
		}
	}
	return journal.updateService(name, func(service *journalService) {
		service.StartedByUs = true
		if active {
			service.StoppedByUs = true
		}
	})
}

func probeLinuxService(ctx context.Context, manager, name string) (active, enabled bool) {
	switch manager {
	case "systemd":
		active = cmdOK(ctx, "systemctl", "is-active", "--quiet", name)
		enabled = cmdOK(ctx, "systemctl", "is-enabled", "--quiet", name)
	case "openrc":
		active = cmdOK(ctx, "rc-service", name, "status")
		enabled = cmdOK(ctx, "rc-update", "show", "default") &&
			bytes.Contains(cmdOutput(ctx, "rc-update", "show", "default"), []byte(name))
	}
	return active, enabled
}

func linuxAutostartRestore(manager string, wasEnabled bool) (bin, action string) {
	switch manager {
	case "systemd":
		if wasEnabled {
			return "systemctl", "enable"
		}
		return "systemctl", "disable"
	case "openrc":
		if wasEnabled {
			return "rc-update", "add"
		}
		return "rc-update", "del"
	}
	return "", ""
}
