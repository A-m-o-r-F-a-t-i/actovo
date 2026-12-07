package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDefaultToolsKeepBuiltinAndDeviceDiscoverySeparate(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "recovery.txt"), []byte("unchanged fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	harness := newMCPAppTestHarnessWithApps(t, config.Config{AgentDockDefaultDir: root, AgentDockHome: filepath.Join(root, ".actovo")}, false)
	const host = "fixed-device-discovery"
	tools := listToolsForHost(t, harness, host)
	for _, name := range []string{"device_mcp_call", "device_mcp_search_tools", "device_mcp_describe_tools", "exec_command", "read_file"} {
		if tools[name] == nil || tools[name].InputSchema == nil {
			t.Fatalf("host tools/list did not expose executable schema for %s", name)
		}
	}
	for _, name := range []string{"mcp_tool_search", "mcp_tool_inspect", "mcp_tool_call"} {
		if tools[name] != nil {
			t.Fatalf("the fixed model directory still advertises %s", name)
		}
	}
	fixture := mcpsdk.NewServer(&mcpsdk.Implementation{Name: "discovery-fixture", Version: "1.0.0"}, nil)
	var calls atomic.Int32
	dispatched := make(chan struct{}, 1)
	fixture.AddTool(&mcpsdk.Tool{Name: "read_file", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
			if calls.Add(1) == 1 {
				dispatched <- struct{}{}
			}
			return &mcpsdk.CallToolResult{StructuredContent: map[string]any{"content": "device fixture"}}, nil
		})
	handler := mcpsdk.NewStreamableHTTPHandler(func(*http.Request) *mcpsdk.Server { return fixture },
		&mcpsdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)
	if _, err := harness.runtime.RuntimeMCPManage(t.Context(), map[string]any{
		"action": "add", "name": "fixture", "description": "Device discovery fixture",
		"transport": "streamable_http", "url": upstream.URL, "enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	search := callToolForHost(t, harness, host, "device_mcp_search_tools", map[string]any{"query": "read_file", "server": "fixture"})
	matches, _ := asMap(search.StructuredContent)["tools"].([]any)
	if search.IsError || len(matches) != 1 || asMap(matches[0])["server"] != "fixture" || asMap(matches[0])["tool"] != "read_file" {
		t.Fatalf("device discovery did not resolve the exact device tool: %#v", search.StructuredContent)
	}
	device := callToolForHost(t, harness, host, "device_mcp_call", map[string]any{
		"server": "fixture", "tool": "read_file", "arguments": map[string]any{},
	})
	meta := asMap(device.Meta["actovo"])
	approvalID, _ := meta["approval_id"].(string)
	if !device.IsError || len(device.Content) != 1 || approvalID == "" || meta["call_id"] == "" ||
		meta["execution_state"] != "not_executed" || meta["executed"] != false ||
		meta["error_code"] != "approval_required" || meta["required_action"] != "wait_for_approval" || calls.Load() != 0 {
		t.Fatalf("device call did not return its pending approval: %#v", device)
	}
	decision, err := harness.runtime.RuntimeApprovalDecision(activity.WithLocalManagement(t.Context()), approvalID, "approve", false)
	if err != nil || decision["dispatched"] != true {
		t.Fatalf("local approval did not dispatch the exact request: %#v, %v", decision, err)
	}
	select {
	case <-dispatched:
	case <-time.After(5 * time.Second):
		t.Fatal("the approved request did not reach the device")
	}
	local := callToolForHost(t, harness, host, "read_file", map[string]any{"path": "recovery.txt"})
	if local.IsError || asMap(local.StructuredContent)["content"] != "unchanged fixture" {
		t.Fatalf("builtin read used the wrong target after discovery: %#v", local)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected one device call, got %d", calls.Load())
	}
}
