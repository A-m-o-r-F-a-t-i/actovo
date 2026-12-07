package app

import (
	"context"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcapability "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/capability"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const loadToolBundle = "load_tool_bundle"

func capabilityToolSpecs() []ToolSpec {
	annotations := readOnlyToolAnnotations(false)
	annotations.IdempotentHint = true
	return []ToolSpec{{
		Name: loadToolBundle, DefaultVisible: true,
		Title:       "Load tool bundle",
		Description: "Reveal a named built-in tool bundle for the current conversation. Refresh the host directory before using its tools.",
		Annotations: annotations,
		Contract: func(_ string, _ config.Config) (ToolContract, bool) {
			bundles := toolcapability.Bundles()
			names := make([]string, len(bundles))
			for i, bundle := range bundles {
				names[i] = bundle.Name
			}
			input := toolcontract.InputObject(map[string]any{"bundle": map[string]any{"type": "string", "enum": names}}, "bundle")
			output, _ := toolcapability.OutputSchema(toolcapability.ToolLoad)
			return newToolContract(loadToolBundle, input, output), true
		},
		Handler: func(ctx context.Context, r *Runtime, args map[string]any) (Result, error) {
			return r.loadBuiltinToolBundle(ctx, toolcapability.Request{Action: toolcapability.ActionLoad, Name: stringArg(args, "bundle")})
		},
	}, {
		Name: toolcapability.ToolLoad, Contract: capabilityToolContract,
		Title:       "Load built-in tool bundle",
		Description: "Load a needed built-in bundle from the agentdock_context index once per conversation. Refresh the host tools/list snapshot before calling the revealed tool. Repeated loads return changed=false. Loading changes visibility only; external MCP discovery, permissions and plugin state remain separate.",
		Annotations: annotations,
		Handler: typedToolHandler(toolcapability.ToolLoad, func(ctx context.Context, r *Runtime, request toolcapability.Request) (Result, error) {
			return r.loadBuiltinToolBundle(ctx, request)
		}),
	}}
}

func capabilityToolContract(name string, _ config.Config) (ToolContract, bool) {
	return staticToolContract(name, toolcapability.InputSchema, toolcapability.OutputSchema)
}
