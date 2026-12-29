package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setTestUserHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("ACTOVO_HOME", "")
	t.Setenv("ACTOVO_DEFAULT_DIR", "")
	t.Setenv("ACTOVO_LEGACY_DEFAULT_DIR", "")
	t.Setenv("ACTOVO_ARTIFACT_ROOT", "")
	t.Setenv("ACTOVO_SCRATCH_ROOT", "")
	t.Setenv("ACTOVO_CACHE_ROOT", "")
}

func TestSecurityAllowElevatedRequiresExplicitConfig(t *testing.T) {
	for _, tc := range []struct {
		name, config string
		want         bool
	}{{"default", "", false}, {"enabled", "[security]\nallow_elevated = true\n", true}} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			setTestUserHome(t, root)
			service := FileService{Path: filepath.Join(root, "config.toml")}
			settings, err := service.decode([]byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := service.RuntimeConfig(settings)
			if err != nil || cfg.AllowElevated != tc.want {
				t.Fatalf("配置的提权许可为 %t，期望 %t: %v", cfg.AllowElevated, tc.want, err)
			}
		})
	}
}

func TestFileRuntimeConfigUsesSeparateAdminPort(t *testing.T) {
	root := t.TempDir()
	setTestUserHome(t, root)
	service := FileService{Path: filepath.Join(root, "config.toml")}
	for _, tc := range []struct {
		name, config, override string
		want                   int
	}{
		{"legacy settings", "[server]\nport = 8765\n", "", 8766},
		{"public port uses admin default", "[server]\nport = 8766\n", "", 8767},
		{"explicit local override", "[server]\nport = 8765\n", "0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ACTOVO_ADMIN_PORT", tc.override)
			settings, err := service.decode([]byte(tc.config))
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := service.RuntimeConfig(settings)
			if err != nil || cfg.AdminPort != tc.want {
				t.Fatalf("管理端口为 %d，期望 %d：%v", cfg.AdminPort, tc.want, err)
			}
		})
	}
}

func TestPublicOAuthRequiresIsolatedAdminPort(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_PASSWORD", "test-oauth-password")
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", strings.Repeat("t", 32))
	cfg := Config{Host: "127.0.0.1", Port: 8765, OAuthEnabled: true, OAuthServerURL: "https://actovo.example.com"}
	for _, port := range []int{0, cfg.Port} {
		cfg.AdminPort = port
		if err := cfg.ValidateAuth(); err == nil || !strings.Contains(err.Error(), "separate local administration port") {
			t.Fatalf("公网 OAuth 管理端口 %d：%v", port, err)
		}
	}
	cfg.AdminPort = 8766
	if err := cfg.ValidateAuth(); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeDefaultsToUserDirectories(t *testing.T) {
	home := t.TempDir()
	setTestUserHome(t, home)
	cfg := Config{}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	wantHome := filepath.Join(home, ".actovo")
	wantDefault := filepath.Join(home, "ACTOVO")
	if cfg.AgentDockHome != wantHome {
		t.Fatalf("AgentDockHome = %q, want %q", cfg.AgentDockHome, wantHome)
	}
	if cfg.AgentDockDefaultDir != wantDefault {
		t.Fatalf("AgentDockDefaultDir = %q, want %q", cfg.AgentDockDefaultDir, wantDefault)
	}
}

func TestFromEnvParsesCommandEnvironmentMapping(t *testing.T) {
	t.Setenv("ACTOVO_COMMAND_ENV_FROM_ENV_JSON", `{"NIX_LD":"NIX_LD","CHILD_TOKEN":"HOST_TOKEN"}`)

	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if cfg.CommandEnvFromEnv["NIX_LD"] != "NIX_LD" || cfg.CommandEnvFromEnv["CHILD_TOKEN"] != "HOST_TOKEN" {
		t.Fatalf("CommandEnvFromEnv = %#v", cfg.CommandEnvFromEnv)
	}
}

func TestFromEnvMCPAppsEnabledDefaultsAndOverride(t *testing.T) {
	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if !cfg.MCPAppsEnabled {
		t.Fatal("MCPAppsEnabled = false, want true by default")
	}

	t.Setenv("ACTOVO_MCP_APPS_ENABLED", "false")
	cfg, err = FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() with override error = %v", err)
	}
	if cfg.MCPAppsEnabled {
		t.Fatal("MCPAppsEnabled = true, want false from environment override")
	}
}

