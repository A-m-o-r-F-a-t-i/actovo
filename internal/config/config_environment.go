package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func FromEnv() (Config, error) {
	contextTimeoutMS, err := getenvInt("ACTOVO_CONTEXT_TIMEOUT_MS", 5000)
	if err != nil {
		return Config{}, err
	}
	if contextTimeoutMS < 100 || contextTimeoutMS > 30000 {
		return Config{}, fmt.Errorf("ACTOVO_CONTEXT_TIMEOUT_MS must be between 100 and 30000")
	}

	agentsAutoLoad, err := getenvBool("ACTOVO_AGENTS_AUTOLOAD", true)
	if err != nil {
		return Config{}, err
	}
	port, err := getenvInt("ACTOVO_PORT", 8765)
	if err != nil {
		return Config{}, err
	}
	adminPort, err := RuntimeAdminPort(port)
	if err != nil {
		return Config{}, err
	}
	oauthEnabled, err := getenvBool("ACTOVO_OAUTH_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	oauthAllowStaticPasswordConsent, err := getenvBool("ACTOVO_OAUTH_ALLOW_STATIC_PASSWORD_CONSENT", false)
	if err != nil {
		return Config{}, err
	}
	oauthAccessTokenTTLSeconds, oauthAccessTokenNeverExpires, err := getenvOAuthAccessTokenTTL("ACTOVO_OAUTH_ACCESS_TOKEN_TTL", defaultOAuthAccessTokenTTLSeconds)
	if err != nil {
		return Config{}, err
	}
	stdio, err := getenvBool("ACTOVO_STDIO", false)
	if err != nil {
		return Config{}, err
	}
	mcpAppsEnabled, err := getenvBool("ACTOVO_MCP_APPS_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	commandEnvFromEnv, err := getenvStringMapJSON("ACTOVO_COMMAND_ENV_FROM_ENV_JSON")
	if err != nil {
		return Config{}, err
	}
	windowsCommandShell, err := NormalizeWindowsCommandShell(os.Getenv("ACTOVO_WINDOWS_COMMAND_SHELL"))
	if err != nil {
		return Config{}, fmt.Errorf("ACTOVO_WINDOWS_COMMAND_SHELL: %w", err)
	}
	acpEnabled, err := getenvBool("ACTOVO_ACP_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	var acpProfiles []ACPProfile
	acpDefaultProfile := ""
	acpMaxPrompts := 2
	acpInteractionMS := 300000
	if acpEnabled {
		profilesJSON := strings.TrimSpace(os.Getenv("ACTOVO_ACP_PROFILES_JSON"))
		if profilesJSON != "" {
			if err := json.Unmarshal([]byte(profilesJSON), &acpProfiles); err != nil {
				return Config{}, fmt.Errorf("ACTOVO_ACP_PROFILES_JSON: %w", err)
			}
			acpDefaultProfile = strings.TrimSpace(os.Getenv("ACTOVO_ACP_DEFAULT_PROFILE"))
		} else {
			// 旧单 ACP 环境变量只在配置入口存在：读取后立即转换成 Profile。
			// 旧 custom 保持 ID=custom，因此原 session store identity 不变。
			legacyProfile, legacyErr := legacyACPProfileFromEnv()
			if legacyErr != nil {
				return Config{}, legacyErr
			}
			acpProfiles = []ACPProfile{legacyProfile}
			acpDefaultProfile = legacyProfile.ID
		}
		acpMaxPrompts, err = getenvInt("ACTOVO_ACP_MAX_CONCURRENT_PROMPTS", acpMaxPrompts)
		if err != nil {
			return Config{}, err
		}
		acpInteractionMS, err = getenvInt("ACTOVO_ACP_INTERACTION_TIMEOUT_MS", acpInteractionMS)
		if err != nil {
			return Config{}, err
		}
	}
	return Config{
		ContextTimeoutMS:                contextTimeoutMS,
		AgentDockHome:                   strings.TrimSpace(os.Getenv("ACTOVO_HOME")),
		AgentDockDefaultDir:             strings.TrimSpace(os.Getenv("ACTOVO_DEFAULT_DIR")),
		AgentDockLegacyDefaultDir:       strings.TrimSpace(os.Getenv("ACTOVO_LEGACY_DEFAULT_DIR")),
		AgentDockArtifactRoot:           strings.TrimSpace(os.Getenv("ACTOVO_ARTIFACT_ROOT")),
		AgentDockScratchRoot:            strings.TrimSpace(os.Getenv("ACTOVO_SCRATCH_ROOT")),
		AgentDockCacheRoot:              strings.TrimSpace(os.Getenv("ACTOVO_CACHE_ROOT")),
		CommandEnvFromEnv:               commandEnvFromEnv,
		WindowsCommandShell:             windowsCommandShell,
		Host:                            getenv("ACTOVO_HOST", "127.0.0.1"),
		Port:                            port,
		AdminPort:                       adminPort,
		AuthToken:                       os.Getenv("ACTOVO_AUTH_TOKEN"),
		OAuthEnabled:                    oauthEnabled,
		OAuthServerURL:                  os.Getenv("ACTOVO_SERVER_URL"),
		OAuthAccessTokenTTLSeconds:      oauthAccessTokenTTLSeconds,
		OAuthAccessTokenNeverExpires:    oauthAccessTokenNeverExpires,
		OAuthAllowedRedirectHosts:       splitCommaSeparated(os.Getenv("ACTOVO_OAUTH_ALLOWED_REDIRECT_HOSTS")),
		OAuthAllowStaticPasswordConsent: oauthAllowStaticPasswordConsent,
		LogLevel:                        getenv("ACTOVO_LOG_LEVEL", "info"),
		MCPAppsEnabled:                  mcpAppsEnabled,
		ACPEnabled:                      acpEnabled,
		ACPProfiles:                     acpProfiles,
		ACPDefaultProfile:               acpDefaultProfile,
		ACPMaxPrompts:                   acpMaxPrompts,
		ACPInteractionMS:                acpInteractionMS,
		Stdio:                           stdio,
		TrustedProxyCIDRs:               splitCommaSeparated(os.Getenv("ACTOVO_TRUSTED_PROXY_CIDRS")),
		TrustedHosts:                    splitCommaSeparated(os.Getenv("ACTOVO_TRUSTED_HOSTS")),
		InstructionsFile:                strings.TrimSpace(os.Getenv("ACTOVO_INSTRUCTIONS_FILE")),
		AgentsAutoLoadDisabled:          !agentsAutoLoad,
	}, nil
}

// RuntimeAdminPort 解析 Core 与桌面控制入口共用的本机管理端口。
func RuntimeAdminPort(port int) (int, error) {
	defaultPort := 8766
	if port == defaultPort {
		defaultPort++
	}
	adminPort, err := getenvInt("ACTOVO_ADMIN_PORT", defaultPort)
	if err != nil {
		return 0, err
	}
	if adminPort < 0 || adminPort > 65535 {
		return 0, fmt.Errorf("ACTOVO_ADMIN_PORT must be between 0 and 65535")
	}
	return adminPort, nil
}

func splitCommaSeparated(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if cleaned := strings.TrimSpace(part); cleaned != "" {
			result = append(result, cleaned)
		}
	}
	return result
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func getenvInt(key string, fallback int) (int, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s as integer: %w", key, err)
	}
	return parsed, nil
}

func getenvBool(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("parse %s as boolean: %w", key, err)
	}
	return parsed, nil
}

func getenvStringSliceJSON(key string) ([]string, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return nil, nil
	}
	var result []string
	if err := json.Unmarshal([]byte(value), &result); err != nil {
		return nil, fmt.Errorf("parse %s as JSON string array: %w", key, err)
	}
	if err := validateACPArguments(result); err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return result, nil
}
