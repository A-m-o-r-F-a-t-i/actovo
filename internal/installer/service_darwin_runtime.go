package installer

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
)

func startDarwinServices(ctx context.Context, request Request, journal *rollbackJournal) error {
	if !request.RegisterService {
		return nil
	}
	domain := "gui/" + strconv.Itoa(currentUnixUID())
	label := darwinCLICoreLabel
	plist := filepath.Join(launchAgentsDir(request), label+".plist")
	loaded := cmdOK(ctx, "launchctl", "print", domain+"/"+label)
	if err := journal.NoteService(journalService{
		Manager:   "launchd",
		Name:      label,
		Domain:    domain,
		Plist:     plist,
		WasActive: loaded,
	}); err != nil {
		return err
	}
	if loaded {
		if err := journal.updateService(label, func(service *journalService) {
			service.StopAttempted = true
		}); err != nil {
			return err
		}
		if err := runCmd(ctx, "launchctl", "bootout", domain+"/"+label); err != nil {
			return err
		}
		if err := journal.updateService(label, func(service *journalService) {
			service.StoppedByUs = true
		}); err != nil {
			return err
		}
	}
	if err := journal.updateService(label, func(service *journalService) {
		service.LoadAttempted = true
	}); err != nil {
		return err
	}
	if err := runCmd(ctx, "launchctl", "bootstrap", domain, plist); err != nil {
		return err
	}
	if err := journal.updateService(label, func(service *journalService) {
		service.LoadedByUs = true
	}); err != nil {
		return err
	}
	if err := runCmd(ctx, "launchctl", "kickstart", "-k", domain+"/"+label); err != nil {
		return err
	}
	return journal.updateService(label, func(service *journalService) {
		service.StartedByUs = true
	})
}

func startDarwinTunnel(ctx context.Context, request Request, journal *rollbackJournal) error {
	if !request.RegisterService {
		return nil
	}
	domain := "gui/" + strconv.Itoa(currentUnixUID())
	label := darwinCLITunnelLabel
	plist := filepath.Join(launchAgentsDir(request), label+".plist")
	loaded := cmdOK(ctx, "launchctl", "print", domain+"/"+label)
	if err := journal.NoteService(journalService{
		Manager:   "launchd",
		Name:      label,
		Domain:    domain,
		Plist:     plist,
		WasActive: loaded,
	}); err != nil {
		return err
	}
	if loaded {
		if err := journal.updateService(label, func(service *journalService) {
			service.StopAttempted = true
		}); err != nil {
			return err
		}
		if err := runCmd(ctx, "launchctl", "bootout", domain+"/"+label); err != nil {
			return err
		}
		if err := journal.updateService(label, func(service *journalService) {
			service.StoppedByUs = true
		}); err != nil {
			return err
		}
	}
	if err := journal.updateService(label, func(service *journalService) {
		service.LoadAttempted = true
	}); err != nil {
		return err
	}
	if err := runCmd(ctx, "launchctl", "bootstrap", domain, plist); err != nil {
		return err
	}
	if err := journal.updateService(label, func(service *journalService) {
		service.LoadedByUs = true
	}); err != nil {
		return err
	}
	if err := runCmd(ctx, "launchctl", "kickstart", "-k", domain+"/"+label); err != nil {
		return err
	}
	return journal.updateService(label, func(service *journalService) {
		service.StartedByUs = true
	})
}

func launchAgentsDir(request Request) string {
	if request.LaunchAgentsDir != "" {
		return request.LaunchAgentsDir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents")
}
