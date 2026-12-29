package task

import (
	"context"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

type Service struct {
	activity          *activity.Store
	tasks             *taskstate.Store
	captureCompletion func(context.Context, taskstate.Task) error
}

func New(tasks *taskstate.Store) *Service {
	return &Service{tasks: tasks}
}

func (s *Service) SetCompletionCapture(capture func(context.Context, taskstate.Task) error) {
	s.captureCompletion = capture
}
