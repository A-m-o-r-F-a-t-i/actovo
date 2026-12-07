package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (c *Config) normalizeACP() error {
	if !c.ACPEnabled {
		c.ACPProfiles = nil
		c.ACPDefaultProfile = ""
		c.ACPMaxPrompts = 2
		c.ACPInteractionMS = 300000
		return nil
	}
	if c.ACPMaxPrompts == 0 {
		c.ACPMaxPrompts = 2
	}
	if c.ACPInteractionMS == 0 {
		c.ACPInteractionMS = 300000
	}
	if c.ACPMaxPrompts < 1 || c.ACPMaxPrompts > 8 {
		return fmt.Errorf("ACTOVO_ACP_MAX_CONCURRENT_PROMPTS must be between 1 and 8: %d", c.ACPMaxPrompts)
	}
	if c.ACPInteractionMS < 1000 || c.ACPInteractionMS > 3600000 {
		return fmt.Errorf("ACTOVO_ACP_INTERACTION_TIMEOUT_MS must be between 1000 and 3600000: %d", c.ACPInteractionMS)
	}
	return c.normalizeACPProfiles()
}

func (c *Config) normalizeACPProfiles() error {
	seen := make(map[string]struct{}, len(c.ACPProfiles))
	enabled := make(map[string]struct{}, len(c.ACPProfiles))
	firstEnabled := ""

	for index := range c.ACPProfiles {
		profile := &c.ACPProfiles[index]
		profile.ID = strings.TrimSpace(profile.ID)
		profile.Kind = strings.ToLower(strings.TrimSpace(profile.Kind))
		if !validACPAgentName(profile.ID) {
			return fmt.Errorf("ACTOVO_ACP_PROFILES_JSON profile id must be a 1-64 character identifier using letters, numbers, dot, underscore, or hyphen: %q", profile.ID)
		}
		if _, exists := seen[profile.ID]; exists {
			return fmt.Errorf("ACTOVO_ACP_PROFILES_JSON contains duplicate profile id %q", profile.ID)
		}
		seen[profile.ID] = struct{}{}

		switch profile.Kind {
		case "codex", "claude", "grok":
			if profile.ID != profile.Kind {
				return fmt.Errorf("built-in ACP profile %q must use id %q", profile.Kind, profile.Kind)
			}
		case "custom":
			if profile.ID == "codex" || profile.ID == "claude" || profile.ID == "grok" {
				return fmt.Errorf("custom ACP profile id %q is reserved for the built-in profile", profile.ID)
			}
		default:
			return fmt.Errorf("unsupported ACP profile kind %q", profile.Kind)
		}

		if err := validateACPArguments(profile.Args); err != nil {
			return fmt.Errorf("ACTOVO_ACP_PROFILES_JSON profile %q args: %w", profile.ID, err)
		}
		if err := validateEnvironmentMapping(profile.EnvFromEnv); err != nil {
			return fmt.Errorf("ACTOVO_ACP_PROFILES_JSON profile %q env_from_env: %w", profile.ID, err)
		}

		profile.Command = strings.TrimSpace(profile.Command)
		if profile.Command != "" {
			profile.Command = filepath.Clean(profile.Command)
			if !filepath.IsAbs(profile.Command) {
				return fmt.Errorf("ACP profile %q command must be an absolute executable path: %s", profile.ID, profile.Command)
			}
		}
		if !profile.Enabled {
			continue
		}
		if profile.Command == "" {
			return fmt.Errorf("enabled ACP profile %q requires a command", profile.ID)
		}
		// The optional agent is launched lazily. A removed executable must not
		// prevent the HTTP Core from starting; validate it at the launch boundary.
		enabled[profile.ID] = struct{}{}
		if firstEnabled == "" {
			firstEnabled = profile.ID
		}
	}

	if len(enabled) == 0 {
		return errors.New("ACTOVO_ACP_PROFILES_JSON must contain at least one enabled ACP profile")
	}
	c.ACPDefaultProfile = strings.TrimSpace(c.ACPDefaultProfile)
	if c.ACPDefaultProfile == "" {
		c.ACPDefaultProfile = firstEnabled
	}
	if _, exists := enabled[c.ACPDefaultProfile]; !exists {
		return fmt.Errorf("ACTOVO_ACP_DEFAULT_PROFILE must reference an enabled ACP profile: %q", c.ACPDefaultProfile)
	}
	return nil
}

// EffectiveACPProfiles 返回 Runtime 实际需要启动的 ACP profile。
func (c Config) EffectiveACPProfiles() []ACPProfile {
	if !c.ACPEnabled {
		return nil
	}
	profiles := make([]ACPProfile, 0, len(c.ACPProfiles))
	for _, profile := range c.ACPProfiles {
		if profile.Enabled {
			profiles = append(profiles, profile)
		}
	}
	return profiles
}

func (c Config) EffectiveACPDefaultProfile() string {
	return c.ACPDefaultProfile
}

func legacyACPProfileKind(agent string) string {
	agent = strings.ToLower(strings.TrimSpace(agent))
	switch agent {
	case "codex", "claude", "grok":
		return agent
	default:
		return "custom"
	}
}

func legacyACPProfileFromEnv() (ACPProfile, error) {
	agent := strings.TrimSpace(getenv("ACTOVO_ACP_AGENT", "claude"))
	if !validACPAgentName(agent) {
		return ACPProfile{}, fmt.Errorf("ACTOVO_ACP_AGENT must be a 1-64 character identifier using letters, numbers, dot, underscore, or hyphen: %q", agent)
	}
	args, err := getenvStringSliceJSON("ACTOVO_ACP_ARGS_JSON")
	if err != nil {
		return ACPProfile{}, err
	}
	if err := validateACPArguments(args); err != nil {
		return ACPProfile{}, fmt.Errorf("ACTOVO_ACP_ARGS_JSON: %w", err)
	}
	envFromEnv, err := getenvStringMapJSON("ACTOVO_ACP_ENV_FROM_ENV_JSON")
	if err != nil {
		return ACPProfile{}, err
	}
	if err := validateEnvironmentMapping(envFromEnv); err != nil {
		return ACPProfile{}, fmt.Errorf("ACTOVO_ACP_ENV_FROM_ENV_JSON: %w", err)
	}
	return ACPProfile{
		ID:         agent,
		Kind:       legacyACPProfileKind(agent),
		Command:    os.Getenv("ACTOVO_ACP_COMMAND"),
		Args:       args,
		EnvFromEnv: envFromEnv,
		Enabled:    true,
	}, nil
}

func validateACPArguments(arguments []string) error {
	if len(arguments) > 128 {
		return fmt.Errorf("contains %d arguments; maximum is 128", len(arguments))
	}
	totalBytes := 0
	for _, argument := range arguments {
		if strings.ContainsRune(argument, 0) {
			return errors.New("contains an argument with an invalid NUL byte")
		}
		totalBytes += len(argument)
	}
	if totalBytes > 64<<10 {
		return errors.New("argument payload exceeds 65536 bytes")
	}
	return nil
}

func validACPAgentName(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '.', char == '_', char == '-':
		default:
			return false
		}
	}
	return true
}
