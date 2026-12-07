package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (c *Config) Normalize() error {
	return c.normalize(true)
}

func (c *Config) normalize(prepare bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve user home for AgentDock directories: %w", err)
	}
	if strings.TrimSpace(home) == "" {
		return errors.New("resolve user home for AgentDock directories: home directory is empty")
	}
	if c.AgentDockHome == "" {
		c.AgentDockHome = filepath.Join(home, ".actovo")
	}
	if c.AgentDockDefaultDir == "" {
		c.AgentDockDefaultDir = filepath.Join(home, "ACTOVO")
	}
	paths := []struct {
		label    string
		value    *string
		private  bool
		optional bool
		prepare  bool
	}{
		{label: "AgentDockHome", value: &c.AgentDockHome, private: true, prepare: true},
		{label: "AgentDockDefaultDir", value: &c.AgentDockDefaultDir, prepare: true},
		{label: "AgentDockLegacyDefaultDir", value: &c.AgentDockLegacyDefaultDir, optional: true},
		{label: "AgentDockArtifactRoot", value: &c.AgentDockArtifactRoot, optional: true, prepare: true},
		{label: "AgentDockScratchRoot", value: &c.AgentDockScratchRoot, private: true, optional: true, prepare: true},
		{label: "AgentDockCacheRoot", value: &c.AgentDockCacheRoot, private: true, optional: true, prepare: true},
	}
	for _, path := range paths {
		raw := strings.TrimSpace(*path.value)
		if raw == "" && path.optional {
			continue
		}
		cleaned := filepath.Clean(raw)
		if !filepath.IsAbs(cleaned) {
			return fmt.Errorf("%s must resolve to an absolute path: %s", path.label, cleaned)
		}
		if path.prepare && prepare {
			if err := prepareDirectory(cleaned, path.private); err != nil {
				return fmt.Errorf("prepare %s %s: %w", path.label, cleaned, err)
			}
		}
		*path.value = cleaned
	}
	c.InstructionsFile = strings.TrimSpace(c.InstructionsFile)
	if c.InstructionsFile != "" {
		c.InstructionsFile = filepath.Clean(c.InstructionsFile)
		instructions, err := ReadInstructionsFile(c.InstructionsFile)
		if err != nil {
			return err
		}
		c.Instructions = instructions
	}
	if err := validateEnvironmentMapping(c.CommandEnvFromEnv); err != nil {
		return fmt.Errorf("ACTOVO_COMMAND_ENV_FROM_ENV_JSON: %w", err)
	}
	c.WindowsCommandShell, err = NormalizeWindowsCommandShell(c.WindowsCommandShell)
	if err != nil {
		return fmt.Errorf("ACTOVO_WINDOWS_COMMAND_SHELL: %w", err)
	}
	if err := c.normalizeACP(); err != nil {
		return err
	}
	c.Host = strings.TrimSpace(c.Host)
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	c.OAuthServerURL = strings.TrimSpace(c.OAuthServerURL)
	if c.OAuthAccessTokenNeverExpires {
		c.OAuthAccessTokenTTLSeconds = 0
	} else if c.OAuthAccessTokenTTLSeconds == 0 {
		c.OAuthAccessTokenTTLSeconds = defaultOAuthAccessTokenTTLSeconds
	}
	if !c.OAuthAccessTokenNeverExpires && (c.OAuthAccessTokenTTLSeconds < int64(time.Minute/time.Second) || c.OAuthAccessTokenTTLSeconds > maxOAuthAccessTokenTTLSeconds) {
		return fmt.Errorf(
			"ACTOVO_OAUTH_ACCESS_TOKEN_TTL must be between 1m and 999999d: %ds",
			c.OAuthAccessTokenTTLSeconds,
		)
	}
	if c.Port == 0 {
		c.Port = 8765
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535: %d", c.Port)
	}
	c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel))
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.LogLevel == "warning" {
		c.LogLevel = "warn"
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("unsupported log level %q; expected debug, info, warn, or error", c.LogLevel)
	}
	networks := make([]string, 0, len(c.TrustedProxyCIDRs))
	seenNetworks := map[string]struct{}{}
	for _, raw := range c.TrustedProxyCIDRs {
		_, network, err := net.ParseCIDR(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("ACTOVO_TRUSTED_PROXY_CIDRS contains invalid CIDR %q: %w", raw, err)
		}
		canonical := network.String()
		if _, exists := seenNetworks[canonical]; exists {
			continue
		}
		seenNetworks[canonical] = struct{}{}
		networks = append(networks, canonical)
	}
	c.TrustedProxyCIDRs = networks
	return nil
}
