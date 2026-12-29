package app

import (
	"context"
	"fmt"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/snapshot"
	toolcapability "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/capability"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/office"
)

// UndoStore 返回文件工具和管理 API 共用的持久化撤销历史。
func (r *Runtime) UndoStore() *snapshot.UndoStore { return r.undo }

func (r *Runtime) executionScope(p *preparedExecution) string {
	scope := "当前进程操作系统账户权限；此模式不提升权限，也不限制任意命令内部的文件访问。"
	if p.spec.Name == "exec_command" && androidBackend(p.args) {
		scope = "手机执行后端：" + stringArg(p.args, "backend") + "\n工作目录：" + stringArg(p.args, "workdir") + "\n使用该后端的实际 Android 授权身份；不会自动改用其他后端。"
	}
	if p.spec.Name == "android_device_read" || p.spec.Name == "android_device_act" {
		scope = "手机结构化系统操作：" + stringArg(p.args, "action") + "；使用已验证的 android_shizuku 后端实际身份，不更改后端。"
	}
	if p.sessionIDs != nil {
		scope += "\n本次停止的固定会话集合：" + fmt.Sprint(p.sessionIDs)
	}
	if p.state.selected != nil {
		scope = "工作区：" + p.state.selected.Root + "\n" + scope
	}
	if p.state.target != nil {
		scope += "\n目标：" + p.state.target.ResolvedPath + "（" + p.state.target.Kind + "）"
	}
	if isDeviceMCPBusinessTool(p.spec.Name) {
		scope += "\n第三方 MCP 的内部副作用由该服务实现，未将其注释当作可信只读授权。"
		if summary := preparedMCPExecutionSummary(p); summary != "" {
			scope += "\n固定 MCP 调用快照：" + summary
		}
	}
	return scope
}
func (r *Runtime) executionFacts(name string, args map[string]any, state executionObservation) permission.Facts {
	f := permission.Facts{Binding: state.binding, Tool: name, Action: stringArg(args, "action")}
	semanticName := name
	if isTaskLifecycleTool(name) {
		semanticName = "task_manage"
		f.Action = taskLifecycleAction(name, f.Action)
	}
	if action := workspaceRegistrationAction(name); action != "" {
		semanticName, f.Action = "workspace_manage", action
	}
	switch semanticName {
	case worktreeTaskTool:
		f.ReadOnly = f.Action == "diff"
	case "update_plan":
		f.Management = true
	case continueResultTool, deviceMCPList, deviceMCPSearch, deviceMCPDescribe, recallQueryTasksTool, "recall_search", "recall_read", loadCheckpointTool, toolfile.ToolFindFiles, toolfile.ToolFileOutline, toolfile.ToolStructuredQuery, toolfile.ToolGitInspect, office.ToolReadDocument, office.ToolReadPDF:
		f.ReadOnly = true
	case "private_note_manage":
		f.ReadOnly = f.Action == "read" || f.Action == "search" || f.Action == "status"
	case "recall_maintain":
		f.ReadOnly = f.Action == "" || f.Action == "status" || f.Action == "versions"
	case "recall_write":
		f.ReadOnly = args["preview"] == true
	case toolcapability.ToolLoad, loadToolBundle:
		// Revealing already-available built-ins changes only this conversation's
		// directory projection. The revealed tools keep their own permissions.
		f.ReadOnly = true
	case "insertion_ack":
		// A receipt cannot change tasks, commands, permissions or user text.
		f.ReadOnly = true
	case "agentdock_context", "workspace_context", "read_file", "list_dir", "search_text", "view_image", "mcp_tool_search", "mcp_tool_list", "mcp_tool_inspect", "mcp_result_continue", "mcp_result_raw", "plugin_load", "session_observe", "android_device_read", runCompoundTool:
		f.ReadOnly = true
	case "task_manage":
		switch f.Action {
		case "list", "get", "thread_list", "thread_get":
			f.ReadOnly = true
		case "create", "set_current", "unbind", "checkpoint", "block", "resume", "final_review", "complete", "archive", "unarchive", "cancel", "thread_create", "thread_fork", "thread_switch", "thread_checkpoint", "thread_block", "thread_resume", "thread_close":
			f.Management = true
		}
	case "workspace_manage":
		f.ReadOnly = f.Action == "list" || f.Action == "get" || f.Action == "resolve"
	case "plugin_manage", "mcp_manage":
		f.ReadOnly = f.Action == "list" || f.Action == "inspect" || f.Action == "env_list"
	case "skill_package":
		f.ReadOnly = f.Action == "env_list"
	case writeStdinTool:
		f.ReadOnly = stringArg(args, "chars") == ""
	case terminateSessionTool:
		f.Management = true
	case listSessionsTool, loadPluginTool:
		f.ReadOnly = true
	case "session_act":
		f.Management = f.Action == "kill"
		f.Reason = "向命令进程写入数据或批量停止可能改变任务执行，需要确认。"
	case "android_device_act":
		f.Reason = "固定 Android 操作会控制应用、修改系统设置或输入事件，使用已授权 Shizuku 身份执行。"
	case "exec_command":
		f.Reason = "任意命令可能修改文件、安装软件、访问网络或控制服务，需要确认实际命令与工作目录。"
	case "apply_patch":
		f.ReadOnly = args["dry_run"] == true
		f.Reason = "文件变更将在指定目标执行；请确认修改内容、删除范围及工作区。"
	}
	return r.profileFacts(f, args, state)
}

