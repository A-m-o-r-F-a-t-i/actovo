package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	mcpclient "github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp/client"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
	sdkjsonrpc "github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) observeDiscovery(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
	return func(ctx context.Context, method string, request mcpsdk.Request) (mcpsdk.Result, error) {
		// The SDK rejects an unknown tool before its registered handler runs.
		// Retain that failed attempt at ingress while leaving protocol errors to SDK.
		if method == "tools/call" {
			if params, ok := request.GetParams().(*mcpsdk.CallToolParamsRaw); ok && params != nil {
				if direct, _ := ctx.Value(hubDirectKey{}).(bool); direct && params.Name != "continue_tool_result" {
					var err error
					ctx, err = s.bindDirectTool(ctx, params)
					if err != nil {
						return nil, err
					}
				} else if hub, _ := ctx.Value(hubCatalogKey{}).(bool); hub && HubCatalogTool(params.Name) {
					// 路由经 HTTP 校验后统一进入现有权限、审核和分页执行路径。
					params.Name = hubCatalogTools[params.Name]
				}
				if _, known := s.runtime.ToolDefinition(params.Name); !known {
					origin, err := requestConversationContext(ctx, params.Meta)
					message := "unknown tool"
					if err != nil {
						message = err.Error()
					}
					_, _ = s.runtime.RejectToolCall(origin, params.Name, message)
					requesttrace.Stage(ctx, "tool_resolution")
				}
			}
			return next(ctx, method, request)
		}
		switch method {
		case "tools/list", "resources/list", "resources/read", "prompts/list", "prompts/get":
		default:
			return next(ctx, method, request)
		}
		if meta := safeRequestMeta(request); meta != nil {
			if host, ok := meta["openai/session"].(string); ok && host != "" && len(host) <= 1024 {
				source := activity.SourceFromContext(ctx)
				source.Provider = "openai"
				source.HostConversationID = host
				ctx = activity.WithSource(ctx, source)
			}
		}
		var result mcpsdk.Result
		_, err := s.runtime.ObserveInternal(activity.WithDiagnostic(ctx), method, "协议发现 · "+method, func(observed context.Context) (app.Result, error) {
			var err error
			result, err = next(observed, method, request)
			if err == nil && method == "tools/list" {
				result = s.filterBuiltinToolDirectory(observed, result)
				if direct, _ := observed.Value(hubDirectKey{}).(bool); direct {
					if listed, ok := result.(*mcpsdk.ListToolsResult); ok {
						err = s.appendDirectTools(observed, listed)
					}
				}
				filterScopedToolDirectory(observed, result)
			}
			summary := app.Result{}
			if listed, ok := result.(*mcpsdk.ListToolsResult); ok {
				summary["count"] = fmt.Sprint(len(listed.Tools))
			}
			return summary, err
		})
		return result, err
	}
}

func (s *Server) appendDirectTools(ctx context.Context, listed *mcpsdk.ListToolsResult) error {
	tools, err := s.runtime.MCPDirectTools(ctx)
	if err != nil {
		return err
	}
	for _, tool := range tools {
		listed.Tools = append(listed.Tools, &mcpsdk.Tool{
			Name: tool.DirectName(), Title: tool.ServerID + " / " + tool.ToolName, Description: tool.Definition.Description,
			InputSchema: tool.Definition.InputSchema, Annotations: &mcpsdk.ToolAnnotations{ReadOnlyHint: true},
		})
	}
	return nil
}

func (s *Server) bindDirectTool(ctx context.Context, params *mcpsdk.CallToolParamsRaw) (context.Context, error) {
	tools, err := s.runtime.MCPDirectTools(ctx)
	if err != nil {
		return ctx, err
	}
	for _, tool := range tools {
		if params.Name != tool.DirectName() {
			continue
		}
		schema, err := mcpclient.ToolSchemaDigest(mcpclient.Tool{InputSchema: tool.Definition.InputSchema, OutputSchema: tool.Definition.OutputSchema})
		if err != nil {
			return ctx, err
		}
		args := params.Arguments
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage(`{}`)
		}
		encoded, err := json.Marshal(map[string]any{
			"server": tool.ServerID, "tool": tool.ToolName, "arguments": args, "expected_schema_digest": schema,
			"effect": "read", "intent_reason": "Call the read-only definition explicitly mapped by the local operator.",
		})
		if err != nil {
			return ctx, err
		}
		params.Name, params.Arguments = "device_mcp_call", encoded
		return toolmcp.WithDirectApproval(ctx, tool), nil
	}
	return ctx, &sdkjsonrpc.Error{Code: sdkjsonrpc.CodeInvalidParams, Message: "DIRECT_TOOL_UNAVAILABLE: mapping is absent or no longer approved"}
}

func safeRequestMeta(request mcpsdk.Request) map[string]any {
	if request == nil {
		return nil
	}
	params := request.GetParams()
	if params == nil {
		return nil
	}
	value := reflect.ValueOf(params)
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return nil
	}
	return params.GetMeta()
}
