package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	protocol "github.com/A-m-o-r-F-a-t-i/actovo/protocol"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpAppTestHarness struct {
	runtime    *app.Runtime
	server     *Server
	session    *mcpsdk.ClientSession
	serverDone chan error
}

func assertToolUIResource(t *testing.T, tool *mcpsdk.Tool, uri string, allowedMetaKeys ...string) {
	t.Helper()
	if tool == nil {
		t.Fatal("UI tool is nil")
	}
	ui, ok := tool.Meta["ui"].(map[string]any)
	if !ok || ui["resourceUri"] != uri {
		t.Fatalf("%s standard ui metadata = %#v", tool.Name, tool.Meta["ui"])
	}
	allowed := map[string]bool{"ui": true}
	for _, key := range allowedMetaKeys {
		allowed[key] = true
	}
	for key := range tool.Meta {
		if !allowed[key] {
			t.Fatalf("%s has unexpected tool metadata %q: %#v", tool.Name, key, tool.Meta)
		}
	}
}

func assertResourceUIMeta(t *testing.T, meta mcpsdk.Meta, domain string) {
	t.Helper()
	ui, ok := meta["ui"].(map[string]any)
	if !ok || ui["prefersBorder"] != true {
		t.Fatalf("standard resource ui metadata = %#v", meta["ui"])
	}
	csp, ok := ui["csp"].(map[string]any)
	if !ok || csp["connectDomains"] == nil || csp["resourceDomains"] == nil {
		t.Fatalf("standard resource csp = %#v", ui["csp"])
	}
	if domain == "" {
		if _, exists := ui["domain"]; exists {
			t.Fatalf("unexpected resource ui.domain = %#v", ui["domain"])
		}
	} else if ui["domain"] != domain {
		t.Fatalf("resource domain metadata = %#v", meta)
	}
	if len(meta) != 1 {
		t.Fatalf("resource should expose only standard ui metadata: %#v", meta)
	}
}

func newMCPAppTestHarness(t *testing.T, cfg config.Config) *mcpAppTestHarness {
	return newMCPAppTestHarnessWithApps(t, cfg, true)
}

func newMCPAppTestHarnessWithApps(t *testing.T, cfg config.Config, enabled bool) *mcpAppTestHarness {
	t.Helper()
	cfg.MCPAppsEnabled = enabled
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}

	serverTransport, clientTransport := mcpsdk.NewInMemoryTransports()
	server := NewServer(runtime, cfg)
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.sdk.Run(t.Context(), serverTransport) }()

	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{Name: "agentdock-mcp-apps-test", Version: "1.0.0"},
		&mcpsdk.ClientOptions{Capabilities: &mcpsdk.ClientCapabilities{}},
	)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		_ = runtime.Close()
		t.Fatalf("Connect() error = %v", err)
	}

	harness := &mcpAppTestHarness{runtime: runtime, server: server, session: session, serverDone: serverDone}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
		if err := <-serverDone; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("Server.Run() error = %v", err)
		}
		if err := runtime.Close(); err != nil {
			t.Errorf("Runtime.Close() error = %v", err)
		}
	})
	return harness
}

func TestUIResourcesMatchServedResourceRegistry(t *testing.T) {
	server := &Server{cfg: config.Config{ACPEnabled: true, MCPAppsEnabled: true}}
	definitions := server.appResourceDefinitions()
	resources := server.UIResources()
	if len(definitions) != 7 || len(resources) != len(definitions) {
		t.Fatalf("resource registry=%d capabilities=%d, want 7", len(definitions), len(resources))
	}
	byURI := make(map[string]protocol.UIResourceCapability, len(resources))
	for _, resource := range resources {
		if _, duplicate := byURI[resource.URI]; duplicate {
			t.Fatalf("duplicate UI resource capability: %s", resource.URI)
		}
		byURI[resource.URI] = resource
	}
	for _, definition := range definitions {
		contract, known := protocol.UIResourceContract(definition.URI)
		if !known {
			t.Fatalf("served resource %s is missing from shared protocol registry", definition.URI)
		}
		resource, ok := byURI[definition.URI]
		if !ok {
			t.Fatalf("served resource %s was not advertised", definition.URI)
		}
		if resource.Contract != contract || resource.MIMEType != protocol.MCPAppMIMEType {
			t.Fatalf("resource capability %s = %#v", definition.URI, resource)
		}
	}
}

