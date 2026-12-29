package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/desktopruntime"
)

func TestRunPrintsVersionWithoutLoadingServerConfiguration(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if err := run(context.Background(), []string{"--version"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stdout.String(), "ACTOVO v"+strings.TrimPrefix(buildinfo.Version, "v")+"\n") || !strings.Contains(stdout.String(), "product: "+buildinfo.ProductName) || !strings.Contains(stdout.String(), "platform:") {
		t.Fatalf("unexpected version output: %s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %s", stderr.String())
	}
}

func TestConfiguredServeAcceptsExplicitElevationFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	var allowElevated bool
	service, err := parseSettingsPath("actovo serve", []string{"--config", path, "--allow-elevated"}, &bytes.Buffer{}, &allowElevated)
	if err != nil || !allowElevated || service.Path != path {
		t.Fatalf("服务参数未传递提权许可: %v, %t, %v", service, allowElevated, err)
	}
}

func TestRunPrintsMachineReadableBuildInfo(t *testing.T) {
	var human bytes.Buffer
	if err := run(context.Background(), []string{"version"}, &human, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(human.String(), "ACTOVO v"+buildinfo.Version+"\n") {
		t.Fatal("human version output lost ACTOVO branding")
	}
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"version", "--json"}, &stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var info buildinfo.Info
	if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
		t.Fatalf("version --json returned invalid JSON: %v", err)
	}
	if info.ProductName != "ACTOVO" || info.Version != buildinfo.Version || info.Platform == "" || info.GoVersion == "" {
		t.Fatalf("unexpected build info: %#v", info)
	}
}

func TestRunRejectsUnexpectedUpdateArguments(t *testing.T) {
	err := run(context.Background(), []string{"update", "--check", "extra"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "actovo update [--check|--progress-json|--local-archive") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallEngineReadyDoesNotStartServer(t *testing.T) {
	stdout := &bytes.Buffer{}
	if err := run(context.Background(), []string{"install", "--engine-ready"}, stdout, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "actovo-installer-engine") {
		t.Fatalf("engine-ready handshake missing: %q", stdout.String())
	}
}

func TestInstallInspectRequiresStateRoot(t *testing.T) {
	err := run(context.Background(), []string{"install", "inspect"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--state-root") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallCommitRequiresInstallRoot(t *testing.T) {
	err := run(context.Background(), []string{"install", "commit"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--install-root") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallAbandonRequiresInstallRoot(t *testing.T) {
	err := run(context.Background(), []string{"install", "abandon"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--install-root") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPrepareWindowsLegacyIsRejectedOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows implementation has its own native tests")
	}
	err := run(context.Background(), []string{"install", "prepare-windows-legacy"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "仅支持 Windows") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDetachEngineIsRejectedOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows implementation has its own native tests")
	}
	err := run(context.Background(), []string{"install", "detach-engine"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "仅支持 Windows") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	err := run(context.Background(), []string{"unknown"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "未知命令或参数") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunServiceLaunchCoreRequiresRuntimeRoot(t *testing.T) {
	if runtime.GOOS == "darwin" {
		if desktopruntime.DefaultRuntimeRoot() == "" {
			t.Fatal("macOS App 内部 launch-core 必须能解析默认 runtime root")
		}
		return
	}
	err := run(context.Background(), []string{"service", "launch-core"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--runtime-root") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunTunnelRequiresRuntimeRoot(t *testing.T) {
	err := run(context.Background(), []string{"tunnel", "start"}, &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--runtime-root") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestConfigFileValidateIsReadOnlyAndUsesExplicitPath(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "config.toml")
	t.Setenv("ACTOVO_CONFIG", filepath.Join(root, "wrong.toml"))
	t.Setenv("ACTOVO_HOME", filepath.Join(root, "state"))
	var output bytes.Buffer
	if err := run(t.Context(), []string{"config", "print-default"}, &output, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, output.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := run(t.Context(), []string{"config", "validate", "--config", configPath}, &output, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(output.String()) != configPath {
		t.Fatalf("explicit config path was not used: %s", output.String())
	}
	if _, err := os.Stat(filepath.Join(root, "state")); !os.IsNotExist(err) {
		t.Fatalf("validating settings created runtime files: %v", err)
	}
	prefs := filepath.Join(root, "desktop.json")
	if err := os.WriteFile(prefs, []byte(`{"port":9880,"log_level":"warn","mcp_apps_enabled":true,"acp_enabled":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"config", "set-desktop", "--config", configPath, "--settings-file", prefs}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil || !bytes.Contains(raw, []byte("port = 9880")) || !bytes.Contains(raw, []byte("revision = 2")) || !bytes.Contains(raw, []byte("mcp_apps_enabled = true")) {
		t.Fatalf("desktop settings were not saved to the active TOML: %s (%v)", raw, err)
	}
}
