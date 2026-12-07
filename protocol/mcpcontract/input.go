package mcpcontract

// InputSchema returns a fresh canonical model-facing input schema.
func InputSchema(name string) (map[string]any, bool) {
	stringField := map[string]any{"type": "string"}
	booleanField := map[string]any{"type": "boolean"}
	props := map[string]any{}
	var required []string
	switch name {
	case ToolAgentDockContext:
	case ToolWorkspaceContext:
		props = map[string]any{
			"workspace_id":              stringProperty("Registered workspace identifier."),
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
		props = map[string]any{"query": stringField, "scope": stringField, "kind": stringField, "max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "include_snippet": booleanField}
		required = []string{"query"}
	case ToolRecallRead:
		props["path"] = stringField
		required = []string{"path"}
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
		for _, field := range []string{"path", "kind", "scope", "title", "content", "old", "new"} {
			props[field] = stringField
		}
		props["action"] = map[string]any{"type": "string", "enum": []string{"create", "replace", "append", "patch", "delete", "capture"}}
		props["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
		props["preview"] = booleanField
		required = []string{"path", "action"}
	default:
		return nil, false
	}
	return strictObject(props, required...), true
}
