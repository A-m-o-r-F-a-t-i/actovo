//go:build windows

package desktopruntime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopStartupIsolatesStaleInheritedRuntimeParameters(t *testing.T) {
	root := t.TempDir()
	for _, name := range append(append([]string{}, managedCoreEnvironment...), "ACTOVO_HOME", "ACTOVO_RUNTIME_ROOT") {
		t.Setenv(name, os.Getenv(name))
	}
	for key, value := range map[string]string{"ACTOVO_INSTRUCTIONS_FILE": filepath.Join(root, "removed", "AGENTS.md"), "ACTOVO_PORT": "invalid", "ACTOVO_STDIO": "true", "ACTOVO_BROWSER_ENABLED": "invalid", "ACTOVO_ACP_ENABLED": "invalid", "ACTOVO_DEFAULT_DIR": "relative-obsolete", "ACTOVO_OAUTH_ACCESS_TOKEN_TTL": "broken"} {
		t.Setenv(key, value)
	}
	t.Setenv("ACTOVO_WINDOWS_COMMAND_SHELL", "cmd")
	t.Setenv("ACTOVO_ALLOW_ELEVATED", "true")
	manifest := Manifest{SchemaVersion: SchemaVersion, InstallRoot: root, AgentDockBinary: filepath.Join(root, "actovo.exe"), AgentDockHome: filepath.Join(root, "home"), AgentDockDefaultDir: filepath.Join(root, "workspace"), Host: "127.0.0.1", Port: 19879, LocalMCPURL: "http://127.0.0.1:19879/mcp", TunnelMode: "none", InstallChannel: "test"}
	if err := Save(filepath.Join(root, "runtime.json"), manifest); err != nil {
		t.Fatal(err)
	}
	if err := platformPrepareCoreEnvironment(root); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ACTOVO_INSTRUCTIONS_FILE") != "" || os.Getenv("ACTOVO_STDIO") != "" || os.Getenv("ACTOVO_DEFAULT_DIR") != manifest.AgentDockDefaultDir || os.Getenv("ACTOVO_WINDOWS_COMMAND_SHELL") != "pwsh" {
		t.Fatal("stale parameters remained effective")
	}
	if _, inherited := os.LookupEnv("ACTOVO_ALLOW_ELEVATED"); inherited {
		t.Fatal("standard startup inherited elevated permission")
	}
	manifest.PrivilegeMode = "elevated"
	manifest.AgentDockTaskName = "ACTOVO"
	if err := Save(filepath.Join(root, "runtime.json"), manifest); err != nil {
		t.Fatal(err)
	}
	if err := platformPrepareCoreEnvironment(root); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ACTOVO_ALLOW_ELEVATED") != "true" {
		t.Fatal("explicit elevated task did not authorize elevated Core startup")
	}
	options := defaultRuntimeOptions()
	options.DefaultDir = manifest.AgentDockDefaultDir
	options.InstructionsFile = filepath.Join(root, "missing-explicit.md")
	raw, _ := json.Marshal(controlPanelSettings{Port: 19879, LogLevel: "info", MCPAppsEnabled: true, RuntimeOptions: &options})
	if err := os.WriteFile(filepath.Join(root, "control-panel-settings.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := platformPrepareCoreEnvironment(root); err == nil {
		t.Fatal("explicit invalid instruction path was silently ignored")
	}
	view, err := platformReadRuntimeOptions(root)
	if err != nil || view.Options.InstructionsFile != options.InstructionsFile {
		t.Fatal("invalid saved option cannot be read for repair")
	}
}
