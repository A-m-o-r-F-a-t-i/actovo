package app

import (
	"strings"
	"testing"
)

func TestRecallSearchOutputSchemaDeclaresCitationIdentityWithoutDroppingNativeFields(t *testing.T) {
	schema := testOutputSchema("recall_search")
	props := schema["properties"].(map[string]any)
	results, ok := props["entries"].(map[string]any)
	if !ok {
		t.Fatal("recall_search output schema missing entries")
	}
	item := results["items"].(map[string]any)
	itemProps := item["properties"].(map[string]any)
	for _, field := range []string{"path", "snippet", "id", "title", "revision", "citation", "kind", "scope"} {
		if _, ok := itemProps[field]; !ok {
			t.Fatalf("recall_search result schema missing %q", field)
		}
	}
	required := item["required"].([]string)
	if strings.Join(required, ",") != "id,path,title,revision,citation" {
		t.Fatalf("recall_search result required = %#v", required)
	}
	if additional, _ := item["additionalProperties"].(bool); !additional {
		t.Fatalf("recall_search result schema must keep native backend fields: %#v", item)
	}
}