func TestMCPAppsCanBeDisabledWithoutRemovingTools(t *testing.T) {
	root := t.TempDir()
	harness := newMCPAppTestHarnessWithApps(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
	}, false)

	tools := map[string]*mcpsdk.Tool{}
	for tool, err := range harness.session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatalf("Tools() error = %v", err)
		}
		tools[tool.Name] = tool
	}
	if tools["agentdock_context"] == nil || tools["apply_patch"] == nil || tools["task_manage"] == nil {
		t.Fatalf("core tools disappeared when MCP Apps UI was disabled: %#v", tools)
	}
	for _, name := range []string{"agentdock_context", "apply_patch", "task_manage", "mcp_tool_call", "file_publish"} {
		if ui := tools[name].Meta["ui"]; ui != nil {
			t.Fatalf("%s still exposes Apps UI metadata while disabled: %#v", name, ui)
		}
	}
	if tools["file_publish"].Meta["file_arg_rewrite_paths"] == nil {
		t.Fatalf("file_publish lost non-UI metadata while MCP Apps UI was disabled: %#v", tools["file_publish"].Meta)
	}

	resources := 0
	for _, err := range harness.session.Resources(t.Context(), nil) {
		if err != nil {
			t.Fatalf("Resources() error = %v", err)
		}
		resources++
	}
	if resources != 0 {
		t.Fatalf("resources/list count = %d, want 0 while MCP Apps UI is disabled", resources)
	}
	if got := harness.server.UIResources(); len(got) != 0 {
		t.Fatalf("UIResources() = %#v, want empty while disabled", got)
	}
	legacy, err := harness.server.ReadAppResource(protocol.ContextUIResourceURI)
	if err != nil {
		t.Fatalf("known cached template should get an inert compatibility result: %v", err)
	}
	if text := legacy["contents"].([]any)[0].(map[string]any)["text"]; text != disabledTemplateHTML {
		t.Fatal("disabled resource served an active App")
	}
}

