package app

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/agentinstructions"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	mcpclient "github.com/A-m-o-r-F-a-t-i/actovo/internal/mcp/client"
)

func TestContextCatalogSummaryPreservesRemarshalCounts(t *testing.T) {
	known := true
	items := []capabilityDynamicMCPItem{
		{Name: "first", ToolCount: 7, ToolCountKnown: &known, CatalogState: &mcpclient.CatalogState{State: "fresh"}},
		{Name: "second", ToolCount: 12, ToolCountKnown: &known, CatalogState: &mcpclient.CatalogState{State: "cached"}},
	}
	var servers []any
	if err := remarshal(items, &servers); err != nil {
		t.Fatal(err)
	}
	if modelObject(servers[0])["tool_count"] != json.Number("7") {
		t.Fatalf("fixture did not cross the canonical JSON boundary: %#v", servers)
	}
	summary := contextCatalogSummary(servers, nil, "catalog-test")
	if summary["tool_count"] != 19 || summary["tool_count_known"] != true || summary["server_count"] != 2 || summary["state"] != "cached" || summary["catalog_revision"] != "catalog-test" || summary["absence_authoritative"] != false {
		t.Fatalf("remarshaled directory counts or freshness changed: %#v", summary)
	}
}

func TestContextCatalogSummaryRejectsInvalidCounts(t *testing.T) {
	for _, test := range []struct {
		name  string
		value any
		want  int
		known bool
	}{
		{"zero", 0, 0, true},
		{"native integer", 7, 7, true},
		{"integral float", float64(7), 7, true},
		{"JSON integer", json.Number("7"), 7, true},
		{"maximum integer", json.Number(strconv.Itoa(math.MaxInt)), math.MaxInt, true},
		{"fractional float", 7.5, 0, false},
		{"fractional JSON", json.Number("7.5"), 0, false},
		{"negative integer", -1, 0, false},
		{"negative JSON", json.Number("-1"), 0, false},
		{"overflowing float", math.Ldexp(1, strconv.IntSize-1), 0, false},
		{"overflowing JSON", json.Number("18446744073709551615"), 0, false},
		{"numeric string", "7", 0, false},
		{"missing", nil, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			summary := contextCatalogSummary([]any{map[string]any{"tool_count": test.value, "tool_count_known": true}}, nil, "catalog-test")
			if summary["tool_count"] != test.want || summary["tool_count_known"] != test.known {
				t.Fatalf("count %T(%v) became %#v; want total=%d known=%t", test.value, test.value, summary, test.want, test.known)
			}
		})
	}
	t.Run("aggregate overflow", func(t *testing.T) {
		summary := contextCatalogSummary([]any{
			map[string]any{"tool_count": json.Number(strconv.Itoa(math.MaxInt)), "tool_count_known": true},
			map[string]any{"tool_count": json.Number("1"), "tool_count_known": true},
		}, nil, "catalog-test")
		if summary["tool_count"] != math.MaxInt || summary["tool_count_known"] != false {
			t.Fatalf("overflowing aggregate was reported as an exact count: %#v", summary)
		}
	})
}

func TestContextBootstrapCountsMatchFullAndReference(t *testing.T) {
	// Activity storage rejects symlink ancestors; resolve platform temp aliases
	// before constructing the fixture's Home as well as its workspace.
	testRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	setUserHomeForTest(t, testRoot)
	server := newPluginTestMCPServer(t)
	t.Cleanup(server.Close)
	cfg := config.Config{AgentDockHome: filepath.Join(testRoot, "home"), AgentDockDefaultDir: filepath.Join(testRoot, "workspace")}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	rt, err := newUnrestrictedTestRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	// Force multiple pages while keeping the workspace rules within the file cap.
	rulesPath := filepath.Join(rt.ws.Root(), "AGENTS.md")
	rules := strings.Repeat("Preserve each context page and exact capability counts. 💡\n", 440) + "CONTEXT_COUNTS_RULES_END"
	if err := os.WriteFile(rulesPath, []byte(rules), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.capabilityManager.Add(mcpclient.ServerConfig{
		Name: "context-counts", Description: "Workspace context count fixture",
		Transport: mcpclient.TransportStreamableHTTP, URL: server.URL, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	ctx := WithModelProjection(activity.WithSource(t.Context(), activity.Source{
		Principal: "context-count-test", Namespace: "mcp", HostConversationID: "context-counts",
	}))
	if _, err := rt.Call(ctx, deviceMCPList, map[string]any{"server": "context-counts"}); err != nil {
		t.Fatal(err)
	}
	first, err := rt.Call(ctx, "workspace_context", nil)
	if err != nil {
		t.Fatal(err)
	}
	summary := modelObject(first["dynamic_mcp_summary"])
	if integerArgument(summary["tool_count"]) != 1 || summary["tool_count_known"] != true || integerArgument(summary["server_count"]) != 1 {
		t.Fatalf("first Context lost the discovered tool count: %#v", summary)
	}
	revision := stringArg(first, "context_revision")
	if revision == "" || first["has_more"] != true || first["context_ready"] != false {
		t.Fatal("workspace context marked a paginated rules snapshot as ready")
	}
	page := first
	for pages := 0; page["has_more"] == true; pages++ {
		delivery := modelObject(page["delivery"])
		cursor := stringArg(modelObject(delivery["continuation"]), "cursor")
		if pages >= 32 || cursor == "" || delivery["continuation_required"] != true {
			t.Fatalf("required Context continuation failed to advance: %#v", delivery)
		}
		page, err = rt.Call(ctx, continueResultTool, map[string]any{"cursor": cursor})
		if err != nil {
			t.Fatal(err)
		}
	}
	if page["context_ready"] != true || stringArg(page, "context_revision") != revision {
		t.Fatal("final Context page did not complete the original revision")
	}
	canonicalPage, err := rt.activity.ReadCallPayloadCharacters(ctx, stringArg(first, "call_id"), "source", 0, 100000)
	if err != nil || canonicalPage.HasMore {
		t.Fatalf("read immutable Context source: %v", err)
	}
	var canonical Result
	if err := remarshal(json.RawMessage(canonicalPage.Text), &canonical); err != nil {
		t.Fatal(err)
	}
	var instructions agentinstructions.Snapshot
	if err := remarshal(canonical["instruction_files"], &instructions); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, file := range instructions.Files {
		if sameExistingTestPath(file.Path, rulesPath) {
			found = file.Status == "loaded" && file.Content == rules
			break
		}
	}
	if !found {
		t.Fatal("Context source lost the complete workspace rules")
	}
	reference, err := rt.Call(ctx, "workspace_context", map[string]any{"known_context_revision": revision})
	if err != nil {
		t.Fatal(err)
	}
	if reference["unchanged"] != true || reference["context_ready"] != true || stringArg(reference, "context_revision") != revision {
		t.Fatal("completed context did not reuse its delivered revision")
	}
	for _, snapshot := range []Result{canonical, reference} {
		catalog := modelObject(snapshot["dynamic_mcp_summary"])
		if integerArgument(catalog["tool_count"]) != 1 || integerArgument(catalog["server_count"]) != 1 ||
			catalog["tool_count_known"] != true || catalog["catalog_revision"] != summary["catalog_revision"] {
			t.Fatalf("source or reference changed the MCP catalog facts: %#v", catalog)
		}
	}
}