func TestCommandEnvironmentMappingRejectsInvalidNames(t *testing.T) {
	t.Setenv("ACTOVO_COMMAND_ENV_FROM_ENV_JSON", `{"BAD-NAME":"HOST_TOKEN"}`)
	if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), "ACTOVO_COMMAND_ENV_FROM_ENV_JSON") {
		t.Fatalf("FromEnv() error = %v, want command env mapping validation error", err)
	}

	setTestUserHome(t, t.TempDir())
	cfg := Config{CommandEnvFromEnv: map[string]string{"CHILD_TOKEN": "BAD-HOST"}}
	if err := cfg.Normalize(); err == nil || !strings.Contains(err.Error(), "ACTOVO_COMMAND_ENV_FROM_ENV_JSON") {
		t.Fatalf("Normalize() error = %v, want command env mapping validation error", err)
	}
}

func TestCommandEnvironmentMappingRejectsSkillDataDir(t *testing.T) {
	setTestUserHome(t, t.TempDir())
	for _, key := range []string{"SKILL_DATA_DIR", "skill_data_dir"} {
		t.Run(key, func(t *testing.T) {
			cfg := Config{CommandEnvFromEnv: map[string]string{key: "HOST_DATA_DIR"}}
			if err := cfg.Normalize(); err == nil || !strings.Contains(err.Error(), "reserved") {
				t.Fatalf("Normalize() error = %v, want reserved Skill runtime variable error", err)
			}
		})
	}
}

func TestFromEnvIgnoresOldDirectoryConfig(t *testing.T) {
	home := t.TempDir()
	setTestUserHome(t, home)
	t.Setenv("ACTOVO_WORKSPACE", "/tmp/old-workspace")
	t.Setenv("ACTOVO_RUNTIME_PROFILE", "workspace")
	t.Setenv("ACTOVO_DIR", "/tmp/old-control")

	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if cfg.AgentDockHome != filepath.Join(home, ".actovo") {
		t.Fatalf("AgentDockHome = %q", cfg.AgentDockHome)
	}
	if cfg.AgentDockDefaultDir != filepath.Join(home, "ACTOVO") {
		t.Fatalf("AgentDockDefaultDir = %q", cfg.AgentDockDefaultDir)
	}
}

func TestFromEnvIgnoresRemovedNexusCredentials(t *testing.T) {
	before, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ACTOVO_NEXUS_ENDPOINT", "https://legacy-nexus.example.com")
	t.Setenv("ACTOVO_NEXUS_TOKEN", "legacy-secret")
	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if !reflect.DeepEqual(cfg, before) {
		t.Fatal("removed Nexus environment variables changed the runtime configuration")
	}
}

func TestFromEnvUsesExplicitAgentDockDirectories(t *testing.T) {
	profile := t.TempDir()
	setTestUserHome(t, profile)
	home := filepath.Join(t.TempDir(), "state")
	workspace := filepath.Join(t.TempDir(), "workspace")
	t.Setenv("ACTOVO_HOME", home)
	t.Setenv("ACTOVO_DEFAULT_DIR", workspace)

	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if cfg.AgentDockHome != home {
		t.Fatalf("AgentDockHome = %q, want %q", cfg.AgentDockHome, home)
	}
	if cfg.AgentDockDefaultDir != workspace {
		t.Fatalf("AgentDockDefaultDir = %q, want %q", cfg.AgentDockDefaultDir, workspace)
	}
}

func TestFromEnvUsesSeparateWorkspaceStorageRoots(t *testing.T) {
	profile := t.TempDir()
	setTestUserHome(t, profile)
	artifact := filepath.Join(t.TempDir(), "artifacts")
	scratch := filepath.Join(t.TempDir(), "scratch")
	cache := filepath.Join(t.TempDir(), "cache")
	legacy := filepath.Join(t.TempDir(), "removed-workspace")
	t.Setenv("ACTOVO_ARTIFACT_ROOT", artifact)
	t.Setenv("ACTOVO_SCRATCH_ROOT", scratch)
	t.Setenv("ACTOVO_CACHE_ROOT", cache)
	t.Setenv("ACTOVO_LEGACY_DEFAULT_DIR", legacy)
	cfg, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if cfg.AgentDockArtifactRoot != artifact || cfg.AgentDockScratchRoot != scratch || cfg.AgentDockCacheRoot != cache || cfg.AgentDockLegacyDefaultDir != legacy {
		t.Fatalf("separate workspace roots were not retained: %#v", cfg)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy workspace path must remain read-only and absent, err=%v", err)
	}
}

