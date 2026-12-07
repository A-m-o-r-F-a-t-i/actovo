package app

import (
	"context"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	tooltask "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/task"
)

type taskLifecycleTool struct {
	action      string
	description string
	fields      string
	required    []string
	readOnly    bool
}

var taskLifecycleTools = []taskLifecycleTool{
	{"list", "Find recoverable tasks before creating a new task.", "include_archived status limit", nil, true},
	{"get", "Read the stored task and its current recovery checkpoint.", "task_id thread_id", []string{"task_id"}, true},
	{"create", "Create and bind a recoverable task with steps and completion conditions.", "title goal project device completion_conditions steps workspace_id source_ref", []string{"title", "goal", "completion_conditions"}, false},
	{"resume", "Resume a saved task or bind it to the current conversation.", "task_id thread_id summary", []string{"task_id"}, false},
	{"set_current", "Bind an active task and thread to the current conversation.", "task_id thread_id", []string{"task_id"}, false},
	{"checkpoint", "Persist observed progress and the next action so work can resume.", "task_id thread_id step_id completed_step_ids current_step_id status summary next_action", []string{"summary"}, false},
	{"block", "Record the specific condition blocking a task.", "task_id thread_id summary", []string{"summary"}, false},
	{"final_review", "Record verified completion conditions or remaining risks before completing a task.", "task_id status summary verified risks", []string{"status", "summary"}, false},
	{"complete", "Complete a task after its final review passes.", "task_id summary", nil, false},
	{"archive", "Archive a task for later inspection.", "task_id", []string{"task_id"}, false},
	{"thread_list", "List the durable threads belonging to one task.", "task_id", []string{"task_id"}, true},
	{"thread_get", "Read a thread's saved state and checkpoint.", "task_id thread_id", []string{"task_id", "thread_id"}, true},
	{"thread_create", "Create a thread for a distinct part of the task.", "task_id title steps workspace_id source_ref", []string{"task_id", "title"}, false},
	{"thread_switch", "Select the current task thread for this conversation.", "task_id thread_id", []string{"task_id", "thread_id"}, false},
}

func taskLifecycleToolSpecs() []ToolSpec {
	specs := make([]ToolSpec, 0, len(taskLifecycleTools)+1)
	for _, definition := range taskLifecycleTools {
		name := "task__" + definition.action
		annotations := mutatingToolAnnotations(false, false)
		if definition.readOnly {
			annotations = readOnlyToolAnnotations(false)
		}
		specs = append(specs, ToolSpec{
			Name:        name,
			Title:       name,
			Description: definition.description,
			Annotations: annotations,
			Contract: func(name string, _ config.Config) (ToolContract, bool) {
				standard := tooltask.ManageInputSchema()["properties"].(map[string]any)
				properties := make(map[string]any)
				for _, field := range strings.Fields(definition.fields) {
					properties[field] = standard[field]
				}
				output := tooltask.ManageOutputSchema()
				output["additionalProperties"] = true
				return newToolContract(name, toolcontract.InputObject(properties, definition.required...), output), true
			},
			Handler: typedToolHandler(name, func(ctx context.Context, r *Runtime, request tooltask.ManageRequest) (Result, error) {
				request.Action = definition.action
				binding := activity.FromContext(ctx)
				if request.Action != "list" && request.Action != "create" {
					if request.TaskID == "" {
						request.TaskID = binding.TaskID
					}
					if request.TaskID == "" {
						return nil, toolError("TASK_BINDING_REQUIRED", "Resume or create a task first.", "validation")
					}
				}
				if request.Action == "checkpoint" && request.ThreadID == "" {
					request.ThreadID = binding.ThreadID
				}
				return r.taskTools.Manage(ctx, request)
			}),
		})
	}
	return append(specs, ToolSpec{
		Name: "update_plan", DefaultVisible: true,
		Title:       "Update task plan",
		Description: "Update the plan of the current task. Set at most one step to in_progress. Use task__checkpoint to persist recovery details.",
		Annotations: mutatingToolAnnotations(false, false),
		Contract:    updatePlanContract,
		Handler:     typedToolHandler("update_plan", updateTaskPlan),
	})
}

func taskLifecycleAction(name, legacyAction string) string {
	if name == "task_manage" {
		return legacyAction
	}
	return strings.TrimPrefix(name, "task__")
}

func isTaskLifecycleTool(name string) bool {
	return name == "task_manage" || strings.HasPrefix(name, "task__")
}

type updatePlanRequest struct {
	Plan        []taskstate.PlanStep `json:"plan"`
	Explanation string               `json:"explanation,omitempty"`
}

func updatePlanContract(name string, _ config.Config) (ToolContract, bool) {
	item := toolcontract.InputObject(map[string]any{
		"step":   map[string]any{"type": "string", "minLength": 1, "maxLength": 512},
		"status": map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed"}},
	}, "step", "status")
	input := toolcontract.InputObject(map[string]any{
		"plan":        map[string]any{"type": "array", "minItems": 1, "maxItems": taskstate.MaxPlanSteps, "items": item},
		"explanation": toolcontract.String("Reason for this plan update."),
	}, "plan")
	output := toolcontract.OutputObject(map[string]any{
		"plan": map[string]any{"type": "array", "items": item},
	}, "plan")
	return newToolContract(name, input, output), true
}

func updateTaskPlan(ctx context.Context, r *Runtime, request updatePlanRequest) (Result, error) {
	binding := activity.FromContext(ctx)
	if binding.TaskID == "" {
		return nil, toolError("TASK_BINDING_REQUIRED", "Load task-lifecycle and resume or create a task first.", "validation")
	}
	thread, err := r.tasks.UpdateThread(binding.TaskID, binding.ThreadID, "update_plan", taskstate.ThreadInput{
		Plan: request.Plan, PlanExplanation: request.Explanation,
	})
	if err != nil {
		return nil, toolError("INVALID_PLAN", err.Error(), "validation")
	}
	return Result{"plan": thread.Plan}, nil
}
