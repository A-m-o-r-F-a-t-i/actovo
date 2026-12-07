package app

import (
	"context"
	"errors"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

func (r *Runtime) RuntimeLinkConversation(ctx context.Context, id, taskID string) (Result, error) {
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	item, err := r.conversations.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	task, err := r.tasks.Get(taskID)
	if err != nil {
		return nil, err
	}
	if item.TrashedAt != nil || task.TrashedAt != nil {
		return nil, errors.New("restore the conversation and task before linking them")
	}
	binding, err := r.localManagementStart(ctx, "conversation.link_task", activity.Binding{ConversationID: id, TaskID: taskID}, "关联已有任务")
	if err != nil {
		return nil, err
	}
	if err = r.conversations.Link(ctx, id, taskID, task.WorkspaceID); err != nil {
		r.localManagementFinish(binding, "conversation.link_task", "failed", err.Error())
		return nil, err
	}
	r.localManagementFinish(binding, "conversation.link_task", "succeeded", "关联仅影响管理关系，不改写历史调用的 task_id。")
	return Result{"linked": true, "conversation_id": id, "task_id": taskID, "history_rewritten": false}, nil
}

// RuntimeConversationBinding is a low-frequency, explicit local-user action.
// It never changes scopes of calls that have already entered the executor.
func (r *Runtime) RuntimeConversationBinding(ctx context.Context, id string, request ConversationBindingRequest) (Result, error) {
	if !activity.IsLocalManagement(ctx) {
		return nil, toolError("LOCAL_ONLY", "Only an authenticated direct local control action may change another conversation's continuation state.", "permission")
	}
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	if request.TaskID == "" && request.TaskThreadID != "" {
		return nil, errors.New("task_id is required with task_thread_id")
	}
	if request.BindingRevision == nil {
		return nil, errors.New("binding_revision is required")
	}
	item, err := r.conversations.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	next := item.State
	if request.TaskID == "" {
		next.ActiveTaskID, next.ActiveTaskThreadID = "", ""
	} else {
		task, err := r.tasks.Get(request.TaskID)
		if err != nil {
			return nil, err
		}
		if task.TrashedAt != nil || task.Status == taskstate.StatusCompleted || string(task.Status) == "cancelled" {
			return nil, errors.New("only an unfinished task may be selected")
		}
		resolved, err := r.taskTools.ResolveBinding(activity.Binding{TaskID: request.TaskID, ThreadID: request.TaskThreadID}, false)
		if err != nil {
			return nil, err
		}
		next.ActiveTaskID, next.ActiveTaskThreadID, next.WorkspaceID = resolved.TaskID, resolved.ThreadID, resolved.WorkspaceID
	}
	binding, err := r.localManagementStart(ctx, "conversation.set_current", activity.Binding{TaskID: request.TaskID}, "设置对话当前任务")
	if err != nil {
		return nil, err
	}
	state, err := r.conversations.UpdateBinding(ctx, id, *request.BindingRevision, next)
	if err != nil {
		r.localManagementFinish(binding, "conversation.set_current", "failed", err.Error())
		return nil, err
	}
	if err = r.conversations.Link(ctx, id, state.ActiveTaskID, state.WorkspaceID); err != nil {
		r.localManagementFinish(binding, "conversation.set_current", "partial", err.Error())
		return nil, err
	}
	r.localManagementFinish(binding, "conversation.set_current", "succeeded", "已更新后续调用的默认任务。运行项和审批快照保持不变。")
	return Result{"state": state, "binding_updated": true, "history_rewritten": false}, nil
}

type ConversationBindingRequest struct {
	TaskID          string  `json:"task_id"`
	TaskThreadID    string  `json:"task_thread_id,omitempty"`
	BindingRevision *uint64 `json:"binding_revision"`
}