func TestFromEnvRejectsRelativeAgentDockDirectories(t *testing.T) {
	setTestUserHome(t, t.TempDir())
	for _, test := range []struct {
		name string
		key  string
		want string
	}{
		{name: "home", key: "ACTOVO_HOME", want: "AgentDockHome"},
		{name: "default directory", key: "ACTOVO_DEFAULT_DIR", want: "AgentDockDefaultDir"},
		{name: "legacy default directory", key: "ACTOVO_LEGACY_DEFAULT_DIR", want: "AgentDockLegacyDefaultDir"},
		{name: "artifact root", key: "ACTOVO_ARTIFACT_ROOT", want: "AgentDockArtifactRoot"},
		{name: "scratch root", key: "ACTOVO_SCRATCH_ROOT", want: "AgentDockScratchRoot"},
		{name: "cache root", key: "ACTOVO_CACHE_ROOT", want: "AgentDockCacheRoot"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("ACTOVO_HOME", "")
			t.Setenv("ACTOVO_DEFAULT_DIR", "")
			t.Setenv(test.key, "relative/path")
			cfg, err := FromEnv()
			if err != nil {
				t.Fatalf("FromEnv() error = %v", err)
			}
			err = cfg.Normalize()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Normalize() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestSkillDirUsesAgentDockHome(t *testing.T) {
	home := t.TempDir()
	cfg := Config{AgentDockHome: filepath.Join(home, ".actovo")}
	got, err := SkillStateDir(cfg)
	if err != nil {
		t.Fatalf("SkillStateDir() error = %v", err)
	}
	want := filepath.Join(cfg.AgentDockHome, "skills")
	if got != want {
		t.Fatalf("SkillStateDir() = %q, want %q", got, want)
	}
}

func TestSkillDataDirUsesManagedPrivateRoot(t *testing.T) {
	home := t.TempDir()
	cfg := Config{AgentDockHome: filepath.Join(home, ".actovo")}
	got, err := SkillDataDir(cfg, "demo-skill")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(cfg.AgentDockHome, "skill-data", "demo-skill")
	if got != want {
		t.Fatalf("SkillDataDir() = %q, want %q", got, want)
	}
}

func TestLegacySkillDataDirUsesMigrationOnlyRoot(t *testing.T) {
	home := t.TempDir()
	cfg := Config{AgentDockHome: filepath.Join(home, ".actovo")}
	got, err := LegacySkillDataDir(cfg, "demo-skill")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(cfg.AgentDockHome, "data", "skills", "demo-skill")
	if got != want {
		t.Fatalf("LegacySkillDataDir() = %q, want %q", got, want)
	}
}

func TestSkillDataDirRejectsUnsafeIdentity(t *testing.T) {
	cfg := Config{AgentDockHome: filepath.Join(t.TempDir(), ".actovo")}
	for _, skill := range []string{
		"", "a", "../demo", "demo/child", `demo\child`, "/tmp/demo",
		"Demo-skill", "demo_skill", " demo-skill", "demo-skill ",
	} {
		t.Run(skill, func(t *testing.T) {
			if got, err := SkillDataDir(cfg, skill); err == nil {
				t.Fatalf("SkillDataDir(%q) = %q, want validation error", skill, got)
			}
		})
	}
	if _, err := SkillDataDir(Config{AgentDockHome: "relative"}, "demo-skill"); err == nil {
		t.Fatal("SkillDataDir accepted relative AgentDockHome")
	}
}

func TestValidateAuthAllowsNoOAuthOrServerURLOnly(t *testing.T) {
	cases := []Config{
		{Host: "127.0.0.1"},
		{Host: "127.0.0.1", OAuthServerURL: "https://agentdock.example.com"},
		{Host: "0.0.0.0", AuthToken: "static-token", OAuthServerURL: "https://agentdock.example.com"},
	}
	for _, cfg := range cases {
		if err := cfg.ValidateAuth(); err != nil {
			t.Fatalf("ValidateAuth() error = %v for cfg %#v", err, cfg)
		}
		if cfg.OAuthEnabled {
			t.Fatalf("OAuthEnabled = true without the explicit enable flag")
		}
	}
}

func TestValidateAuthOAuthRequiresCompleteConfig(t *testing.T) {
	base := Config{AdminPort: 8766, OAuthEnabled: true, OAuthServerURL: "https://agentdock.example.com"}
	t.Setenv("ACTOVO_OAUTH_PASSWORD", "strong-password")
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "0123456789abcdef0123456789abcdef")
	if err := base.ValidateAuth(); err != nil {
		t.Fatalf("ValidateAuth() complete config error = %v", err)
	}

	cases := []struct {
		name    string
		cfg     Config
		unset   string
		missing string
	}{
		{name: "server url", cfg: Config{OAuthEnabled: true}, missing: "ACTOVO_SERVER_URL"},
		{name: "password", cfg: base, unset: "ACTOVO_OAUTH_PASSWORD", missing: "ACTOVO_OAUTH_PASSWORD"},
		{name: "token secret", cfg: base, unset: "ACTOVO_OAUTH_TOKEN_SECRET", missing: "ACTOVO_OAUTH_TOKEN_SECRET"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ACTOVO_OAUTH_PASSWORD", "strong-password")
			t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "0123456789abcdef0123456789abcdef")
			if tc.unset != "" {
				t.Setenv(tc.unset, "")
			}
			err := tc.cfg.ValidateAuth()
			if err == nil || !strings.Contains(err.Error(), tc.missing) {
				t.Fatalf("ValidateAuth() error = %v, want missing %s", err, tc.missing)
			}
		})
	}
}

