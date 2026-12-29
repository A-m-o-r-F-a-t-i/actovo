package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	acpruntime "github.com/A-m-o-r-F-a-t-i/actovo/internal/acp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/filelock"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
	toolacp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/acp"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	tooltask "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/task"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

const worktreeTaskTool = "worktree_task"

func taskManageToolSpecs() []ToolSpec {
	return []ToolSpec{{Name: "task_manage", Contract: taskToolContract, Title: "Manage recoverable tasks", Description: "Persist substantial AgentDock tasks and update live step progress with checkpoint.", Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler("task_manage", func(ctx context.Context, r *Runtime, request tooltask.ManageRequest) (Result, error) {
		return r.taskTools.Manage(ctx, request)
	})}, {Name: worktreeTaskTool, Contract: worktreeTaskContract, Title: "Manage a task worktree",
		Description: "Create an isolated Git worktree for a task, launch an ACP background run, inspect its diff, fast-forward committed changes, or remove a clean merged worktree.",
		Annotations: mutatingToolAnnotations(false, true), Handler: typedToolHandler(worktreeTaskTool, manageTaskWorktree)}}
}

type worktreeTaskRequest struct {
	Action         string `json:"action"`
	TaskID         string `json:"task_id"`
	Base           string `json:"base"`
	ReviewedCommit string `json:"reviewed_commit"`
	ProfileID      string `json:"profile_id"`
	Prompt         string `json:"prompt"`
}

type taskWorktreeRecord struct {
	workspace.TaskWorktree
	WorkspaceID     string                 `json:"workspace_id,omitempty"`
	BaseWorkspaceID string                 `json:"base_workspace_id,omitempty"`
	Background      *worktreeBackgroundRun `json:"background,omitempty"`
}

type worktreeBackgroundRun struct {
	ProfileID string `json:"profile_id"`
	SessionID string `json:"session_id"`
	RunID     string `json:"run_id,omitempty"`
	Status    string `json:"status"`
}

func manageTaskWorktree(ctx context.Context, r *Runtime, req worktreeTaskRequest) (Result, error) {
	binding := activity.FromContext(ctx)
	if req.TaskID == "" {
		req.TaskID = binding.TaskID
	}
	task, err := r.tasks.Get(req.TaskID)
	if err != nil {
		return nil, err
	}
	if req.Action == "launch" && (r.acp == nil || strings.TrimSpace(req.Prompt) == "") {
		return nil, toolError("WORKTREE_BACKGROUND_UNAVAILABLE", "Configure an ACP profile and provide a background prompt.", "validation")
	}
	dir := filepath.Join(r.tasks.Root(), "worktrees")
	path := filepath.Join(dir, task.ID+".json")
	if req.Action != "diff" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		release, err := filelock.Acquire(ctx, filepath.Join(dir, task.ID+".lock"))
		if err != nil {
			return nil, err
		}
		defer release()
	}
	var record taskWorktreeRecord
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, err
		}
		if record.TaskID != task.ID {
			return nil, errors.New("managed worktree does not match the task")
		}
	} else if !errors.Is(err, os.ErrNotExist) || req.Action != "create" && req.Action != "launch" {
		return nil, err
	}
	result := Result{"action": req.Action, "task_id": task.ID}
	if record.Background != nil {
		result["background"] = *record.Background
		if record.Background.RunID != "" && r.acp != nil {
			limit := 1
			events, err := r.acp.Prompt(ctx, toolacp.PromptRequest{Action: "events", RunID: record.Background.RunID, ProfileID: record.Background.ProfileID, Limit: &limit})
			if err == nil {
				record.Background.Status = stringArg(events, "status")
				if status, ok := events["status"].(acpruntime.RunStatus); ok {
					record.Background.Status = string(status)
				}
				result["background"] = *record.Background
				if record.Background.Status == string(acpruntime.RunCompleted) {
					result["review_required"] = true
				}
				if record.Background.Status == string(acpruntime.RunRunning) && (req.Action == "merge" || req.Action == "cleanup") {
					return nil, toolError("WORKTREE_BACKGROUND_RUNNING", "Wait for the ACP run to finish before merging or removing its worktree.", "validation")
				}
			}
		}
	}
	switch req.Action {
	case "create", "launch":
		if task.Status != taskstate.StatusActive && task.Status != taskstate.StatusBlocked {
			return nil, errors.New("only an active or blocked task can start a managed worktree")
		}
		if record.Path == "" {
			base, err := r.workspaceRegistry.Select(ctx, task.WorkspaceID, "")
			if err != nil || base.Runtime == "wsl" {
				return nil, errors.New("select a native Git workspace for the task first")
			}
			worktree, err := workspace.CreateTaskWorktree(ctx, base.Root, task.ID, req.Base)
			if err != nil {
				return nil, err
			}
			record = taskWorktreeRecord{TaskWorktree: worktree, BaseWorkspaceID: base.ID}
			if err := writeTaskWorktree(path, record); err != nil {
				return nil, errors.Join(err, workspace.CleanupTaskWorktree(context.WithoutCancel(ctx), worktree))
			}
		}
		registered, err := r.workspaceRegistry.Register(ctx, workspace.RegisterInput{Root: record.Path, Name: task.Title})
		if err != nil {
			return nil, err
		}
		record.WorkspaceID = registered.ID
		if err := writeTaskWorktree(path, record); err != nil {
			return nil, err
		}
		if _, err := r.tasks.SetWorkspace(task.ID, record.WorkspaceID); err != nil {
			return nil, err
		}
		if req.Action == "launch" && record.Background == nil {
			launch, err := r.launchWorktreeBackground(ctx, req, &record, path)
			if err != nil {
				return nil, err
			}
			result["background"] = launch
		}
	case "diff":
		diff, err := workspace.DiffTaskWorktree(ctx, record.TaskWorktree)
		if err != nil {
			return nil, err
		}
		limit := 4096
		if activity.IsLocalManagement(ctx) {
			limit = 512 << 10
		}
		result["truncated"] = len(diff) > limit
		result["diff"] = strings.ToValidUTF8(diff[:min(len(diff), limit)], "")
		commit, dirty, err := workspace.TaskWorktreeHead(ctx, record.TaskWorktree)
		if err != nil {
			return nil, err
		}
		result["head_commit"], result["dirty"] = commit, dirty
	case "merge":
		output, err := workspace.MergeTaskWorktree(ctx, record.TaskWorktree, req.ReviewedCommit)
		if err != nil {
			return nil, err
		}
		result["merge_output"] = strings.ToValidUTF8(output[:min(len(output), 4096)], "")
	case "cleanup":
		if err := workspace.CleanupTaskWorktree(ctx, record.TaskWorktree); err != nil {
			return nil, err
		}
		if task.WorkspaceID == record.WorkspaceID && (task.Status == taskstate.StatusActive || task.Status == taskstate.StatusBlocked) {
			if _, err := r.tasks.SetWorkspace(task.ID, record.BaseWorkspaceID); err != nil {
				return nil, err
			}
		}
		if record.WorkspaceID != "" {
			registered, err := r.workspaceRegistry.Select(ctx, record.WorkspaceID, "")
			if err == nil {
				_, err = r.workspaceRegistry.Remove(ctx, registered.ID, &registered.RulesRevision)
			}
			if err != nil && !errors.Is(err, workspace.ErrWorkspaceNotFound) {
				return nil, err
			}
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		result["task_workspace_id"] = record.BaseWorkspaceID
		return result, nil
	default:
		return nil, errors.New("invalid task worktree action")
	}
	result["task_workspace_id"] = record.WorkspaceID
	result["worktree"] = record.TaskWorktree
	return result, nil
}

