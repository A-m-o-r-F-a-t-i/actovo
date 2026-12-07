package mcpcontract

// OutputSchema returns the shared response schema for the protocol tool.
func OutputSchema(name string) (map[string]any, bool) {
	switch name {
	case ToolAgentDockContext:
		return LocalAgentDockContextOutputSchema(), true
	case ToolWorkspaceContext:
		return WorkspaceContextOutputSchema(), true
	case ToolRecallSearch, ToolRecallRead, ToolRecallWrite, ToolRecallMaintain, ToolPrivateNoteManage, ToolRecallQueryTasks:
	default:
		return nil, false
	}
	output := openObject("Recall authority response.")
	if name == ToolRecallSearch || name == ToolRecallRead || name == ToolRecallWrite {
		field := map[string]any{"type": "string"}
		entry := openObject("Indexed entry and its revision-specific citation.")
		properties := recallMetadataProperties()
		for key, value := range map[string]any{
			"id": field, "path": field, "title": field,
			"kind": field, "scope": field, "citation": field,
			"revision":   map[string]any{"type": "integer", "minimum": 1},
			"updated_at": map[string]any{"type": "string", "format": "date-time"},
		} {
			properties[key] = value
		}
		entry["properties"] = properties
		entry["required"] = []string{"id", "path", "title", "revision", "citation"}
		switch name {
		case ToolRecallSearch:
			delete(properties, "facts")
			properties["snippet"] = field
			output["properties"] = map[string]any{"entries": map[string]any{"type": "array", "items": entry}}
		case ToolRecallRead:
			properties["content"] = field
			output["properties"] = map[string]any{"entry": entry}
		case ToolRecallWrite:
			// A no-op can return the current entry even for a preview.
			write := strictObject(map[string]any{
				"entry": entry, "action": field, "committed": booleanProperty("Whether a new revision was committed."),
				"preview": booleanProperty("Whether the change was previewed."), "duplicate": booleanProperty("Whether the write was already applied."),
				"store_revision": map[string]any{"type": "integer", "minimum": 0},
			}, "entry", "action", "committed", "preview", "store_revision")
			output["properties"] = map[string]any{"write": write, "capture": openObject("Proposal awaiting review.")}
		}
	}
	return output, true
}

func WorkspaceContextOutputSchema() map[string]any {
	instruction := strictObject(map[string]any{
		"scope":        enumProperty("Instruction scope.", "global", "workspace"),
		"path":         stringProperty("Host path to the AGENTS.md candidate."),
		"status":       enumProperty("Load status.", "loaded", "not_found", "empty", "duplicate", "skipped", "error"),
		"content":      stringProperty("Complete instruction text when status=loaded."),
		"sha256":       stringProperty("SHA-256 of the complete source bytes when status=loaded."),
		"size_bytes":   integerProperty("Source size in bytes when known."),
		"reason":       stringProperty("Machine-readable reason when the file was skipped or could not be loaded."),
		"duplicate_of": stringProperty("Earlier physical file path when status=duplicate."),
	}, "scope", "path", "status")
	skill := strictObject(map[string]any{
		"name":        stringProperty("Workspace Skill name."),
		"description": stringProperty("Short workspace Skill capability description."),
		"file":        stringProperty("Exact skill:// resource URI for the workspace-local SKILL.md."),
		"skill_ref":   stringProperty("Exact host-issued Skill reference for runtime binding."),
		"source_type": enumProperty("Skill source type.", "workspace"),
	}, "name", "description", "file", "skill_ref", "source_type")
	warning := strictObject(map[string]any{
		"source":  stringProperty("Workspace context section identifier."),
		"message": stringProperty("Safe warning message."),
	}, "source", "message")
	return strictObject(map[string]any{
		"workdir":          stringProperty("Resolved workspace directory inspected for this request."),
		"workspace_root":   stringProperty("Workspace inheritance root used for AGENTS.md and .agents/skills discovery."),
		"instructions":     map[string]any{"type": "array", "items": instruction},
		"workspace_skills": map[string]any{"type": "array", "items": skill},
		"warnings":         map[string]any{"type": "array", "items": warning},
	}, "workdir", "workspace_root", "instructions", "workspace_skills", "warnings")
}

func LocalAgentDockContextOutputSchema() map[string]any {
	props := localContextProperties(true, false)
	props["runtime"] = agentDockRuntimeSchema()
	return strictObject(props, "runtime", "skills", "plugins", "dynamic_mcp", "rules")
}

