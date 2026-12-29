package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func isFileConfigCommand(command string) bool {
	switch command {
	case "path", "validate", "print-default":
		return true
	}
	return false
}

func parseSettingsPath(name string, args []string, stderr io.Writer, allowElevated *bool) (config.FileService, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("config", "", "Path to config.toml")
	if allowElevated != nil {
		flags.BoolVar(allowElevated, "allow-elevated", false, "allow starting Actovo Core with Administrator/root privileges")
	}
	if err := flags.Parse(args); err != nil {
		return config.FileService{}, err
	}
	if flags.NArg() != 0 {
		return config.FileService{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	path, err := config.ResolveSettingsFile(*filename)
	return config.FileService{Path: path}, err
}

func runFileConfigCommand(command string, args []string, stdout, stderr io.Writer) error {
	service, err := parseSettingsPath("actovo config "+command, args, stderr, nil)
	if err != nil {
		return err
	}
	switch command {
	case "path":
		_, err = fmt.Fprintln(stdout, service.Path)
	case "print-default":
		var defaults []byte
		defaults, err = config.DefaultSettingsTOML()
		if err == nil {
			_, err = stdout.Write(defaults)
		}
	case "validate":
		var settings config.FileSettings
		settings, err = service.Load()
		if err == nil {
			_, err = service.RuntimeConfig(settings)
		}
		if err == nil {
			_, err = fmt.Fprintln(stdout, service.Path)
		}
	}
	return err
}

func runConfiguredServe(ctx context.Context, args []string, stderr io.Writer) error {
	var allowElevated bool
	service, err := parseSettingsPath("actovo serve", args, stderr, &allowElevated)
	if err != nil {
		return err
	}
	return serveSettings(ctx, service, stderr, false, allowElevated)
}

func setDesktopConfig(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("actovo config set-desktop", flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("config", "", "Path to config.toml")
	updateFile := flags.String("settings-file", "", "Desktop settings JSON file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *updateFile == "" {
		return errors.New("desktop configuration requires --settings-file")
	}
	path, err := config.ResolveSettingsFile(*filename)
	if err != nil {
		return err
	}
	var update struct {
		Port        int                 `json:"port"`
		LogLevel    string              `json:"log_level"`
		MCPApps     bool                `json:"mcp_apps_enabled"`
		ACPEnabled  bool                `json:"acp_enabled"`
		ACPProfiles []config.ACPProfile `json:"acp_profiles"`
		ACPDefault  string              `json:"acp_default_profile"`
	}
	input, err := os.Open(*updateFile)
	if err != nil {
		return err
	}
	defer input.Close()
	decoder := json.NewDecoder(io.LimitReader(input, config.MaxSettingsBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&update); err != nil {
		return err
	}
	if decoder.Decode(new(struct{})) != io.EOF || update.Port < 1024 || update.Port > 65535 || update.LogLevel == "" {
		return errors.New("invalid desktop configuration")
	}
	service := config.FileService{Path: path}
	settings, err := service.Load()
	if err != nil {
		return err
	}
	settings.Server.Port, settings.Server.MCPAppsEnabled = update.Port, update.MCPApps
	settings.Runtime.LogLevel = update.LogLevel
	settings.ACP.Enabled, settings.ACP.Profiles, settings.ACP.DefaultProfile = update.ACPEnabled, update.ACPProfiles, update.ACPDefault
	_, err = service.Save(ctx, settings, settings.Revision)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, path)
	return err
}

func serveSettings(ctx context.Context, service config.FileService, stderr io.Writer, managed, allowElevated bool) error {
	settings, err := service.Load()
	if err != nil {
		return err
	}
	if managed {
		// The desktop supervisor owns the current public endpoint and its credential lifetime.
		settings.Server.OAuthServerURL = strings.TrimSpace(os.Getenv("ACTOVO_SERVER_URL"))
		var enabled bool
		if value := strings.TrimSpace(os.Getenv("ACTOVO_OAUTH_ENABLED")); value != "" {
			enabled, err = strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("parse desktop OAuth mode: %w", err)
			}
		}
		settings.Server.OAuthEnabled = enabled && settings.Server.OAuthServerURL != ""
	}
	cfg, err := service.RuntimeConfig(settings)
	if err != nil {
		return err
	}
	cfg.AllowElevated = cfg.AllowElevated || allowElevated
	return serveConfigured(ctx, cfg, stderr)
}
