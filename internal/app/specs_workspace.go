package app

import (
	"context"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	toolworkspace "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/workspace"
)

const workspaceListTool = "workspace__list"

func workspaceRegistrationAction(name string) string {
	switch name {
	case workspaceListTool, "workspace__register", "workspace__update", "workspace__remove":
		return strings.TrimPrefix(name, "workspace__")
	default:
		return ""
	}
}

func workspaceToolSpecs() []ToolSpec {
	specs := []ToolSpec{{Name: toolworkspace.ToolManage, InternalOnly: true, Title: "Manage workspaces", Description: "Register and inspect project workspaces, resolve source/artifact/scratch/cache paths, and declare one-call external targets. Bind returned workspace_id to tasks and execution tools; this is path routing, not a shell sandbox.", Contract: func(name string, cfg config.Config) (ToolContract, bool) {
		input, ok := toolworkspace.InputSchema(name, cfg)
		if !ok {
			return ToolContract{}, false
		}
		output, ok := toolworkspace.OutputSchema(name, cfg)
		return newToolContract(name, input, output), ok
	}, Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler(toolworkspace.ToolManage, func(ctx context.Context, r *Runtime, request toolworkspace.Request) (Result, error) {
		return r.workspaceTools.Manage(ctx, request)
	})}}
	const writable = "name project kind runtime wsl_distribution root default_workdir artifact_root scratch_root cache_root"
	for _, definition := range []struct {
		action, title, description, fields string
		required                           []string
	}{
		{"list", "List workspaces", "List registered workspaces and their current metadata.", "", nil},
		{"register", "Register workspace", "Persist a workspace registration for the supplied root.", writable + " create_root", []string{"root"}},
		{"update", "Update workspace registration", "Update a workspace registration using its current revision.", "workspace_id expected_revision " + writable, []string{"workspace_id", "expected_revision"}},
		{"remove", "Remove workspace registration", "Remove a workspace registration while preserving its files.", "workspace_id expected_revision", []string{"workspace_id", "expected_revision"}},
	} {
		name := "workspace__" + definition.action
		annotations := mutatingToolAnnotations(definition.action == "remove", false)
		if name == workspaceListTool {
			annotations = readOnlyToolAnnotations(false)
		}
		specs = append(specs, ToolSpec{
			Name: name, Title: definition.title, Description: definition.description, Annotations: annotations,
			Contract: func(name string, cfg config.Config) (ToolContract, bool) {
				input, _ := toolworkspace.InputSchema(toolworkspace.ToolManage, cfg)
				standard := input["properties"].(map[string]any)
				properties := make(map[string]any)
				for _, field := range strings.Fields(definition.fields) {
					properties[field] = standard[field]
				}
				output, _ := toolworkspace.OutputSchema(toolworkspace.ToolManage, cfg)
				return newToolContract(name, toolcontract.InputObject(properties, definition.required...), output), true
			},
			Handler: typedToolHandler(name, func(ctx context.Context, r *Runtime, request toolworkspace.Request) (Result, error) {
				if definition.action == "remove" {
					return r.workspaceTools.Remove(ctx, request)
				}
				request.Action = definition.action
				if definition.action == "update" {
					request.Action = "register"
				}
				result, err := r.workspaceTools.Manage(ctx, request)
				if err == nil {
					result["action"] = definition.action
				}
				return result, err
			}),
		})
	}
	return specs
}