func localContextProperties(includeShared, allowLegacyACP bool) map[string]any {
	skill := map[string]any{
		"type": "object", "properties": map[string]any{
			"name": stringProperty("Skill name."), "description": stringProperty("Short capability description."),
			"file":        stringProperty("Exact skill:// resource URI for SKILL.md."),
			"skill_ref":   stringProperty("Exact host-issued Skill reference for runtime binding."),
			"source_type": enumProperty("Skill source type.", "managed", "plugin"),
			"plugin_name": stringProperty("Owning Plugin name when source_type is plugin."),
		}, "required": []string{"name", "description", "file", "skill_ref", "source_type"}, "additionalProperties": false,
	}
	commonSkill := map[string]any{
		"type": "object", "properties": map[string]any{
			"name": stringProperty("Common Skill name."), "description": stringProperty("Short capability description."),
			"file":        stringProperty("Exact skill:// resource URI for the common SKILL.md."),
			"skill_ref":   stringProperty("Exact host-issued Skill reference for runtime binding."),
			"source_type": enumProperty("Skill source type.", "shared"),
		}, "required": []string{"name", "description", "file", "skill_ref", "source_type"}, "additionalProperties": false,
	}
	commonSkills := strictObject(map[string]any{
		"root":      stringProperty("Common Agent Skills root path."),
		"total":     integerProperty("Total valid common Skills discovered before truncation."),
		"truncated": booleanProperty("Whether the common Skill index was truncated."),
		"items":     map[string]any{"type": "array", "items": commonSkill},
	}, "root", "total", "truncated", "items")
	commonSkills["description"] = "Lower-priority common Agent Skill capability index; installed AgentDock Skills take precedence on conflicts."
	pluginItem := pluginContextItemSchema()
	dynamicItem := dynamicMCPItemSchema()
	indexItem := contextItemSchema(false)
	warning := map[string]any{
		"type": "object", "properties": map[string]any{
			"source": stringProperty("Context section identifier."), "message": stringProperty("Safe warning message."),
		}, "required": []string{"source", "message"}, "additionalProperties": false,
	}
	props := map[string]any{
		"skills":        map[string]any{"type": "array", "description": "Installed document Skill capability index.", "items": skill},
		"common_skills": commonSkills,
		"plugins":       map[string]any{"type": "array", "description": "Installed Plugin capability index.", "items": pluginItem},
		"dynamic_mcp":   map[string]any{"type": "array", "description": "Enabled dynamic MCP server capability index.", "items": dynamicItem},
		"acp":           acpContextSchema(allowLegacyACP),
		"rules":         map[string]any{"type": "array", "description": "Operational rules for using this AgentDock runtime.", "items": map[string]any{"type": "string"}},
		"warnings":      map[string]any{"type": "array", "description": "Best-effort context sections that could not be loaded.", "items": warning},
	}
	if includeShared {
		props["recall"] = strictObject(map[string]any{
			"enabled": booleanProperty("Whether Recall context is configured."),
			"items":   map[string]any{"type": "array", "items": indexItem},
		}, "enabled", "items")
	}
	return props
}

func agentDockRuntimeSchema() map[string]any {
	return strictObject(map[string]any{
		"version":               stringProperty("AgentDock runtime version."),
		"os":                    stringProperty("Host operating system."),
		"arch":                  stringProperty("Host architecture."),
		"agentdock_home":        stringProperty("AgentDock state and configuration directory."),
		"agentdock_default_dir": stringProperty("AgentDock default working directory."),
		"default_cwd":           stringProperty("Default cwd relative to the AgentDock working directory when applicable."),
		"path_model":            stringProperty("Path resolution model used by host tools."),
	}, "version", "os", "arch", "agentdock_home", "agentdock_default_dir", "default_cwd", "path_model")
}

func contextItemSchema(requireDescription bool) map[string]any {
	required := []string{"name"}
	if requireDescription {
		required = append(required, "description")
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":        stringProperty("Capability name."),
			"description": stringProperty("Short capability description."),
		},
		"required":             required,
		"additionalProperties": false,
	}
}

func acpContextSchema(allowLegacy bool) map[string]any {
	profile := strictObject(map[string]any{
		"id":   stringProperty("Stable ACP profile identifier."),
		"kind": stringProperty("ACP profile kind."),
	}, "id", "kind")
	current := strictObject(map[string]any{
		"enabled":         booleanProperty("Whether ACP is enabled."),
		"default_profile": stringProperty("Default ACP profile identifier."),
		"profiles":        map[string]any{"type": "array", "items": profile},
		"description":     stringProperty("Short ACP usage orientation."),
	}, "enabled", "default_profile", "profiles", "description")
	if !allowLegacy {
		return current
	}
	legacy := strictObject(map[string]any{
		"enabled":     booleanProperty("Whether ACP is enabled."),
		"agent":       stringProperty("Legacy single ACP agent name."),
		"description": stringProperty("Short ACP usage orientation."),
	}, "enabled", "agent", "description")
	return map[string]any{"oneOf": []any{current, legacy}}
}

func pluginContextItemSchema() map[string]any {
	return strictObject(map[string]any{
		"name":         stringProperty("Plugin name."),
		"version":      stringProperty("Installed Plugin version."),
		"enabled":      booleanProperty("Whether the Plugin runtime is enabled."),
		"description":  stringProperty("Short Plugin description."),
		"skills_count": integerProperty("Number of Skills owned by the Plugin."),
		"mcp_count":    integerProperty("Number of MCP servers owned by the Plugin."),
		"format":       stringProperty("Original or canonical Plugin format."),
	}, "name", "version", "enabled", "description", "skills_count", "mcp_count", "format")
}

func dynamicMCPItemSchema() map[string]any {
	schema := contextItemSchema(true)
	properties := schema["properties"].(map[string]any)
	properties["display_name"] = stringProperty("Human-facing server component name when it differs from the stable runtime name.")
	properties["source_type"] = enumProperty("MCP ownership source type.", "standalone", "plugin")
	properties["plugin_name"] = stringProperty("Owning Plugin name when source_type is plugin.")
	properties["status"] = map[string]any{
		"type": "string", "description": "Runtime health state: idle, auth_required, authorizing, ready, or error.",
		"enum": []string{"idle", "auth_required", "authorizing", "ready", "error"},
	}
	properties["tool_count"] = integerProperty("Discovered tool count from the latest successful refresh.")
	properties["last_error_code"] = stringProperty("Safe machine-readable code for the latest refresh error.")
	return schema
}
