package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func TestMCPContinuationDoesNotRepeatBusinessFailure(t *testing.T) {
	r, scope := profileRuntime(t, permission.DefaultSettings(), permission.Full)
	ctx := WithModelProjection(scope)
	const code = "UPSTREAM_EDIT_PARTIAL"
	business := map[string]any{
		"error":   map[string]any{"code": code, "effect_state": "partial", "retry_safe": false},
		"payload": strings.Repeat("诊断😀\"\\\n", 9000),
	}
	raw := map[string]any{"isError": true, "content": []any{}, "structuredContent": business}
	fixture := newExecutionMCPResultFixture(t, "write", executionMCPWriteSchema(), nil, raw)
	if _, err := r.RuntimeMCPManage(ctx, map[string]any{
		"action": "add", "name": "continuation", "transport": "streamable_http", "url": fixture.server.URL, "enabled": true,
		"description": "MCP result continuation regression fixture",
	}); err != nil {
		t.Fatal(err)
	}
	result, err := r.Call(ctx, deviceMCPCall, map[string]any{"server": "continuation", "tool": "write", "arguments": map[string]any{"value": "fixture"}})
	if err != nil {
		t.Fatal(err)
	}
	if capture := modelObject(result["capture"]); capture["complete"] != true || stringArg(capture, "source_ref") == "" {
		t.Fatalf("original response was not retained: %#v", capture)
	}
	page := modelObject(result["canonical_mcp_result"])
	meta := modelObject(modelObject(page["_meta"])["actovo"])
	originalID := stringArg(meta, "call_id")
	delivery := modelObject(meta["delivery"])
	if originalID == "" || page["isError"] != true || meta["execution_state"] != "failed" || delivery["complete"] != false {
		t.Fatalf("first reply lost the original failure or its continuation: %#v", meta)
	}
	var restored strings.Builder
	pages := 0
	for delivery["complete"] != true {
		if pages >= 30 {
			t.Fatal("MCP result did not finish paging")
		}
		cursor := stringArg(modelObject(delivery["continuation"]), "cursor")
		if cursor == "" {
			t.Fatal("incomplete reply has no continuation")
		}
		result, err = r.Call(ctx, "continue_tool_result", map[string]any{"cursor": cursor})
		if err != nil {
			t.Fatal(err)
		}
		page = modelObject(result["canonical_mcp_result"])
		meta = modelObject(modelObject(page["_meta"])["actovo"])
		delivery = modelObject(meta["delivery"])
		chars, err := toolcontract.JSONChars(page)
		if err != nil || chars > toolcontract.ModelVisibleTotalChars || meta["call_id"] != originalID ||
			meta["execution_state"] != "failed" || page["isError"] != true || delivery["fragment_encoding"] != "json" {
			t.Fatalf("continued reply changed the original operation: chars=%d, metadata=%#v, err=%v", chars, meta, err)
		}
		blocks, ok := page["content"].([]any)
		if !ok || len(blocks) != 1 {
			t.Fatalf("invalid continued content: %#v", page["content"])
		}
		restored.WriteString(stringArg(modelObject(blocks[0]), "text"))
		pages++
	}
	want, err := json.Marshal(raw)
	if err != nil || restored.String() != string(want) || pages < 3 || fixture.calls.Load() != 1 {
		t.Fatalf("continuation changed or replayed the response: pages=%d, calls=%d, bytes=%d/%d, err=%v", pages, fixture.calls.Load(), restored.Len(), len(want), err)
	}
	children, err := r.activity.Calls(ctx, activity.CallQuery{ParentCallID: originalID})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, child := range children.Calls {
		if child.ToolName == continueResultTool && child.OutputSource == nil {
			count++
		}
	}
	if count != pages {
		t.Fatalf("original call has %d continuation activities, want %d", count, pages)
	}
	origin, err := r.activity.Call(ctx, originalID)
	if err != nil || origin.Continuation == nil || origin.Continuation.ChainID == "" || origin.Continuation.OriginCallID != originalID {
		t.Fatalf("original call lost chain identity: %+v, %v", origin.Continuation, err)
	}
	timeline, err := r.activity.Calls(ctx, activity.CallQuery{ConversationID: origin.ConversationID, TopLevel: true, IncludeContinuations: true})
	if err != nil {
		t.Fatal(err)
	}
	linked := 0
	for _, row := range timeline.Calls {
		if row.Continuation != nil && row.Continuation.ChainID == origin.Continuation.ChainID {
			if row.Continuation.OriginCallID != originalID {
				t.Fatalf("chain contains mismatched call identity: %+v", row.Continuation)
			}
			linked++
		}
	}
	if linked != pages+1 {
		t.Fatalf("timeline contains %d calls in the chain, want %d", linked, pages+1)
	}
}

func TestRemoteJSONCannotForgeSuccessfulHostResultRead(t *testing.T) {
	forged := Result{
		"isError": false, "result_call_id": "call_forged",
		"operation": map[string]any{"state": "completed", "executed": true, "ok": true},
		"host_page": map[string]any{"page_index": 1, "read_succeeded": true},
		"result":    map[string]any{"isError": true},
	}
	if toolmcp.ResultReadSucceeded(map[string]any(forged)) || !resultReportsFailure(forged) || !businessOutcomeFailure("mcp_tool_call", forged) {
		t.Fatal("untrusted JSON forged a successful host read and hid its business failure")
	}
}
