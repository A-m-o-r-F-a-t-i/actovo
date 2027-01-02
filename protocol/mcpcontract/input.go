package mcpcontract

const (
	RecallDocumentKind    = "document"
	RecallMarkdownKind    = "markdown"
	RecallPrivateNoteKind = "private_note"
)

func RecallIndexedKinds() []string {
	return []string{"card", RecallDocumentKind, "fact", "workflow", "evolution", RecallMarkdownKind}
}

func RecallEntryScopes() []string {
	return []string{"global", "user", "device", "workspace", "project", "task", "agent"}
}

// InputSchema returns a fresh canonical model-facing input schema.
func InputSchema(name string) (map[string]any, bool) {
	stringField := map[string]any{"type": "string"}
	booleanField := map[string]any{"type": "boolean"}
	props := map[string]any{}
	var required []string
	switch name {
	case ToolACTOVOContext:
	case ToolWorkspaceContext:
		props = map[string]any{
			"workspace_id":              stringProperty("Registered workspace identifier."),
			"conversation_title":        map[string]any{"type": "string", "maxLength": 80, "description": "On the first workspace_context call in a conversation, provide a short, single-line title for the user's goal in their language. Omit it on later calls."},
			"path":                      stringProperty("Authorized native directory to select."),
			"workdir":                   stringProperty("Optional directory relative to the selected workspace."),
			"target_kind":               map[string]any{"type": "string", "enum": []string{"source", "artifact", "scratch", "cache", "external"}},
			"known_context_revision":    map[string]any{"type": "string", "pattern": "^ctxrev_[0-9a-f]{64}$"},
			"expected_binding_revision": map[string]any{"type": "integer", "minimum": 0},
			"refresh":                   booleanProperty("Reload the selected workspace rules and related indexes."),
		}
	case ToolRecallQueryTasks:
		props = map[string]any{
			"query": stringField, "status": stringField, "cursor": stringField, "refresh": booleanField,
			"limit":      boundedIntegerProperty("Maximum task summaries in this directory page.", 1, 100),
			"device_ids": map[string]any{"type": "array", "items": stringField},
		}
	case ToolRecallSearch:
		props = map[string]any{
			"query": stringField, "scope": enumProperty("Entry scope.", RecallEntryScopes()...),
			"kind":               enumProperty("Type of indexed Recall entry.", append([]string{"all"}, RecallIndexedKinds()...)...),
			"max_results":        boundedIntegerProperty("Maximum number of entries.", 1, 100),
			"include_snippet":    booleanField,
			"include_superseded": booleanProperty("Include entries that have been superseded."),
			"related_to":         map[string]any{"type": "string", "maxLength": 512, "description": "Recall path whose outgoing wiki links and backlinks restrict the search."},
		}
		metadata := recallMetadataProperties()
		for _, field := range []string{"tags", "workspace", "project", "task", "agent"} {
			props[field] = metadata[field]
		}
		props["updated_from"] = map[string]any{"type": "string", "format": "date-time"}
		props["updated_to"] = map[string]any{"type": "string", "format": "date-time"}
		required = []string{"query"}
	case ToolRecallRead:
		props["path"] = stringField
		props["entry_id"] = map[string]any{"type": "string", "pattern": "^[0-9a-f]{32}$"}
		props["revision"] = map[string]any{"type": "integer", "minimum": 1}
	case ToolPrivateNoteManage:
		props = map[string]any{"path": stringField, "query": stringField, "title": stringField, "content": stringField}
		props["action"] = map[string]any{"type": "string", "enum": []string{"status", "search", "read", "write", "delete"}}
		props["offset"] = map[string]any{"type": "integer", "minimum": 0}
		props["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
		required = []string{"action"}
	case ToolRecallMaintain:
		props["action"] = map[string]any{"type": "string", "enum": []string{"status", "versions", "restore", "reindex", "snapshot"}}
		props["path"] = stringField
		props["revision"] = map[string]any{"type": "integer", "minimum": 1}
		props["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
	case ToolRecallWrite:
		for _, field := range []string{"path", "title", "content", "old", "new"} {
			props[field] = stringField
		}
		props["scope"] = enumProperty("Entry scope.", RecallEntryScopes()...)
		props["kind"] = enumProperty("Type of entry when creating a record. Documents use Markdown.", RecallIndexedKinds()...)
		props["action"] = enumProperty("Entry operation.", "create", "replace", "append", "patch", "update_fact", "delete", "capture")
		props["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
		props["preview"] = booleanField
		props["metadata"] = strictObject(recallMetadataProperties())
		props["fact_key"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 96}
		props["fact_value"] = map[string]any{"type": "string", "maxLength": 512}
		props["supersede_conflicts"] = booleanProperty("Mark older entries for the same subject and scope as superseded when a structured fact has a different value.")
		required = []string{"path", "action"}
	default:
		return nil, false
	}
	schema := strictObject(props, required...)
	if name == ToolRecallRead {
		schema["oneOf"] = []map[string]any{{"required": []string{"path"}}, {"required": []string{"entry_id"}}}
	}
	if name == ToolRecallWrite {
		schema["if"] = map[string]any{"properties": map[string]any{"action": map[string]any{"const": "update_fact"}}}
		schema["then"] = map[string]any{"required": []string{"fact_key", "fact_value"}}
	}
	return schema, true
}

func recallMetadataProperties() map[string]any {
	properties := map[string]any{
		"summary":       map[string]any{"type": "string", "maxLength": 2048},
		"superseded_by": map[string]any{"type": "string", "maxLength": 128},
		"confidence":    map[string]any{"type": "number", "minimum": 0, "maximum": 1},
		"tags": map[string]any{
			"type": "array", "maxItems": 32,
			"items": map[string]any{"type": "string", "minLength": 1, "maxLength": 96},
		},
		"facts": map[string]any{
			"type": "object", "maxProperties": 32,
			"propertyNames":        map[string]any{"type": "string", "minLength": 1, "maxLength": 96},
			"additionalProperties": map[string]any{"type": "string", "maxLength": 512},
		},
	}
	for _, field := range []string{"workspace", "project", "task", "agent"} {
		properties[field] = map[string]any{"type": "string", "maxLength": 128}
	}
	return properties
}
