package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
)

func (r *Runtime) RuntimePermissions(ctx context.Context, binding activity.Binding) (Result, error) {
	if binding.ConversationID != "" && binding.WorkspaceID == "" {
		item, err := r.conversations.Get(ctx, binding.ConversationID)
		if err != nil {
			return nil, err
		}
		binding.WorkspaceID = item.State.WorkspaceID
	}
	policy, err := r.permissions.Get(ctx)
	if err != nil {
		return nil, err
	}
	effective, err := r.permissions.Effective(ctx, binding)
	if err != nil {
		return nil, err
	}
	workspaces, _, err := r.workspaceRegistry.List(ctx)
	if err != nil {
		return nil, err
	}
	return Result{"policy": policy, "effective": effective, "workspaces": workspaces, "conversation_id": binding.ConversationID, "workspace_id": binding.WorkspaceID, "os_privileges_unchanged": true, "sandbox_enforcement": "tool_admission_only", "native_os_sandbox_available": false}, nil
}
func (r *Runtime) RuntimePermissionsUpdate(ctx context.Context, change permission.Change) (Result, error) {
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	if change.Scope == "workspace" {
		if _, err := r.workspaceRegistry.Select(ctx, change.ScopeID, ""); err != nil {
			return nil, err
		}
	}
	if change.Scope == "conversation" {
		if _, err := r.conversations.Get(ctx, change.ScopeID); err != nil {
			return nil, err
		}
	}
	if change.Rules != nil {
		for _, rule := range *change.Rules {
			if _, available := r.ToolDefinition(rule.Tool); !available {
				return nil, errors.New("permission rules require an available AgentDock tool")
			}
			if rule.WorkspaceID != "" {
				if _, err := r.workspaceRegistry.Select(ctx, rule.WorkspaceID, ""); err != nil {
					return nil, err
				}
			}
		}
	}
	binding, err := r.localManagementStart(ctx, "permission.update", activity.Binding{}, "修改执行权限")
	if err != nil {
		return nil, err
	}
	policy, err := r.permissions.Update(ctx, change)
	if err != nil {
		r.localManagementFinish(binding, "permission.update", "failed", err.Error())
		return nil, err
	}
	r.localManagementFinish(binding, "permission.update", "succeeded", fmt.Sprintf("scope=%s scope_id=%s mode=%s revision=%d；操作系统权限未改变。", change.Scope, change.ScopeID, change.Mode, policy.Revision))
	return Result{"policy": policy, "os_privileges_unchanged": true, "sandbox_enforcement": "tool_admission_only", "native_os_sandbox_available": false}, nil
}
