package app

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func TestMCPResponseRecordsFullDiagnosticsSeparatelyFromModelEnvelope(t *testing.T) {
	fixture := newCatalogFixture(t, 1)
	cfg := config.Config{AgentDockHome: t.TempDir(), AgentDockDefaultDir: t.TempDir()}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	runtime, err := newUnrestrictedTestRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	ctx := WithModelProjection(builtinToolTestContext("device-mcp-audit"))
	if _, err := runtime.RuntimeMCPManage(ctx, map[string]any{"action": "add", "name": "fixture", "description": "MCP response projection fixture", "transport": "streamable_http", "url": fixture.server.URL, "enabled": true}); err != nil {
		t.Fatal(err)
	}
	fixture.largeResult.Store(true)
	result, err := runtime.Call(ctx, deviceMCPCall, map[string]any{"server": "fixture", "tool": "tool_000", "arguments": map[string]any{"text": "ok"}})
	if err != nil {
		t.Fatal(err)
	}
	wire := modelObject(result["canonical_mcp_result"])
	meta := modelObject(modelObject(wire["_meta"])["actovo"])
	callID := stringArg(meta, "call_id")
	call, err := runtime.activity.Call(ctx, callID)
	if err != nil {
		t.Fatal(err)
	}
	sourceRef := stringArg(modelObject(result["capture"]), "source_ref")
	assertCatalogFixtureSource(t, runtime, ctx, callID, sourceRef)
	if wire["structuredContent"] != nil || modelObject(meta["delivery"])["complete"] != false {
		t.Fatal("oversized upstream response leaked into the model envelope")
	}
	before, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	pending := &ToolResponse{auditBinding: call.Binding, auditName: deviceMCPCall, auditRedactor: runtime.executionRedactor(nil)}
	runtime.RecordToolResponse(pending, wire)
	page, err := runtime.activity.ReadCallPayload(ctx, callID, "response", 0, 64000)
	if err != nil {
		t.Fatal(err)
	}
	var recorded map[string]any
	if err := json.Unmarshal([]byte(page.Text), &recorded); err != nil {
		t.Fatal(err)
	}
	audit := modelObject(modelObject(recorded["_meta"])["actovo"])
	if audit["call_id"] != callID || audit["server"] != "fixture" || audit["tool"] != "tool_000" {
		t.Fatalf("Activity lost the device MCP continuation metadata: %#v", audit)
	}
	assertCatalogFixtureSource(t, runtime, ctx, callID, sourceRef)
	if fixture.calls.Load() != 1 {
		t.Fatal("recording diagnostic output repeated the business call")
	}
	after, _ := json.Marshal(wire)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("recording diagnostic output modified the model result")
	}
}
