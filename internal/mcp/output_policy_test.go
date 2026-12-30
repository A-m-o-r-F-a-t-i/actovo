package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/insertion"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOutputBudgetBothAdaptersPreserveCopiesAndInsertion(t *testing.T) {
	for _, adapter := range []string{"SDK", "Invoke"} {
		t.Run(adapter, func(t *testing.T) {
			h := newMCPAppTestHarness(t, config.Config{AgentDockHome: t.TempDir(), AgentDockDefaultDir: t.TempDir()})
			_, err := h.runtime.RuntimeUpdateDisplaySettings(t.Context(), config.DisplayChange{ExpectedRevision: h.runtime.MCPPresentationSettings().Revision, ToolOutput: &config.ToolOutputSettings{Enabled: true, MaxChars: 1000}})
			if err != nil {
				t.Fatal(err)
			}
			host := "budget-" + adapter
			ctx := activity.WithSource(t.Context(), activity.Source{Principal: "local", Provider: "openai", Namespace: "native", HostConversationID: host})
			call := func(name string, args map[string]any) map[string]any {
				t.Helper()
				if adapter == "Invoke" {
					result, err := h.server.Invoke(ctx, name, args)
					if err != nil {
						t.Fatal(err)
					}
					return normalizedEnvelope(t, result)
				}
				result, err := h.session.CallTool(t.Context(), &mcpsdk.CallToolParams{Name: name, Arguments: args, Meta: mcpsdk.Meta{
					"openai/session":            host,
					StructuredResultsCapability: map[string]any{"structured": true, "text": responseTextFull},
				}})
				if err != nil {
					t.Fatal(err)
				}
				return normalizedEnvelope(t, result)
			}
			root := h.runtime.Config().AgentDockDefaultDir
			body := strings.Repeat("中😀e\u0301\r\n", 500)
			path := filepath.Join(root, "large-output.txt")
			if err = os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			first := call("list_dir", map[string]any{"path": root, "max_entries": 1})
			conversation, _ := asMap(first["structuredContent"])["conversation_id"].(string)
			if conversation == "" {
				t.Fatal("missing conversation")
			}
			local := activity.WithLocalManagement(t.Context())
			message := strings.Repeat("保留用户补充", 240)
			queued, err := h.runtime.RuntimeEnqueueInsertion(local, conversation, app.InsertionRequest{SubmissionID: "budget-user-insertion", Text: message})
			if err != nil {
				t.Fatal(err)
			}
			id := queued["insertion"].(insertion.PublicItem).ID
			envelope := call("read_file", map[string]any{"path": path})
			assertResponseSupplement(t, envelope, id, message)
			assertInsertionAttention(t, envelope)
			structured := asMap(envelope["structuredContent"])
			visible, _ := structured["content"].(string)
			if utf8.RuneCountInString(visible) > 1000 || !strings.HasPrefix(body, visible) || envelope["isError"] == true {
				t.Fatal("business preview budget or status changed")
			}
			blocks := envelope["content"].([]any)
			business, _ := asMap(blocks[0])["text"].(string)
			if utf8.RuneCountInString(business) > 512 || strings.Contains(business, visible) || strings.Contains(business, id) {
				t.Fatal("compatibility text duplicated the structured body or insertion")
			}
			delivery := asMap(structured["delivery"])
			cursor, _ := asMap(delivery["continuation"])["cursor"].(string)
			if cursor == "" || delivery["continuation_required"] != true {
				t.Fatalf("adapter lost the retained result cursor: %#v", delivery)
			}
			if !strings.Contains(business, "continue_tool_result") || !strings.Contains(business, cursor) {
				t.Fatal("compatibility text omitted the retained result cursor")
			}
			ack := call("insertion_ack", supplementReceipts(t, envelope))
			if ack["isError"] == true {
				t.Fatalf("supplement receipt failed: %v", ack)
			}
			page := call("continue_tool_result", map[string]any{"cursor": cursor})
			pageData := asMap(page["structuredContent"])
			pageBody, _ := pageData["content"].(string)
			if page["isError"] == true || pageBody == "" || utf8.RuneCountInString(pageBody) > 1000 || !strings.HasPrefix(body, visible+pageBody) {
				t.Fatalf("adapter could not resume at the retained source position: %#v", pageData)
			}
			if asMap(pageData["agentdock_guidance"])["response_additions"] != nil {
				t.Fatal("source read claimed insertion twice")
			}
			replayed, err := activity.New(filepath.Join(h.runtime.Config().AgentDockHome, "tasks", "activity"), activity.Options{})
			if err != nil {
				t.Fatal(err)
			}
			chain, _ := structured["continuation_chain_id"].(string)
			if chain == "" || pageData["continuation_chain_id"] != chain {
				t.Fatal("the adapters changed the retained file range identity")
			}
			for _, observed := range []map[string]any{structured, pageData} {
				callID, _ := observed["call_id"].(string)
				saved, err := replayed.ReadCallPayloadCharacters(local, callID, "response", 0, 12000)
				if err != nil || !strings.Contains(saved.Text, chain) || !strings.Contains(saved.Text, "delivered_range") {
					t.Fatalf("journal lost the delivered file range for %s: %v", callID, err)
				}
			}
		})
	}
}
