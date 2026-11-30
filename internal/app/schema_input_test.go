package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolcommand "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/command"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
	toolrecall "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/recall"
)

func TestTaskManageSchemaHidesNexusExtensionsWithoutNexus(t *testing.T) {
	inputProps := testInputSchemaForConfig("task_manage", config.Config{})["properties"].(map[string]any)
	for _, hidden := range []string{"template_id", "source_template_ids", "learning_checks"} {
		if _, ok := inputProps[hidden]; ok {
			t.Fatalf("task_manage input schema should hide %s without Nexus", hidden)
		}
	}
	for _, field := range []string{"project", "device", "steps"} {
		description, _ := inputProps[field].(map[string]any)["description"].(string)
		if description == "" || containsNexusExtensionTerm(description) {
			t.Fatalf("task_manage %s description should stay neutral without Nexus: %q", field, description)
		}
	}

	outputProps := testOutputSchemaForConfig("task_manage", config.Config{})["properties"].(map[string]any)
	for _, hidden := range []string{"guidance_context", "review_revision", "evolution_candidates", "evolution_warning"} {
		if _, ok := outputProps[hidden]; ok {
			t.Fatalf("task_manage output schema should hide %s without Nexus", hidden)
		}
	}
	nextDescription, _ := outputProps["next_required_action"].(map[string]any)["description"].(string)
	if nextDescription == "" || containsNexusExtensionTerm(nextDescription) {
		t.Fatalf("task_manage next_required_action description should stay neutral without Nexus: %q", nextDescription)
	}
}

func TestTaskManageSchemaKeepsNexusExtensionsWithNexus(t *testing.T) {
	cfg := config.Config{NexusEndpoint: "http://127.0.0.1:18777"}
	inputProps := testInputSchemaForConfig("task_manage", cfg)["properties"].(map[string]any)
	for _, field := range []string{"template_id", "source_template_ids", "learning_checks"} {
		if _, ok := inputProps[field]; !ok {
			t.Fatalf("task_manage input schema should expose %s with Nexus", field)
		}
	}
	outputProps := testOutputSchemaForConfig("task_manage", cfg)["properties"].(map[string]any)
	for _, field := range []string{"guidance_context", "review_revision", "evolution_candidates", "evolution_warning"} {
		if _, ok := outputProps[field]; !ok {
			t.Fatalf("task_manage output schema should expose %s with Nexus", field)
		}
	}
}

func containsNexusExtensionTerm(value string) bool {
	for _, term := range []string{"Evolution", "evolution", "template"} {
		if strings.Contains(value, term) {
			return true
		}
	}
	return false
}

func TestInputSchemaPublishesRuntimeBounds(t *testing.T) {
	tests := []struct {
		tool, property   string
		minimum, maximum int
	}{
		{tool: "read_file", property: "max_bytes", minimum: 1, maximum: toolfile.MaxTextOutputBytes},
		{tool: "list_dir", property: "max_depth", minimum: 1, maximum: 20},
		{tool: "list_dir", property: "max_entries", minimum: 1, maximum: 5000},
		{tool: "search_text", property: "context_lines", minimum: 0, maximum: 20},
		{tool: "search_text", property: "max_results", minimum: 1, maximum: 1000},
		{tool: "exec_command", property: "timeout_ms", minimum: 1, maximum: 86400000},
		{tool: "exec_command", property: "yield_time_ms", minimum: 0, maximum: 30000},
		{tool: "exec_command", property: "max_output_bytes", minimum: 1, maximum: toolcommand.MaxOutputBytes},
		{tool: "session_observe", property: "max_output_bytes", minimum: 1, maximum: toolcommand.MaxOutputBytes},
		{tool: "session_observe", property: "wait_ms", minimum: 0, maximum: toolcommand.MaxSessionObserveWaitMS},
		{tool: "session_act", property: "max_output_bytes", minimum: 1, maximum: toolcommand.MaxOutputBytes},
		{tool: "task_manage", property: "limit", minimum: 1, maximum: 200},
		{tool: "view_image", property: "max_source_bytes", minimum: 1, maximum: 100 * 1024 * 1024},
		{tool: "view_image", property: "max_bytes", minimum: 1, maximum: 2 * 1024 * 1024},
		{tool: "view_image", property: "quality", minimum: 35, maximum: 95},
		{tool: "file_publish", property: "retention_seconds", minimum: 0, maximum: 7 * 24 * 60 * 60},
		{tool: "private_note_manage", property: "max_results", minimum: 1, maximum: toolrecall.MaxPrivateNoteSearchResults},
		{tool: "private_note_manage", property: "max_bytes", minimum: 1, maximum: toolrecall.MaxPrivateNoteReadBytes},
	}
	for _, test := range tests {
		t.Run(test.tool+"/"+test.property, func(t *testing.T) {
			schema := testInputSchema(test.tool)
			properties, ok := schema["properties"].(map[string]any)
			if !ok {
				t.Fatalf("properties type = %T", schema["properties"])
			}
			property, ok := properties[test.property].(map[string]any)
			if !ok {
				t.Fatalf("property %s = %#v", test.property, properties[test.property])
			}
			if property["minimum"] != test.minimum || property["maximum"] != test.maximum {
				t.Fatalf("bounds = min:%#v max:%#v, want %d..%d", property["minimum"], property["maximum"], test.minimum, test.maximum)
			}
		})
	}
}

