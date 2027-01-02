//go:build windows

package desktopruntime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	agentconfig "github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"golang.org/x/sys/windows"
)

var managedCoreEnvironment = []string{
	"ACTOVO_STDIO",
	"ACTOVO_DEFAULT_DIR",
	"ACTOVO_AGENTS_AUTOLOAD",
	"ACTOVO_INSTRUCTIONS_FILE",
	"ACTOVO_TRUSTED_PROXY_CIDRS",
	"ACTOVO_COMMAND_ENV_FROM_ENV_JSON",
	"ACTOVO_WINDOWS_COMMAND_SHELL",
	"ACTOVO_AUTH_TOKEN",
	"ACTOVO_ALLOW_ELEVATED",
	"ACTOVO_HOST",
	"ACTOVO_PORT",
	"ACTOVO_ADMIN_PORT",
	"ACTOVO_LOG_LEVEL",
	"ACTOVO_MCP_APPS_ENABLED",
	// Remove retired keys from the inherited environment before launching Core.
	"ACTOVO_NEXUS_ENDPOINT",
	"ACTOVO_NEXUS_TOKEN",
	"ACTOVO_BROWSER_EXECUTABLE_PATH",
	"ACTOVO_BROWSER_ENABLED",
	"ACTOVO_BROWSER_CDP_URL",
	"ACTOVO_BROWSER_REUSE_EXISTING_CDP",
	"ACTOVO_ACP_ENABLED",
	"ACTOVO_ACP_PROFILES_JSON",
	"ACTOVO_ACP_DEFAULT_PROFILE",
	"ACTOVO_ACP_AGENT",
	"ACTOVO_ACP_COMMAND",
	"ACTOVO_ACP_ARGS_JSON",
	"ACTOVO_ACP_ENV_FROM_ENV_JSON",
	"ACTOVO_ACP_ALLOWED_ROOTS",
	"ACTOVO_ACP_MAX_CONCURRENT_PROMPTS",
	"ACTOVO_ACP_INTERACTION_TIMEOUT_MS",
	"ACTOVO_SERVER_URL",
	"ACTOVO_OAUTH_ENABLED",
	"ACTOVO_OAUTH_PASSWORD",
	"ACTOVO_OAUTH_TOKEN_SECRET",
	"ACTOVO_OAUTH_ACCESS_TOKEN_TTL",
}

type controlPanelSettings struct {
	RuntimeOptions      *RuntimeOptions          `json:"runtime_options,omitempty"`
	Port                int                      `json:"port"`
	LogLevel            string                   `json:"log_level"`
	OAuthAccessTokenTTL string                   `json:"oauth_access_token_ttl,omitempty"`
	MCPAppsEnabled      bool                     `json:"mcp_apps_enabled"`
	ACPEnabled          bool                     `json:"acp_enabled"`
	ACPProfiles         []agentconfig.ACPProfile `json:"acp_profiles,omitempty"`
	ACPDefaultProfile   string                   `json:"acp_default_profile,omitempty"`
}

