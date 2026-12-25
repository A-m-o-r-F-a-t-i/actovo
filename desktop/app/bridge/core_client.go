package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	state  RuntimeState
	client *http.Client
}

/**
 * NewCoreClient 创建对接本机 Core 的轻量 HTTP 客户端。
 * 参数 state：运行时连接信息。
 * 返回值：可复用的 CoreClient 实例。
 */
func NewCoreClient(state RuntimeState) *CoreClient {
	return &CoreClient{
		state: state,
		client: &http.Client{
			Timeout: 8 * time.Second,
		},
	}
}

func (c *CoreClient) bearerToken() string {
	if env := strings.TrimSpace(os.Getenv("ACTOVO_AUTH_TOKEN")); env != "" {
		return env
	}
	for _, name := range []string{"auth-token", "auth.token"} {
		if raw, err := os.ReadFile(filepath.Join(c.state.RuntimeRoot, name)); err == nil {
			if token := strings.TrimSpace(string(raw)); token != "" {
				return token
			}
		}
	}
	return ""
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

	resp := c.Request(reqCtx, http.MethodGet, "/internal/runtime/status", "")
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

	var reader io.Reader
	if bodyJSON != "" {
		reader = bytes.NewBufferString(bodyJSON)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.state.LocalOrigin+path, reader)
	if err != nil {
		return CoreResponse{OK: false, Error: err.Error()}
	}
	if bodyJSON != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token := c.bearerToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.client.Do(req)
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
