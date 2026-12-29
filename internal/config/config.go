package config

import (
	"time"
)

const (
	ProtocolVersion    = "2026-08-11"
	ServerName         = "actovo"
	DefaultServiceName = "actovo"
	PathModel          = "host"
	RecallTimeoutMS    = 30000

	defaultOAuthAccessTokenTTLSeconds = int64(time.Hour / time.Second)
	maxOAuthAccessTokenTTLSeconds     = int64(999999 * 24 * 60 * 60)
)

type Config struct {
	SettingsFile                    string
	AllowElevated                   bool
	SystemProtection                SystemProtection
	PeerMonitor                     PeerMonitorSettings
	Recall                          RecallSettings
	Interconnect                    InterconnectSettings
	ContextTimeoutMS                int
	AgentDockHome                   string
	AgentDockDefaultDir             string
	AgentDockLegacyDefaultDir       string
	AgentDockArtifactRoot           string
	AgentDockScratchRoot            string
	AgentDockCacheRoot              string
	CommandEnvFromEnv               map[string]string
	WindowsCommandShell             string
	BrowserExecutable               string
	Host                            string
	Port                            int
	AdminPort                       int
	AuthToken                       string
	OAuthEnabled                    bool
	OAuthServerURL                  string
	OAuthAccessTokenTTLSeconds      int64
	OAuthAccessTokenNeverExpires    bool
	OAuthAllowedRedirectHosts       []string
	OAuthAllowStaticPasswordConsent bool
	LogLevel                        string
	MCPAppsEnabled                  bool
	ACPEnabled                      bool
	ACPProfiles                     []ACPProfile
	ACPDefaultProfile               string
	ACPMaxPrompts                   int
	ACPInteractionMS                int
	Stdio                           bool
	TrustedProxyCIDRs               []string
	TrustedHosts                    []string
	InstructionsFile                string
	Instructions                    string
	AgentsAutoLoadDisabled          bool
}

// ACPProfile 表示一个可独立运行、独立持久化会话的 ACP 实例。
// 内置类型使用固定 ID（codex/claude/grok）保持单实例；custom 使用自定义 ID 支持多个实例。
type ACPProfile struct {
	ID          string            `json:"id" toml:"id"`
	DisplayName string            `json:"display_name,omitempty" toml:"display_name,omitempty"`
	Kind        string            `json:"kind" toml:"kind"`
	Command     string            `json:"command" toml:"command"`
	Args        []string          `json:"args,omitempty" toml:"args,omitempty"`
	EnvFromEnv  map[string]string `json:"env_from_env,omitempty" toml:"env_from_env,omitempty"`
	Enabled     bool              `json:"enabled" toml:"enabled"`
}

// ContextBudget bounds preparation of read-only bootstrap contexts only. It
// does not shorten command, browser, adapter or dynamic MCP business timeouts.
func (c Config) ContextBudget() time.Duration {
	if c.ContextTimeoutMS <= 0 {
		return 5 * time.Second
	}
	return time.Duration(c.ContextTimeoutMS) * time.Millisecond
}