func TestValidateAuthRejectsWeakOAuthCredentials(t *testing.T) {
	cfg := Config{OAuthEnabled: true, OAuthServerURL: "https://agentdock.example.com"}
	for name, credentials := range map[string][2]string{
		"short password": {"short", "0123456789abcdef0123456789abcdef"},
		"short secret":   {"strong-password", "short"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ACTOVO_OAUTH_PASSWORD", credentials[0])
			t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", credentials[1])
			if err := cfg.ValidateAuth(); err == nil {
				t.Fatal("ValidateAuth() accepted weak OAuth credentials")
			}
		})
	}
}

func TestFromEnvRejectsInvalidTypedValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "port", key: "ACTOVO_PORT", value: "not-a-number"},
		{name: "oauth enabled", key: "ACTOVO_OAUTH_ENABLED", value: "enabled"},
		{name: "oauth access token ttl", key: "ACTOVO_OAUTH_ACCESS_TOKEN_TTL", value: "one-day"},
		{name: "stdio", key: "ACTOVO_STDIO", value: "enabled"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("ACTOVO_PORT", "")
			t.Setenv("ACTOVO_OAUTH_ENABLED", "")
			t.Setenv("ACTOVO_OAUTH_ACCESS_TOKEN_TTL", "")
			t.Setenv("ACTOVO_STDIO", "")
			t.Setenv(test.key, test.value)
			if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), test.key) {
				t.Fatalf("FromEnv() error = %v, want %s parse error", err, test.key)
			}
		})
	}
}

func TestFromEnvParsesTypedValues(t *testing.T) {
	t.Setenv("ACTOVO_PORT", " 9876 ")
	t.Setenv("ACTOVO_OAUTH_ENABLED", "true")
	t.Setenv("ACTOVO_OAUTH_ACCESS_TOKEN_TTL", "24h")
	t.Setenv("ACTOVO_STDIO", "1")
	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if cfg.Port != 9876 || !cfg.OAuthEnabled || !cfg.Stdio || cfg.OAuthAccessTokenTTLSeconds != int64(24*time.Hour/time.Second) {
		t.Fatalf("config = %#v", cfg)
	}
}

func TestFromEnvParsesLongOAuthAccessTokenTTLInDays(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_ACCESS_TOKEN_TTL", "999999d")
	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	want := int64(999999 * 24 * 60 * 60)
	if cfg.OAuthAccessTokenTTLSeconds != want {
		t.Fatalf("OAuthAccessTokenTTLSeconds = %d, want %d", cfg.OAuthAccessTokenTTLSeconds, want)
	}
}

func TestFromEnvParsesNeverExpiringOAuthAccessToken(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_ACCESS_TOKEN_TTL", "never")
	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv() error = %v", err)
	}
	if !cfg.OAuthAccessTokenNeverExpires || cfg.OAuthAccessTokenTTLSeconds != 0 {
		t.Fatalf("config = %#v, want a non-expiring OAuth access token", cfg)
	}
}

func TestValidateOAuthAccessTokenTTL(t *testing.T) {
	for _, value := range []string{"1m", "24h", "30d", "999999d", "never"} {
		if err := ValidateOAuthAccessTokenTTL(value); err != nil {
			t.Fatalf("ValidateOAuthAccessTokenTTL(%q) error = %v", value, err)
		}
	}
	for _, value := range []string{"", "59s", "1000000d", "1.5s", "invalid"} {
		if err := ValidateOAuthAccessTokenTTL(value); err == nil {
			t.Fatalf("ValidateOAuthAccessTokenTTL(%q) accepted invalid value", value)
		}
	}
}

