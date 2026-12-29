package mcp

import (
	"context"
	"strings"

	toolcapability "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/capability"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const HubPath = "/mcp/hub"
const HubDirectPath = "/mcp/hub/direct"
const hubResponseByteLimit = 48 << 10
const hubResponseCharLimit = hubResponseByteLimit / 4

var hubCatalogTools = map[string]string{
	"mcp_hub_search":       "device_mcp_search_tools",
	"mcp_hub_describe":     "device_mcp_describe_tools",
	"mcp_hub_call":         "device_mcp_call",
	"continue_tool_result": "continue_tool_result",
}

func HubCatalogTool(name string) bool { return hubCatalogTools[name] != "" }

func HubDirectTool(name string) bool {
	return name == "continue_tool_result" || strings.HasPrefix(name, "hub_direct_")
}

type hubCatalogKey struct{}
type hubDirectKey struct{}
type toolDirectoryScopeKey struct{}

func WithToolDirectoryScope(ctx context.Context, allow func(*mcpsdk.Tool) bool) context.Context {
	if earlier, _ := ctx.Value(toolDirectoryScopeKey{}).(func(*mcpsdk.Tool) bool); earlier != nil {
		current := allow
		allow = func(tool *mcpsdk.Tool) bool { return earlier(tool) && current(tool) }
	}
	return context.WithValue(ctx, toolDirectoryScopeKey{}, allow)
}

func filterScopedToolDirectory(ctx context.Context, result mcpsdk.Result) {
	allow, _ := ctx.Value(toolDirectoryScopeKey{}).(func(*mcpsdk.Tool) bool)
	listed, ok := result.(*mcpsdk.ListToolsResult)
	if allow == nil || !ok || listed == nil {
		return
	}
	tools := make([]*mcpsdk.Tool, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		if tool != nil && allow(tool) {
			tools = append(tools, tool)
		}
	}
	listed.Tools = tools
}

func WithHubCatalog(ctx context.Context) context.Context {
	return context.WithValue(ctx, hubCatalogKey{}, true)
}

func WithHubDirect(ctx context.Context) context.Context {
	return context.WithValue(WithHubCatalog(ctx), hubDirectKey{}, true)
}

func (s *Server) filterBuiltinToolDirectory(ctx context.Context, result mcpsdk.Result) mcpsdk.Result {
	listed, ok := result.(*mcpsdk.ListToolsResult)
	if !ok || listed == nil || s == nil || s.runtime == nil {
		return result
	}
	copy := *listed
	copy.Tools = make([]*mcpsdk.Tool, 0, len(listed.Tools))
	hub, _ := ctx.Value(hubCatalogKey{}).(bool)
	direct, _ := ctx.Value(hubDirectKey{}).(bool)
	for _, tool := range listed.Tools {
		if tool == nil || !s.runtime.BuiltinToolVisible(ctx, tool.Name) {
			continue
		}
		if !hub {
			copy.Tools = append(copy.Tools, tool)
			continue
		}
		if direct && tool.Name != "continue_tool_result" {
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
