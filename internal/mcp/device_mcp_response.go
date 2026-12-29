package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func thinDeviceMCPResponse(ctx context.Context, arguments map[string]any, result app.Result, failure error) map[string]any {
	response := maps.Clone(asMap(result["canonical_mcp_result"]))
	if len(response) == 0 {
		response = map[string]any{"content": []any{}}
		trace := requesttrace.Read(ctx)
		state, _ := result["execution_state"].(string)
		if state == "" {
			state = "not_executed"
		}
		metadata := map[string]any{"call_id": trace.CallID, "execution_state": state, "delivery": map[string]any{"complete": true}}
		for _, key := range []string{"server", "tool"} {
			if value, ok := arguments[key]; ok {
				metadata[key] = value
			}
		}
		for _, key := range []string{"approval_id", "approval", "required_action"} {
			if value, ok := result[key]; ok {
				metadata[key] = value
			}
		}
		if result["status"] == "pending_approval" {
			metadata["status"] = "pending_approval"
			metadata["executed"] = false
			metadata["error_code"] = "APPROVAL_REQUIRED"
			metadata["stage"] = "approval"
			metadata["retryable"] = false
			metadata["required_action"] = "wait_for_approval"
			if action, _ := result["next_required_action"].(string); action != "" {
				response["content"] = []any{map[string]any{"type": "text", "text": action}}
			}
			response["isError"] = true
		}
		response["_meta"] = map[string]any{"actovo": metadata}
	}
	if failure != nil {
		response["isError"] = true
		meta := maps.Clone(asMap(response["_meta"]))
		actovo := maps.Clone(asMap(meta["actovo"]))
		var failureFact *app.ToolError
		if errors.As(failure, &failureFact) {
			actovo["error_code"] = failureFact.Code
			if failureFact.Category != "" {
				actovo["stage"] = failureFact.Category
			}
			actovo["retryable"] = failureFact.Retryable
			if executed, ok := failureFact.Details["executed"]; ok {
				actovo["executed"] = executed
			}
			if required, ok := failureFact.Details["required_action"]; ok {
				actovo["required_action"] = required
			}
		}
		actovo["message"] = failure.Error()
		meta["actovo"] = actovo
		response["_meta"] = meta
		blocks := envelopeBlocks(response["content"])
		if len(blocks) == 0 {
			response["content"] = []any{map[string]any{"type": "text", "text": failure.Error()}}
		}
	}
	return response
}

func (s *Server) finishDeviceMCPResponse(ctx context.Context, arguments map[string]any, pending *app.ToolResponse, result app.Result, failure error, fields []string) (*mcpsdk.CallToolResult, error) {
	response := projectSelectedResultFields("device_mcp_call", thinDeviceMCPResponse(ctx, arguments, result, failure), fields)
	if _, err := sdkToolResult(response); err != nil {
		return nil, err
	}
	_ = s.runtime.FinishToolResponse(ctx, pending, true)
	additions := pending.CompletedAdditions()
	if len(additions.UserMessages) > 0 || len(additions.CommandCompletions) > 0 || len(additions.TextBlocks) > 0 {
		meta := maps.Clone(asMap(response["_meta"]))
		actovo := maps.Clone(asMap(meta["actovo"]))
		actovo["response_additions"] = additions
		meta["actovo"] = actovo
		response["_meta"] = meta
	}
	size, err := modelEnvelopeChars(response)
	if err != nil {
		return nil, err
	}
	if size > toolcontract.ModelVisibleTotalChars {
		return nil, fmt.Errorf("device MCP result exceeds the model response budget after projection")
	}
	wire, err := sdkToolResult(response)
	if err != nil {
		return nil, err
	}
	large, err := exceedsHubResponseBytes(ctx, wire)
	if err != nil {
		return nil, err
	}
	if large {
		return nil, fmt.Errorf("device MCP result exceeds the Hub response budget of %d bytes after projection", hubResponseByteLimit)
	}
	s.runtime.RecordToolResponse(pending, response)
	return wire, nil
}
