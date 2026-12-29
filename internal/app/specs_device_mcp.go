package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

const (
	deviceMCPList     = "device_mcp_list_tools"
	deviceMCPSearch   = "device_mcp_search_tools"
	deviceMCPDescribe = "device_mcp_describe_tools"
	deviceMCPCall     = "device_mcp_call"
)

func deviceMCPToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: deviceMCPList, DefaultVisible: true, Title: "List device MCP tools", Description: "List concise tool summaries for one exact device MCP server. Follow page.next_cursor with the same server.", Contract: deviceMCPContract, Annotations: readOnlyToolAnnotations(true), Handler: runtimeDeviceMCPList},
		{Name: deviceMCPSearch, DefaultVisible: true, Title: "Search device MCP tools", Description: "Search the device MCP catalog for a capability. Returns summaries; describe selected tools to obtain their schemas.", Contract: deviceMCPContract, Annotations: readOnlyToolAnnotations(true), Handler: runtimeDeviceMCPSearch},
		{Name: deviceMCPDescribe, DefaultVisible: true, Title: "Describe device MCP tools", Description: "Get the complete schemas of selected exact server and tool pairs. Reuse the schema digest while unchanged.", Contract: deviceMCPContract, Annotations: readOnlyToolAnnotations(true), Handler: typedToolHandler(deviceMCPDescribe, runtimeDeviceMCPDescribe)},
		{Name: deviceMCPCall, DefaultVisible: true, Title: "Call a device MCP tool", Description: "Call one exact device MCP server and tool with its business arguments. Pass a known schema digest to reject changed contracts.", Contract: deviceMCPContract, Annotations: mutatingToolAnnotations(true, true), Handler: runtimeDeviceMCPCall},
	}
}

func deviceMCPContract(name string, _ config.Config) (ToolContract, bool) {
	server := map[string]any{"type": "string", "minLength": 1, "pattern": `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`}
	tool := map[string]any{"type": "string", "minLength": 1}
	digest := toolcontract.String("Exact schema digest from device_mcp_describe_tools.")
	var input map[string]any
	switch name {
	case deviceMCPList:
		input = toolcontract.InputObject(map[string]any{
			"server": server, "limit": toolcontract.BoundedInteger("Number of tools per catalog page.", 1, 100),
			"cursor": toolcontract.String("Collection cursor from page.next_cursor."),
		}, "server")
	case deviceMCPSearch:
		input = toolcontract.InputObject(map[string]any{
			"query": tool, "server": server, "limit": toolcontract.BoundedInteger("Maximum summaries.", 1, 20),
		}, "query")
	case deviceMCPDescribe:
		item := toolcontract.InputObject(map[string]any{"server": server, "tool": tool, "known_schema_digest": digest}, "server", "tool")
		input = toolcontract.InputObject(map[string]any{
			"tools": map[string]any{"type": "array", "minItems": 1, "maxItems": 16, "items": item},
		}, "tools")
	case deviceMCPCall:
		input = toolcontract.InputObject(map[string]any{
			"server": server, "tool": tool, "arguments": toolcontract.OpenObject("Business input validated by the target MCP schema."),
			"expected_schema_digest": digest, "interaction_intent": toolcontract.String("Explicit desktop_gui intent for computer use tools."),
			"effect":        map[string]any{"type": "string", "enum": []string{"read", "write", "destructive"}},
			"intent_reason": map[string]any{"type": "string", "maxLength": 256},
		}, "server", "tool", "arguments")
	default:
		return ToolContract{}, false
	}
	return newToolContract(name, input, toolcontract.OpenObject("Device MCP tool output.")), true
}

func runtimeDeviceMCPList(ctx context.Context, runtime *Runtime, input map[string]any) (Result, error) {
	server := stringArg(input, "server")
	cursor := stringArg(input, "cursor")
	if cursor != "" {
		return runtime.deviceMCPCatalogPage(ctx, server, cursor, integerArgument(input["limit"]))
	}
	limit := toolcontractLimit(input, "limit", 50)
	catalog, err := runtime.dynamicMCP.DeviceCatalog(ctx, server)
	if err != nil {
		return nil, err
	}
	rows, err := toolmcp.DeviceToolSummaries(catalog)
	if err != nil {
		return nil, err
	}
	result := Result{"domain": "actovo_device_mcp", "server": server, "catalog_revision": catalog.Revision, "complete": catalog.Complete, "tools": rows}
	if len(rows) <= limit {
		result["page"] = map[string]any{"limit": limit, "total": len(rows)}
		return result, nil
	}
	_, encoded, err := cloneStructuredResult(result)
	if err != nil {
		return nil, err
	}
	revision, _ := ctx.Value(toolResultPermissionRevision{}).(uint64)
	snapshot, err := runtime.storeStructuredSnapshot(&structuredOutputSnapshot{
		Tool: deviceMCPList, Binding: activity.FromContext(ctx), Encoded: encoded, PermissionRevision: revision,
		PageBudget: limit,
	})
	if err != nil {
		return nil, err
	}
	next, err := runtime.newStructuredCursor(snapshot.ID, structuredPageState{ItemIndex: limit})
	if err != nil {
		return nil, err
	}
	result["tools"], result["page"] = rows[:limit], map[string]any{"limit": limit, "total": len(rows), "next_cursor": next}
	return result, nil
}

