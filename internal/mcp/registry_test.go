package mcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func TestToolRegistryHasNoDuplicates(t *testing.T) {
	seen := map[string]bool{}
	for _, def := range toolRegistry {
		if def.Name == "" {
			t.Fatalf("tool registry contains empty name")
		}
		if seen[def.Name] {
			t.Fatalf("duplicate tool definition: %s", def.Name)
		}
		seen[def.Name] = true
	}
}

func TestRuntimeToolsHaveRegistryDefinitionsAndSchemas(t *testing.T) {
	cfg := config.Config{
		AgentDockDefaultDir: t.TempDir(), AgentDockHome: filepath.Join(t.TempDir(), ".actovo"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range rt.ToolNames() {
		def, ok := toolDefinition(name)
		if !ok {
			t.Fatalf("runtime exposes tool without registry definition: %s", name)
		}
		if def.Name != name {
			t.Fatalf("registry lookup mismatch: got %q want %q", def.Name, name)
		}
		assertObjectSchema(t, name, "input", inputSchema(name))
		assertObjectSchema(t, name, "output", outputSchema(name))
	}
}

func TestToolOutputSchemasDoNotExposeGenericOK(t *testing.T) {
	for _, def := range toolRegistry {
		schema := outputSchema(def.Name)
		properties, _ := schema["properties"].(map[string]any)
		if _, exists := properties["ok"]; exists {
			t.Fatalf("%s output schema exposes ambiguous generic ok", def.Name)
		}
		required, _ := schema["required"].([]string)
		for _, field := range required {
			if field == "ok" {
				t.Fatalf("%s output schema requires ambiguous generic ok", def.Name)
			}
		}
	}
}

func TestRuntimeExposesSingleToolSet(t *testing.T) {
	cfg := config.Config{
		AgentDockDefaultDir: t.TempDir(), AgentDockHome: filepath.Join(t.TempDir(), ".actovo"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, name := range rt.ToolNames() {
		seen[name] = true
	}
	for _, name := range []string{"agentdock_context", "workspace_context", "apply_patch", "session_observe", "session_act", "recall_read", "recall_write", "skill_package", "mcp_manage", "mcp_tool_search", "mcp_tool_inspect", "mcp_tool_call"} {
		if !seen[name] {
			t.Fatalf("single tool set missing %s: %#v", name, seen)
		}
	}
	for _, removed := range []string{"git_read", "git_write", "skill_read", "skill_run", "skill_env_manage"} {
		if seen[removed] {
			t.Fatalf("removed model-facing tool still exposed: %s", removed)
		}
	}
}

func TestAgentDockContextSchemaIsStructuredEntrypoint(t *testing.T) {
	def, ok := toolDefinition("agentdock_context")
	if !ok {
		t.Fatal("agentdock_context definition missing")
	}
	for _, phrase := range []string{"first page keeps workspace and tool routes", "unrelated work may continue"} {
		if !strings.Contains(def.Description, phrase) {
			t.Fatalf("agentdock_context description missing %q: %q", phrase, def.Description)
		}
	}

	inputProps := schemaProperties(t, "agentdock_context")
	if inputProps["conversation_id"] != nil || inputProps["call_id"] != nil {
		t.Fatal("invalid public execution context")
	}
	businessProps := map[string]any{}
	for key, value := range inputProps {
		businessProps[key] = value
	}
	for _, key := range []string{"conversation_id", "task_id", "thread_id", "step_id", "workspace_id", "activity_label", "retry_of_call_id"} {
		delete(businessProps, key)
	}
	if len(businessProps) != 4 || inputProps["workdir"] == nil || inputProps["known_context_revision"] == nil || inputProps["cursor"] == nil || inputProps["force_refresh"] == nil || inputProps["max_response_bytes"] != nil {
		t.Fatalf("agentdock_context should expose workdir, revision, refresh and cursor controls without a caller-owned response budget: %#v", inputProps)
	}
	if required, _ := inputSchema("agentdock_context")["required"].([]string); len(required) != 0 {
		t.Fatalf("agentdock_context must still accept empty arguments: %#v", required)
	}
	output := outputSchema("agentdock_context")
	outputProps, ok := output["properties"].(map[string]any)
	if !ok {
		t.Fatal("agentdock_context output schema properties missing")
	}
	for _, name := range []string{"runtime", "skills", "dynamic_mcp", "acp", "recall", "rules", "warnings", "instruction_files", "context_revision"} {
		if _, ok := outputProps[name]; !ok {
			t.Fatalf("agentdock_context output schema missing %q: %#v", name, outputProps)
		}
	}
	if _, legacy := outputProps["context"]; legacy {
		t.Fatalf("agentdock_context output schema still exposes legacy Markdown context: %#v", outputProps)
	}
	alternatives, ok := output["anyOf"].([]any)
	if !ok || len(alternatives) != 3 {
		t.Fatal("execution output must distinguish success, pending approval and bounded model projection")
	}
	success := alternatives[0].(map[string]any)
	required, ok := success["required"].([]string)
	if !ok || !reflect.DeepEqual(required, []string{"runtime", "skills", "dynamic_mcp", "rules"}) {
		t.Fatalf("agentdock_context output schema required = %#v", success["required"])
	}
}

func TestAgentDockContextValidationRejectsRemovedResponseBudget(t *testing.T) {
	root := t.TempDir()
	cfg := config.Config{AgentDockHome: filepath.Join(root, ".actovo"), AgentDockDefaultDir: root}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	_, err = runtime.Call(context.Background(), "agentdock_context", map[string]any{"max_response_bytes": 4096})
	var toolErr *app.ToolError
	if !errors.As(err, &toolErr) || toolErr.Code != "INVALID_ARGUMENT" {
		t.Fatalf("agentdock_context accepted removed max_response_bytes: %v", err)
	}
}

func TestMCPToolCallSchemaOmitsReason(t *testing.T) {
	def, ok := toolDefinition("mcp_tool_call")
	if !ok {
		t.Fatal("mcp_tool_call definition missing")
	}
	if strings.Contains(strings.ToLower(def.Description), "reason") {
		t.Fatalf("mcp_tool_call description still asks for reason: %q", def.Description)
	}
	validation, ok := toolmcp.InputSchema(toolmcp.ToolCall)
	if !ok {
		t.Fatal("mcp_tool_call validation schema missing")
	}
	for label, schema := range map[string]map[string]any{"public": def.InputSchema, "validation": validation} {
		properties, _ := schema["properties"].(map[string]any)
		if properties["reason"] != nil || properties["interaction_intent"] == nil {
			t.Fatalf("%s mcp_tool_call schema = %#v", label, properties)
		}
	}
}

func TestWorkspaceContextSchemaUsesSupportedSelectors(t *testing.T) {
	def, ok := toolDefinition("workspace_context")
	if !ok {
		t.Fatal("workspace_context definition missing")
	}
	if !strings.Contains(def.Description, "workspace AGENTS.md") {
		t.Fatalf("workspace_context description should explain workspace rules: %q", def.Description)
	}
	inputProps := schemaProperties(t, "workspace_context")
	expected := []string{"workspace_id", "path", "workdir", "known_context_revision", "expected_binding_revision", "refresh", "target_kind"}
	if len(inputProps) != len(expected) {
		t.Fatalf("workspace_context selector schema: %#v", inputProps)
	}
	for _, name := range expected {
		if inputProps[name] == nil {
			t.Fatalf("workspace_context selector %q is missing", name)
		}
	}
	if required, _ := inputSchema("workspace_context")["required"].([]string); len(required) != 0 {
		t.Fatalf("workspace_context must accept empty arguments: %#v", required)
	}
	outputProps := outputSchema("workspace_context")["properties"].(map[string]any)
	for _, name := range []string{"workdir", "workspace", "instruction_files", "workspace_skills", "warnings", "context_revision", "context_diagnostics", "structured_output"} {
		if _, ok := outputProps[name]; !ok {
			t.Fatalf("workspace_context output missing %q: %#v", name, outputProps)
		}
	}
}

func TestRecallToolNamesHideLegacyMemoryTools(t *testing.T) {
	cfg := config.Config{
		AgentDockDefaultDir: t.TempDir(), AgentDockHome: filepath.Join(t.TempDir(), ".actovo"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, name := range rt.ToolNames() {
		seen[name] = true
	}
	for _, name := range []string{"recall_search", "recall_read", "recall_write", "recall_maintain", "private_note_manage"} {
		if !seen[name] {
			t.Fatalf("full profile missing memory tool %q", name)
		}
	}
	oldPrefixes := []string{"mem" + "ory_", "notes_", "private_notes_"}
	for _, prefix := range oldPrefixes {
		for name := range seen {
			if strings.HasPrefix(name, prefix) {
				t.Fatalf("full profile still exposes legacy memory/private-notes tool %q", name)
			}
		}
	}
}

func TestPrivateNoteManageIsHiddenInDefaultDirectory(t *testing.T) {
	cfg := config.Config{
		AgentDockDefaultDir: t.TempDir(), AgentDockHome: filepath.Join(t.TempDir(), ".actovo"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	rt, err := app.NewRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	if rt.BuiltinToolVisible(t.Context(), "private_note_manage") {
		t.Fatal("default directory exposed private_note_manage before loading Recall")
	}
}

func TestRecallBootstrapIsNotModelFacing(t *testing.T) {
	if _, ok := toolDefinition("recall_bootstrap"); ok {
		t.Fatal("recall_bootstrap should be absorbed by agentdock_context")
	}
}

func TestSkillPackageSchemaAndRemovedRuntimeTools(t *testing.T) {
	packageProps := schemaProperties(t, "skill_package")
	assertSameStrings(t, enumStrings(t, packageProps["action"]), []string{"validate", "install", "uninstall", "activate", "enable", "disable", "rollback", "env_set", "env_unset", "env_list"})
	for _, name := range []string{"source", "digest", "activate", "max_bytes", "skill", "version", "key", "value"} {
		if _, ok := packageProps[name]; !ok {
			t.Fatalf("skill_package input schema missing %q", name)
		}
	}

	for _, removed := range []string{"skill_read", "skill_run", "skill_env_manage"} {
		if _, ok := toolDefinition(removed); ok {
			t.Fatalf("removed model-facing tool still has definition: %s", removed)
		}
	}

	packageOutputProps, ok := outputSchema("skill_package")["properties"].(map[string]any)
	if !ok {
		t.Fatal("skill_package output schema properties missing")
	}
	for _, name := range []string{"valid", "source", "digest", "document", "issues"} {
		if _, ok := packageOutputProps[name]; !ok {
			t.Fatalf("skill_package output schema missing %q", name)
		}
	}
}
func assertObjectSchema(t *testing.T, name, kind string, schema map[string]any) {
	t.Helper()
	if schema == nil {
		t.Fatalf("%s schema for %s is nil", kind, name)
	}
	if got := schema["type"]; got != "object" {
		t.Fatalf("%s schema for %s has type %v, want object", kind, name, got)
	}
	if _, ok := schema["properties"].(map[string]any); !ok {
		t.Fatalf("%s schema for %s missing object properties", kind, name)
	}
}

func TestTaskManageSchemaExposesLifecycleActions(t *testing.T) {
	props := schemaProperties(t, "task_manage")
	assertSameStrings(t, enumStrings(t, props["action"]), []string{"create", "list", "get", "set_current", "unbind", "checkpoint", "block", "resume", "final_review", "complete", "cancel", "archive", "unarchive", "thread_create", "thread_list", "thread_get", "thread_switch", "thread_checkpoint", "thread_block", "thread_resume", "thread_fork", "thread_close"})
	for _, name := range []string{"completion_conditions", "steps", "step_id", "completed_step_ids", "current_step_id", "status", "summary", "verified", "risks", "thread_id", "workspace_id", "next_action", "source_ref", "include_archived"} {
		if _, ok := props[name]; !ok {
			t.Fatalf("task_manage input schema missing %q", name)
		}
	}
	completedStepIDs := props["completed_step_ids"].(map[string]any)
	if completedStepIDs["minItems"] != 1 || completedStepIDs["maxItems"] != 12 || completedStepIDs["uniqueItems"] != true {
		t.Fatalf("completed_step_ids schema bounds are incorrect: %#v", completedStepIDs)
	}
	for _, removed := range []string{"template_version", "selected_reason", "template_candidates", "blocker", "evidence", "review_status", "verified_facts", "open_risks", "missing_checks"} {
		if _, ok := props[removed]; ok {
			t.Fatalf("task_manage input schema still exposes removed field %q", removed)
		}
	}

	outputProps, ok := outputSchema("task_manage")["properties"].(map[string]any)
	if !ok {
		t.Fatal("task_manage output schema properties missing")
	}
	for _, name := range []string{"task_id", "task", "task_summary", "next_required_action", "tasks", "count", "state_dir"} {
		if _, ok := outputProps[name]; !ok {
			t.Fatalf("task_manage output schema missing %q", name)
		}
	}

	checkpointProps := schemaProperties(t, "task__checkpoint")
	ids, _ := checkpointProps["completed_step_ids"].(map[string]any)
	if fmt.Sprint(ids["minItems"]) != "1" || fmt.Sprint(ids["maxItems"]) != "12" || ids["uniqueItems"] != true || checkpointProps["action"] != nil {
		t.Fatalf("task lifecycle checkpoint should expose bounded step IDs: %#v", checkpointProps)
	}
	if _, ok := toolDefinition("workflow_template_manage"); ok {
		t.Fatal("removed workflow template tool still has a definition")
	}
}

func TestApplyPatchPublicSchemaIsPatchOnly(t *testing.T) {
	props := schemaProperties(t, "apply_patch")
	if len(props) != 1 || props["patch"] == nil {
		t.Fatalf("apply_patch public schema must contain only patch: %#v", props)
	}
	required, _ := inputSchema("apply_patch")["required"].([]string)
	if !reflect.DeepEqual(required, []string{"patch"}) {
		t.Fatalf("apply_patch required fields = %#v", required)
	}
}

func TestExecCommandSchemaOmitsUnsupportedRedaction(t *testing.T) {
	if _, ok := schemaProperties(t, "exec_command")["redact_patterns"]; ok {
		t.Fatal("exec_command should not expose unsupported redact_patterns")
	}
}

func TestLegacyModelEntrypointsAreRemoved(t *testing.T) {
	for _, name := range []string{"file_edit", "edit_file", "workspace_repos", "git_read", "git_write", "git_status", "git_diff", "git_log", "git_remote", "git_clone", "git_commit", "check_github_repo_access", "browser_profile", "private_notes_search", "private_notes_read", "private_notes_write", "private_notes_status", "private_notes_maintain"} {
		if _, ok := toolDefinition(name); ok {
			t.Fatalf("legacy tool should not be model-facing: %s", name)
		}
	}
}

func TestRecallModelChoiceFieldsUseEnums(t *testing.T) {
	searchProps := schemaProperties(t, "recall_search")
	assertSameStrings(t, enumStrings(t, searchProps["kind"]), []string{"all", "card", "document", "fact", "workflow", "evolution", "markdown"})
	if _, ok := searchProps["note_scope"]; ok {
		t.Fatal("recall_search should not expose note_scope")
	}

	writeProps := schemaProperties(t, "recall_write")
	assertSameStrings(t, enumStrings(t, writeProps["kind"]), []string{"card", "document", "fact", "workflow", "evolution", "markdown"})
	assertSameStrings(t, enumStrings(t, writeProps["action"]), []string{"create", "replace", "append", "patch", "update_fact", "delete", "capture"})
	if _, ok := writeProps["note_scope"]; ok {
		t.Fatal("recall_write should not expose note_scope")
	}

	maintainProps := schemaProperties(t, "recall_maintain")
	assertSameStrings(t, enumStrings(t, maintainProps["action"]), []string{"status", "versions", "restore", "reindex", "snapshot"})
}

func TestRecallPublicSchemasAreClosedForModelFacingArgs(t *testing.T) {
	for _, name := range []string{"recall_search", "recall_read", "recall_write", "recall_maintain", "private_note_manage"} {
		schema := inputSchema(name)
		if got, _ := schema["additionalProperties"].(bool); got {
			t.Fatalf("%s input schema should be closed to keep hidden compatibility args out of model-facing schema: %#v", name, schema)
		}
	}
}

func TestPrivateNoteManageModelEntrypoint(t *testing.T) {
	def, ok := toolDefinition("private_note_manage")
	if !ok {
		t.Fatal("private_note_manage definition missing")
	}
	for _, text := range []string{"Search metadata", "read explicitly selected pages", "encrypted Recall private notes", "require the current revision"} {
		if !strings.Contains(def.Description, text) {
			t.Fatalf("private_note_manage description missing %q: %q", text, def.Description)
		}
	}

	props := schemaProperties(t, "private_note_manage")
	assertSameStrings(t, enumStrings(t, props["action"]), []string{"search", "read", "write", "delete", "status"})
	for _, name := range []string{"query", "path", "title", "content", "expected_revision", "offset"} {
		if _, ok := props[name]; !ok {
			t.Fatalf("private_note_manage input schema missing %q", name)
		}
	}
	for _, name := range []string{"private_notes_search", "private_notes_read", "private_notes_write", "private_notes_status", "private_notes_maintain"} {
		if _, ok := toolDefinition(name); ok {
			t.Fatalf("legacy private notes tool should not be model-facing: %s", name)
		}
	}
}

func TestRecallToolDescriptionsMatchCompactModelEntrypoints(t *testing.T) {
	searchDef, ok := toolDefinition("recall_search")
	if !ok {
		t.Fatal("recall_search definition missing")
	}
	if strings.Contains(searchDef.Description, "use kind or prefix") || strings.Contains(searchDef.Description, "use prefix") {
		t.Fatalf("recall_search description should not tell the model to choose prefix: %q", searchDef.Description)
	}
	writeDef, ok := toolDefinition("recall_write")
	if !ok {
		t.Fatal("recall_write definition missing")
	}
	for _, legacy := range []string{"append_note", "target=card/markdown", "target=auto"} {
		if strings.Contains(writeDef.Description, legacy) {
			t.Fatalf("recall_write description should not advertise legacy alias %q: %q", legacy, writeDef.Description)
		}
	}
	for _, required := range []string{"entry path", "action", "update_fact", "inbox proposal", "current entry revision"} {
		if !strings.Contains(writeDef.Description, required) {
			t.Fatalf("recall_write description missing %q: %q", required, writeDef.Description)
		}
	}
}

func TestRecallWriteSchemaExposesCompactCoreFields(t *testing.T) {
	schema := inputSchema("recall_write")
	inputProps, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatal("recall_write input schema properties missing")
	}
	for _, name := range []string{"action", "path", "kind", "scope", "title", "content", "old", "new", "expected_revision", "preview", "metadata", "fact_key", "fact_value", "supersede_conflicts"} {
		if _, ok := inputProps[name]; !ok {
			t.Fatalf("recall_write input schema missing compact core field %q", name)
		}
	}
	for _, name := range []string{"target", "overwrite", "confirmed", "append_note", "project", "prefix", "status", "confidence", "source", "evidence", "boundary", "pattern", "replacement", "operations", "dry_run", "query", "note_scope", "conclusion", "open_questions"} {
		if _, ok := inputProps[name]; ok {
			t.Fatalf("recall_write input schema should hide advanced/internal field %q", name)
		}
	}
	required, _ := schema["required"].([]string)
	assertSameStrings(t, required, []string{"path", "action"})
	if condition, ok := schema["then"].(map[string]any); !ok || !reflect.DeepEqual(condition["required"], []string{"fact_key", "fact_value"}) {
		t.Fatalf("recall_write must require both update_fact fields: %#v", condition)
	}
	outputProps, ok := outputSchema("recall_write")["properties"].(map[string]any)
	if !ok {
		t.Fatal("recall_write output schema properties missing")
	}
	for _, name := range []string{"write", "capture"} {
		if _, ok := outputProps[name]; !ok {
			t.Fatalf("recall_write output schema missing %q", name)
		}
	}
}

func TestRecallSearchSchemaHidesInternalRoutingFields(t *testing.T) {
	inputProps, ok := inputSchema("recall_search")["properties"].(map[string]any)
	if !ok {
		t.Fatal("recall_search input schema properties missing")
	}
	for _, name := range []string{"prefix", "exclude_prefix", "mode", "include_search_results", "note_scope"} {
		if _, ok := inputProps[name]; ok {
			t.Fatalf("recall_search input schema should hide internal field %q", name)
		}
	}
	for _, key := range []string{"conversation_id", "task_id", "thread_id", "step_id", "workspace_id", "activity_label", "retry_of_call_id"} {
		delete(inputProps, key)
	}
	fields := []string{"query", "kind", "scope", "max_results", "include_snippet", "include_superseded", "related_to", "tags", "workspace", "project", "task", "agent", "updated_from", "updated_to"}
	if len(inputProps) != len(fields) {
		t.Fatalf("recall_search model-facing inputs drifted: %#v", inputProps)
	}
	for _, field := range fields {
		if inputProps[field] == nil {
			t.Fatalf("recall_search is missing %q", field)
		}
	}
	if asMap(inputProps["include_superseded"])["type"] != "boolean" {
		t.Fatalf("recall_search include_superseded must be a boolean: %#v", inputProps["include_superseded"])
	}
	if asMap(inputProps["related_to"])["type"] != "string" {
		t.Fatalf("recall_search related_to must be a document path: %#v", inputProps["related_to"])
	}
	outputProps, ok := outputSchema("recall_search")["properties"].(map[string]any)
	if !ok {
		t.Fatal("recall_search output schema properties missing")
	}
	for _, name := range []string{"candidate_paths", "candidates", "search_result_count", "search_results"} {
		if _, ok := outputProps[name]; ok {
			t.Fatalf("recall_search output schema should not expose note-only field %q", name)
		}
	}
}

func schemaProperties(t *testing.T, name string) map[string]any {
	t.Helper()
	schema := inputSchema(name)
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema properties missing for %s: %#v", name, schema)
	}
	return props
}

func enumStrings(t *testing.T, value any) []string {
	t.Helper()
	obj, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("schema property is not object: %#v", value)
	}
	raw, ok := obj["enum"]
	if !ok {
		t.Fatalf("enum missing: %#v", obj)
	}
	items, ok := raw.([]string)
	if !ok {
		t.Fatalf("enum has unexpected type: %#v", raw)
	}
	return items
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func assertSameStrings(t *testing.T, actual, expected []string) {
	t.Helper()
	if len(actual) != len(expected) {
		t.Fatalf("unexpected enum length: got %#v want %#v", actual, expected)
	}
	seen := map[string]bool{}
	for _, item := range actual {
		seen[item] = true
	}
	for _, item := range expected {
		if !seen[item] {
			t.Fatalf("enum missing %q: got %#v want %#v", item, actual, expected)
		}
	}
}
