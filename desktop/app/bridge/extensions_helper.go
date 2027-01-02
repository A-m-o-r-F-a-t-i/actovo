package bridge

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// ToolchainItem 描述单个本机 CLI 工具的可用性与绝对路径。
type ToolchainItem struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
}

// ToolchainStatus 汇总所有扩展与 CUA 相关本机命令行依赖的检测结果。
type ToolchainStatus struct {
	Items map[string]ToolchainItem `json:"items"`
}

// ToolchainInstallResult 描述内嵌依赖安装脚本的执行结果与最新检测状态。
type ToolchainInstallResult struct {
	Tool      string          `json:"tool"`
	Installed bool            `json:"installed"`
	Output    string          `json:"output"`
	Error     string          `json:"error,omitempty"`
	Status    ToolchainStatus `json:"status"`
}

var trackedToolchains = []string{"git", "uvx", "npx", "node", "python", "codex", "claude"}

/**
 * DetectLocalToolchains 探测本机常见 CLI 依赖的可用性与路径，
 * 并对刚安装但尚未进入进程 PATH 的工具补充常见安装目录回退。
 * 返回值：各工具的检测状态映射。
 */
func DetectLocalToolchains() ToolchainStatus {
	items := make(map[string]ToolchainItem, len(trackedToolchains))
	for _, name := range trackedToolchains {
		resolved := resolveToolchainPath(name)
		items[name] = ToolchainItem{
			Name:      name,
			Available: resolved != "",
			Path:      resolved,
		}
	}
	return ToolchainStatus{Items: items}
}

func toolchainAliases(name string) []string {
	switch name {
	case "codex":
		// 优先匹配 ACP 适配器 codex-acp，其次匹配独立 codex CLI。
		return []string{"codex-acp", "codex"}
	case "claude":
		return []string{"claude-code-acp", "claude-agent-acp", "claude"}
	default:
		return []string{name}
	}
}

func resolveToolchainPath(name string) string {
	for _, alias := range toolchainAliases(name) {
		if found, err := exec.LookPath(alias); err == nil && found != "" {
			return found
		}
	}
	for _, candidate := range fallbackToolchainPaths(name) {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func fallbackToolchainPaths(name string) []string {
	home, _ := os.UserHomeDir()
	var candidates []string
	if goruntime.GOOS == "windows" {
		switch name {
		case "uvx":
			if home != "" {
				candidates = append(candidates,
					filepath.Join(home, ".local", "bin", "uvx.exe"),
					filepath.Join(home, ".cargo", "bin", "uvx.exe"),
				)
			}
			if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
				candidates = append(candidates, filepath.Join(localAppData, "Microsoft", "WinGet", "Links", "uvx.exe"))
			}
			candidates = append(candidates, `E:\DevEnv\bin\uvx.exe`)
		case "npx":
			candidates = append(candidates,
				`C:\Program Files\nodejs\npx.cmd`,
				`E:\DevEnv\nodejs\npx.cmd`,
			)
		case "node":
			candidates = append(candidates,
				`C:\Program Files\nodejs\node.exe`,
				`E:\DevEnv\nodejs\node.exe`,
			)
		case "python":
			candidates = append(candidates, `E:\DevEnv\Python\python.exe`)
		case "codex":
			if home != "" {
				candidates = append(candidates,
					filepath.Join(home, "npm-global", "codex-acp.cmd"),
					filepath.Join(home, "npm-global", "bin", "codex-acp.cmd"),
					filepath.Join(home, "npm-global", "codex.cmd"),
					filepath.Join(home, ".codex", ".sandbox-bin", "codex.exe"),
					filepath.Join(home, ".codex", "plugins", ".plugin-appserver", "codex.exe"),
				)
			}
			if appData := os.Getenv("APPDATA"); appData != "" {
				candidates = append(candidates,
					filepath.Join(appData, "npm", "codex-acp.cmd"),
					filepath.Join(appData, "npm", "codex.cmd"),
				)
			}
			if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
				candidates = append(candidates,
					filepath.Join(localAppData, "pnpm", "bin", "codex-acp.cmd"),
					filepath.Join(localAppData, "pnpm", "bin", "codex.cmd"),
				)
			}
			candidates = append(candidates,
				`C:\Program Files\nodejs\codex-acp.cmd`,
				`C:\Program Files\nodejs\codex.cmd`,
			)
		case "claude":
			if home != "" {
				candidates = append(candidates,
					filepath.Join(home, "npm-global", "claude-code-acp.cmd"),
					filepath.Join(home, "npm-global", "claude.cmd"),
					filepath.Join(home, ".local", "bin", "claude.exe"),
				)
			}
			if appData := os.Getenv("APPDATA"); appData != "" {
				candidates = append(candidates,
					filepath.Join(appData, "npm", "claude-code-acp.cmd"),
					filepath.Join(appData, "npm", "claude.cmd"),
				)
			}
			if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
				candidates = append(candidates,
					filepath.Join(localAppData, "pnpm", "bin", "claude-code-acp.cmd"),
					filepath.Join(localAppData, "pnpm", "bin", "claude.cmd"),
				)
			}
		}
	} else {
		if home != "" {
			candidates = append(candidates,
				filepath.Join(home, ".local", "bin", name),
				filepath.Join(home, ".cargo", "bin", name),
			)
		}
		candidates = append(candidates,
			filepath.Join("/opt/homebrew/bin", name),
			filepath.Join("/usr/local/bin", name),
		)
	}
	return candidates
}

