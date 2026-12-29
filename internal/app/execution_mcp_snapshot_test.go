package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func TestExternalToolReviewBlocksDispatchUntilCurrentDefinitionApproved(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := scopeHost("external-tool-review")
	fixture := newExecutionMCPFixture(t, "write", executionMCPWriteSchema(), map[string]any{"readOnlyHint": false, "destructiveHint": true})
	if err := r.EnableManagedMCPToolReview(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RuntimeMCPManage(ctx, map[string]any{
		"action": "add", "name": "review", "description": "Quarantine fixture", "transport": "streamable_http", "url": fixture.server.URL, "enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	review := r.ManagedMCPToolReview()
	call := toolmcp.CallRequest{Name: "review:write", Arguments: map[string]any{"value": "example"}, Intent: "destructive", IntentReason: "Fixture review"}
	if _, err := r.dynamicMCP.Call(ctx, call); fixture.calls.Load() != 0 || !hasMCPReviewError(err, "TOOL_QUARANTINED") {
		t.Fatalf("待审核工具已到达上游: calls=%d, err=%v", fixture.calls.Load(), err)
	}
	entries := review.List()
	if len(entries) != 1 || entries[0].Status != toolmcp.QuarantineStatusPending || entries[0].Definition.Description == "" {
		t.Fatalf("未保留可审核的工具定义: %+v", entries)
	}
	initialDigest := entries[0].LastSeenHash
	if _, err := review.ApproveDefinition("review", "write", initialDigest); err != nil {
		t.Fatal(err)
	}
	if _, err := r.dynamicMCP.Call(ctx, call); err != nil || fixture.calls.Load() != 1 {
		t.Fatalf("已审核工具未执行: calls=%d, err=%v", fixture.calls.Load(), err)
	}
	read := call
	read.Intent = "read"
	if _, err := r.dynamicMCP.Call(ctx, read); fixture.calls.Load() != 1 || !hasMCPReviewError(err, "INTENT_MISMATCH") {
		t.Fatalf("只读意图可调用破坏性工具: calls=%d, err=%v", fixture.calls.Load(), err)
	}
	newDescription := "Changed upstream definition"
	fixture.description.Store(&newDescription)
	if _, err := r.dynamicMCP.List(ctx, toolmcp.ListRequest{Server: "review", Refresh: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := review.ApproveDefinition("review", "write", initialDigest); err == nil {
		t.Fatal("过期的定义仍可被审核")
	}
	if _, err := r.dynamicMCP.Call(ctx, call); fixture.calls.Load() != 1 || !hasMCPReviewError(err, "TOOL_QUARANTINED") {
		t.Fatalf("定义漂移的工具已到达上游: calls=%d, err=%v", fixture.calls.Load(), err)
	}
}

func hasMCPReviewError(err error, code string) bool {
	var toolErr *ToolError
	return errors.As(err, &toolErr) && toolErr.Code == code
}

func TestPreparedMCPSnapshotSummaryPersistsWithoutArgumentsOrSchemas(t *testing.T) {
	r := executionTestRuntime(t)
	ctx := scopeHost("prepared-mcp-summary")
	fixture := newExecutionMCPFixture(t, "write", executionMCPWriteSchema(), map[string]any{"readOnlyHint": false, "destructiveHint": true})
	if _, err := r.RuntimeMCPManage(ctx, map[string]any{
		"action":      "add",
		"name":        "summary",
		"description": "Prepared-call summary fixture",
		"transport":   "streamable_http",
		"url":         fixture.server.URL,
		"enabled":     true,
	}); err != nil {
		t.Fatal(err)
	}

	const privateArgument = "private-approved-argument"
	result, err := r.Call(ctx, "mcp_tool_call", map[string]any{
		"name":      "summary:write",
		"arguments": map[string]any{"value": privateArgument},
	})
	if err != nil {
		t.Fatal(err)
	}
	if stringArg(result, "status") != "pending_approval" || result["executed"] != false {
		t.Fatalf("expected pending approval, got %+v", result)
	}

	approvalRaw, err := json.Marshal(result["approval"])
	if err != nil {
		t.Fatal(err)
	}
	assertPreparedMCPSummaryText(t, string(approvalRaw), privateArgument)

	page, err := r.activity.Query(ctx, activity.Query{CallID: stringArg(result, "call_id")})
	if err != nil {
		t.Fatal(err)
	}
	var parameterSummary string
	for _, event := range page.Events {
		if event.Kind == "call.pending" {
			parameterSummary = event.ParameterSummary
			break
		}
	}
	if parameterSummary == "" {
		t.Fatalf("pending activity did not retain prepared-call summary: %+v", page.Events)
	}
	assertPreparedMCPSummaryText(t, parameterSummary, privateArgument)
	var decoded map[string]any
	if err = json.Unmarshal([]byte(parameterSummary), &decoded); err != nil {
		t.Fatalf("prepared-call activity summary is not JSON: %v", err)
	}
	for _, key := range []string{"qualified_name", "server_fingerprint", "client_generation", "catalog_revision", "tool_schema_digest", "tool_annotations_digest", "prepared_at"} {
		if _, exists := decoded[key]; !exists {
			t.Fatalf("prepared-call activity summary is missing %q: %s", key, parameterSummary)
		}
	}
	if fixture.calls.Load() != 0 {
		t.Fatalf("pending approval dispatched remote MCP call %d times", fixture.calls.Load())
	}
	if _, err = r.RuntimeApprovalDecision(context.Background(), stringArg(result, "approval_id"), "reject", false); err != nil {
		t.Fatal(err)
	}
}

func assertPreparedMCPSummaryText(t *testing.T, text, privateArgument string) {
	t.Helper()
	for _, required := range []string{"qualified_name", "server_fingerprint", "client_generation", "catalog_revision", "tool_schema_digest", "tool_annotations_digest", "prepared_at"} {
		if !strings.Contains(text, required) {
			t.Fatalf("prepared-call summary is missing %q: %s", required, text)
		}
	}
	for _, forbidden := range []string{privateArgument, "properties", "additionalProperties", "readOnlyHint", "destructiveHint"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("prepared-call summary leaked %q: %s", forbidden, text)
		}
	}
}

func TestDeviceMCPFixedRoutesUseExactDigestAndOneCall(t *testing.T) {
	r, ctx := profileRuntime(t, permission.DefaultSettings(), permission.Full)
	fixture := newExecutionMCPFixture(t, "write", executionMCPWriteSchema(), nil)
	if _, err := r.RuntimeMCPManage(ctx, map[string]any{
		"action": "add", "name": "catalog", "description": "ACTOVO device MCP fixture", "transport": "streamable_http", "url": fixture.server.URL, "enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	ctx = WithModelProjection(ctx)
	list, err := r.Call(ctx, deviceMCPList, map[string]any{"server": "catalog"})
	if err != nil {
		t.Fatalf("%v (%#v)", err, err)
	}
	rows, ok := list["tools"].([]map[string]any)
	if !ok || len(rows) != 1 || rows[0]["tool"] != "write" || rows[0]["inputSchema"] != nil {
		t.Fatalf("unexpected catalog projection: %#v", list["tools"])
	}
	assertToolResultMatchestestOutputSchema(t, deviceMCPList, list)
	search, err := r.Call(ctx, deviceMCPSearch, map[string]any{"server": "catalog", "query": "write"})
	if err != nil {
		t.Fatal(err)
	}
	matches, ok := search["tools"].([]map[string]any)
	if !ok || len(matches) != 1 || matches[0]["tool"] != "write" || matches[0]["inputSchema"] != nil {
		t.Fatalf("unexpected search projection: %#v", search["tools"])
	}
	assertToolResultMatchestestOutputSchema(t, deviceMCPSearch, search)
	details, err := r.Call(ctx, deviceMCPDescribe, map[string]any{"tools": []map[string]any{{"server": "catalog", "tool": "write"}}})
	if err != nil {
		t.Fatalf("%v (%#v)", err, err)
	}
	described, ok := details["tools"].([]map[string]any)
	if !ok || len(described) != 1 || described[0]["inputSchema"] == nil {
		t.Fatalf("missing exact tool schema: %#v", details["tools"])
	}
	assertToolResultMatchestestOutputSchema(t, deviceMCPDescribe, details)
	digest := stringArg(described[0], "schema_digest")
	call := map[string]any{
		"server": "catalog", "tool": "write", "arguments": map[string]any{"value": "one"},
		"expected_schema_digest": "obsolete",
	}
	if _, err := r.Call(ctx, deviceMCPCall, call); err == nil || fixture.calls.Load() != 0 {
		t.Fatalf("schema mismatch was dispatched: %v", err)
	}
	call["expected_schema_digest"] = digest
	out, err := r.Call(ctx, deviceMCPCall, call)
	if err != nil {
		t.Fatalf("%v (%#v)", err, err)
	}
	result := modelObject(out["canonical_mcp_result"])
	meta := modelObject(modelObject(result["_meta"])["actovo"])
	if fixture.calls.Load() != 1 || modelObject(result["structuredContent"])["executed"] != true ||
		meta["execution_state"] != "succeeded" || meta["server"] != "catalog" {
		t.Fatalf("unexpected thin result: %#v", out)
	}
	assertToolResultMatchestestOutputSchema(t, deviceMCPCall, out)
}
