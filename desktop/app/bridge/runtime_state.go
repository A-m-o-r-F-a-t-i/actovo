// Package bridge 提供 ACTOVO 跨平台桌面端与本机 Core 及本地 UI 偏好之间的通信层。
package bridge

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// DefaultListenPort 为 ACTOVO Core 默认对外 MCP 监听端口。
const DefaultListenPort = 8765

// DefaultAdminPort 为 ACTOVO Core 默认仅回环管理端口。
const DefaultAdminPort = 8766

// RuntimeManifest 对应 runtime.json 中桌面端所需的最小字段。
type RuntimeManifest struct {
	Host          string `json:"host"`
	Port          int    `json:"port"`
	AdminPort     int    `json:"admin_port"`
	ListenPort    int    `json:"listen_port"`
	LocalMCPURL   string `json:"local_mcp_url"`
	AgentDockHome string `json:"agentdock_home"`
	InstallRoot   string `json:"install_root"`
	Version       string `json:"version"`
}

// RuntimeState 描述当前发现的本机 ACTOVO 运行时路径与连接地址。
type RuntimeState struct {
	RuntimeRoot string `json:"runtime_root"`
	CoreHome    string `json:"core_home"`
	ConfigPath  string `json:"config_path"`
	ListenPort  int    `json:"listen_port"`
	AdminPort   int    `json:"admin_port"`
	LocalOrigin string `json:"local_origin"`
	LocalMCPURL string `json:"local_mcp_url"`
	Version     string `json:"version"`
	Platform    string `json:"platform"`
	Arch        string `json:"arch"`
}

/**
 * ResolveRuntimeRoot 按环境变量、可执行文件邻近目录与系统应用数据目录的顺序定位运行时根目录。
 * 返回值：规范化后的运行时目录路径。
 */
func ResolveRuntimeRoot() string {
	if env := strings.TrimSpace(os.Getenv("ACTOVO_RUNTIME_DIR")); env != "" {
		return env
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for range 3 {
			if fileExists(filepath.Join(dir, "runtime.json")) {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return defaultRuntimeRoot()
}

func defaultRuntimeRoot() string {
	switch runtime.GOOS {
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "ACTOVO")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "ACTOVO")
		}
	default:
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "actovo")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".local", "share", "actovo")
		}
	}
	return "."
}

/**
 * ResolveCoreHome 定位 ACTOVO Core 状态目录（默认 ~/.actovo）。
 * 返回值：Core 状态根目录路径。
 */
func ResolveCoreHome() string {
	if env := strings.TrimSpace(os.Getenv("ACTOVO_HOME")); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".actovo")
	}
	return ".actovo"
}

/**
 * DiscoverRuntimeState 读取本机 runtime.json 并构建运行时快照。
 * 返回值：当前平台、监听地址与配置路径信息。
 */
func DiscoverRuntimeState() RuntimeState {
	const defaultVersion = "0.0.5"
	root := ResolveRuntimeRoot()
	coreHome := ResolveCoreHome()
	manifest := RuntimeManifest{Host: "127.0.0.1", Port: DefaultListenPort, Version: defaultVersion}

	if raw, err := os.ReadFile(filepath.Join(root, "runtime.json")); err == nil {
		_ = json.Unmarshal(raw, &manifest)
	}
	port := manifest.Port
	if port < 1 || port > 65535 {
		port = manifest.ListenPort
	}
	if port < 1 || port > 65535 {
		port = DefaultListenPort
	}
	host := strings.TrimSpace(manifest.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	if strings.TrimSpace(manifest.AgentDockHome) != "" {
		coreHome = strings.TrimSpace(manifest.AgentDockHome)
	}
	if strings.TrimSpace(manifest.Version) == "" {
		manifest.Version = defaultVersion
	}

	adminPort := manifest.AdminPort
	if raw := os.Getenv("ACTOVO_ADMIN_PORT"); raw != "" {
		if configured, err := strconv.Atoi(raw); err == nil && configured >= 0 && configured <= 65535 {
			adminPort = configured
			if adminPort == 0 {
				adminPort = port
			}
		}
	}
	if adminPort < 1 || adminPort > 65535 {
		if port > 0 && port < 65535 {
			adminPort = port + 1
		} else {
			adminPort = DefaultAdminPort
		}
		if adminPort == port {
			adminPort++
		}
	}
	origin := "http://" + net.JoinHostPort(strings.Trim(host, "[]"), itoa(port))
	mcpURL := strings.TrimSpace(manifest.LocalMCPURL)
	if mcpURL == "" {
		mcpURL = origin + "/mcp"
	}
	return RuntimeState{
		RuntimeRoot: root,
		CoreHome:    coreHome,
		ConfigPath:  filepath.Join(coreHome, "config.toml"),
		ListenPort:  port,
		AdminPort:   adminPort,
		LocalOrigin: origin,
		LocalMCPURL: mcpURL,
		Version:     manifest.Version,
		Platform:    runtime.GOOS,
		Arch:        runtime.GOARCH,
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