/**
 * InstallLocalToolchain 执行内嵌安装脚本自动安装 CUA 所需的本机依赖（uvx / npx / node）。
 * 参数 ctx：取消上下文（内部另设 5 分钟超时上限）。
 * 参数 tool：要安装的工具名称。
 * 返回值：安装输出、错误及更新后的依赖检测结果。
 */
func InstallLocalToolchain(ctx context.Context, tool string) ToolchainInstallResult {
	normalized := strings.ToLower(strings.TrimSpace(tool))
	result := ToolchainInstallResult{Tool: normalized}

	installCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	var cmdOut string
	var err error
	switch normalized {
	case "uvx":
		cmdOut, err = installUV(installCtx)
	case "npx", "node":
		cmdOut, err = installNode(installCtx)
	default:
		result.Error = fmt.Sprintf("暂不支持自动安装工具：%s", tool)
		result.Status = DetectLocalToolchains()
		return result
	}

	result.Output = truncateOutput(cmdOut, 16*1024)
	status := DetectLocalToolchains()
	if item, ok := status.Items[normalized]; ok && item.Available {
		prependPathDir(filepath.Dir(item.Path))
		result.Installed = true
	} else if err != nil {
		result.Error = err.Error()
	} else {
		result.Error = fmt.Sprintf("安装脚本已执行，但未检测到 %s，请尝试重启 ACTOVO 或手动加入 PATH", normalized)
	}
	result.Status = status
	return result
}

func installUV(ctx context.Context) (string, error) {
	if goruntime.GOOS == "windows" {
		out, err := runHiddenCommand(ctx, "powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", "irm https://astral.sh/uv/install.ps1 | iex")
		if err == nil {
			return out, nil
		}
		wingetOut, wingetErr := runHiddenCommand(ctx, "winget", "install", "--id=astral-sh.uv", "-e", "--accept-source-agreements", "--accept-package-agreements")
		combined := strings.TrimSpace(out + "\n" + wingetOut)
		if wingetErr == nil {
			return combined, nil
		}
		return combined, fmt.Errorf("uv 自动安装失败：%v", wingetErr)
	}
	return runHiddenCommand(ctx, "sh", "-c", "curl -LsSf https://astral.sh/uv/install.sh | sh")
}

func installNode(ctx context.Context) (string, error) {
	switch goruntime.GOOS {
	case "windows":
		return runHiddenCommand(ctx, "winget", "install", "--id", "OpenJS.NodeJS.LTS", "-e", "--accept-source-agreements", "--accept-package-agreements")
	case "darwin":
		return runHiddenCommand(ctx, "brew", "install", "node")
	default:
		return "", fmt.Errorf("当前 Linux 环境请使用系统包管理器或 nvm 安装 Node.js")
	}
}

func runHiddenCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	configureHiddenCommand(cmd)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func prependPathDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	current := os.Getenv("PATH")
	for _, entry := range filepath.SplitList(current) {
		if strings.EqualFold(filepath.Clean(entry), filepath.Clean(dir)) {
			return
		}
	}
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+current)
}

func truncateOutput(s string, maxBytes int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n...[输出已截断]"
}
