package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var publicPathPrefix = regexp.MustCompile(`^/[a-zA-Z0-9][a-zA-Z0-9_-]{0,31}$`)

func (c Config) AuthRequired() bool {
	return c.AuthToken != "" || c.OAuthEnabled
}

func (c Config) ValidateAuth() error {
	// stdio 不开放网络监听；HTTP 模式只允许回环地址在无认证下启动。
	// AgentDock 暴露命令和文件写入能力，非回环无认证不是可接受的默认配置。
	if !c.Stdio && !c.AuthRequired() && !isLoopbackBindHost(c.Host) {
		return fmt.Errorf("non-loopback host %q requires ACTOVO_AUTH_TOKEN or OAuth", c.Host)
	}
	if !c.OAuthEnabled {
		return nil
	}
	missing := []string{}
	if c.OAuthServerURL == "" {
		missing = append(missing, "ACTOVO_SERVER_URL")
	}
	if os.Getenv("ACTOVO_OAUTH_PASSWORD") == "" {
		missing = append(missing, "ACTOVO_OAUTH_PASSWORD")
	}
	if os.Getenv("ACTOVO_OAUTH_TOKEN_SECRET") == "" {
		missing = append(missing, "ACTOVO_OAUTH_TOKEN_SECRET")
	}
	if len(missing) > 0 {
		return fmt.Errorf("OAuth enabled by ACTOVO_OAUTH_ENABLED but missing required environment variable(s): %s", strings.Join(missing, ", "))
	}
	password := os.Getenv("ACTOVO_OAUTH_PASSWORD")
	if len([]rune(password)) < 12 {
		return errors.New("ACTOVO_OAUTH_PASSWORD must contain at least 12 characters")
	}
	tokenSecret := os.Getenv("ACTOVO_OAUTH_TOKEN_SECRET")
	if len(tokenSecret) < 32 {
		return errors.New("ACTOVO_OAUTH_TOKEN_SECRET must contain at least 32 bytes")
	}
	serverURL, err := url.Parse(strings.TrimSpace(c.OAuthServerURL))
	if err != nil || serverURL.Scheme == "" || serverURL.Host == "" {
		return fmt.Errorf("ACTOVO_SERVER_URL must be an absolute HTTP(S) URL: %q", c.OAuthServerURL)
	}
	if serverURL.User != nil || serverURL.RawQuery != "" || serverURL.Fragment != "" {
		return fmt.Errorf("ACTOVO_SERVER_URL must not contain user info, a query, or a fragment: %q", c.OAuthServerURL)
	}
	prefix := strings.TrimSuffix(serverURL.Path, "/")
	if prefix != "" {
		if serverURL.RawPath != "" || !publicPathPrefix.MatchString(prefix) || serverURL.Scheme != "https" {
			return fmt.Errorf("ACTOVO_SERVER_URL requires HTTPS and a single unescaped path prefix: %q", c.OAuthServerURL)
		}
		switch strings.ToLower(prefix) {
		case "/mcp", "/oauth", "/context", "/healthz", "/register", "/artifacts", "/preview", "/api", "/internal":
			return fmt.Errorf("ACTOVO_SERVER_URL uses a reserved route prefix %q", prefix)
		}
		if c.AdminPort == 0 || c.AdminPort == c.Port {
			return errors.New("a public URL path prefix requires a separate local administration port")
		}
	}
	if serverURL.Scheme == "https" {
		if !isLoopbackBindHost(serverURL.Hostname()) && (c.AdminPort <= 0 || c.AdminPort == c.Port) {
			return errors.New("public OAuth requires a separate local administration port")
		}
		return nil
	}
	if serverURL.Scheme != "http" {
		return fmt.Errorf("ACTOVO_SERVER_URL must use https, or http for a loopback host: %q", c.OAuthServerURL)
	}
	hostname := strings.ToLower(serverURL.Hostname())
	if hostname != "localhost" {
		ip := net.ParseIP(hostname)
		if ip == nil || !ip.IsLoopback() {
			return fmt.Errorf("ACTOVO_SERVER_URL must use https for non-loopback hosts: %q", c.OAuthServerURL)
		}
	}
	return nil
}

func isLoopbackBindHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(strings.TrimSpace(host), "[]"))
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func getenvOAuthAccessTokenTTL(key string, fallback int64) (seconds int64, never bool, err error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, false, nil
	}
	seconds, never, err = parseOAuthAccessTokenTTL(value)
	if err != nil {
		return 0, false, fmt.Errorf("parse %s as duration: %w", key, err)
	}
	return seconds, never, nil
}

// ValidateOAuthAccessTokenTTL validates an explicit access-token lifetime using
// the same syntax and bounds as ACTOVO_OAUTH_ACCESS_TOKEN_TTL.
func ValidateOAuthAccessTokenTTL(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return errors.New("value is empty")
	}
	seconds, never, err := parseOAuthAccessTokenTTL(value)
	if err != nil {
		return err
	}
	if !never && (seconds < int64(time.Minute/time.Second) || seconds > maxOAuthAccessTokenTTLSeconds) {
		return fmt.Errorf("value must be between 1m and 999999d: %ds", seconds)
	}
	return nil
}

func parseOAuthAccessTokenTTL(value string) (seconds int64, never bool, err error) {
	value = strings.TrimSpace(value)
	if strings.EqualFold(value, "never") {
		return 0, true, nil
	}
	if strings.HasSuffix(strings.ToLower(value), "d") {
		days, err := strconv.ParseInt(strings.TrimSpace(value[:len(value)-1]), 10, 64)
		if err != nil || days <= 0 || days > maxOAuthAccessTokenTTLSeconds/(24*60*60) {
			return 0, false, fmt.Errorf("invalid day count %q", value)
		}
		return days * 24 * 60 * 60, false, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, false, err
	}
	if parsed%time.Second != 0 {
		return 0, false, errors.New("value must use whole seconds")
	}
	return int64(parsed / time.Second), false, nil
}
