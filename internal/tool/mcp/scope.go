package mcp

import (
	"strings"

	mcpclient "github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp/client"
)

const (
	// ScopeACTOVOBuiltin identifies tools exposed directly by the ACTOVO
	// gateway. They are never members of a nested dynamic MCP catalog.
	ScopeACTOVOBuiltin = "actovo_builtin"
	// ScopeACTOVOMCP identifies tools provided by dynamic MCP servers that are
	// registered inside ACTOVO.
	ScopeACTOVOMCP = "actovo_mcp"
	// InvokeDirect means the caller invokes the already exposed ACTOVO tool.
	InvokeDirect = "direct"
)

func dynamicMCPOrigin(server string) string {
	server = strings.TrimSpace(server)
	if server == "" {
		return ScopeACTOVOMCP
	}
	return ScopeACTOVOMCP + ":" + server
}

func annotateDynamicMCPRoute(result map[string]any, server string) {
	if result == nil {
		return
	}
	result["scope"] = ScopeACTOVOMCP
	result["origin"] = dynamicMCPOrigin(server)
	result["discover_via"] = ToolList
	result["inspect_via"] = ToolInspect
	result["invoke_via"] = ToolCall
}

func annotateDynamicMCPTool(result map[string]any, server, qualifiedName string) {
	annotateDynamicMCPRoute(result, server)
	result["qualified_name"] = qualifiedName
}

func annotateDynamicMCPToolSummary(item *mcpclient.ToolSummary) {
	if item == nil {
		return
	}
	item.Scope = ScopeACTOVOMCP
	item.Origin = dynamicMCPOrigin(item.Server)
	item.InvokeVia = ToolCall
}
