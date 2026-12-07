package app

import (
	"context"
	"encoding/json"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"

	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func (r *Runtime) prepareMCPExecution(ctx context.Context, prepared *preparedExecution) error {
	if prepared == nil || !isDeviceMCPBusinessTool(prepared.spec.Name) {
		return nil
	}
	var request toolmcp.CallRequest
	var err error
	ctx = activity.WithBinding(ctx, prepared.state.binding)
	if prepared.spec.Name == deviceMCPCall {
		request, err = deviceMCPCallRequest(prepared.args)
	} else {
		err = decodeToolInput("mcp_tool_call", prepared.args, &request)
		if err == nil {
			ctx, err = r.prepareManagedMCPRetry(ctx, prepared)
		}
	}
	if err != nil {
		return err
	}
	fixed, err := r.dynamicMCP.PrepareCall(ctx, request)
	if err != nil {
		return err
	}
	if expected := stringArg(prepared.args, "expected_schema_digest"); expected != "" && expected != fixed.Summary().ToolSchemaDigest {
		return toolErrorDetails("MCP_SCHEMA_CHANGED", "The target schema changed. Describe the exact tool again.", "conflict", map[string]any{"executed": false})
	}
	prepared.mcpCall = fixed
	return nil
}

func (r *Runtime) validatePreparedMCPExecution(ctx context.Context, prepared *preparedExecution) error {
	if prepared == nil || !isDeviceMCPBusinessTool(prepared.spec.Name) {
		return nil
	}
	if prepared.mcpCall == nil {
		return toolErrorDetails("MCP_PREPARED_CALL_REQUIRED", "prepared MCP call is missing", "validation", map[string]any{"executed": false})
	}
	return r.dynamicMCP.ValidatePreparedCall(ctx, prepared.mcpCall)
}

func bindPreparedMCPExecution(ctx context.Context, prepared *preparedExecution) context.Context {
	if prepared == nil || prepared.mcpCall == nil {
		return ctx
	}
	return toolmcp.WithPreparedCall(ctx, prepared.mcpCall)
}

func preparedMCPExecutionSummary(prepared *preparedExecution) string {
	if prepared == nil || prepared.mcpCall == nil {
		return ""
	}
	raw, err := json.Marshal(prepared.mcpCall.Summary())
	if err != nil {
		return ""
	}
	return string(raw)
}

func isDeviceMCPBusinessTool(name string) bool {
	return name == "mcp_tool_call" || name == deviceMCPCall
}
