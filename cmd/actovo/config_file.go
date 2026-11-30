package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func isFileConfigCommand(command string) bool {
	switch command {
	case "path", "validate", "print-default":
		return true
	}
	return false
}

func parseSettingsPath(name string, args []string, stderr io.Writer) (config.FileService, error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	filename := flags.String("config", "", "Path to config.toml")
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
	service, err := parseSettingsPath("actovo config "+command, args, stderr)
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
	service, err := parseSettingsPath("actovo serve", args, stderr)
	if err != nil {
		return err
	}
	settings, err := service.Load()
	if err != nil {
		return err
	}
	cfg, err := service.RuntimeConfig(settings)
	if err != nil {
		return err
	}
	return serveConfigured(ctx, cfg, stderr)
}
