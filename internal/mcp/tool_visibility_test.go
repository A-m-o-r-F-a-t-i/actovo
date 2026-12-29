package mcp

import (
	"path/filepath"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcapability "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/capability"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func listToolsForHost(t *testing.T, harness *mcpAppTestHarness, host string) map[string]*mcpsdk.Tool {
	t.Helper()
	var params *mcpsdk.ListToolsParams
	if host != "" {
		params = &mcpsdk.ListToolsParams{Meta: mcpsdk.Meta{"openai/session": host}}
	}
	listed, err := harness.session.ListTools(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]*mcpsdk.Tool, len(listed.Tools))
	for _, tool := range listed.Tools {
		tools[tool.Name] = tool
	}
	return tools
}

func callToolForHost(t *testing.T, harness *mcpAppTestHarness, host, name string, arguments map[string]any) *mcpsdk.CallToolResult {
	t.Helper()
	result, err := harness.session.CallTool(t.Context(), &mcpsdk.CallToolParams{
		Name: name, Arguments: arguments, Meta: mcpsdk.Meta{"openai/session": host},
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestTrustedToolDirectoriesLoadLowFrequencyBundlesPerConversation(t *testing.T) {
	root := t.TempDir()
	harness := newMCPAppTestHarness(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
	})

	unscoped := listToolsForHost(t, harness, "")
	hostA := "bundle-tools-a"
	hostB := "bundle-tools-b"
	initialA := listToolsForHost(t, harness, hostA)
	for _, tools := range []map[string]*mcpsdk.Tool{unscoped, initialA} {
		if len(tools) != 19 || tools["load_tool_bundle"] == nil || tools["workspace_context"] == nil {
			t.Fatalf("unexpected ACTOVO default directory: %v", tools)
		}
		for _, name := range []string{"mcp_manage", "plugin_manage", "skill_package", "mcp_result_raw", "file_publish", "task__resume"} {
			if tools[name] != nil {
				t.Fatalf("default directory exposed %s", name)
			}
		}
	}

	blocked := callToolForHost(t, harness, hostA, "mcp_manage", map[string]any{"action": "list"})
	if !blocked.IsError {
		t.Fatalf("hidden direct call unexpectedly succeeded: %#v", blocked)
	}
	blockedData, _ := blocked.StructuredContent.(map[string]any)
	blockedDetails, _ := blockedData["details"].(map[string]any)
	if blockedData["code"] != "TOOL_BUNDLE_REQUIRED" || blockedDetails["executed"] != false {
		t.Fatalf("hidden direct call result = %#v", blockedData)
	}

	loaded := callToolForHost(t, harness, hostA, "load_tool_bundle", map[string]any{
		"bundle": toolcapability.BundleSystemManagement,
	})
	if loaded.IsError {
		t.Fatalf("system bundle load failed: %#v", loaded)
	}
	afterSystem := listToolsForHost(t, harness, hostA)
	for _, name := range []string{"mcp_manage", "plugin_manage", "skill_package", "mcp_result_raw"} {
		if afterSystem[name] == nil {
			t.Fatalf("loaded directory is missing %s", name)
		}
	}
	if afterSystem["file_publish"] != nil {
		t.Fatal("system bundle revealed file_publish")
	}
	other := listToolsForHost(t, harness, hostB)
	for _, name := range []string{"mcp_manage", "plugin_manage", "skill_package", "mcp_result_raw", "file_publish"} {
		if other[name] != nil {
			t.Fatalf("bundle visibility leaked to second conversation for %s", name)
		}
	}

	published := callToolForHost(t, harness, hostA, "load_tool_bundle", map[string]any{
		"bundle": toolcapability.BundleArtifactPublishing,
	})
	if published.IsError {
		t.Fatalf("artifact bundle load failed: %#v", published)
	}
	filePublish := listToolsForHost(t, harness, hostA)["file_publish"]
	if filePublish == nil {
		t.Fatal("artifact bundle did not reveal file_publish")
	}
	paths, _ := filePublish.Meta["openai/fileParams"].([]any)
	if len(paths) != 1 || paths[0] != "file" {
		t.Fatalf("file_publish lost its SDK file parameter metadata: %v", filePublish.Meta)
	}
	analysis := callToolForHost(t, harness, hostA, "load_tool_bundle", map[string]any{"bundle": toolcapability.BundleWorkspaceAnalysis})
	if analysis.IsError {
		t.Fatalf("workspace analysis bundle load failed: %#v", analysis)
	}
	analysisTools := listToolsForHost(t, harness, hostA)
	for _, name := range []string{"get_file_outline", "query_structured_data", "git_inspect"} {
		if initialA[name] != nil || analysisTools[name] == nil || other[name] != nil {
			t.Fatalf("unexpected workspace analysis visibility for %s", name)
		}
	}
}
