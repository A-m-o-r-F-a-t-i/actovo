package app

import (
	"context"

	tooltask "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/task"
)

func taskManageToolSpecs() []ToolSpec {
	return []ToolSpec{{Name: "task_manage", Contract: taskToolContract, Title: "Manage recoverable tasks", Description: "Persist substantial AgentDock tasks and update live step progress with checkpoint.", Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler("task_manage", func(ctx context.Context, r *Runtime, request tooltask.ManageRequest) (Result, error) {
		return r.taskTools.Manage(ctx, request)
	})}}
}
