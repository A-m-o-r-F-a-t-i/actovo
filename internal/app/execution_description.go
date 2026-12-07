package app

import (
	"encoding/json"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func (r *Runtime) executionRedactor(args map[string]any) activity.Redactor {
	values := []string{r.cfg.AuthToken}
	if env, ok := args["env"].(map[string]any); ok {
		for _, value := range env {
			if text, ok := value.(string); ok && text != "" {
				values = append(values, text)
			}
		}
	}
	if value := stringArg(args, "value"); value != "" {
		values = append(values, value)
	}
	if text := stringArg(args, "text"); text != "" {
		values = append(values, text)
	}
	return activity.NewRedactor(values...)
}

func compactExecutionIdentifier(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 18 {
		return value
	}
	return value[:18] + "…"
}

func contextExecutionTitle(name string, args map[string]any) string {
	base, detail, refresh, revision := "加载上下文", "读取上下文详情", "刷新上下文", "检查上下文版本"
	if name == "workspace_context" {
		base, detail, refresh, revision = "读取工作区规则", "读取工作区规则详情", "刷新工作区规则", "检查工作区规则版本"
	}
	if cursor := stringArg(args, "cursor"); cursor != "" {
		return detail + " · " + compactExecutionIdentifier(cursor)
	}
	if args["force_refresh"] == true {
		return refresh
	}
	if known := stringArg(args, "known_context_revision"); known != "" {
		return revision + " · " + compactExecutionIdentifier(known)
	}
	return base
}

func (r *Runtime) describeExecution(name string, args map[string]any, state executionObservation) string {
	action := stringArg(args, "action")
	if name == "private_note_manage" {
		return name
	}
	if name == "mcp_tool_call" {
		return r.executionRedactor(args).Text(stringArg(args, "name"), 512)
	}
	if name == "agentdock_context" || name == "workspace_context" {
		return r.executionRedactor(args).Text(contextExecutionTitle(name, args), 512)
	}
	descriptions := map[string]string{"agentdock_context": "加载上下文", "workspace_context": "读取工作区规则", "read_file": "读取文件", "list_dir": "列出目录", "search_text": "搜索文本", "exec_command": "运行命令", "apply_patch": "apply_patch", "task_manage": "任务管理", "workspace_manage": "工作区管理", "mcp_tool_search": "发现动态工具", "mcp_tool_list": "读取工具目录", "mcp_tool_inspect": "加载工具 Schema", "mcp_tool_call": "调用动态工具", "plugin_load": "展开插件", "session_observe": "查看命令会话", "session_act": "控制命令会话"}
	title := descriptions[name]
	if name == toolmcp.ToolResultContinue {
		title = "继续读取 MCP 结果"
	} else if name == toolmcp.ToolResultRaw {
		title = "查看 MCP 原始结果"
	} else if name == "read_file" && strings.HasPrefix(stringArg(args, "path"), "skill://") {
		title = "读取 Skill"
	}
	if title == "" {
		title = name
	}
	if action != "" {
		title += " · " + action
	}
	for _, key := range []string{"path", "name", "query", "session_id"} {
		if value := stringArg(args, key); value != "" {
			title += " · " + value
			break
		}
	}
	return r.executionRedactor(args).Text(title, 512)
}

// Persist only bounded operational selectors, not file bodies, credentials or
// arbitrary third-party nested data. The fixed request stays in memory.
func (r *Runtime) executionParameters(name string, args map[string]any) string {
	if name == "private_note_manage" {
		return ""
	}
	selected := map[string]any{}
	for _, key := range []string{"action", "name", "origin_call_id", "path", "new_path", "workdir", "query", "cmd", "session_id", "cursor", "known_context_revision", "force_refresh", "max_response_bytes", "runtime", "backend", "target_kind", "dry_run", "timeout_ms", "package", "component", "namespace", "key", "operation", "mode", "permission", "capture_dir", "x", "y", "x2", "y2", "keycode"} {
		if value, found := args[key]; found {
			selected[key] = value
		}
	}
	if nested, ok := args["arguments"].(map[string]any); ok {
		selected["argument_count"] = len(nested)
	}
	for _, key := range []string{"content", "patch", "stdin", "text", "value"} {
		if value, ok := args[key].(string); ok {
			selected[key+"_bytes"] = len(value)
		}
	}
	raw, _ := json.Marshal(selected)
	return r.executionRedactor(args).Text(string(raw), 4096)
}
