package desktopruntime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadForBinary(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "bin", "actovo.exe")
	if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "schema_version": 1,
  "actovo_binary": "` + filepath.ToSlash(binary) + `",
  "tray_binary": "` + filepath.ToSlash(filepath.Join(root, "bin", "ACTOVO.exe")) + `",
  "actovo_launcher": "` + filepath.ToSlash(filepath.Join(root, "start-actovo.ps1")) + `",
  "cloudflared_binary": "` + filepath.ToSlash(filepath.Join(root, "bin", "cloudflared.exe")) + `",
  "startup_value_name": "ACTOVOCore",
  "tray_startup_value_name": "ACTOVOTray",
  "cloudflared_startup_value_name": "ACTOVOCloudflared",
  "host": "127.0.0.1",
  "port": 8765,
  "local_mcp_url": "http://127.0.0.1:8765/mcp",
  "tunnel_mode": "none",
  "install_channel": "setup"
}`
	if err := os.WriteFile(PathForBinary(binary), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadForBinary(binary)
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.HealthURL(); got != "http://127.0.0.1:8765/healthz" {
		t.Fatalf("unexpected health URL: %s", got)
	}
	if loaded.StartupValueName != "ACTOVOCore" || loaded.TrayStartupValueName != "ACTOVOTray" {
		t.Fatalf("startup names were not loaded: %#v", loaded)
	}
	if got := filepath.Base(loaded.CloudflaredBinary); got != "cloudflared.exe" {
		t.Fatalf("unexpected cloudflared binary: %s", got)
	}
}

func TestLoadRebasesPathsFromRecordedInstallRoot(t *testing.T) {
	recordedRoot := filepath.Join(t.TempDir(), "logical-install")
	runtimeRoot := filepath.Join(t.TempDir(), "redirected-install")
	binDir := filepath.Join(runtimeRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(binDir, "actovo.exe"),
		filepath.Join(binDir, "ACTOVO.exe"),
		filepath.Join(binDir, "cloudflared.exe"),
		filepath.Join(runtimeRoot, "start-actovo.ps1"),
		filepath.Join(runtimeRoot, "start-cloudflared.ps1"),
	} {
		if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	manifest := Manifest{
		SchemaVersion:       SchemaVersion,
		InstallRoot:         recordedRoot,
		ACTOVOBinary:     filepath.Join(recordedRoot, "bin", "actovo.exe"),
		TrayBinary:          filepath.Join(recordedRoot, "bin", "ACTOVO.exe"),
		ACTOVOLauncher:   filepath.Join(recordedRoot, "start-actovo.ps1"),
		CloudflaredBinary:   filepath.Join(recordedRoot, "bin", "cloudflared.exe"),
		CloudflaredLauncher: filepath.Join(recordedRoot, "start-cloudflared.ps1"),
		Host:                "127.0.0.1",
		Port:                8765,
		LocalMCPURL:         "http://127.0.0.1:8765/mcp",
		TunnelMode:          "none",
	}
	manifestPath := filepath.Join(runtimeRoot, "runtime.json")
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, pair := range map[string][2]string{
		"install_root":         {loaded.InstallRoot, runtimeRoot},
		"actovo_binary":     {loaded.ACTOVOBinary, filepath.Join(binDir, "actovo.exe")},
		"tray_binary":          {loaded.TrayBinary, filepath.Join(binDir, "ACTOVO.exe")},
		"actovo_launcher":   {loaded.ACTOVOLauncher, filepath.Join(runtimeRoot, "start-actovo.ps1")},
		"cloudflared_binary":   {loaded.CloudflaredBinary, filepath.Join(binDir, "cloudflared.exe")},
		"cloudflared_launcher": {loaded.CloudflaredLauncher, filepath.Join(runtimeRoot, "start-cloudflared.ps1")},
	} {
		if !samePath(pair[0], pair[1]) {
			t.Fatalf("%s = %q, want %q", name, pair[0], pair[1])
		}
	}
}

func TestLoadFallsBackWhenRecordedBinaryIsMissing(t *testing.T) {
	runtimeRoot := t.TempDir()
	binDir := filepath.Join(runtimeRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	corePath := filepath.Join(binDir, "actovo.exe")
	trayPath := filepath.Join(binDir, "ACTOVO.exe")
	for _, path := range []string{corePath, trayPath} {
		if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		InstallRoot:     runtimeRoot,
		ACTOVOBinary: filepath.Join(runtimeRoot, "missing", "actovo.exe"),
		TrayBinary:      filepath.Join(runtimeRoot, "missing", "ACTOVO.exe"),
		Host:            "127.0.0.1",
		Port:            8765,
		LocalMCPURL:     "http://127.0.0.1:8765/mcp",
		TunnelMode:      "none",
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(runtimeRoot, "runtime.json")
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadForBinary(corePath)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(loaded.ACTOVOBinary, corePath) {
		t.Fatalf("actovo_binary = %q, want %q", loaded.ACTOVOBinary, corePath)
	}
	if !samePath(loaded.TrayBinary, trayPath) {
		t.Fatalf("tray_binary = %q, want %q", loaded.TrayBinary, trayPath)
	}
}

func TestLoadKeepsExistingExternalManagedPath(t *testing.T) {
	runtimeRoot := t.TempDir()
	binDir := filepath.Join(runtimeRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	corePath := filepath.Join(binDir, "actovo.exe")
	if err := os.WriteFile(corePath, []byte("core"), 0o600); err != nil {
		t.Fatal(err)
	}
	externalRoot := t.TempDir()
	externalCloudflared := filepath.Join(externalRoot, "cloudflared.exe")
	if err := os.WriteFile(externalCloudflared, []byte("cloudflared"), 0o600); err != nil {
		t.Fatal(err)
	}

	manifest := Manifest{
		SchemaVersion:     SchemaVersion,
		InstallRoot:       runtimeRoot,
		ACTOVOBinary:   corePath,
		CloudflaredBinary: externalCloudflared,
		Host:              "127.0.0.1",
		Port:              8765,
		LocalMCPURL:       "http://127.0.0.1:8765/mcp",
		TunnelMode:        "none",
	}
	manifestPath := filepath.Join(runtimeRoot, "runtime.json")
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(loaded.CloudflaredBinary, externalCloudflared) {
		t.Fatalf("existing external cloudflared path was rewritten: %q", loaded.CloudflaredBinary)
	}
}

func TestLoadKeepsMissingExternalCloudflaredPath(t *testing.T) {
	runtimeRoot := t.TempDir()
	binDir := filepath.Join(runtimeRoot, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	corePath := filepath.Join(binDir, "actovo.exe")
	bundledCloudflared := filepath.Join(binDir, "cloudflared.exe")
	for path, content := range map[string]string{
		corePath:           "core",
		bundledCloudflared: "bundled",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	externalCloudflared := filepath.Join(t.TempDir(), "missing-cloudflared.exe")
	manifest := Manifest{
		SchemaVersion:     SchemaVersion,
		InstallRoot:       runtimeRoot,
		ACTOVOBinary:   corePath,
		CloudflaredBinary: externalCloudflared,
		Host:              "127.0.0.1",
		Port:              8765,
		LocalMCPURL:       "http://127.0.0.1:8765/mcp",
		TunnelMode:        "none",
	}
	manifestPath := filepath.Join(runtimeRoot, "runtime.json")
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(loaded.CloudflaredBinary, externalCloudflared) {
		t.Fatalf("missing external cloudflared path was replaced: %q", loaded.CloudflaredBinary)
	}
}

func TestManifestAllowsQuickModeWithoutPublicURL(t *testing.T) {
	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		ACTOVOBinary: filepath.Join(t.TempDir(), "actovo.exe"),
		Host:            "127.0.0.1",
		Port:            8765,
		LocalMCPURL:     "http://127.0.0.1:8765/mcp",
		TunnelMode:      "quick",
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("quick mode must allow an empty public URL before cloudflared is ready: %v", err)
	}
}

func TestManifestRejectsPublicURLInLocalMode(t *testing.T) {
	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		ACTOVOBinary: filepath.Join(t.TempDir(), "actovo.exe"),
		Host:            "127.0.0.1",
		Port:            8765,
		LocalMCPURL:     "http://127.0.0.1:8765/mcp",
		TunnelMode:      "none",
		PublicURL:       "https://example.com",
	}
	if err := manifest.Validate(); err == nil {
		t.Fatal("expected local mode with public URL to fail")
	}
}

func TestManifestElevatedModeRequiresScheduledTask(t *testing.T) {
	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		ACTOVOBinary: filepath.Join(t.TempDir(), "actovo.exe"),
		PrivilegeMode:   "elevated",
		Host:            "127.0.0.1",
		Port:            8765,
		LocalMCPURL:     "http://127.0.0.1:8765/mcp",
		TunnelMode:      "none",
	}
	if err := manifest.Validate(); err == nil {
		t.Fatal("expected elevated mode without a scheduled task to fail")
	}

	manifest.ACTOVOTaskName = "ACTOVO"
	if err := manifest.Validate(); err != nil {
		t.Fatalf("elevated manifest should be valid: %v", err)
	}
	if !manifest.UsesScheduledTask() {
		t.Fatal("elevated manifest should use Task Scheduler")
	}
}

func TestManifestKeepsLegacyStandardModeCompatible(t *testing.T) {
	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		ACTOVOBinary: filepath.Join(t.TempDir(), "actovo.exe"),
		Host:            "127.0.0.1",
		Port:            8765,
		LocalMCPURL:     "http://127.0.0.1:8765/mcp",
		TunnelMode:      "none",
	}
	if err := manifest.Validate(); err != nil {
		t.Fatalf("legacy manifest without privilege fields should remain valid: %v", err)
	}
	if manifest.UsesScheduledTask() {
		t.Fatal("legacy manifest must remain a standard launcher installation")
	}
}

func TestSaveManifestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.json")
	manifest := Manifest{
		SchemaVersion:               SchemaVersion,
		ACTOVOHome:               filepath.Join(filepath.Dir(path), "state"),
		ACTOVODefaultDir:         filepath.Join(filepath.Dir(path), "workspace"),
		ACTOVOBinary:             filepath.Join(filepath.Dir(path), "bin", "actovo.exe"),
		TrayBinary:                  filepath.Join(filepath.Dir(path), "bin", "ACTOVO.exe"),
		CloudflaredBinary:           filepath.Join(filepath.Dir(path), "bin", "cloudflared.exe"),
		StartupValueName:            "ACTOVOCoreTest",
		CloudflaredStartupValueName: "ACTOVOTunnelTest",
		Host:                        "127.0.0.1",
		Port:                        28765,
		LocalMCPURL:                 "http://127.0.0.1:28765/mcp",
		TunnelMode:                  "quick",
		PublicURL:                   "https://native-test.trycloudflare.com",
		InstallChannel:              "setup",
	}
	if err := Save(path, manifest); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PublicURL != manifest.PublicURL || loaded.CloudflaredStartupValueName != manifest.CloudflaredStartupValueName ||
		loaded.ACTOVOHome != manifest.ACTOVOHome || loaded.ACTOVODefaultDir != manifest.ACTOVODefaultDir {
		t.Fatalf("manifest round trip mismatch: %#v", loaded)
	}
}

func TestManifestRejectsRelativeRuntimeStatePaths(t *testing.T) {
	manifest := Manifest{
		SchemaVersion:       SchemaVersion,
		ACTOVOHome:       "relative-state",
		ACTOVODefaultDir: filepath.Join(t.TempDir(), "workspace"),
		ACTOVOBinary:     filepath.Join(t.TempDir(), "actovo.exe"),
		Host:                "127.0.0.1",
		Port:                8765,
		LocalMCPURL:         "http://127.0.0.1:8765/mcp",
		TunnelMode:          "none",
	}
	if err := manifest.Validate(); err == nil {
		t.Fatal("expected relative actovo_home to be rejected")
	}
}