func (r *Runtime) launchWorktreeBackground(ctx context.Context, req worktreeTaskRequest, record *taskWorktreeRecord, path string) (worktreeBackgroundRun, error) {
	session, err := r.acp.Session(ctx, toolacp.SessionRequest{Action: "new", ProfileID: req.ProfileID, CWD: record.Path})
	if err != nil {
		return worktreeBackgroundRun{}, err
	}
	info, ok := session["session"].(acpruntime.SessionRecord)
	if !ok || info.ID == "" {
		return worktreeBackgroundRun{}, errors.New("ACP session did not return a session ID")
	}
	running := worktreeBackgroundRun{ProfileID: stringArg(session, "profile_id"), SessionID: info.ID, Status: "dispatching"}
	record.Background = &running
	// 先记录会话，再派发 prompt，避免中断后的重试重复启动同一任务。
	if err := writeTaskWorktree(path, *record); err != nil {
		return worktreeBackgroundRun{}, err
	}
	started, err := r.acp.Prompt(ctx, toolacp.PromptRequest{
		Action: "start", SessionID: info.ID, ProfileID: running.ProfileID,
		Prompt: []map[string]any{{"type": "text", "text": req.Prompt}},
	})
	if err != nil {
		record.Background = nil
		return worktreeBackgroundRun{}, errors.Join(err, writeTaskWorktree(path, *record))
	}
	running.RunID = stringArg(started, "run_id")
	running.Status = string(acpruntime.RunRunning)
	if err := writeTaskWorktree(path, *record); err != nil {
		return worktreeBackgroundRun{}, err
	}
	return running, nil
}

func writeTaskWorktree(path string, record taskWorktreeRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, data, 0o600)
}

func worktreeTaskContract(name string, cfg config.Config) (ToolContract, bool) {
	actions := []string{"create", "diff", "merge", "cleanup"}
	if cfg.ACPEnabled {
		actions = append(actions, "launch")
	}
	return newToolContract(name, toolcontract.InputObject(map[string]any{
		"action":          map[string]any{"type": "string", "enum": actions},
		"task_id":         toolcontract.String("Task ID; defaults to the bound task."),
		"base":            toolcontract.String("Optional Git revision to branch from on create."),
		"reviewed_commit": toolcontract.String("Exact head_commit returned by a completed diff review. Required to merge."),
		"profile_id":      toolcontract.String("ACP profile for launch."),
		"prompt":          map[string]any{"type": "string", "maxLength": 8192, "description": "Task prompt for launch."},
	}, "action"), toolcontract.OutputObject(map[string]any{
		"action": toolcontract.String("Worktree action."), "task_id": toolcontract.String("Associated task."),
		"task_workspace_id": toolcontract.String("Workspace to select after this operation."),
		"worktree":          toolcontract.OpenObject("Isolated Git worktree details."),
		"diff":              toolcontract.String("Review diff."), "truncated": toolcontract.Boolean("Whether the diff exceeded the preview budget."),
		"merge_output":    toolcontract.String("Git merge output."),
		"head_commit":     toolcontract.String("Commit selected for review."),
		"dirty":           toolcontract.Boolean("Whether task files have uncommitted changes."),
		"background":      toolcontract.OpenObject("Background ACP profile, session, run, and current status."),
		"review_required": toolcontract.Boolean("Whether a completed run is ready for diff review."),
	}, "action", "task_id")), true
}
