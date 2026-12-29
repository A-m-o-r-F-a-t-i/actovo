package task

import (
	"context"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
)

var taskActions = []string{"create", "list", "get", "set_current", "unbind", "checkpoint", "block", "resume", "final_review", "complete", "cancel", "archive", "unarchive", "thread_create", "thread_list", "thread_get", "thread_switch", "thread_checkpoint", "thread_block", "thread_resume", "thread_fork", "thread_close"}

type taskManageInput struct {
	Action               string
	Title                string
	Goal                 string
	Project              string
	Device               string
	CompletionConditions []string
	Steps                []taskstate.TaskStepInput
	Status               string
	Limit                int
	TaskID               string
	StepID               string
	CompletedStepIDs     []string
	CompletedStepIDsSet  bool
	CurrentStepID        string
	Summary              string
	Verified             []string
	Risks                []string
}

func normalizeTaskManageRequest(request ManageRequest) taskManageInput {
	steps := make([]taskstate.TaskStepInput, len(request.Steps))
	for i, step := range request.Steps {
		steps[i] = taskstate.TaskStepInput{ID: step.ID, Title: step.Title}
	}
	input := taskManageInput{
		Action:               strings.ToLower(strings.TrimSpace(request.Action)),
		Title:                request.Title,
		Goal:                 request.Goal,
		Project:              strings.ToLower(strings.TrimSpace(request.Project)),
		Device:               strings.TrimSpace(request.Device),
		CompletionConditions: append([]string(nil), request.CompletionConditions...),
		Steps:                steps,
		Status:               strings.ToLower(strings.TrimSpace(request.Status)),
		Limit:                intValue(request.Limit, 50),
		TaskID:               request.TaskID,
		StepID:               request.StepID,
		CurrentStepID:        request.CurrentStepID,
		Summary:              request.Summary,
		Verified:             append([]string(nil), request.Verified...),
		Risks:                append([]string(nil), request.Risks...),
	}
	if request.CompletedStepIDs != nil {
		input.CompletedStepIDsSet = true
		input.CompletedStepIDs = append([]string(nil), (*request.CompletedStepIDs)...)
	}
	return input
}

func (s *Service) manageLegacy(ctx context.Context, request ManageRequest) (Result, error) {
	input := normalizeTaskManageRequest(request)
	var err error
	var task taskstate.Task
	switch input.Action {
	case "create":
		task, err = s.tasks.CreateWithContext(input.Title, input.Goal, input.Project, input.Device,
			input.CompletionConditions, input.Steps, nil)
		if err != nil {
			return nil, taskToolError(err)
		}
		result := Result{
			"action": input.Action, "task_id": task.ID, "task_summary": compactTaskSummary(task), "state_dir": s.tasks.Root(),
			"next_required_action": "Use checkpoint at meaningful recovery points; completed_step_ids/current_step_id can update several steps atomically. Use block only for a real blocker. After all steps and real verification are complete, call final_review, then complete.",
		}
		return result, nil
	case "list":
		status := taskstate.Status(input.Status)
		if status != "" && status != taskstate.StatusActive && status != taskstate.StatusBlocked && status != taskstate.StatusCompleted {
			return nil, toolErrorDetails("INVALID_STATUS", "unsupported task status filter", "validation", map[string]any{"status": status, "allowed": []string{"active", "blocked", "completed"}})
		}
		tasks, listErr := s.tasks.ListHistory(status, input.Limit, request.IncludeArchived)
		if listErr != nil {
			return nil, taskToolError(listErr)
		}
		items := make([]map[string]any, 0, len(tasks))
		for _, item := range tasks {
			items = append(items, compactTaskListItem(item))
		}
		return Result{"action": input.Action, "tasks": items, "count": len(items), "state_dir": s.tasks.Root()}, nil
	case "get":
		task, err = s.tasks.Get(input.TaskID)
		if err != nil {
			return nil, taskToolError(err)
		}
		return Result{"action": input.Action, "task": task, "state_dir": s.tasks.Root()}, nil
	case "checkpoint":
		singleStepMode := strings.TrimSpace(input.StepID) != "" || input.Status != ""
		batchMode := input.CompletedStepIDsSet || strings.TrimSpace(input.CurrentStepID) != ""
		if singleStepMode && batchMode {
			return nil, toolErrorDetails("VALIDATION_ERROR", "single-step and batch checkpoint fields cannot be combined", "validation", map[string]any{
				"single_step_fields": []string{"step_id", "status"},
				"batch_fields":       []string{"completed_step_ids", "current_step_id"},
			})
		}
		if batchMode {
			task, err = s.tasks.BatchCheckpoint(input.TaskID, input.CompletedStepIDs, input.CurrentStepID, input.Summary)
		} else {
			task, err = s.tasks.Checkpoint(input.TaskID, input.StepID, input.Status, input.Summary)
		}
	case "block":
		task, err = s.tasks.Block(input.TaskID, input.Summary)
	case "resume":
		task, err = s.tasks.Get(input.TaskID)
		// Re-entering an active task establishes continuation without replaying
		// lifecycle transitions. Blocked tasks still use the guarded transition.
		if err == nil && task.Status != taskstate.StatusActive {
			task, err = s.tasks.Resume(input.TaskID, input.Summary)
		}
	case "final_review":
		review := taskstate.FinalReviewInput{Status: input.Status, Summary: input.Summary, VerifiedFacts: input.Verified, OpenRisks: input.Risks}
		task, err = s.tasks.FinalReview(input.TaskID, review)
	case "complete":
		binding := activity.FromContext(ctx)
		task, err = s.tasks.CompleteWithSource(input.TaskID, binding.ConversationID, binding.ThreadID)
	default:
		return nil, toolErrorDetails("INVALID_ACTION", "unsupported task_manage action", "validation", map[string]any{"action": input.Action, "allowed": taskActions})
	}
	if err != nil {
		return nil, taskToolError(err)
	}
	result := Result{"action": input.Action, "task_id": task.ID, "task_summary": compactTaskSummary(task), "state_dir": s.tasks.Root()}
	if input.Action == "complete" && s.captureCompletion != nil {
		result["recall_capture"] = "pending_review"
		if err := s.captureCompletion(ctx, task); err != nil {
			result["recall_capture"] = "unavailable"
		}
	}
	return result, nil
}
