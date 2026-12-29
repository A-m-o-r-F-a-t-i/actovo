package capability

import (
	"fmt"
	"sort"
	"strings"

	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const (
	ToolLoad                  = "capability_load"
	ActionList                = "list"
	ActionLoad                = "load"
	BundleTaskLifecycle       = "task-lifecycle"
	BundleWorkspaceManagement = "workspace-management"
	BundleSystemManagement    = "system-management"
	BundleArtifactPublishing  = "artifact-publishing"
	BundleWorkspaceAnalysis   = "workspace-analysis"
	BundleOffice              = "office"
)

type Bundle struct {
	Name        string
	Description string
	Tools       []string
}

type Request struct {
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
}

var builtinBundles = []Bundle{
	{
		Name:        "browser",
		Description: "Inspect web pages using isolated Chromium accessibility snapshots and browser diagnostics.",
		Tools:       []string{"browser_inspect"},
	},
	{
		Name:        BundleTaskLifecycle,
		Description: "Resume or create durable tasks and record recovery checkpoints and completion.",
		Tools:       []string{"task__list", "task__get", "task__create", "task__resume", "task__set_current", "task__checkpoint", "task__block", "task__final_review", "task__complete", "task__archive", "task__thread_list", "task__thread_get", "task__thread_create", "task__thread_switch", "worktree_task"},
	},
	{
		Name:        BundleWorkspaceManagement,
		Description: "List, register, update and remove persistent workspace registrations.",
		Tools:       []string{"workspace__list", "workspace__register", "workspace__update", "workspace__remove"},
	},
	{
		Name:        BundleSystemManagement,
		Description: "Configure dynamic MCP servers, plugins, installed Skill packages, and explicit raw MCP diagnostics.",
		Tools:       []string{"mcp_manage", "plugin_manage", "skill_package", "mcp_result_raw"},
	},
	{
		Name:        BundleWorkspaceAnalysis,
		Description: "Find files, read source symbols, query structured data, and inspect Git within the selected workspace.",
		Tools:       []string{"find_files", "get_file_outline", "query_structured_data", "git_inspect"},
	},
	{
		Name:        BundleOffice,
		Description: "Read and edit Office documents and inspect PDF pages in the selected workspace.",
		Tools:       []string{"read_office_document", "edit_office_document", "read_pdf_page"},
	},
	{
		Name:        "android-device",
		Description: "Read and act on an enrolled Android device through its verified backend.",
		Tools:       []string{"android_device_read", "android_device_act"},
	},
	{
		Name:        "recall",
		Description: "Search, read, and update entries on the configured Recall authority.",
		Tools:       []string{"recall_search", "recall_query_tasks", "recall_read", "recall_write", "recall_maintain", "private_note_manage", "save_session_checkpoint", "load_session_checkpoint"},
	},
	{
		Name:        BundleArtifactPublishing,
		Description: "Publish a local file or directory as a signed ACTOVO artifact.",
		Tools:       []string{"file_publish", "expose_port"},
	},
}

func Bundles() []Bundle {
	items := make([]Bundle, len(builtinBundles))
	for index, bundle := range builtinBundles {
		items[index] = bundle
		items[index].Tools = append([]string(nil), bundle.Tools...)
	}
	return items
}

func ByName(name string) (Bundle, bool) {
	name = strings.TrimSpace(name)
	for _, bundle := range builtinBundles {
		if bundle.Name == name {
			bundle.Tools = append([]string(nil), bundle.Tools...)
			return bundle, true
		}
	}
	return Bundle{}, false
}

func ForTool(name string) (Bundle, bool) {
	for _, bundle := range builtinBundles {
		for _, tool := range bundle.Tools {
			if tool == name {
				bundle.Tools = append([]string(nil), bundle.Tools...)
				return bundle, true
			}
		}
	}
	return Bundle{}, false
}

func Validate(request Request) error {
	request.Action = strings.TrimSpace(request.Action)
	request.Name = strings.TrimSpace(request.Name)
	switch request.Action {
	case ActionList:
		if request.Name != "" {
			return fmt.Errorf("name is only valid for action=load")
		}
		return nil
	case ActionLoad:
		if _, ok := ByName(request.Name); !ok {
			return fmt.Errorf("unknown built-in tool bundle %q", request.Name)
		}
		return nil
	default:
		return fmt.Errorf("unsupported capability_load action %q", request.Action)
	}
}

func InputSchema(name string) (map[string]any, bool) {
	if name != ToolLoad {
		return nil, false
	}
	bundleNames := make([]string, 0, len(builtinBundles))
	for _, bundle := range builtinBundles {
		bundleNames = append(bundleNames, bundle.Name)
	}
	sort.Strings(bundleNames)
	properties := map[string]any{
		"action": map[string]any{
			"type": "string", "enum": []string{ActionList, ActionLoad},
			"description": "List built-in bundles or load one for the current authenticated conversation.",
		},
		"name": map[string]any{
			"type": "string", "enum": bundleNames,
			"description": "Exact bundle name; required only for action=load.",
		},
	}
	schema := toolcontract.InputObject(properties, "action")
	schema["allOf"] = []any{map[string]any{
		"if": map[string]any{
			"properties": map[string]any{"action": map[string]any{"const": ActionLoad}},
			"required":   []string{"action"},
		},
		"then": map[string]any{"required": []string{"name"}},
	}}
	return schema, true
}

func OutputSchema(name string) (map[string]any, bool) {
	if name != ToolLoad {
		return nil, false
	}
	bundleItem := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"name", "description", "loaded", "tool_count"},
		"properties": map[string]any{
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"loaded":      map[string]any{"type": "boolean"},
			"tool_count":  map[string]any{"type": "integer", "minimum": 0},
			"tools": map[string]any{
				"type": "array", "items": map[string]any{"type": "string"},
			},
		},
	}
	return toolcontract.OutputObject(map[string]any{
		"action":            map[string]any{"type": "string", "enum": []string{ActionList, ActionLoad}},
		"scoped":            map[string]any{"type": "boolean"},
		"changed":           map[string]any{"type": "boolean"},
		"directory_changed": map[string]any{"type": "boolean"},
		"bundles": map[string]any{
			"type": "array", "maxItems": len(builtinBundles), "items": bundleItem,
		},
		"loaded":                map[string]any{"type": "boolean"},
		"bundle":                map[string]any{"type": "string"},
		"tool_catalog_revision": map[string]any{"type": "string"},
		"host_refresh_required": map[string]any{"type": "boolean"},
		"execution_performed":   map[string]any{"type": "boolean"},
		"required_action":       toolcontract.OpenObject("Host directory refresh required before the original business call."),
		"loaded_bundle":         map[string]any{"type": "string"},
		"revealed_tools":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"next_required_action":  map[string]any{"type": "string"},
	}, "action", "scoped", "changed", "directory_changed", "bundles"), true
}