func runtimeDeviceMCPSearch(ctx context.Context, runtime *Runtime, input map[string]any) (Result, error) {
	return runtime.dynamicMCP.SearchDeviceTools(ctx, stringArg(input, "query"), stringArg(input, "server"), toolcontractLimit(input, "limit", 5))
}

type deviceMCPDescribeInput struct {
	Tools []toolmcp.DeviceToolSelector `json:"tools"`
}

func runtimeDeviceMCPDescribe(ctx context.Context, runtime *Runtime, input deviceMCPDescribeInput) (Result, error) {
	return runtime.dynamicMCP.DescribeDeviceTools(ctx, input.Tools)
}

func deviceMCPCallRequest(input map[string]any) (toolmcp.CallRequest, error) {
	server, tool := stringArg(input, "server"), stringArg(input, "tool")
	if tool == "" || tool != strings.TrimSpace(tool) || server == "" {
		return toolmcp.CallRequest{}, toolError("MCP_TOOL_NAME_INVALID", "Use the exact server and tool from the device MCP catalog.", "validation")
	}
	return toolmcp.CallRequest{
		Name: server + ":" + tool, Arguments: modelObject(input["arguments"]), InteractionIntent: stringArg(input, "interaction_intent"),
		Intent: stringArg(input, "effect"), IntentReason: stringArg(input, "intent_reason"),
	}, nil
}

func runtimeDeviceMCPCall(ctx context.Context, runtime *Runtime, input map[string]any) (Result, error) {
	request, err := deviceMCPCallRequest(input)
	if err != nil {
		return nil, err
	}
	raw, err := runtime.dynamicMCP.CallCanonical(ctx, request)
	binding := activity.FromContext(ctx)
	state := "succeeded"
	var toolErr *ToolError
	if err != nil {
		state = "unknown"
		if raw != nil {
			state = "failed"
		} else if errors.As(err, &toolErr) && toolErr.Details["executed"] == false {
			state = "not_executed"
		}
	}
	if raw["isError"] == true {
		state = "failed"
	}
	out := Result{"execution_state": state, "executed": state != "not_executed"}
	if raw == nil {
		return out, err
	}
	capture := runtime.retainMCPRawResult(ctx, binding.CallID, deviceMCPCall, raw, request.Arguments)
	out["capture"] = capture
	projected := maps.Clone(raw)
	deduplicated := false
	if structured := projected["structuredContent"]; structured != nil && err == nil {
		if blocks, ok := projected["content"].([]any); ok {
			kept := make([]any, 0, len(blocks))
			for _, rawBlock := range blocks {
				block := modelObject(rawBlock)
				if block["type"] == "text" && toolmcp.JSONTextMatches(stringArg(block, "text"), structured) {
					deduplicated = true
					continue
				}
				kept = append(kept, rawBlock)
			}
			projected["content"] = kept
		}
	}
	metadata := maps.Clone(modelObject(projected["_meta"]))
	if metadata == nil {
		metadata = map[string]any{}
	}
	delivery := map[string]any{"complete": true}
	actovoMeta := map[string]any{
		"call_id": binding.CallID, "server": input["server"], "tool": input["tool"],
		"execution_state": state, "delivery": delivery,
	}
	if deduplicated {
		actovoMeta["deduplicated_representation"] = true
	}
	metadata["actovo"] = actovoMeta
	projected["_meta"] = metadata
	if projected["content"] == nil {
		projected["content"] = []any{}
	}
	out["canonical_mcp_result"] = projected
	if err == nil {
		if projectErr := runtime.retainDeviceMCPDelivery(ctx, binding, projected, delivery); projectErr != nil {
			return out, projectErr
		}
	}
	return out, err
}