func TestNormalizeValidatesOAuthAccessTokenTTL(t *testing.T) {
	home := t.TempDir()
	for _, test := range []struct {
		name       string
		ttlSeconds int64
	}{
		{name: "too short", ttlSeconds: 1},
		{name: "too long", ttlSeconds: int64(999999*24*60*60) + 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := Config{
				AgentDockHome:              filepath.Join(home, test.name, "home"),
				AgentDockDefaultDir:        filepath.Join(home, test.name, "workspace"),
				OAuthAccessTokenTTLSeconds: test.ttlSeconds,
			}
			if err := cfg.Normalize(); err == nil || !strings.Contains(err.Error(), "ACTOVO_OAUTH_ACCESS_TOKEN_TTL") {
				t.Fatalf("Normalize() error = %v, want OAuth access token TTL error", err)
			}
		})
	}
}

func TestNormalizeValidatesPortAndLogLevel(t *testing.T) {
	home := t.TempDir()
	for _, test := range []struct {
		name     string
		port     int
		logLevel string
		want     string
	}{
		{name: "negative port", port: -1, logLevel: "info", want: "port must be between"},
		{name: "large port", port: 65536, logLevel: "info", want: "port must be between"},
		{name: "unknown log level", port: 8765, logLevel: "verbose", want: "unsupported log level"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg := Config{
				AgentDockHome:       filepath.Join(home, test.name, "home"),
				AgentDockDefaultDir: filepath.Join(home, test.name, "workspace"),
				Port:                test.port, LogLevel: test.logLevel,
			}
			if err := cfg.Normalize(); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Normalize() error = %v, want %q", err, test.want)
			}
		})
	}

	cfg := Config{
		AgentDockHome:       filepath.Join(home, "valid", "home"),
		AgentDockDefaultDir: filepath.Join(home, "valid", "workspace"),
		Port:                443,
		LogLevel:            " WARNING ",
		Host:                " 0.0.0.0 ",
		OAuthServerURL:      " https://agentdock.example.com ",
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if cfg.LogLevel != "warn" || cfg.Host != "0.0.0.0" || cfg.OAuthServerURL != "https://agentdock.example.com" {
		t.Fatalf("normalized config = %#v", cfg)
	}
}

func TestValidateAuthRejectsInvalidServerURL(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_PASSWORD", "strong-password")
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "0123456789abcdef0123456789abcdef")
	for _, serverURL := range []string{
		"relative/path",
		"ftp://agentdock.example",
		"http://agentdock.example",
		"https://user:pass@agentdock.example",
		"https://agentdock.example/base",
		"https://agentdock.example?mode=test",
		"https://agentdock.example/#fragment",
	} {
		cfg := Config{OAuthEnabled: true, OAuthServerURL: serverURL}
		if err := cfg.ValidateAuth(); err == nil {
			t.Fatalf("ValidateAuth() accepted %q", serverURL)
		}
	}
}

func TestValidateAuthAllowsHTTPOnlyForLoopbackHosts(t *testing.T) {
	t.Setenv("ACTOVO_OAUTH_PASSWORD", "strong-password")
	t.Setenv("ACTOVO_OAUTH_TOKEN_SECRET", "0123456789abcdef0123456789abcdef")
	for _, serverURL := range []string{
		"http://localhost:8765",
		"http://127.0.0.1:8765",
		"http://[::1]:8765",
	} {
		cfg := Config{OAuthEnabled: true, OAuthServerURL: serverURL}
		if err := cfg.ValidateAuth(); err != nil {
			t.Fatalf("ValidateAuth() rejected loopback URL %q: %v", serverURL, err)
		}
	}
}

func TestValidateAuthRejectsUnauthenticatedNonLoopbackListener(t *testing.T) {
	for _, host := range []string{"0.0.0.0", "::", "192.0.2.10", "agentdock.internal"} {
		cfg := Config{Host: host}
		if err := cfg.ValidateAuth(); err == nil || !strings.Contains(err.Error(), "requires ACTOVO_AUTH_TOKEN or OAuth") {
			t.Fatalf("ValidateAuth(%q) error = %v, want non-loopback authentication error", host, err)
		}
	}
}

