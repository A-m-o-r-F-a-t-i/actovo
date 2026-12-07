package app

import (
	"maps"
	"reflect"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
)

func TestCanonicalToolDefinitionsMatchSharedContract(t *testing.T) {
	definitions := make(map[string]ToolDefinition, len(mcpcontract.ToolNames()))
	for _, definition := range ToolDefinitions() {
		if mcpcontract.IsCanonicalTool(definition.Name) {
			definitions[definition.Name] = definition
		}
	}
	if mcpcontract.IsCanonicalTool("workflow_template_manage") {
		t.Fatal("removed workflow tool still appears in the shared protocol")
	}

	for _, name := range mcpcontract.ToolNames() {
		definition, ok := definitions[name]
		if !ok {
			t.Fatalf("canonical tool %s missing", name)
		}
		wantInput, _ := mcpcontract.InputSchema(name)
		spec, _ := toolSpecByName(name)
		base, _ := spec.Contract(name, config.Config{})
		base = completeToolContract(name, base)
		actualInput, actualOutput := base.ValidationInputSchema, base.ValidationOutputSchema
		if !reflect.DeepEqual(base.PublicInputSchema, definition.InputSchema) {
			t.Fatalf("%s public input contract drifted from its projection", name)
		}
		if len(definition.OutputSchema) != 0 {
			t.Fatalf("%s unexpectedly publishes an MCP output schema", name)
		}
		if !reflect.DeepEqual(executionOutputSchema(base.ValidationOutputSchema), definition.ValidationOutputSchema) {
			t.Fatalf("%s complete validation output extension drifted", name)
		}
		switch name {
		case mcpcontract.ToolAgentDockContext:
			for _, field := range []string{"workdir", "cursor", "known_context_revision", "force_refresh"} {
				actualInput = withoutLocalContextProperty(t, actualInput, field)
			}
		case mcpcontract.ToolWorkspaceContext:
			// Workspace context specializes the response with device and binding data.
		default:
			wantOutput, _ := mcpcontract.OutputSchema(name)
			if !reflect.DeepEqual(actualOutput, wantOutput) {
				t.Fatalf("%s output schema drifted from shared contract", name)
			}
		}
		if !reflect.DeepEqual(actualInput, wantInput) {
			t.Fatalf("%s input schema drifted from shared contract", name)
		}

		wantAnnotations, _ := mcpcontract.AnnotationContract(name)
		annotations := definition.Annotations
		if annotations == nil ||
			annotations.ReadOnlyHint != wantAnnotations.ReadOnlyHint ||
			!reflect.DeepEqual(annotations.DestructiveHint, wantAnnotations.DestructiveHint) ||
			!reflect.DeepEqual(annotations.OpenWorldHint, wantAnnotations.OpenWorldHint) {
			t.Fatalf("%s annotations drifted: got=%#v want=%#v", name, annotations, wantAnnotations)
		}
		wantIdempotent := wantAnnotations.IdempotentHint != nil && *wantAnnotations.IdempotentHint
		if annotations.IdempotentHint != wantIdempotent {
			t.Fatalf("%s idempotentHint=%v want=%v", name, annotations.IdempotentHint, wantIdempotent)
		}
	}
}

func withoutLocalContextProperty(t *testing.T, schema map[string]any, name string) map[string]any {
	t.Helper()
	copy := maps.Clone(schema)
	properties := maps.Clone(schema["properties"].(map[string]any))
	if properties[name] == nil {
		t.Fatalf("local context extension %q missing", name)
	}
	requiredFields, _ := schema["required"].([]string)
	for _, required := range requiredFields {
		if required == name {
			t.Fatalf("local extension %q must remain optional", name)
		}
	}
	delete(properties, name)
	copy["properties"] = properties
	return copy
}
