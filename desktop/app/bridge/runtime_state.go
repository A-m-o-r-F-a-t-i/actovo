// Package bridge 提供 ACTOVO 跨平台桌面端与本机 Core 及本地 UI 偏好之间的通信层。
package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultListenPort 为 ACTOVO Core 默认本机监听端口。
const DefaultListenPort = 8765

// RuntimeManifest 对应 runtime.json 中桌面端所需的最小字段。
type RuntimeManifest struct {
	ListenPort int    `json:"listen_port"`
	Version    string `json:"version"`
}

// RuntimeState 描述当前发现的本机 ACTOVO 运行时路径与连接地址。
type RuntimeState struct {
	RuntimeRoot string `json:"runtime_root"`
	CoreHome    string `json:"core_home"`
	ConfigPath  string `json:"config_path"`
	ListenPort  int    `json:"listen_port"`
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
		if fileExists(filepath.Join(dir, "runtime.json")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if fileExists(filepath.Join(parent, "runtime.json")) {
			return parent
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
	root := ResolveRuntimeRoot()
	coreHome := ResolveCoreHome()
	manifest := RuntimeManifest{ListenPort: DefaultListenPort, Version: "0.0.1"}

	if raw, err := os.ReadFile(filepath.Join(root, "runtime.json")); err == nil {
		_ = json.Unmarshal(raw, &manifest)
	}
	if manifest.ListenPort < 1 || manifest.ListenPort > 65535 {
		manifest.ListenPort = DefaultListenPort
	}
	if strings.TrimSpace(manifest.Version) == "" {
		manifest.Version = "0.0.1"
	}

	origin := "http://127.0.0.1:" + itoa(manifest.ListenPort)
	return RuntimeState{
		RuntimeRoot: root,
		CoreHome:    coreHome,
		ConfigPath:  filepath.Join(coreHome, "config.toml"),
		ListenPort:  manifest.ListenPort,
		LocalOrigin: origin,
		LocalMCPURL: origin + "/mcp",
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