func TestValidateAuthAllowsSafeListenerModes(t *testing.T) {
	for _, cfg := range []Config{
		{Host: "127.0.0.1"},
		{Host: "::1"},
		{Host: "localhost"},
		{Host: "0.0.0.0", AuthToken: "configured-token"},
		{Host: "0.0.0.0", Stdio: true},
	} {
		if err := cfg.ValidateAuth(); err != nil {
			t.Fatalf("ValidateAuth(%#v) error = %v", cfg, err)
		}
	}
}

func TestNormalizeValidatesAndCanonicalizesTrustedProxyCIDRs(t *testing.T) {
	home := t.TempDir()
	cfg := Config{
		AgentDockHome:       filepath.Join(home, "home"),
		AgentDockDefaultDir: filepath.Join(home, "workspace"),
		TrustedProxyCIDRs:   []string{"127.0.0.1/8", "127.0.0.0/8", "::1/128"},
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxyCIDRs) != 2 || cfg.TrustedProxyCIDRs[0] != "127.0.0.0/8" || cfg.TrustedProxyCIDRs[1] != "::1/128" {
		t.Fatalf("TrustedProxyCIDRs = %#v", cfg.TrustedProxyCIDRs)
	}
	cfg.TrustedProxyCIDRs = []string{"not-a-cidr"}
	if err := cfg.Normalize(); err == nil || !strings.Contains(err.Error(), "invalid CIDR") {
		t.Fatalf("Normalize() error = %v, want invalid CIDR", err)
	}
}

func TestFromEnvReadsTrustedProxyCIDRs(t *testing.T) {
	home := t.TempDir()
	setTestUserHome(t, home)
	t.Setenv("ACTOVO_TRUSTED_PROXY_CIDRS", "127.0.0.0/8, ::1/128")
	cfg, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxyCIDRs) != 2 {
		t.Fatalf("TrustedProxyCIDRs = %#v", cfg.TrustedProxyCIDRs)
	}
}

func TestValidateAuthTreatsEmptyHostAsWildcard(t *testing.T) {
	cfg := Config{Host: ""}
	if err := cfg.ValidateAuth(); err == nil || !strings.Contains(err.Error(), "requires ACTOVO_AUTH_TOKEN or OAuth") {
		t.Fatalf("ValidateAuth() error = %v, want wildcard authentication error", err)
	}
}

func TestManagedConfigInitializationPreservesAnExistingDocument(t *testing.T) {
	root := t.TempDir()
	service := FileService{Path: filepath.Join(root, ConfigFileName)}
	runtime := Config{
		AgentDockHome: root, AgentDockDefaultDir: t.TempDir(), Host: "127.0.0.1",
		Port: 9786, AuthToken: "fixture-managed-bearer", LogLevel: "warn", ContextTimeoutMS: 6000,
		ACPEnabled: true, ACPDefaultProfile: "local-adapter", ACPMaxPrompts: 4, ACPInteractionMS: 2000,
		ACPProfiles: []ACPProfile{{ID: "local-adapter", Kind: "custom", Enabled: true, Command: filepath.Join(root, "adapter"), EnvFromEnv: map[string]string{"MODEL_CONFIG": "HOST_MODEL_CONFIG"}}},
	}
	if err := service.InitializeManaged(t.Context(), runtime); err != nil {
		t.Fatal(err)
	}
	document, err := service.Document()
	if err != nil || strings.Contains(document.TOML, runtime.AuthToken) {
		t.Fatalf("initial document was missing or contained an inline credential: %v", err)
	}
	runtime.Port, runtime.AuthToken = 9645, "another-fixture-bearer"
	if err := service.InitializeManaged(t.Context(), runtime); err != nil {
		t.Fatal(err)
	}
	settings, err := service.Load()
	if err != nil {
		t.Fatal(err)
	}
	active, err := service.RuntimeConfig(settings)
	if err != nil || active.Port != 9786 || active.AuthToken != "fixture-managed-bearer" || active.SettingsFile != service.Path {
		t.Fatalf("installed configuration changed during repeated initialization: %v", err)
	}
	if !active.ACPEnabled || active.ACPDefaultProfile != "local-adapter" || active.ACPMaxPrompts != 4 || len(active.ACPProfiles) != 1 || active.ACPProfiles[0].EnvFromEnv["MODEL_CONFIG"] != "HOST_MODEL_CONFIG" {
		t.Fatalf("configured agent profiles did not survive a TOML round trip: %+v", active.EffectiveACPProfiles())
	}
}