func TestMCPAppsBindResourcesDirectlyToBusinessTools(t *testing.T) {
	root := t.TempDir()
	const widgetDomain = "https://dockmini.example.test"
	harness := newMCPAppTestHarness(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
		OAuthServerURL:      widgetDomain + "/",
	})

	initialize := harness.session.InitializeResult()
	if initialize == nil || initialize.Capabilities == nil || initialize.Capabilities.Resources == nil {
		t.Fatalf("resources capability not advertised: %#v", initialize)
	}

	const host = "mcp-apps-business-tools"
	defaultTools := listToolsForHost(t, harness, host)
	if len(defaultTools) != 19 {
		t.Fatalf("default tools/list count = %d, want 19", len(defaultTools))
	}
	assertToolUIResource(t, defaultTools["workspace_context"], protocol.ContextUIResourceURI)
	assertToolUIResource(t, defaultTools["apply_patch"], protocol.FileChangeUIResourceURI)
	assertToolUIResource(t, defaultTools["device_mcp_call"], protocol.DynamicMCPUIResourceURI)
	for _, name := range []string{"exec_command", "list_sessions", "write_stdin"} {
		tool := defaultTools[name]
		if tool == nil || tool.Meta["ui"] != nil {
			t.Fatalf("expected command tool %s without an App resource: %#v", name, tool)
		}
	}
	for _, bundle := range []string{"task-lifecycle", "artifact-publishing"} {
		if result := callToolForHost(t, harness, host, "load_tool_bundle", map[string]any{"bundle": bundle}); result.IsError {
			t.Fatalf("load %s: %#v", bundle, result)
		}
	}
	tools := listToolsForHost(t, harness, host)
	assertToolUIResource(t, tools["task__create"], protocol.TaskProgressUIResourceURI)
	assertToolUIResource(t, tools["task__list"], protocol.TaskProgressUIResourceURI)
	assertToolUIResource(t, tools["file_publish"], protocol.ArtifactUIResourceURI, "file_arg_rewrite_paths", "openai/fileParams")
	if hints := tools["task__create"].Annotations; hints == nil || hints.ReadOnlyHint {
		t.Fatalf("task__create annotations = %#v", hints)
	}

	resources := map[string]*mcpsdk.Resource{}
	for resource, err := range harness.session.Resources(t.Context(), nil) {
		if err != nil {
			t.Fatalf("Resources() error = %v", err)
		}
		resources[resource.URI] = resource
	}
	if len(resources) != 6 {
		t.Fatalf("resources/list count = %d, want 6", len(resources))
	}
	for _, uri := range []string{
		protocol.ContextUIResourceURI,
		protocol.TaskProgressUIResourceURI,
		protocol.FileChangeUIResourceURI,
		protocol.DynamicMCPUIResourceURI,
		protocol.ArtifactUIResourceURI,
	} {
		resource := resources[uri]
		if resource == nil || resource.MIMEType != protocol.MCPAppMIMEType {
			t.Fatalf("resource %s = %#v", uri, resource)
		}
		read, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("ReadResource(%s) error = %v", uri, err)
		}
		if len(read.Contents) != 1 || read.Contents[0].MIMEType != protocol.MCPAppMIMEType || !strings.Contains(read.Contents[0].Text, `window.addEventListener("message"`) || !strings.Contains(read.Contents[0].Text, "connect-src 'none'") {
			t.Fatalf("ReadResource(%s) = %#v", uri, read.Contents)
		}
		html := read.Contents[0].Text
		for _, marker := range []string{
			`window.parent.postMessage({jsonrpc:"2.0",id,method`,
			`rpcRequest("ui/initialize"`,
			`protocolVersion:"2026-01-26"`,
			`rpcNotify("ui/notifications/initialized"`,
			`rpcNotify("ui/notifications/size-changed",{height})`,
			`html.style.height="max-content"`,
			`html.getBoundingClientRect().height`,
			`new ResizeObserver(reportSize)`,
			`startAutoResize()`,
			`message.method==="ui/notifications/tool-result"`,
			`message.params&&message.params.structuredContent`,
		} {
			if !strings.Contains(html, marker) {
				t.Fatalf("resource %s missing standard MCP Apps bridge marker %q", uri, marker)
			}
		}
		for _, legacy := range []string{"window.openai", "toolOutput", "openai/widget", "openai/outputTemplate", "ui/resourceUri"} {
			if strings.Contains(html, legacy) {
				t.Fatalf("resource %s contains legacy bridge marker %q", uri, legacy)
			}
		}
		assertResourceUIMeta(t, resource.Meta, widgetDomain)
		assertResourceUIMeta(t, read.Contents[0].Meta, widgetDomain)
	}
	contextRead, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: protocol.ContextUIResourceURI})
	if err != nil {
		t.Fatalf("ReadResource(agent context) error = %v", err)
	}
	if len(contextRead.Contents) != 1 {
		t.Fatalf("agent context resource = %#v", contextRead.Contents)
	}
	contextHTML := contextRead.Contents[0].Text
	for _, marker := range []string{`expectedView="agentdock_context"`, "renderAgentContext", "appendNodeAgentContext", "contextItems", "appendContextOverview", "appendContextSection", "contextPill", `contextItems(data.skills)`, `appendContextOverview(overview,skills.length,t("agentDockSkills"))`, `appendContextSection(groups,t("agentDockSkills"),skills,10)`, `contextPill(summary.skills.length,t("agentDockSkills"))`, `const commonSkillIndex=isObject(data.common_skills)?data.common_skills:{}`, `appendContextSection(groups,t("commonSkills"),commonSkills,10)`, `contextItems(data.dynamic_mcp)`, `contextPill(summary.recall?t("on"):t("off"),t("recall"))`, ".context-overview{display:grid;grid-template-columns:repeat(3", ".context-overview-card{min-width:0;padding:1px 12px;border-right:1px solid var(--ad-border)", ".context-overview-value{font-size:18px;font-weight:760;line-height:1;color:var(--ad-text-primary)", ".context-section+.context-section{border-top:1px solid var(--ad-border)", ".context-list{display:grid;grid-template-columns:repeat(2", ".context-item{min-width:0;padding:7px 0;border-bottom:1px solid var(--ad-border-soft)", ".context-section-title{font-size:11.5px;font-weight:750;letter-spacing:.01em;color:var(--ad-text-primary)", ".context-name{font-size:11.5px;font-weight:650;color:var(--ad-text-primary)", ".context-desc{margin-top:1px;min-width:0;color:var(--ad-text-muted)", ".compact-context"} {
		if !strings.Contains(contextHTML, marker) {
			t.Fatalf("agent context resource missing structured summary marker %q", marker)
		}
	}
	for _, rawMarker := range []string{`el("pre","context-text",text)`, "contextSectionLines", "contextNamedItems", "renderFleetAgentContext", "workflow_templates", `String(data.context||"")`, ".context-overview-card{padding:10px 11px", ".context-item{min-width:0;padding:8px 9px;border-radius:9px;background:#f8f8f8"} {
		if strings.Contains(contextHTML, rawMarker) {
			t.Fatalf("agent context resource still renders raw context marker %q", rawMarker)
		}
	}

	fileChangeRead, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: protocol.FileChangeUIResourceURI})
	if err != nil {
		t.Fatalf("ReadResource(file change) error = %v", err)
	}
	if len(fileChangeRead.Contents) != 1 || !strings.Contains(fileChangeRead.Contents[0].Text, `expectedView="file_change"`) || !strings.Contains(fileChangeRead.Contents[0].Text, "renderFileChange") || strings.Contains(fileChangeRead.Contents[0].Text, "innerHTML") {
		t.Fatalf("file change resource = %#v", fileChangeRead.Contents)
	}
	fileChangeHTML := fileChangeRead.Contents[0].Text
	for _, marker := range []string{`.waiting-empty{text-align:center}`, `<main><div id="content" class="empty waiting-empty">Waiting for tool output…</div></main>`, `root.classList.remove("empty","waiting-empty")`} {
		if !strings.Contains(fileChangeHTML, marker) {
			t.Fatalf("file change resource missing scoped waiting-state marker %q", marker)
		}
	}
	for _, forbidden := range []string{`.empty{text-align:center`, `main{text-align:center`} {
		if strings.Contains(fileChangeHTML, forbidden) {
			t.Fatalf("file change resource contains global waiting-state alignment marker %q", forbidden)
		}
	}
	for _, marker := range []string{"@media(max-width:560px){:root{font-size:12px}", ".compact-title{font-size:12px;font-weight:700}", ".compact-summary{font-size:11px", ".compact-path{font-size:10.5px}", ".summary{font-size:11px", ".message-text{font-size:11px", ".context-name{font-size:10.5px;color:var(--ad-text-primary)}", ".context-desc{font-size:9.5px;color:var(--ad-text-muted)}", "@media(max-width:400px){:root{font-size:11.5px}"} {
		if !strings.Contains(fileChangeHTML, marker) {
			t.Fatalf("file change resource missing mobile typography marker %q", marker)
		}
	}
	for _, marker := range []string{"body{margin:0;padding:0;background:transparent", ".compact-toggle{width:100%;min-height:68px;border:0", ".compact-toggle.single-line{min-height:44px", ".compact-row", ".compact-path", ".compact-file-row", ".compact-file-stats", ".compact-file-stat.add{color:var(--ad-success)}", ".compact-file-stat.del{color:var(--ad-danger)}", `end.append(el("span","brand","ACTOVO"))`, ".detail-panel{border-top:1px solid var(--ad-border)", ".detail-panel[hidden]", `toggle.setAttribute("aria-expanded","false")`, `toggle.classList.add("single-line")`, `toggle.addEventListener("click"`, `compactRows.push(el("span","compact-path",pathText))`, `const detailMeta=el("div","meta")`, `detailMeta.append(el("span","compact-file-stat add",insertions))`, `detailMeta.append(el("span","compact-file-stat del",deletions))`, `stats.append(el("span","compact-file-stat add",insertions))`, `stats.append(el("span","compact-file-stat del",deletions))`, `compactRows.push(fileRow)`, `compactShell({action:data.action||"change",title:fileName},compactRows,fragment)`, ".diff-add{color:var(--ad-diff-add);background:var(--ad-diff-add-bg)", ".diff-del{color:var(--ad-diff-del);background:var(--ad-diff-del-bg)", `line.startsWith("--- ")`, `line.startsWith("+++ ")`, `line.startsWith("@@")`, `@media(max-width:560px){`, `.brand,.compact-action{display:none}`, `@media(max-width:400px){`, `.compact-file-state{display:none}`} {
		if !strings.Contains(fileChangeHTML, marker) {
			t.Fatalf("file change resource missing simplified UI marker %q", marker)
		}
	}
	for _, nestedFrame := range []string{".compact-toggle{width:100%;min-height:68px;border:1px", ".detail-panel{border:1px"} {
		if strings.Contains(fileChangeHTML, nestedFrame) {
			t.Fatalf("file change resource still contains nested app frame marker %q", nestedFrame)
		}
	}
	taskRead, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: protocol.TaskProgressUIResourceURI})
	if err != nil {
		t.Fatalf("ReadResource(task progress) error = %v", err)
	}
	for _, marker := range []string{".compact-progress", ".compact-progress-row", ".compact-summary", ".progress-fill", ".progress-node.completed", ".progress-node.in-progress", ".progress-node.blocked", `node.title=(step.title||step.id||t("step"))+" · "+stateLabel(status)`, `fill.style.width="calc((100% - 14px) * "+ratio+")"`, "taskProgress(steps)", `compactRows.push(el("span","compact-summary",task.summary))`, `progressRow.append(progress)`, `compactRows.push(progressRow)`, ".steps::before", ".step-marker", `status==="completed"?"✓"`} {
		if len(taskRead.Contents) != 1 || !strings.Contains(taskRead.Contents[0].Text, marker) {
			t.Fatalf("task resource missing compact or detailed progress marker %q", marker)
		}
	}
	for _, tc := range []struct {
		uri      string
		view     string
		renderer string
	}{
		{protocol.DynamicMCPUIResourceURI, "dynamic_mcp", "renderDynamicMCP"},
		{protocol.ArtifactUIResourceURI, "artifact", "renderArtifact"},
	} {
		read, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: tc.uri})
		if err != nil || len(read.Contents) != 1 {
			t.Fatalf("ReadResource(%s)=%#v err=%v", tc.uri, read, err)
		}
		html := read.Contents[0].Text
		for _, marker := range []string{`expectedView="` + tc.view + `"`, tc.renderer, `compactShell({action:`, `function resultList(fragment,items,emptyText)`, `.compact-result-footer{display:grid;grid-template-columns:minmax(0,1fr);row-gap:2px`, `function compactResultFooter(preview,meta)`} {
			if !strings.Contains(html, marker) {
				t.Fatalf("resource %s missing UI marker %q", tc.uri, marker)
			}
		}
		for _, forbidden := range []string{"result-kicker", "result-heading", "result-head-meta", "resultHead("} {
			if strings.Contains(html, forbidden) {
				t.Fatalf("resource %s contains a separate gray domain header marker %q", tc.uri, forbidden)
			}
		}
		if tc.uri == protocol.ArtifactUIResourceURI {
			for _, marker := range []string{`.detail-link{color:var(--ad-link);text-decoration:none}`, `href:data.url`, `link.target="_blank"`, `link.rel="noopener noreferrer"`} {
				if !strings.Contains(html, marker) {
					t.Fatalf("artifact resource missing clickable signed URL marker %q", marker)
				}
			}
		}
	}
	if resources[protocol.RecallUIResourceURI] == nil || resources["ui://actovo/workflow"] != nil {
		t.Fatal("expected the Recall resource and no legacy workflow resource")
	}
	if resources[protocol.ACPStatusUIResourceURI] != nil {
		t.Fatal("ACP UI resource should not be listed when ACP is disabled")
	}

	contextResult, err := harness.session.CallTool(t.Context(), &mcpsdk.CallToolParams{Name: "workspace_context", Arguments: map[string]any{}})
	if err != nil || contextResult.IsError {
		t.Fatalf("workspace_context result=%#v err=%v", contextResult, err)
	}
	contextStructured := requiredSDKPayload(t, harness.session, contextResult, map[string]any{}, nil)
	for _, field := range []string{"rules", "instruction_files", "workspace", "dynamic_mcp_summary"} {
		if contextStructured[field] == nil {
			t.Fatalf("workspace_context structuredContent missing %s: %#v", field, contextStructured)
		}
	}
	// Empty capability lists may be omitted from the model projection; their
	// authoritative availability remains in the fixed Bootstrap summaries.
	if contextStructured["context"] != nil {
		t.Fatalf("workspace_context structuredContent still contains legacy Markdown context: %#v", contextStructured)
	}

	filePath := filepath.Join(root, "note.txt")
	if err := os.WriteFile(filePath, []byte("alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	patchMeta := mcpsdk.Meta{"openai/session": "mcp-apps-apply-patch"}
	contextResult, err = harness.session.CallTool(t.Context(), &mcpsdk.CallToolParams{Name: "workspace_context", Arguments: map[string]any{}, Meta: patchMeta})
	if err != nil || contextResult.IsError {
		t.Fatalf("patch context result=%#v err=%v", contextResult, err)
	}
	patch := "*** Begin Patch\n*** Update File: note.txt\n@@\n-alpha\n+beta\n*** End Patch\n"
	applyPatchResult, err := harness.session.CallTool(t.Context(), &mcpsdk.CallToolParams{Name: "apply_patch", Arguments: map[string]any{"patch": patch}, Meta: patchMeta})
	if err != nil || applyPatchResult.IsError {
		t.Fatalf("apply_patch result=%#v err=%v", applyPatchResult, err)
	}
	applyPatchStructured, ok := applyPatchResult.StructuredContent.(map[string]any)
	if !ok || applyPatchStructured["status"] != "pending_approval" || applyPatchStructured["executed"] != false || applyPatchStructured["view"] != nil {
		t.Fatalf("apply_patch pending result = %#v", applyPatchResult.StructuredContent)
	}
	fileBytes, err := os.ReadFile(filePath)
	if err != nil || string(fileBytes) != "alpha\n" {
		t.Fatalf("pending patch changed file: content=%q err=%v", fileBytes, err)
	}
	approvalID, _ := applyPatchStructured["approval_id"].(string)
	if approvalID == "" {
		t.Fatalf("apply_patch pending result omitted approval id: %#v", applyPatchStructured)
	}
	if _, err = harness.runtime.RuntimeApprovalDecision(activity.WithLocalManagement(t.Context()), approvalID, "reject", false); err != nil {
		t.Fatalf("reject apply_patch preview: %v", err)
	}

	createdTask := callToolForHost(t, harness, host, "task__create", map[string]any{
		"title": "Widget task", "goal": "verify direct task UI",
		"completion_conditions": []string{"done"},
		"steps":                 []map[string]any{{"id": "verify", "title": "Verify"}},
	})
	created, ok := createdTask.StructuredContent.(map[string]any)
	if createdTask.IsError || !ok || created["action"] != "create" || created["task_summary"] == nil {
		t.Fatalf("task__create result = %#v", createdTask)
	}
	listedTasks := callToolForHost(t, harness, host, "task__list", nil)
	listed, ok := listedTasks.StructuredContent.(map[string]any)
	if listedTasks.IsError || !ok || listed["action"] != "list" || listed["tasks"] == nil {
		t.Fatalf("task__list result = %#v", listedTasks)
	}

}

func TestMCPAppsExposeRecallViewWhenBundleLoaded(t *testing.T) {
	root := t.TempDir()
	harness := newMCPAppTestHarness(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
	})

	const host = "recall-app-test"
	if listToolsForHost(t, harness, host)["recall_write"] != nil {
		t.Fatal("default directory exposed recall_write")
	}
	loaded := callToolForHost(t, harness, host, "load_tool_bundle", map[string]any{"bundle": "recall"})
	if loaded.IsError {
		t.Fatalf("Recall bundle load failed: %#v", loaded)
	}
	tools := listToolsForHost(t, harness, host)
	assertToolUIResource(t, tools["recall_write"], protocol.RecallUIResourceURI)
	for _, name := range []string{"recall_search", "recall_read", "recall_maintain"} {
		tool := tools[name]
		if tool == nil {
			t.Fatalf("tools/list did not expose %s", name)
		}
		if tool.Meta["ui"] != nil {
			t.Fatalf("%s should not bind an Apps UI: %#v", name, tool.Meta)
		}
	}
	for _, name := range []string{"workflow_template_manage", "recall_bootstrap"} {
		if tools[name] != nil {
			t.Fatalf("Recall bundle exposed removed tool %s", name)
		}
	}

	resources := map[string]*mcpsdk.Resource{}
	for resource, err := range harness.session.Resources(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		resources[resource.URI] = resource
	}
	if len(resources) != 6 || resources["ui://actovo/workflow"] != nil {
		t.Fatalf("resources/list count = %d, want 6 and no legacy workflow view", len(resources))
	}
	for _, tc := range []struct {
		uri      string
		view     string
		renderer string
	}{
		{protocol.RecallUIResourceURI, "recall", "renderRecall"},
	} {
		resource := resources[tc.uri]
		if resource == nil || resource.MIMEType != protocol.MCPAppMIMEType {
			t.Fatalf("resource %s = %#v", tc.uri, resource)
		}
		read, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: tc.uri})
		if err != nil || len(read.Contents) != 1 {
			t.Fatalf("ReadResource(%s)=%#v err=%v", tc.uri, read, err)
		}
		html := read.Contents[0].Text
		for _, marker := range []string{`expectedView="` + tc.view + `"`, tc.renderer, `function resultList(fragment,items,emptyText)`} {
			if !strings.Contains(html, marker) {
				t.Fatalf("resource %s missing UI marker %q", tc.uri, marker)
			}
		}
		for _, forbidden := range []string{"result-kicker", "result-heading", "result-head-meta", "resultHead("} {
			if strings.Contains(html, forbidden) {
				t.Fatalf("resource %s contains a separate gray domain header marker %q", tc.uri, forbidden)
			}
		}
	}
}

