package mcp

import (
	"context"

	toolcapability "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/capability"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const HubPath = "/mcp/hub"
const hubResponseByteLimit = 48 << 10
const hubResponseCharLimit = hubResponseByteLimit / 4

var hubCatalogTools = map[string]string{
	"mcp_hub_search":       "device_mcp_search_tools",
	"mcp_hub_describe":     "device_mcp_describe_tools",
	"mcp_hub_call":         "device_mcp_call",
	"continue_tool_result": "continue_tool_result",
}

func HubCatalogTool(name string) bool { return hubCatalogTools[name] != "" }

type hubCatalogKey struct{}

func WithHubCatalog(ctx context.Context) context.Context {
	return context.WithValue(ctx, hubCatalogKey{}, true)
}

func (s *Server) filterBuiltinToolDirectory(ctx context.Context, result mcpsdk.Result) mcpsdk.Result {
	listed, ok := result.(*mcpsdk.ListToolsResult)
	if !ok || listed == nil || s == nil || s.runtime == nil {
		return result
	}
	copy := *listed
	copy.Tools = make([]*mcpsdk.Tool, 0, len(listed.Tools))
	hub, _ := ctx.Value(hubCatalogKey{}).(bool)
	for _, tool := range listed.Tools {
		if tool == nil || !s.runtime.BuiltinToolVisible(ctx, tool.Name) {
			continue
		}
		if !hub {
			copy.Tools = append(copy.Tools, tool)
			continue
		}
		for alias, canonical := range hubCatalogTools {
			if tool.Name == canonical {
				clone := *tool
				clone.Name = alias
				copy.Tools = append(copy.Tools, &clone)
				break
			}
		}
	}
	return &copy
}

// Loading a conversation-scoped bundle changes only the per-request directory
// projection. Re-register one stable loader descriptor to emit a single global
// tools/list_changed notification; each client then receives its own filtered list.
func (s *Server) refreshBuiltinToolDirectory() {
	if s == nil || s.sdk == nil || s.runtime == nil {
		return
	}
	definition, ok := s.runtime.ToolDefinition(toolcapability.ToolLoad)
	if !ok {
		return
	}
	s.toolMu.Lock()
	s.registerTool(definition)
	if s.registeredTools == nil {
		s.registeredTools = map[string]struct{}{}
	}
	s.registeredTools[definition.Name] = struct{}{}
	s.toolMu.Unlock()
}