func toolcontractLimit(input map[string]any, key string, fallback int) int {
	if n := integerArgument(input[key]); n > 0 {
		return n
	}
	return fallback
}

func (r *Runtime) deviceMCPCatalogPage(ctx context.Context, server, cursor string, limit int) (Result, error) {
	position, snapshot, err := r.retainedCursor(cursor)
	if err != nil {
		return nil, err
	}
	if snapshot.Tool != deviceMCPList {
		return nil, toolError("CURSOR_KIND_MISMATCH", "Use the cursor returned by this catalog list.", "validation")
	}
	revision, _ := ctx.Value(toolResultPermissionRevision{}).(uint64)
	if err := r.authorizeCursorScope(ctx, snapshot, activity.FromContext(ctx), revision); err != nil {
		return nil, err
	}
	result, err := decodeStructuredResult(snapshot.Encoded)
	if err != nil {
		return nil, err
	}
	if result["server"] != server || limit != 0 && limit != snapshot.PageBudget {
		return nil, toolError("INVALID_ARGUMENTS", "Reuse the original catalog server and page limit.", "validation")
	}
	limit = snapshot.PageBudget
	rows, _ := result["tools"].([]any)
	index := position.ItemIndex
	end := min(index+limit, len(rows))
	page := map[string]any{"limit": limit, "total": len(rows)}
	if end < len(rows) {
		next, nextErr := r.newStructuredCursor(snapshot.ID, structuredPageState{ItemIndex: end})
		if nextErr != nil {
			return nil, nextErr
		}
		page["next_cursor"] = next
	}
	result["tools"], result["page"] = rows[index:end], page
	return result, nil
}

func (r *Runtime) retainDeviceMCPDelivery(ctx context.Context, binding activity.Binding, result map[string]any, delivery map[string]any) error {
	chars, err := toolcontract.JSONChars(result)
	if err != nil {
		return err
	}
	limit := r.resultPageLimit(ctx, 0)
	if chars <= limit-1024 {
		return nil
	}
	actual := maps.Clone(result)
	delete(actual, "_meta")
	body, err := json.Marshal(actual)
	if err != nil {
		return err
	}
	base := maps.Clone(result)
	delete(base, "structuredContent")
	base["content"] = []any{}
	_, metadata, err := cloneStructuredResult(base)
	if err != nil {
		return err
	}
	revision, _ := ctx.Value(toolResultPermissionRevision{}).(uint64)
	now := time.Now()
	snapshot, err := r.storeStructuredSnapshot(&structuredOutputSnapshot{
		Tool: deviceMCPCall, Binding: binding, FileText: string(body), Encoded: metadata, PermissionRevision: revision,
		PageBudget: limit, CreatedAt: now, ExpiresAt: now.Add(structuredSnapshotTTL),
	})
	if err != nil {
		return err
	}
	cursor, err := r.newStructuredCursor(snapshot.ID, structuredPageState{})
	if err != nil {
		return err
	}
	delete(result, "structuredContent")
	result["content"] = []any{}
	delivery["complete"] = false
	delivery["continuation"] = map[string]any{"cursor": cursor}
	return nil
}

func (r *Runtime) continueDeviceMCPResult(snapshot *structuredOutputSnapshot, position structuredOutputCursor, result Result, limit int) (Result, error) {
	metadata := modelObject(result["_meta"])
	actovo := modelObject(metadata["actovo"])
	overhead, err := toolcontract.JSONChars(result)
	if err != nil {
		return nil, err
	}
	text := snapshot.FileText[position.ItemIndex:]
	content := toolcontract.JSONTextPrefix(text, limit-overhead-1024)
	if text != "" && content == "" {
		return nil, toolError("CURSOR_NO_PROGRESS", "The page limit is too small to carry retained MCP data.", "validation")
	}
	result["content"] = []any{map[string]any{"type": "text", "text": content}}
	end := position.ItemIndex + len(content)
	delivery := map[string]any{"complete": end == len(snapshot.FileText), "fragment_encoding": "json", "byte_start": position.ItemIndex, "byte_end": end}
	if end < len(snapshot.FileText) {
		next, nextErr := r.newStructuredCursor(snapshot.ID, structuredPageState{ItemIndex: end})
		if nextErr != nil {
			return nil, nextErr
		}
		delivery["continuation"] = map[string]any{"cursor": next}
	}
	actovo["delivery"] = delivery
	return Result{"canonical_mcp_result": result}, nil
}