func TestReadActovoAppResource(t *testing.T) {
	root := t.TempDir()
	harness := newMCPAppTestHarness(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
		OAuthServerURL:      "https://dockmini.example.test/",
	})

	result, err := harness.server.ReadAppResource(protocol.FileChangeUIResourceURI)
	if err != nil {
		t.Fatalf("ReadAppResource() error = %v", err)
	}
	contents, ok := result["contents"].([]any)
	if !ok || len(contents) != 1 {
		t.Fatalf("ReadAppResource() contents = %#v", result["contents"])
	}
	content, ok := contents[0].(map[string]any)
	if !ok || content["uri"] != protocol.FileChangeUIResourceURI || content["mimeType"] != protocol.MCPAppMIMEType {
		t.Fatalf("ReadAppResource() content = %#v", contents[0])
	}
	text, _ := content["text"].(string)
	if !strings.Contains(text, `expectedView="file_change"`) {
		t.Fatal("ReadAppResource() missing file change UI marker")
	}
	meta, ok := content["_meta"].(mcpsdk.Meta)
	if !ok {
		t.Fatalf("ReadAppResource() meta = %#v", content["_meta"])
	}
	assertResourceUIMeta(t, meta, "https://dockmini.example.test")

	if _, err := harness.server.ReadAppResource("ui://actovo/not-found"); err == nil {
		t.Fatal("ReadAppResource() accepted an unknown AgentDock resource")
	}
}

