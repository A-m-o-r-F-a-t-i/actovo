package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

type RuntimeWorktreeTask struct {
	taskstate.ManagedTask
	Branch string `json:"branch,omitempty"`
}

func (r *Runtime) RuntimeWorktreeTasks(ctx context.Context, offset, limit int) (Result, error) {
	page, err := r.tasks.ManagedTasks(ctx, taskstate.TaskQuery{Offset: offset, Limit: limit})
	if err != nil {
		return nil, err
	}
	tasks := make([]RuntimeWorktreeTask, 0, len(page.Tasks))
	for _, task := range page.Tasks {
		item := RuntimeWorktreeTask{ManagedTask: task}
		data, err := os.ReadFile(filepath.Join(r.tasks.Root(), "worktrees", task.ID+".json"))
		if err == nil {
			var record taskWorktreeRecord
			if err := json.Unmarshal(data, &record); err != nil {
				return nil, err
			}
			if record.TaskID != task.ID {
				return nil, errors.New("managed worktree does not match the task")
			}
			item.Branch = record.Branch
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		tasks = append(tasks, item)
	}
	return Result{"tasks": tasks, "has_more": page.HasMore, "next_offset": page.NextOffset}, nil
}

func (r *Runtime) RuntimeWorktreeAction(ctx context.Context, args map[string]any) (Result, error) {
	return r.Call(ctx, worktreeTaskTool, args)
}

func (r *Runtime) RuntimeManagedTasks(ctx context.Context, query taskstate.TaskQuery) (taskstate.ManagedTaskPage, error) {
	return r.tasks.ManagedTasks(ctx, query)
}
