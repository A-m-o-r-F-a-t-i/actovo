//go:build windows

package desktopruntime

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	agentconfig "github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func TestEnableEmergencyReadOnlyUsesLocalManagementListener(t *testing.T) {
	root := t.TempDir()
	if err := writeProtectedText(filepath.Join(root, "auth-token.dpapi"), "fixture-token", "actovo.startup.v1"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		body string
		ok   bool
	}{
		{"confirmed", `{"read_only":true}`, true},
		{"not confirmed", `{"read_only":false}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					ReadOnly bool `json:"read_only"`
				}
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/runtime/read-only" ||
					r.Header.Get("Authorization") != "Bearer fixture-token" ||
					json.NewDecoder(r.Body).Decode(&request) != nil || !request.ReadOnly {
					t.Error("托盘急停请求缺少本机管理凭据或只读参数")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer listener.Close()
			t.Setenv("ACTOVO_ADMIN_PORT", strconv.Itoa(listener.Listener.Addr().(*net.TCPAddr).Port))
			if err := EnableEmergencyReadOnly(t.Context(), root, 8765); (err == nil) != tc.ok {
				t.Fatalf("EnableEmergencyReadOnly returned %v, want success: %t", err, tc.ok)
			}
		})
	}
}

func TestPrepareCoreEnvironmentKeepsMissingOptionalAgent(t *testing.T) {
	root := t.TempDir()
	for _, name := range append(append([]string(nil), managedCoreEnvironment...), "ACTOVO_RUNTIME_ROOT", "ACTOVO_HOME") {
		t.Setenv(name, os.Getenv(name))
	}
	manifest := Manifest{
		SchemaVersion: SchemaVersion, InstallRoot: root,
		ACTOVOHome: filepath.Join(root, "data"), ACTOVODefaultDir: root,
		ACTOVOBinary: filepath.Join(root, "bin", "actovo.exe"),
		Host:            "127.0.0.1", Port: 18765, LocalMCPURL: "http://127.0.0.1:18765/mcp",
		TunnelMode: "none", InstallChannel: "test",
	}
	if err := Save(filepath.Join(root, "runtime.json"), manifest); err != nil {
		t.Fatal(err)
	}
	command := filepath.Join(root, "removed-agent.exe")
	settings, err := json.Marshal(controlPanelSettings{
		Port: 18765, LogLevel: "info", ACPEnabled: true,
		ACPProfiles:       []agentconfig.ACPProfile{{ID: "helper", Kind: "custom", Command: command, Enabled: true}},
		ACPDefaultProfile: "helper",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "control-panel-settings.json"), settings, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := platformPrepareCoreEnvironment(root); err != nil {
		t.Fatalf("removed optional agent blocked Core environment: %v", err)
	}
	config, err := agentconfig.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Normalize(); err != nil {
		t.Fatalf("removed optional agent blocked Core normalization: %v", err)
	}
	if len(config.ACPProfiles) != 1 || config.ACPProfiles[0].Command != command || !config.ACPProfiles[0].Enabled {
		t.Fatalf("optional agent settings changed: %#v", config.ACPProfiles)
	}
	if !config.OAuthEnabled || config.OAuthServerURL != "http://127.0.0.1:18765" {
		t.Fatalf("纯本机模式应使用回环 OAuth 发行者，实际状态: %t，地址: %s", config.OAuthEnabled, config.OAuthServerURL)
	}
	if err := config.ValidateAuth(); err != nil {
		t.Fatalf("本机 OAuth 配置无效: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "server-url.txt")); !os.IsNotExist(err) {
		t.Fatalf("本机 OAuth 发行者不得写入公网地址文件: %v", err)
	}
}

func TestEffectiveOAuthAccessTokenTTL(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		inherited  string
		want       string
	}{
		{name: "persisted wins", configured: "30d", inherited: "1h", want: "30d"},
		{name: "env fallback", inherited: "24h", want: "24h"},
		{name: "core default", want: ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := effectiveOAuthAccessTokenTTL(test.configured, test.inherited); got != test.want {
				t.Fatalf("effectiveOAuthAccessTokenTTL(%q, %q) = %q, want %q", test.configured, test.inherited, got, test.want)
			}
		})
	}
}

func TestLoadControlPanelSettingsValidatesOAuthAccessTokenTTL(t *testing.T) {
	root := t.TempDir()
	settingsPath := filepath.Join(root, "control-panel-settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"port":8765,"log_level":"info","oauth_access_token_ttl":"never"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	settings, err := loadControlPanelSettings(root, 8765)
	if err != nil {
		t.Fatalf("loadControlPanelSettings() error = %v", err)
	}
	if settings.OAuthAccessTokenTTL != "never" {
		t.Fatalf("OAuthAccessTokenTTL = %q, want never", settings.OAuthAccessTokenTTL)
	}
	if !settings.MCPAppsEnabled {
		t.Fatal("legacy settings without mcp_apps_enabled should default MCP Apps UI to enabled")
	}

	if err := os.WriteFile(settingsPath, []byte(`{"port":8765,"log_level":"info","oauth_access_token_ttl":"59s"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadControlPanelSettings(root, 8765); err == nil {
		t.Fatal("loadControlPanelSettings() accepted invalid OAuth access token TTL")
	}
}

func TestLoadControlPanelSettingsMigratesLegacyACPToProfile(t *testing.T) {
	root := t.TempDir()
	settingsPath := filepath.Join(root, "control-panel-settings.json")
	command := filepath.Join(root, "custom-acp.exe")
	legacy, err := json.Marshal(map[string]any{
		"port": 8765, "log_level": "info", "acp_enabled": true,
		"acp_agent": "custom", "acp_command": command, "acp_args": []string{"--stdio"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, legacy, 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := loadControlPanelSettings(root, 8765)
	if err != nil {
		t.Fatalf("loadControlPanelSettings() error = %v", err)
	}
	if settings.ACPDefaultProfile != "custom" || len(settings.ACPProfiles) != 1 {
		t.Fatalf("legacy ACP migration = default %q profiles %#v", settings.ACPDefaultProfile, settings.ACPProfiles)
	}
	profile := settings.ACPProfiles[0]
	if profile.ID != "custom" || profile.Kind != "custom" || profile.Command != filepath.Clean(command) || !profile.Enabled {
		t.Fatalf("legacy ACP profile = %#v", profile)
	}
	if len(profile.Args) != 1 || profile.Args[0] != "--stdio" {
		t.Fatalf("legacy ACP args = %#v", profile.Args)
	}
}

func TestLoadControlPanelSettingsPrefersProfilesOverLegacyACPFields(t *testing.T) {
	root := t.TempDir()
	settingsPath := filepath.Join(root, "control-panel-settings.json")
	command := filepath.Join(root, "zcode.exe")
	content, err := json.Marshal(map[string]any{
		"port": 8765, "log_level": "info", "acp_enabled": true,
		"acp_profiles":        []map[string]any{{"id": "zcode", "display_name": "ZCode", "kind": "custom", "command": command, "enabled": true}},
		"acp_default_profile": "zcode", "acp_agent": "custom", "acp_command": `C:\legacy.exe`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, content, 0o600); err != nil {
		t.Fatal(err)
	}

	settings, err := loadControlPanelSettings(root, 8765)
	if err != nil {
		t.Fatalf("loadControlPanelSettings() error = %v", err)
	}
	if settings.ACPDefaultProfile != "zcode" || len(settings.ACPProfiles) != 1 || settings.ACPProfiles[0].ID != "zcode" {
		t.Fatalf("profile config did not win over legacy fields: %#v", settings)
	}
	if settings.ACPProfiles[0].DisplayName != "ZCode" {
		t.Fatalf("profile display name = %q", settings.ACPProfiles[0].DisplayName)
	}
}

func TestPlatformPrepareCoreEnvironmentRecoversCorruptGeneratedCredentialsConsistently(t *testing.T) {
	root := t.TempDir()
	for _, name := range append(append([]string(nil), managedCoreEnvironment...), "ACTOVO_RUNTIME_ROOT") {
		t.Setenv(name, os.Getenv(name))
	}

	manifest := Manifest{
		SchemaVersion:   SchemaVersion,
		InstallRoot:     root,
		ACTOVOBinary: filepath.Join(root, "bin", "actovo.exe"),
		Host:            "127.0.0.1",
		Port:            18765,
		LocalMCPURL:     "http://127.0.0.1:18765/mcp",
		TunnelMode:      "none",
		InstallChannel:  "test",
	}
	if err := Save(filepath.Join(root, "runtime.json"), manifest); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "server-url.txt"), []byte("https://actovo.example"), 0o600); err != nil {
		t.Fatal(err)
	}

	garbage := base64.StdEncoding.EncodeToString([]byte("garbage-not-a-dpapi-blob"))
	credentials := []struct {
		path    string
		entropy string
		envName string
		length  int
	}{
		{path: "auth-token.dpapi", entropy: "actovo.startup.v1", envName: "ACTOVO_AUTH_TOKEN", length: 64},
		{path: "oauth-password.dpapi", entropy: "actovo.oauth.password.v1", envName: "ACTOVO_OAUTH_PASSWORD", length: 24},
		{path: "oauth-token-secret.dpapi", entropy: "actovo.oauth.secret.v1", envName: "ACTOVO_OAUTH_TOKEN_SECRET", length: 64},
	}
	for _, credential := range credentials {
		if err := os.WriteFile(filepath.Join(root, credential.path), []byte(garbage), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := platformPrepareCoreEnvironment(root); err != nil {
		t.Fatalf("platformPrepareCoreEnvironment() error = %v", err)
	}
	for _, credential := range credentials {
		persisted, err := readProtectedText(filepath.Join(root, credential.path), credential.entropy)
		if err != nil {
			t.Fatalf("readProtectedText(%s) error = %v", credential.path, err)
		}
		if len(persisted) != credential.length {
			t.Fatalf("%s plaintext length = %d, want %d", credential.path, len(persisted), credential.length)
		}
		if runtimeValue := os.Getenv(credential.envName); runtimeValue != persisted {
			t.Fatalf("%s runtime value differs from persisted DPAPI value", credential.envName)
		}
		backups, err := filepath.Glob(filepath.Join(root, credential.path+".unreadable-*.bak"))
		if err != nil {
			t.Fatal(err)
		}
		if len(backups) != 1 {
			t.Fatalf("%s unreadable backup count = %d, want 1", credential.path, len(backups))
		}
		backupData, err := os.ReadFile(backups[0])
		if err != nil {
			t.Fatal(err)
		}
		if string(backupData) != garbage {
			t.Fatalf("%s unreadable backup did not preserve original ciphertext", credential.path)
		}
	}
	if got := os.Getenv("ACTOVO_OAUTH_ENABLED"); got != "true" {
		t.Fatalf("ACTOVO_OAUTH_ENABLED = %q, want true", got)
	}
	if got := os.Getenv("ACTOVO_SERVER_URL"); got != "https://actovo.example" {
		t.Fatalf("ACTOVO_SERVER_URL = %q", got)
	}
}

func TestSyncConfigTomlPortUpdatesServerPort(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config.toml")
	service := agentconfig.FileService{Path: configPath}
	initial := agentconfig.DefaultFileSettings()
	initial.Server.Port = 8765
	if _, err := service.Save(t.Context(), initial, 0); err != nil {
		t.Fatal(err)
	}
	syncConfigTomlPort(home, 9077)
	reloaded, err := service.Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Server.Port != 9077 {
		t.Fatalf("config.toml server.port = %d, want 9077", reloaded.Server.Port)
	}
	// 端口已一致时不应重复递增 revision。
	prevRev := reloaded.Revision
	syncConfigTomlPort(home, 9077)
	again, err := service.Load()
	if err != nil {
		t.Fatal(err)
	}
	if again.Revision != prevRev {
		t.Fatalf("config.toml revision changed unexpectedly: got %d, want %d", again.Revision, prevRev)
	}
}
