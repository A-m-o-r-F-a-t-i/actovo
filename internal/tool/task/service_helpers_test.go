package task

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

func newTaskTestService(t *testing.T) (*Service, string) {
	t.Helper()
	return newTaskTestServiceAt(t, t.TempDir())
}

func newTaskTestServiceAt(t *testing.T, root string) (*Service, string) {
	t.Helper()
	cfg := &config.Config{AgentDockDefaultDir: root, AgentDockHome: filepath.Join(root, ".actovo")}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	tasks, err := taskstate.New(filepath.Join(cfg.AgentDockHome, "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	return New(tasks), root
}

func decodeTaskTestRequest[T any](input any) (T, error) {
	var request T
	if typed, ok := input.(T); ok {
		return typed, nil
	}
	data, err := json.Marshal(input)
	if err != nil {
		return request, err
	}
	return request, json.Unmarshal(data, &request)
}
func (s *Service) manageTest(ctx context.Context, input any) (Result, error) {
	request, err := decodeTaskTestRequest[ManageRequest](input)
	if err != nil {
		return nil, err
	}
	return s.Manage(ctx, request)
}