func TestMCPAppsExposeACPViewOnlyWhenACPEnabled(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	harness := newMCPAppTestHarness(t, config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
		ACPEnabled:          true,
		ACPProfiles: []config.ACPProfile{
			{ID: "helper", Kind: "custom", Command: executable, Enabled: true},
		},
		ACPDefaultProfile: "helper",
	})

	tools := map[string]*mcpsdk.Tool{}
	for tool, err := range harness.session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools[tool.Name] = tool
	}
	if want := len(harness.server.ToolNames()); len(tools) != want {
		t.Fatalf("tools/list count=%d, want registry %d", len(tools), want)
	}
	assertToolUIResource(t, tools["acp_session"], protocol.ACPStatusUIResourceURI)
	for _, name := range []string{"acp_prompt", "acp_interaction"} {
		if tool := tools[name]; tool == nil {
			t.Fatalf("%s was not exposed", name)
		} else if tool.Meta["ui"] != nil {
			t.Fatalf("%s should not bind a static ACP widget: %#v", name, tool.Meta)
		}
	}

	read, err := harness.session.ReadResource(t.Context(), &mcpsdk.ReadResourceParams{URI: protocol.ACPStatusUIResourceURI})
	if err != nil {
		t.Fatalf("ReadResource() error = %v", err)
	}
	if len(read.Contents) != 1 || !strings.Contains(read.Contents[0].Text, "acp_status") {
		t.Fatalf("ACP resource contents = %#v", read.Contents)
	}
	for _, marker := range []string{"message-role", `message.role!=="user"&&message.role!=="assistant"`, "No user or assistant messages in this AgentDock process.", `session.agent||(isObject(state.agent)`, `const latest=[...state.messages].reverse().find`, `compactRows.push(el("span","compact-summary",latest.content))`, `const sessionMeta=[session.status||state.status,session.agent||"",session.cwd||""]`, `compactShell({action:state.action||"status",title:identity}`} {
		if !strings.Contains(read.Contents[0].Text, marker) {
			t.Fatalf("ACP resource missing conversation marker %q", marker)
		}
	}
	assertResourceUIMeta(t, read.Contents[0].Meta, "")

}

func TestAppWidgetDomainRequiresHTTPSOrigin(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "https origin", raw: "https://dockmini.example.test/", want: "https://dockmini.example.test"},
		{name: "https port", raw: "https://dockmini.example.test:8443", want: "https://dockmini.example.test:8443"},
		{name: "empty", raw: "", want: ""},
		{name: "http", raw: "http://127.0.0.1:8765", want: ""},
		{name: "path", raw: "https://dockmini.example.test/mcp", want: ""},
		{name: "query", raw: "https://dockmini.example.test?x=1", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := appWidgetDomain(test.raw); got != test.want {
				t.Fatalf("appWidgetDomain(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
	}
}
