package app

import (
	"context"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

func (r *Runtime) RuntimeExecutionOverview(ctx context.Context) (Result, error) {
	r.expirePendingApprovals(ctx)
	stats, conversations, err := r.activity.CallStatistics(ctx)
	if err != nil {
		return nil, err
	}
	policy, err := r.permissions.Get(ctx)
	if err != nil {
		return nil, err
	}
	items, err := r.conversations.List(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return Result{"statistics": stats, "append_queue": r.activity.AppendStatistics(), "conversation_activity": conversations,
		"conversation_summary": summarizeConversations(items, conversations, now),
		"in_flight":            r.confirmedConversationActivity(), "server_now": now, "permission_mode": policy.GlobalMode, "policy_revision": policy.Revision, "schema_version": 2}, nil
}

func (r *Runtime) RuntimeCallStop(ctx context.Context, id string) (Result, error) {
	call, err := r.activity.Call(ctx, id)
	if err != nil {
		return nil, err
	}
	if activity.CallTerminal(call.Status) {
		return Result{"already_finished": true, "status": call.Status, "stopped": false}, nil
	}
	if call.Status == "pending_approval" && call.ApprovalID != "" {
		return r.RuntimeApprovalDecision(ctx, call.ApprovalID, "reject", false)
	}
	r.executionMu.Lock()
	live := r.activeCalls[id]
	if live != nil && !isCommandExecutionTool(call.ToolName) { /* cancellation follows the durable stop record below */
	}
	r.executionMu.Unlock()
	binding := call.Binding
	binding.CallID = ""
	binding.ParentCallID = id
	binding.RetryOfCallID = ""
	binding, err = r.localManagementStart(ctx, "call.stop", binding, "停止执行")
	if err != nil {
		return nil, err
	}
	if live != nil && !isCommandExecutionTool(call.ToolName) {
		live.cancel()
	}
	if r.command.CallActivityRunning(id) || live != nil && isCommandExecutionTool(call.ToolName) {
		stopped, stopErr := r.stopStartingCommand(ctx, id)
		status := "succeeded"
		summary := "已发送停止请求，等待进程退出。"
		if stopped {
			summary = "已确认命令进程退出。"
		}
		if stopErr != nil {
			status = "failed"
			summary = stopErr.Error()
		}
		r.localManagementFinish(binding, "call.stop", status, summary)
		return Result{"requested": true, "stopped": stopped, "call_id": id}, stopErr
	}
	if live == nil {
		r.localManagementFinish(binding, "call.stop", "failed", "当前服务没有该运行实例，请核对已记录调用的实际状态。")
		return nil, toolError("CALL_NOT_RUNNING", "The running instance is unavailable; verify its actual state before retrying.", "conflict")
	}
	r.localManagementFinish(binding, "call.stop", "succeeded", "已发送取消请求，最终副作用结果以原调用状态为准。")
	return Result{"requested": true, "stopped": false, "call_id": id}, nil
}
