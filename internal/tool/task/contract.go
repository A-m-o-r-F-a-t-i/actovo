package task

import (
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const ToolTaskManage = "task_manage"

func ManageInputSchema() map[string]any {
	stringProp := toolcontract.String
	boundedIntProp := toolcontract.BoundedInteger
	props := map[string]any{
		"action":                map[string]any{"type": "string", "description": "Task lifecycle action. create/resume/set_current establishes server-side continuation once; unbind clears it. Ordinary tools inherit task/thread automatically. Task threads and host conversations are independent.", "enum": append([]string(nil), taskActions...)},
		"thread_id":             stringProp("Explicit thread within task_id. Omit to use that task's active thread; fork uses this as its source."),
		"workspace_id":          stringProp("Registered workspace to bind to this task or thread."),
		"next_action":           stringProp("Concrete next action retained by thread_checkpoint for cross-conversation recovery."),
		"source_ref":            stringProp("Optional source conversation reference; never confers exclusive ownership."),
		"include_archived":      toolcontract.Boolean("Include archived tasks only when explicitly inspecting history."),
		"task_id":               stringProp("Persistent task id for get, checkpoint, block, resume, final_review, or complete."),
		"title":                 stringProp("Short task title. Required for action=create."),
		"goal":                  stringProp("Fixed task goal. Required for action=create."),
		"completion_conditions": map[string]any{"type": "array", "minItems": 1, "items": map[string]any{"type": "string"}, "description": "Conditions that must be true before final_review can pass. Required for action=create."},
		"step_id":               stringProp("Task step id for a single-step checkpoint."),
		"completed_step_ids":    map[string]any{"type": "array", "minItems": 1, "maxItems": 12, "uniqueItems": true, "items": map[string]any{"type": "string"}, "description": "Task step ids to mark completed in one atomic batch checkpoint."},
		"current_step_id":       stringProp("Single task step id to mark in_progress in a batch checkpoint."),
		"status":                map[string]any{"type": "string", "description": "Action-specific status: task list filter, single-step checkpoint status, or final review status.", "enum": []string{"active", "blocked", "completed", "pending", "in_progress", "pass", "failed"}},
		"limit":                 boundedIntProp("Maximum tasks returned by list. Defaults to 50 and is capped at 200.", 1, 200),
		"summary":               stringProp("Current progress, blocker, resume, or final review summary."),
		"verified":              map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Facts verified during final_review. Required when status=pass."},
		"risks":                 map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Remaining risks. Required when final_review status=failed."},
	}

	props["project"] = stringProp("Optional project identifier stored with the task.")
	props["device"] = stringProp("Optional device identifier stored with the task.")
	props["steps"] = map[string]any{
		"type": "array", "maxItems": 12, "description": "Concrete task steps.",
		"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"id", "title"}, "properties": map[string]any{"id": stringProp("Stable step id."), "title": stringProp("Human-readable step title.")}},
	}
	return taskManageInputObject(props)

}

func taskManageInputObject(props map[string]any) map[string]any {
	schema := toolcontract.InputObject(props, "action")
	schema["allOf"] = []any{map[string]any{
		"if": map[string]any{
			"properties": map[string]any{"action": map[string]any{"const": "create"}},
			"required":   []string{"action"},
		},
		"then": map[string]any{"required": []string{"title", "goal", "completion_conditions"}},
	}}
	return schema
}

func ManageOutputSchema() map[string]any {
	stringProp := toolcontract.String
	intProp := toolcontract.Integer
	arrayProp := toolcontract.ObjectArray
	objectProp := toolcontract.OpenObject
	props := map[string]any{
		"action":               stringProp("Completed task action."),
		"task_id":              stringProp("Persistent task id returned by create and usable with task lifecycle actions."),
		"task":                 objectProp("Full persistent task state returned only by get."),
		"task_summary":         objectProp("Compact task summary returned by task lifecycle actions."),
		"checkpoint":           objectProp("Saved checkpoint receipt with status, step counts and persistence reference. Use thread_get for the complete thread."),
		"review_status":        stringProp("Final review status when present: not_started, pass, or failed."),
		"final_review":         objectProp("Compact final review state with status and counts."),
		"tasks":                arrayProp("Compact task summaries ordered by most recent update."),
		"count":                intProp("Returned item count."),
		"state_dir":            stringProp("Local ACTOVO task state directory."),
		"next_required_action": stringProp("Concise guidance for checkpoint progress or final review."),
	}
	return toolcontract.OutputObject(props)
}

func InputSchema(name string, _ config.Config) (map[string]any, bool) {
	if name != ToolTaskManage {
		return nil, false
	}
	return ManageInputSchema(), true
}

func OutputSchema(name string, _ config.Config) (map[string]any, bool) {
	if name != ToolTaskManage {
		return nil, false
	}
	return ManageOutputSchema(), true
}
