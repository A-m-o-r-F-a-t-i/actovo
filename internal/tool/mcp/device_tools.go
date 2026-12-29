package mcp

import (
	"context"
	"maps"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/capabilityrouting"
	mcpclient "github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp/client"
)

type DeviceToolSelector struct {
	Server            string `json:"server"`
	Tool              string `json:"tool"`
	KnownSchemaDigest string `json:"known_schema_digest,omitempty"`
}

func (s *Service) DeviceCatalog(ctx context.Context, server string) (mcpclient.Catalog, error) {
	if !exactServerName(server) {
		return mcpclient.Catalog{}, toolErrorDetails("MCP_SERVER_INVALID", "Use the exact device MCP server name.", "validation", nil)
	}
	if err := s.ensureAvailable(server); err != nil {
		return mcpclient.Catalog{}, err
	}
	catalog, err := s.mcpClients.Catalog(ctx, server)
	if err != nil {
		return catalog, dynamicMCPToolError(err)
	}
	if err := s.observeReviewCatalog(ctx, catalog); err != nil {
		return catalog, err
	}
	plugin := s.pluginName(server)
	if capabilityrouting.IsComputerUseServer(plugin, server) {
		catalog.Tools = maps.Clone(catalog.Tools)
		for name, tool := range catalog.Tools {
			tool.Description = capabilityrouting.ToolDescription(plugin, server+":"+name, tool.Description)
			catalog.Tools[name] = tool
		}
	}
	return catalog, nil
}

func (s *Service) SearchDeviceTools(ctx context.Context, query, server string, limit int) (Result, error) {
	if server != "" {
		if !exactServerName(server) {
			return nil, toolErrorDetails("MCP_SERVER_INVALID", "Use the exact device MCP server name.", "validation", nil)
		}
		if err := s.ensureAvailable(server); err != nil {
			return nil, err
		}
	}
	found, err := s.mcpClients.SearchCatalogsFiltered(ctx, query, server, limit, func(name string) bool {
		return s.ensureAvailable(name) == nil &&
			(server != "" || !capabilityrouting.RequiresExplicitMCPSelection(s.pluginName(name), name))
	})
	if err != nil {
		return nil, dynamicMCPToolError(err)
	}
	tools := make([]map[string]any, 0, len(found.Tools))
	for _, tool := range found.Tools {
		description := capabilityrouting.ToolDescription(s.pluginName(tool.Server), tool.Server+":"+tool.Name, tool.Description)
		tools = append(tools, deviceToolSummary(tool.Server, tool.Name, description, tool.SchemaDigest, tool.Annotations))
	}
	return Result{"domain": "actovo_device_mcp", "tools": tools, "complete": found.Complete}, nil
}

func (s *Service) DescribeDeviceTools(ctx context.Context, selectors []DeviceToolSelector) (Result, error) {
	catalogs := make(map[string]mcpclient.Catalog)
	failures := make(map[string]error)
	descriptions := make([]map[string]any, 0, len(selectors))
	for _, selector := range selectors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		catalog, known := catalogs[selector.Server]
		if !known {
			catalog, failures[selector.Server] = s.DeviceCatalog(ctx, selector.Server)
			catalogs[selector.Server] = catalog
		}
		item := map[string]any{"server": selector.Server, "tool": selector.Tool}
		tool, exists := catalog.Tools[selector.Tool]
		switch {
		case failures[selector.Server] != nil:
			item["error"] = failures[selector.Server].Error()
		case !exists:
			item["code"] = "MCP_TOOL_NOT_FOUND"
			if !catalog.Complete {
				item["code"] = "MCP_CATALOG_INCOMPLETE"
			}
		default:
			digest, err := mcpclient.ToolSchemaDigest(tool)
			if err != nil {
				return nil, err
			}
			item["schema_digest"], item["catalog_revision"] = digest, catalog.Revision
			if digest == selector.KnownSchemaDigest {
				item["not_modified"] = true
			} else {
				item["description"], item["annotations"] = tool.Description, tool.Annotations
				item["inputSchema"] = tool.InputSchema
				if tool.OutputSchema != nil {
					item["outputSchema"] = tool.OutputSchema
				}
			}
		}
		descriptions = append(descriptions, item)
	}
	return Result{"domain": "actovo_device_mcp", "tools": descriptions}, nil
}

func (s *Service) CallCanonical(ctx context.Context, request CallRequest) (map[string]any, error) {
	validated, err := s.validateCallRequest(request)
	if err != nil {
		return nil, err
	}
	prepared := preparedCallFromContext(ctx)
	if !preparedCallMatches(prepared, validated) {
		return nil, preparedCallMismatch(validated)
	}
	result, err := s.mcpClients.CallPrepared(withToolCallIntent(ctx, prepared.intent), prepared.client)
	return result, dynamicMCPToolError(err)
}

func DeviceToolSummaries(catalog mcpclient.Catalog) ([]map[string]any, error) {
	result := make([]map[string]any, 0, len(catalog.Tools))
	for _, name := range catalog.Names() {
		tool := catalog.Tools[name]
		digest, err := mcpclient.ToolSchemaDigest(tool)
		if err != nil {
			return nil, err
		}
		result = append(result, deviceToolSummary(catalog.Server, name, tool.Description, digest, tool.Annotations))
	}
	return result, nil
}

func deviceToolSummary(server, tool, description, digest string, annotations map[string]any) map[string]any {
	item := map[string]any{
		"server": server, "tool": tool, "description": mcpclient.OneLineDescription(description), "schema_digest": digest,
	}
	if annotations != nil {
		item["annotations"] = annotations
	}
	return item
}

func exactServerName(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && !strings.ContainsAny(value, ":/\\")
}
