package app

import (
	"context"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

func (r *Runtime) RuntimeManagedTasks(ctx context.Context, query taskstate.TaskQuery) (taskstate.ManagedTaskPage, error) {
	return r.tasks.ManagedTasks(ctx, query)
}
