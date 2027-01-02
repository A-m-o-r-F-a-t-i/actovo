package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CoreResponse 封装对本机 ACTOVO Core HTTP 接口的统一响应。
type CoreResponse struct {
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	Body   string `json:"body"`
	Error  string `json:"error,omitempty"`
}

// EnableReadOnly 通过本机管理面执行急停，并确认 Core 已切换到只读模式。
func (c *CoreClient) EnableReadOnly(ctx context.Context) error {
	response := c.Request(ctx, http.MethodPost, "/api/v1/runtime/read-only", `{"read_only":true}`)
	var state struct {
		ReadOnly bool `json:"read_only"`
	}
	if !response.OK || json.Unmarshal([]byte(response.Body), &state) != nil || !state.ReadOnly {
		return errors.New("Core 未确认全局只读状态")
	}
	return nil
}

// HealthSnapshot 描述本机 Core 当前可达性与基础状态。
type HealthSnapshot struct {
	Reachable bool   `json:"reachable"`
	Status    string `json:"status"`
	Version   string `json:"version"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// CoreClient 负责向本机 ACTOVO Core 发起带超时保护的 HTTP 请求。
type CoreClient struct {
	state      RuntimeState
	client     *http.Client
	longClient *http.Client
}

/**
 * NewCoreClient 创建对接本机 Core 的轻量 HTTP 客户端。
 * 参数 state：运行时连接信息。
 * 返回值：可复用的 CoreClient 实例。
 */
func NewCoreClient(state RuntimeState) *CoreClient {
	noRedirect := func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &CoreClient{
		state: state,
		client: &http.Client{
			Timeout:       8 * time.Second,
			CheckRedirect: noRedirect,
		},
		// 扩展市场拉取、Git 克隆、压缩包安装与首次连接 MCP 耗时较长，独立放宽至 120s。
		longClient: &http.Client{
			Timeout:       120 * time.Second,
			CheckRedirect: noRedirect,
		},
	}
}

func (c *CoreClient) bearerToken() string {
	if env := strings.TrimSpace(os.Getenv("ACTOVO_AUTH_TOKEN")); env != "" {
		return env
	}
	if token := readCoreHomeBearerToken(c.state.CoreHome, c.state.ConfigPath); token != "" {
		return token
	}
	return readPlatformBearerToken(c.state.RuntimeRoot)
}

func readCoreHomeBearerToken(coreHome, configPath string) string {
	tokenRel := filepath.Join("credentials", "mcp-bearer")
	if strings.TrimSpace(configPath) != "" {
		if raw, err := os.ReadFile(configPath); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimSpace(line)
				if !strings.HasPrefix(trimmed, "auth_token_file") {
					continue
				}
				key, value, ok := strings.Cut(trimmed, "=")
				if !ok || strings.TrimSpace(key) != "auth_token_file" {
					continue
				}
				value = strings.TrimSpace(value)
				value = strings.Trim(value, `"'`)
				if value != "" {
					tokenRel = value
				}
				break
			}
		}
	}
	tokenPath := tokenRel
	if !filepath.IsAbs(tokenPath) {
		if strings.TrimSpace(coreHome) == "" {
			return ""
		}
		tokenPath = filepath.Join(coreHome, tokenPath)
	}
	raw, err := os.ReadFile(tokenPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

/**
 * CheckHealth 探测本机 Core 健康状态并返回耗时与版本号。
 * 参数 ctx：请求取消上下文。
 * 返回值：健康快照。
 */
func (c *CoreClient) CheckHealth(ctx context.Context) HealthSnapshot {
	start := time.Now()
	reqCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	resp := c.Request(reqCtx, http.MethodGet, "/healthz", "")
	latency := time.Since(start).Milliseconds()
	if resp.Error != "" {
		return HealthSnapshot{
			Reachable: false,
			Status:    "offline",
			Version:   c.state.Version,
			LatencyMs: latency,
			Error:     resp.Error,
		}
	}
	if resp.Status == http.StatusUnauthorized {
		// 收到 401 说明 Core 正在运行且鉴权正常生效。
		return HealthSnapshot{
			Reachable: true,
			Status:    "running",
			Version:   c.state.Version,
			LatencyMs: latency,
		}
	}
	if resp.Status >= 200 && resp.Status < 300 {
		var parsed struct {
			Version string `json:"version"`
		}
		_ = json.Unmarshal([]byte(resp.Body), &parsed)
		ver := parsed.Version
		if ver == "" {
			ver = c.state.Version
		}
		return HealthSnapshot{
			Reachable: true,
			Status:    "running",
			Version:   ver,
			LatencyMs: latency,
		}
	}
	return HealthSnapshot{
		Reachable: true,
		Status:    "degraded",
		Version:   c.state.Version,
		LatencyMs: latency,
		Error:     "HTTP " + itoa(resp.Status),
	}
}

/**
 * Request 透传 HTTP 请求至本机 Core，自动限制路径前缀避免 SSRF。
 * 参数 ctx：取消上下文。
 * 参数 method：HTTP 方法（GET/POST/PUT/DELETE）。
 * 参数 path：必须以 / 开头的相对路径。
 * 参数 bodyJSON：可选 JSON 请求体。
 * 返回值：统一响应结构。
 */
func (c *CoreClient) Request(ctx context.Context, method, path, bodyJSON string) CoreResponse {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return CoreResponse{OK: false, Error: "invalid_path"}
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
	default:
		return CoreResponse{OK: false, Error: "invalid_method"}
	}

	send := func(origin string) (*http.Response, error) {
		var reader io.Reader
		if bodyJSON != "" {
			reader = bytes.NewBufferString(bodyJSON)
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+path, reader)
		if err != nil {
			return nil, err
		}
		if bodyJSON != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token := c.bearerToken(); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		httpClient := c.client
		cleanPath := strings.TrimSuffix(path, "/")
		if strings.EqualFold(method, http.MethodPost) &&
			(cleanPath == "/internal/runtime/plugins" || cleanPath == "/internal/runtime/skills" || cleanPath == "/internal/runtime/mcp") &&
			c.longClient != nil {
			httpClient = c.longClient
		}
		return httpClient.Do(req)
	}
	origin := c.state.LocalOrigin
	if c.state.AdminPort > 0 && c.state.AdminPort != c.state.ListenPort &&
		(strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/internal/runtime/") || strings.HasPrefix(path, "/v1/")) {
		origin = "http://127.0.0.1:" + itoa(c.state.AdminPort)
	}
	resp, err := send(origin)
	var networkError *net.OpError
	// 兼容没有独立管理监听器的旧安装。仅在连接尚未建立时回退，避免重复提交写请求。
	if origin != c.state.LocalOrigin && errors.As(err, &networkError) && networkError.Op == "dial" {
		resp, err = send(c.state.LocalOrigin)
	}
	if err != nil {
		return CoreResponse{OK: false, Error: err.Error()}
	}
	defer resp.Body.Close()

	// 限制单次响应读取上限，防止异常大输出占满桌面进程内存。
	const maxBodyBytes = 4 * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return CoreResponse{OK: false, Status: resp.StatusCode, Error: err.Error()}
	}
	return CoreResponse{
		OK:     resp.StatusCode >= 200 && resp.StatusCode < 300,
		Status: resp.StatusCode,
		Body:   string(data),
	}
}