// SetEmergencyReadOnly 切断新写请求和已派发但仍在运行的写调用。
func (r *Runtime) SetEmergencyReadOnly(enabled bool) {
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	r.emergencyReadOnly = enabled
	if enabled {
		for _, call := range r.activeCalls {
			if !call.readOnly {
				call.cancel()
			}
		}
	}
}

func (r *Runtime) emergencyWriteAdmissionLocked(readOnly bool) error {
	if r.emergencyReadOnly && !readOnly {
		return toolError("READ_ONLY_MODE", "运行时已切换至紧急只读模式，写调用未派发。", "permission")
	}
	return nil
}

func (r *Runtime) executionAdmissionLocked(ctx context.Context, binding activity.Binding, name, action, exclude string) error {
	if err := r.checkConversationGate(ctx, binding.ConversationID); err != nil {
		return err
	}
	r.lifecycleMu.RLock()
	closing := r.closing
	r.lifecycleMu.RUnlock()
	if closing {
		return toolError("RUNTIME_CLOSING", "AgentDock runtime is shutting down", "runtime")
	}
	if binding.TaskID != "" {
		task, err := r.tasks.Get(binding.TaskID)
		if err != nil {
			return err
		}
		if task.TrashedAt != nil {
			return toolError("TASK_TRASHED", "Restore this task from the recycle bin before executing it.", "validation")
		}
		if name == "task_manage" && action == "cancel" && r.taskHasActivityLocked(binding.TaskID, exclude) {
			return toolError("TASK_HAS_ACTIVE_EXECUTIONS", "Stop active commands and reject pending approvals before cancelling this task.", "conflict")
		}
	}
	return nil
}
func (r *Runtime) taskHasActivityLocked(taskID, exclude string) bool {
	for id, live := range r.activeCalls {
		if id != exclude && live.binding.TaskID == taskID {
			return true
		}
	}
	for _, pending := range r.pendingCalls {
		if pending.state.binding.CallID != exclude && pending.state.binding.TaskID == taskID {
			return true
		}
	}
	if r.command.TaskActivityRunning(taskID) {
		return true
	}
	for _, status := range []string{"created", "running", "pending_approval"} {
		page, err := r.activity.Calls(context.Background(), activity.CallQuery{TaskID: taskID, Status: status, Limit: 2})
		if err != nil {
			return true
		}
		for _, call := range page.Calls {
			if call.CallID != exclude {
				return true
			}
		}
	}
	return false
}
func (r *Runtime) validateSessionOwnership(ctx context.Context, name string, args map[string]any, binding activity.Binding) error {
	if !isSessionTool(name) {
		return nil
	}
	id := stringArg(args, "session_id")
	if id == "" {
		return nil
	}
	original, found := r.command.SessionBinding(id)
	if !found {
		return nil
	}
	if original.SourceOwnerKey != "" && original.SourceOwnerKey != activity.SourceOwnerKey(ctx) {
		return toolError("SESSION_OWNER_MISMATCH", "This command belongs to another authenticated client.", "permission")
	}
	if original.ConversationID == "" {
		return nil
	}
	if err := r.conversations.Owns(ctx, original.ConversationID); err != nil {
		return toolError("SESSION_OWNER_MISMATCH", "This command belongs to another authenticated client.", "permission")
	}
	if binding.ConversationID == original.ConversationID || binding.TaskID != "" && binding.TaskID == original.TaskID {
		return nil
	}
	return toolError("SESSION_CONVERSATION_MISMATCH", "Resume the owning task before accessing this command from another conversation. UI selection never redirects command sessions.", "permission")
}
