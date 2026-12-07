// Package capabilityrouting defines model-visible activation boundaries for
// capabilities that must not participate in unrelated tool selection.
package capabilityrouting

import "strings"

const (
	ComputerUsePlugin = "computer-use"
	DesktopGUIIntent  = "desktop_gui"

	// ComputerUseRule is injected only when the Computer Use plugin is enabled.
	ComputerUseRule = "只有当前任务明确需要操作桌面应用或可视网页时，才调用 load_plugin，传入 plugin=computer-use，并选择插件列出的适用本机能力。代码、文件、Git、终端、PCB、API、纯文本及普通 MCP 任务无需加载 computer-use。使用 device_mcp_call 调用其工具时必须传 interaction_intent=desktop_gui。cua-driver:launch_app 仅用于明确要求启动尚未运行的 Windows 应用或打开 URL，不得用于能力探测、会话恢复、查找已有窗口、获取 PID 或通用任务初始化。"
)

const (
	computerUsePluginPrefix = "显式 GUI 控制能力，仅在任务明确需要桌面或可视网页操作时加载。按已安装的工具选择适用平台。"
	currentBrowserPrefix    = "显式网页交互能力；仅在当前任务明确要求控制已打开的 Edge 页面时使用。"
	cuaDriverPrefix         = "显式 Windows GUI 控制能力；仅在 current-browser-control 不适用且当前任务明确需要原生界面时使用。"
	nativeComputerUsePrefix = "最终回退的原生 Computer Use；仅在 cua-driver 不可用、不兼容或用户明确指定时使用。"
	computerUseToolPrefix   = "仅在任务明确需要桌面或可视网页操作时调用，传入 interaction_intent=desktop_gui。"
	launchAppPrefix         = "仅在明确要求启动尚未运行的 Windows 应用或打开 URL 时调用，传入 interaction_intent=desktop_gui，不得用于能力探测。查找已有窗口、恢复会话和获取 PID 需要使用相应工具。"
)

func RequiresExplicitPluginLoad(plugin string) bool {
	return equalName(plugin, ComputerUsePlugin)
}

func IsComputerUseServer(plugin, server string) bool {
	if RequiresExplicitPluginLoad(plugin) {
		return true
	}
	switch normalizeName(server) {
	case "cua-driver", "chatgpt-native-computer-use":
		return true
	default:
		return false
	}
}

func IsComputerUseSkill(plugin, skill string) bool {
	if RequiresExplicitPluginLoad(plugin) {
		return true
	}
	switch normalizeName(skill) {
	case "current-browser-control", "cua-driver-computer-use", "chatgpt-native-computer-use":
		return true
	default:
		return false
	}
}

func RequiresExplicitMCPSelection(plugin, server string) bool {
	return IsComputerUseServer(plugin, server)
}

func RequiresDesktopGUIIntent(plugin, qualifiedName string) bool {
	server, _, ok := strings.Cut(strings.TrimSpace(qualifiedName), ":")
	return ok && IsComputerUseServer(plugin, server)
}

func ValidDesktopGUIIntent(intent string) bool {
	return normalizeName(intent) == DesktopGUIIntent
}

func PluginDescription(plugin, description string) string {
	if !RequiresExplicitPluginLoad(plugin) {
		return strings.TrimSpace(description)
	}
	return prefixDescription(computerUsePluginPrefix, description)
}

func SkillDescription(plugin, skill, description string) string {
	if !IsComputerUseSkill(plugin, skill) {
		return strings.TrimSpace(description)
	}
	prefix := computerUseToolPrefix
	switch normalizeName(skill) {
	case "current-browser-control":
		prefix = currentBrowserPrefix
	case "cua-driver-computer-use":
		prefix = cuaDriverPrefix
	case "chatgpt-native-computer-use":
		prefix = nativeComputerUsePrefix
	}
	return prefixDescription(prefix, description)
}

func ServerDescription(plugin, server, description string) string {
	if !IsComputerUseServer(plugin, server) {
		return strings.TrimSpace(description)
	}
	prefix := computerUseToolPrefix
	switch normalizeName(server) {
	case "cua-driver":
		prefix = cuaDriverPrefix
	case "chatgpt-native-computer-use":
		prefix = nativeComputerUsePrefix
	}
	return prefixDescription(prefix, description)
}

func ToolDescription(plugin, qualifiedName, description string) string {
	server, tool, ok := strings.Cut(strings.TrimSpace(qualifiedName), ":")
	if !ok || !IsComputerUseServer(plugin, server) {
		return strings.TrimSpace(description)
	}
	prefix := computerUseToolPrefix
	if normalizeName(server) == "cua-driver" && normalizeName(tool) == "launch_app" {
		prefix = launchAppPrefix
	}
	return prefixDescription(prefix, description)
}

func prefixDescription(prefix, description string) string {
	prefix = strings.TrimSpace(prefix)
	description = strings.TrimSpace(description)
	if description == "" || description == prefix {
		return prefix
	}
	if strings.HasPrefix(description, prefix) {
		return description
	}
	return prefix + "\n\n" + description
}

func normalizeName(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func equalName(left, right string) bool {
	return normalizeName(left) == normalizeName(right)
}