func platformPrepareCoreEnvironment(runtimeRoot string) error {
	manifest, root, err := loadDesktopManifest(runtimeRoot)
	if err != nil {
		return err
	}
	settings, err := loadControlPanelSettings(root, manifest.Port)
	if err != nil {
		return err
	}
	inheritedOAuthAccessTokenTTL := strings.TrimSpace(os.Getenv("ACTOVO_OAUTH_ACCESS_TOKEN_TTL"))
	options, err := normalizeRuntimeOptions(effectiveRuntimeOptions(manifest, settings))
	if err != nil {
		return err
	}
	optionEnvironment, err := options.environment()
	if err != nil {
		return err
	}

	for _, name := range managedCoreEnvironment {
		if err := os.Unsetenv(name); err != nil {
			return fmt.Errorf("清理 %s 失败: %w", name, err)
		}
	}
	// Device Token 已由 ~/.actovo/nexus/device.json 唯一管理；旧 DPAPI Token 不再读取并立即清除。
	legacyNexusTokenPath := filepath.Join(root, "nexus-token.dpapi")
	if err := os.Remove(legacyNexusTokenPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除已废弃的 Nexus Token 失败: %w", err)
	}
	authToken, err := readOrCreateProtectedText(filepath.Join(root, "auth-token.dpapi"), "actovo.startup.v1", 32, "Bearer Token")
	if err != nil {
		return err
	}

	managed := map[string]string{
		"ACTOVO_RUNTIME_ROOT":     root,
		"ACTOVO_AUTH_TOKEN":       authToken,
		"ACTOVO_HOST":             "127.0.0.1",
		"ACTOVO_PORT":             strconv.Itoa(settings.Port),
		"ACTOVO_ADMIN_PORT":       strconv.Itoa(manifest.EffectiveAdminPort()),
		"ACTOVO_LOG_LEVEL":        settings.LogLevel,
		"ACTOVO_MCP_APPS_ENABLED": strconv.FormatBool(settings.MCPAppsEnabled),
		"ACTOVO_ACP_ENABLED":      strconv.FormatBool(settings.ACPEnabled),
	}
	if manifest.UsesScheduledTask() {
		// 仅显式启用提权模式的桌面计划任务允许 Core 使用管理员令牌。
		managed["ACTOVO_ALLOW_ELEVATED"] = "true"
	}
	if path := strings.TrimSpace(manifest.ACTOVOHome); path != "" {
		managed["ACTOVO_HOME"] = filepath.Clean(path)
		syncConfigTomlPort(filepath.Clean(path), settings.Port)
	}
	for name, value := range optionEnvironment {
		managed[name] = value
	}
	if settings.ACPEnabled {
		if len(settings.ACPProfiles) == 0 {
			return errors.New("启用 Coding Agent 时至少需要一个 ACP Profile")
		}
		// Optional agent executables may have moved since settings were saved.
		// Keep their configuration; the ACP launch boundary checks executability
		// when the agent is used, without preventing Core startup or rollback.
		profilesJSON, marshalErr := json.Marshal(settings.ACPProfiles)
		if marshalErr != nil {
			return fmt.Errorf("编码 ACP Profiles 失败: %w", marshalErr)
		}
		managed["ACTOVO_ACP_PROFILES_JSON"] = string(profilesJSON)
		managed["ACTOVO_ACP_DEFAULT_PROFILE"] = settings.ACPDefaultProfile
	}

	serverURL, err := readTrimmedText(filepath.Join(root, "server-url.txt"))
	if err != nil {
		return err
	}
	if serverURL == "" {
		// 仅本机运行时也需要 OAuth 发行者，供桌面工作台生成配对码。
		serverURL = "http://127.0.0.1:" + strconv.Itoa(settings.Port)
	} else {
		serverURL, err = normalizeHTTPSOrigin(serverURL)
		if err != nil {
			return err
		}
		if err := writeRuntimeText(filepath.Join(root, "server-url.txt"), serverURL); err != nil {
			return err
		}
	}
	oauthPassword, err := readOrCreateProtectedText(filepath.Join(root, "oauth-password.dpapi"), "actovo.oauth.password.v1", 12, "OAuth 密码")
	if err != nil {
		return err
	}
	oauthSecret, err := readOrCreateProtectedText(filepath.Join(root, "oauth-token-secret.dpapi"), "actovo.oauth.secret.v1", 32, "OAuth 签名密钥")
	if err != nil {
		return err
	}
	managed["ACTOVO_SERVER_URL"] = serverURL
	managed["ACTOVO_OAUTH_ENABLED"] = "true"
	managed["ACTOVO_OAUTH_PASSWORD"] = oauthPassword
	managed["ACTOVO_OAUTH_TOKEN_SECRET"] = oauthSecret
	oauthAccessTokenTTL := effectiveOAuthAccessTokenTTL(settings.OAuthAccessTokenTTL, inheritedOAuthAccessTokenTTL)
	if oauthAccessTokenTTL != "" {
		managed["ACTOVO_OAUTH_ACCESS_TOKEN_TTL"] = oauthAccessTokenTTL
	}

	for name, value := range managed {
		if err := os.Setenv(name, value); err != nil {
			return fmt.Errorf("设置 %s 失败: %w", name, err)
		}
	}
	return nil
}

func syncConfigTomlPort(actovoHome string, port int) {
	if actovoHome == "" || port < 1 || port > 65535 {
		return
	}
	configPath := filepath.Join(actovoHome, "config.toml")
	if _, err := os.Stat(configPath); err != nil {
		return
	}
	service := agentconfig.FileService{Path: configPath}
	settings, err := service.Load()
	if err != nil || settings.Server.Port == port {
		return
	}
	settings.Server.Port = port
	_, _ = service.Save(context.Background(), settings, settings.Revision)
}