func TestExecCommandInputSchemaPublishesExecutionModes(t *testing.T) {
	schema := testInputSchema("exec_command")
	properties := schema["properties"].(map[string]any)
	mode, ok := properties["execution_mode"].(map[string]any)
	if !ok {
		t.Fatalf("execution_mode schema = %#v", properties["execution_mode"])
	}
	values, ok := mode["enum"].([]string)
	if !ok || len(values) != 3 || values[0] != "auto" || values[1] != "sync" || values[2] != "async" {
		t.Fatalf("execution_mode enum = %#v", mode["enum"])
	}
	if _, exists := properties["wait_until_exit"]; exists {
		t.Fatal("exec_command schema still exposes wait_until_exit")
	}
	if schema["additionalProperties"] != false {
		t.Fatalf("exec_command additionalProperties = %#v, want false", schema["additionalProperties"])
	}
}

func TestCommandOutputSchemasPublishObservationGuidance(t *testing.T) {
	execProperties := testOutputSchema("exec_command")["properties"].(map[string]any)
	if _, exists := execProperties["session_reason"]; !exists {
		t.Fatal("exec_command output schema missing session_reason")
	}
	for _, tool := range []string{"exec_command", "session_observe", "session_act"} {
		properties := testOutputSchema(tool)["properties"].(map[string]any)
		if _, exists := properties["observe_after_ms"]; !exists {
			t.Fatalf("%s output schema missing observe_after_ms", tool)
		}
	}
	sessionProperties := testOutputSchema("session_observe")["properties"].(map[string]any)
	if _, exists := sessionProperties["session_reason"]; exists {
		t.Fatal("session_observe output schema unexpectedly exposes exec_command session_reason")
	}
}

func TestViewImageInputSchemaDeclaresObjectTypeForEveryOneOfBranch(t *testing.T) {
	schema := testInputSchema("view_image")
	if schema["type"] != "object" {
		t.Fatalf("root type = %#v, want object", schema["type"])
	}

	branches, ok := schema["oneOf"].([]map[string]any)
	if !ok {
		t.Fatalf("oneOf type = %T", schema["oneOf"])
	}
	if len(branches) != 3 {
		t.Fatalf("oneOf branches = %d, want 3", len(branches))
	}

	for index, branch := range branches {
		if branch["type"] != "object" {
			t.Fatalf("oneOf[%d] type = %#v, want object", index, branch["type"])
		}
		required, ok := branch["required"].([]string)
		if !ok || len(required) != 1 || required[0] == "" {
			t.Fatalf("oneOf[%d] required = %#v", index, branch["required"])
		}
	}
}

func TestDynamicMCPArgumentCloneAndTypedInputPreserveNumbers(t *testing.T) {
	arguments := map[string]any{
		"name": "fixture:write",
		"arguments": map[string]any{
			"id":     json.Number("9007199254740993"),
			"values": []any{json.Number("18446744073709551615"), json.Number("0.10000000000000001")},
		},
	}
	accepted, err := cloneExecutionArguments(arguments)
	if err != nil {
		t.Fatal(err)
	}
	arguments["arguments"].(map[string]any)["id"] = json.Number("9007199254740992")
	var request toolmcp.CallRequest
	if err := decodeToolInput("mcp_tool_call", accepted, &request); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(request.Arguments)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":9007199254740993,"values":[18446744073709551615,0.10000000000000001]}`
	if request.Name != "fixture:write" || string(encoded) != want {
		t.Fatalf("accepted arguments changed before capability dispatch: %s", encoded)
	}
}
