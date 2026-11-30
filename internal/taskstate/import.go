package taskstate

import (
	"context"
	"errors"
	"time"
)

// ImportHistory writes a detached task and its checkpoints into a new store.
func (s *Store) ImportHistory(ctx context.Context, task Task, threads []TaskThread, workspaces map[string]string) (Task, map[string]string, error) {
	if task.SchemaVersion != SchemaVersion || task.ID == "" || task.Title == "" || task.Goal == "" {
		return Task{}, nil, errors.New("unsupported legacy task schema")
	}
	switch task.Status {
	case StatusActive, StatusBlocked, StatusCompleted:
	default:
		return Task{}, nil, errors.New("unsupported legacy task status")
	}
	release, err := s.acquireStoreLockContext(ctx)
	if err != nil {
		return Task{}, nil, err
	}
	defer release()
	source := task.ID
	task.ID, err = newID()
	if err != nil {
		return Task{}, nil, err
	}
	mapping := map[string]string{MainThreadID: MainThreadID}
	for _, thread := range threads {
		if thread.TaskID != source || validateThreadID(thread.ID) != nil {
			return Task{}, nil, errors.New("legacy thread task ownership or identity mismatch")
		}
		if thread.ID != MainThreadID {
			mapping[thread.ID], err = newOpaqueID("thr_")
			if err != nil {
				return Task{}, nil, err
			}
		}
	}
	if task.Status != StatusCompleted && task.CancelledAt == nil {
		task.Status = StatusBlocked
		task.Blocker = "Bind to an ACTOVO host before resuming this imported task."
		task.FinalReview = nil
	}
	task.WorkspaceID = workspaces[task.WorkspaceID]
	task.ActiveThread = nil
	task.ActiveThreadID = mapping[task.ActiveThreadID]
	if task.ActiveThreadID == "" {
		task.ActiveThreadID = MainThreadID
	}
	task.EvolutionBindings, task.EvolutionCandidates, task.GuidanceContext = nil, nil, nil
	task.EvolutionGuidanceSeen, task.SourceTemplates, task.Template = nil, nil, nil
	appendTaskEvent(&task, Event{Type: "legacy_import", Summary: "AgentDock Workbench " + source, CreatedAt: time.Now().UTC()})
	for i := range threads {
		thread := &threads[i]
		thread.ID, thread.TaskID = mapping[thread.ID], task.ID
		thread.ParentThreadID = mapping[thread.ParentThreadID]
		thread.WorkspaceID = workspaces[thread.WorkspaceID]
		thread.CheckpointEventID = ""
		thread.SourceRef = "legacy_import:" + source
	}
	if err := s.saveThreadBundleLocked(task, threads); err != nil {
		return Task{}, nil, err
	}
	result, err := s.loadLocked(task.ID)
	return result, mapping, err
}