func loadControlPanelSettings(runtimeRoot string, fallbackPort int) (controlPanelSettings, error) {
	settings := controlPanelSettings{Port: fallbackPort, LogLevel: "info", MCPAppsEnabled: true}
	data, err := os.ReadFile(filepath.Join(runtimeRoot, "control-panel-settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return settings, nil
	}
	if err != nil {
		return controlPanelSettings{}, fmt.Errorf("读取控制面板设置失败: %w", err)
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return controlPanelSettings{}, fmt.Errorf("解析控制面板设置失败: %w", err)
	}
	if settings.Port < 1 || settings.Port > 65535 {
		return controlPanelSettings{}, fmt.Errorf("控制面板端口超出范围: %d", settings.Port)
	}
	settings.LogLevel = strings.ToLower(strings.TrimSpace(settings.LogLevel))
	if settings.LogLevel == "" {
		settings.LogLevel = "info"
	}
	if settings.LogLevel != "debug" && settings.LogLevel != "info" && settings.LogLevel != "warn" && settings.LogLevel != "error" {
		return controlPanelSettings{}, fmt.Errorf("不支持的日志级别: %s", settings.LogLevel)
	}
	settings.OAuthAccessTokenTTL = strings.TrimSpace(settings.OAuthAccessTokenTTL)
	if settings.OAuthAccessTokenTTL != "" {
		if err := agentconfig.ValidateOAuthAccessTokenTTL(settings.OAuthAccessTokenTTL); err != nil {
			return controlPanelSettings{}, fmt.Errorf("OAuth Access Token 有效期无效: %w", err)
		}
	}
	if len(settings.ACPProfiles) == 0 {
		// 旧 control-panel-settings.json 只在读取边界迁移一次；新文件只保存 Profiles。
		var legacy struct {
			Agent   string   `json:"acp_agent"`
			Command string   `json:"acp_command"`
			Args    []string `json:"acp_args"`
		}
		if err := json.Unmarshal(data, &legacy); err != nil {
			return controlPanelSettings{}, fmt.Errorf("解析旧 ACP 控制面板设置失败: %w", err)
		}
		legacy.Agent = strings.ToLower(strings.TrimSpace(legacy.Agent))
		if legacy.Agent != "" {
			if legacy.Agent != "codex" && legacy.Agent != "claude" && legacy.Agent != "grok" && legacy.Agent != "custom" {
				return controlPanelSettings{}, fmt.Errorf("不支持的 Coding Agent: %s", legacy.Agent)
			}
			settings.ACPProfiles = []agentconfig.ACPProfile{{
				ID: legacy.Agent, Kind: legacy.Agent, Command: strings.TrimSpace(legacy.Command),
				Args: append([]string(nil), legacy.Args...), Enabled: true,
			}}
			settings.ACPDefaultProfile = legacy.Agent
		}
	}
	if len(settings.ACPProfiles) > 0 {
		firstEnabled := ""
		for index := range settings.ACPProfiles {
			profile := &settings.ACPProfiles[index]
			profile.ID = strings.TrimSpace(profile.ID)
			profile.Kind = strings.ToLower(strings.TrimSpace(profile.Kind))
			profile.Command = strings.TrimSpace(profile.Command)
			if profile.Command != "" {
				profile.Command = filepath.Clean(profile.Command)
			}
			if profile.Enabled && firstEnabled == "" {
				firstEnabled = profile.ID
			}
		}
		settings.ACPDefaultProfile = strings.TrimSpace(settings.ACPDefaultProfile)
		if settings.ACPDefaultProfile == "" {
			settings.ACPDefaultProfile = firstEnabled
		}
		request := ConfigUpdateRequest{
			RuntimeRoot: runtimeRoot, Port: settings.Port, LogLevel: settings.LogLevel,
			ACPEnabled: settings.ACPEnabled, ACPProfiles: settings.ACPProfiles, ACPDefaultProfile: settings.ACPDefaultProfile,
		}
		if err := validateConfigACPProfiles(request); err != nil {
			return controlPanelSettings{}, err
		}
	}
	return settings, nil
}

func effectiveOAuthAccessTokenTTL(configured, inherited string) string {
	if configured = strings.TrimSpace(configured); configured != "" {
		return configured
	}
	inherited = strings.TrimSpace(inherited)
	if inherited != "" && agentconfig.ValidateOAuthAccessTokenTTL(inherited) == nil {
		return inherited
	}
	return ""
}

func readProtectedText(path, entropy string) (string, error) {
	encoded, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	ciphertext, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
	if err != nil {
		return "", fmt.Errorf("解析 DPAPI 数据失败: %w", err)
	}
	if len(ciphertext) == 0 {
		return "", errors.New("DPAPI 数据为空")
	}
	entropyBytes := []byte(entropy)
	input := windows.DataBlob{Size: uint32(len(ciphertext)), Data: &ciphertext[0]}
	optionalEntropy := windows.DataBlob{Size: uint32(len(entropyBytes)), Data: &entropyBytes[0]}
	var output windows.DataBlob
	if err := windows.CryptUnprotectData(&input, nil, &optionalEntropy, 0, nil, 0, &output); err != nil {
		return "", err
	}
	defer windows.LocalFree(windows.Handle(uintptr(unsafe.Pointer(output.Data))))
	plain := unsafe.Slice(output.Data, int(output.Size))
	return string(append([]byte(nil), plain...)), nil
}

func readTrimmedText(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	return strings.TrimSpace(string(data)), nil
}
