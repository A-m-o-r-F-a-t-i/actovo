package task

import (
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

type Service struct {
	activity *activity.Store
	tasks    *taskstate.Store
}

func New(tasks *taskstate.Store) *Service {
	return &Service{tasks: tasks}
}
