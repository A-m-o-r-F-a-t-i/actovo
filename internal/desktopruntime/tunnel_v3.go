package desktopruntime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// TunnelProviderConfig 支持 cloudflared、tailscale_funnel、frp、ssh_reverse 与 secure_relay。
type TunnelProviderConfig struct {
	Provider      string `json:"provider"` // cloudflared | tailscale_funnel | frp | ssh_reverse | secure_relay
	LocalPort     int    `json:"local_port"`
	PublicBaseURL string `json:"public_base_url,omitempty"`
	PathPrefix    string `json:"path_prefix,omitempty"` // 多主机 FRP 路径前缀，如 /win、/mac、/nas
	ServerAddr    string `json:"server_addr,omitempty"`
	ServerPort    int    `json:"server_port,omitempty"`
	AuthToken     string `json:"auth_token,omitempty"`
}

// FunnelVerificationResult 描述从旧 WPF FunnelVerificationService 迁入的公网可达性自检结果。
type FunnelVerificationResult struct {
	URL        string `json:"url"`
	Reachable  bool   `json:"reachable"`
	StatusCode int    `json:"status_code"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

// VerifyPublicEndpoint 检查公网隧道 /healthz 可达性与往返延迟。
func VerifyPublicEndpoint(ctx context.Context, publicBaseURL string) FunnelVerificationResult {
	base := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	if base == "" {
		return FunnelVerificationResult{Error: "public URL is empty"}
	}
	target := base + "/healthz"
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return FunnelVerificationResult{URL: target, Error: err.Error()}
	}
	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(req)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return FunnelVerificationResult{URL: target, LatencyMs: latency, Error: err.Error()}
	}
	defer resp.Body.Close()
	return FunnelVerificationResult{
		URL:        target,
		Reachable:  resp.StatusCode >= 200 && resp.StatusCode < 400,
		StatusCode: resp.StatusCode,
		LatencyMs:  latency,
	}
}

// RenderFRPCConfig 生成支持路径前缀的多主机 frpc TOML 配置（如 /win、/mac、/nas）。
func RenderFRPCConfig(cfg TunnelProviderConfig, proxyName string) (string, error) {
	if strings.TrimSpace(cfg.ServerAddr) == "" || cfg.ServerPort <= 0 || cfg.ServerPort > 65535 || cfg.LocalPort <= 0 || cfg.LocalPort > 65535 {
		return "", errors.New("frp requires server_addr, server_port, and local_port")
	}
	if strings.TrimSpace(proxyName) == "" {
		proxyName = "actovo-mcp"
	}
	prefix := strings.TrimSpace(cfg.PathPrefix)
	if prefix != "" && !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	var domain string
	if cfg.PublicBaseURL != "" {
		publicURL, err := url.Parse(cfg.PublicBaseURL)
		if err != nil || publicURL.Scheme != "https" || publicURL.Hostname() == "" || publicURL.User != nil ||
			publicURL.RawQuery != "" || publicURL.Fragment != "" || strings.TrimSuffix(publicURL.Path, "/") != prefix {
			return "", errors.New("frp requires a public HTTPS URL matching its path prefix")
		}
		domain = publicURL.Hostname()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "serverAddr = %q\n", cfg.ServerAddr)
	fmt.Fprintf(&b, "serverPort = %d\n", cfg.ServerPort)
	if cfg.AuthToken != "" {
		fmt.Fprintf(&b, "auth.method = \"token\"\nauth.token = %q\n", cfg.AuthToken)
	}
	b.WriteString("\n[[proxies]]\n")
	fmt.Fprintf(&b, "name = %q\n", proxyName)
	b.WriteString("type = \"http\"\n")
	b.WriteString("localIP = \"127.0.0.1\"\n")
	fmt.Fprintf(&b, "localPort = %d\n", cfg.LocalPort)
	if domain != "" {
		fmt.Fprintf(&b, "customDomains = [%q]\n", domain)
	}
	if prefix != "" {
		if domain == "" {
			fmt.Fprintf(&b, "locations = [%q]\n", prefix)
		} else {
			fmt.Fprintf(&b, "locations = [%q, %q, %q]\n", prefix+"/", "/.well-known/oauth-authorization-server"+prefix, "/.well-known/oauth-protected-resource"+prefix+"/")
		}
	}
	return b.String(), nil
}

// RegisterTunnelExitCleanup 在收到 SIGINT / SIGTERM 时自动触发隧道撤回与子进程清理回调。
func RegisterTunnelExitCleanup(ctx context.Context, cleanup func()) func() {
	if cleanup == nil {
		return func() {}
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	var once sync.Once
	runOnce := func() { once.Do(cleanup) }

	go func() {
		select {
		case <-sigCh:
			runOnce()
		case <-ctx.Done():
			runOnce()
		case <-done:
		}
	}()

	return func() {
		signal.Stop(sigCh)
		select {
		case <-done:
		default:
			close(done)
		}
	}
}
