package app

import (
	"testing"

	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func TestWorkspaceContextSeparatesDirectBuiltinsFromDeviceMCP(t *testing.T) {
	runtime := newRuntimeValidationTestRuntime(t)
	enabled := true
	if _, err := runtime.dynamicMCP.Manage(t.Context(), toolmcp.ManageRequest{
		Action: "add", Name: "fixture", Description: "Fixture dynamic MCP",
		Transport: "stdio", Command: "fixture-mcp-do-not-run", Enabled: &enabled,
	}); err != nil {
		t.Fatal(err)
	}
	ctx := WithModelProjection(scopeHost("tool-domain-context"))
	result, err := runtime.Call(ctx, "workspace_context", nil)
	if err != nil {
		t.Fatal(err)
	}
	summary := modelObject(result["dynamic_mcp_summary"])
	if summary["origin"] != "actovo_device_mcp" || summary["absence_authoritative"] != false ||
		summary["state"] == "fresh" || integerArgument(summary["server_count"]) != 1 {
		t.Fatalf("unknown MCP catalog was described incorrectly: %#v", summary)
	}
	assertRoutes := func(page Result) {
		t.Helper()
		domains := modelObject(page["tool_domains"])
		host := modelObject(domains["chatgpt_host"])
		builtins := modelObject(domains["actovo_builtin"])
		devices := modelObject(domains["actovo_device_mcp"])
		if host["visible_to_actovo"] != false || builtins["invoke_via"] != "direct_recipient" ||
			devices["list_via"] != deviceMCPList || devices["describe_via"] != deviceMCPDescribe || devices["invoke_via"] != deviceMCPCall {
			t.Fatalf("workspace context lost tool routing: %#v", domains)
		}
		tasks := modelObject(page["task_capabilities"])
		if tasks["bundle"] != "task-lifecycle" || tasks["loaded"] != false || tasks["can_create"] != true || tasks["can_checkpoint"] != false {
			t.Fatalf("unexpected task capabilities: %#v", tasks)
		}
	}
	assertRoutes(result)
	for page, attempts := result, 0; page["has_more"] == true; attempts++ {
		cursor := stringArg(modelObject(modelObject(page["delivery"])["continuation"]), "cursor")
		if attempts >= 16 || cursor == "" {
			t.Fatal("workspace context continuation did not reach the final page")
		}
		page, err = runtime.Call(ctx, continueResultTool, map[string]any{"cursor": cursor})
		if err != nil {
			t.Fatal(err)
		}
	}
	reference, err := runtime.Call(ctx, "workspace_context", map[string]any{"known_context_revision": result["context_revision"]})
	if err != nil {
		t.Fatal(err)
	}
	if modelObject(reference["projection"])["mode"] != "reference" {
		t.Fatalf("repeat context did not reuse its delivered revision: %#v", reference)
	}
	assertRoutes(reference)
}

func TestUniqueDynamicMCPSelectionKeepsDirectCallTemplate(t *testing.T) {
	runtime := newRuntimeValidationTestRuntime(t)
	fixture := newCatalogFixture(t, 1)
	if _, err := runtime.dynamicMCP.Manage(t.Context(), toolmcp.ManageRequest{
		Action: "add", Name: "fixture", Description: "Exact selection fixture",
		Transport: "streamable_http", URL: fixture.server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	result, err := runtime.Call(t.Context(), "mcp_tool_search", map[string]any{"query": "fixture:tool_000"})
	if err != nil {
		t.Fatal(err)
	}
	assertNestedMCPRoute(t, result, "fixture", "")
	selected := modelObject(result["selected"])
	assertNestedMCPRoute(t, selected, "fixture", "fixture:tool_000")
	schema := modelObject(selected["input_schema"])
	next := modelObject(result["next_call"])
	arguments := modelObject(next["arguments"])
	if result["resolution_status"] != "resolved" || schema["$defs"] == nil || schema["required"] == nil || next["tool"] != toolmcp.ToolCall || arguments["name"] != "fixture:tool_000" || next["required_arguments"] == nil || next["arguments_complete"] != false {
		t.Fatalf("unique selection lost full schema or formal invocation: %#v", result)
	}
	if fixture.lists.Load() != 1 || fixture.calls.Load() != 0 {
		t.Fatalf("search performed unexpected work: lists=%d calls=%d", fixture.lists.Load(), fixture.calls.Load())
	}
	arguments["arguments"] = map[string]any{"text": "ok"}
	called, err := runtime.Call(t.Context(), toolmcp.ToolCall, arguments)
	if err != nil {
		t.Fatal(err)
	}
	assertNestedMCPRoute(t, called, "fixture", "fixture:tool_000")
	assertNestedMCPRoute(t, modelObject(called["mcp_catalog"]), "fixture", "")
	if fixture.lists.Load() != 1 || fixture.calls.Load() != 1 {
		t.Fatalf("formal invocation rediscovered or replayed: lists=%d calls=%d", fixture.lists.Load(), fixture.calls.Load())
	}
}

func assertNestedMCPRoute(t *testing.T, result map[string]any, server, qualifiedName string) {
	t.Helper()
	origin := toolmcp.ScopeAgentDockMCP
	if server != "" {
		origin += ":" + server
	}
	for key, want := range map[string]string{
		"scope": toolmcp.ScopeAgentDockMCP, "origin": origin,
		"discover_via": toolmcp.ToolList, "inspect_via": toolmcp.ToolInspect, "invoke_via": toolmcp.ToolCall,
	} {
		if result[key] != want {
			t.Fatalf("%s=%v want %s: %#v", key, result[key], want, result)
		}
	}
	if qualifiedName != "" && result["qualified_name"] != qualifiedName {
		t.Fatalf("qualified_name=%v want %s: %#v", result["qualified_name"], qualifiedName, result)
	}
}
