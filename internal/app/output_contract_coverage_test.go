package app

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

type outputContractCoverageEntry struct {
	Variants        []string
	IntegrationOnly bool
}

// 这里登记公开 MCP 工具已经被完整内部输出契约校验覆盖的成功路径。
// ToolDefinitions 是公开工具定义的单一事实源；即使 tools/list 省略
// outputSchema，新增工具但忘记补真实结果契约测试时，门禁仍会直接失败。
var outputContractCoverageInventory = map[string]outputContractCoverageEntry{
	"agentdock_context":         {Variants: []string{"success"}},
	"capability_load":           {Variants: []string{"list", "load"}},
	"insertion_ack":             {Variants: []string{"success"}},
	"workspace_context":         {Variants: []string{"success"}},
	"load_tool_bundle":          {Variants: []string{"success"}},
	"load_plugin":               {Variants: []string{"success"}},
	"read_file":                 {Variants: []string{"success"}},
	"list_dir":                  {Variants: []string{"success"}},
	"search_text":               {Variants: []string{"success"}},
	"get_file_outline":          {Variants: []string{"success"}},
	"query_structured_data":     {Variants: []string{"success"}},
	"find_files":                {Variants: []string{"success"}},
	"read_office_document":      {Variants: []string{"success"}},
	"edit_office_document":      {Variants: []string{"success"}},
	"read_pdf_page":             {Variants: []string{"success"}},
	"run_compound_tool":         {Variants: []string{"success"}},
	"git_inspect":               {Variants: []string{"status", "diff", "log", "branches", "show", "blame"}},
	"save_session_checkpoint":   {Variants: []string{"success"}},
	"load_session_checkpoint":   {Variants: []string{"success"}},
	"worktree_task":             {Variants: []string{"create", "diff", "merge", "cleanup"}},
	"apply_patch":               {Variants: []string{"success"}},
	"exec_command":              {Variants: []string{"success"}},
	"list_sessions":             {Variants: []string{"success"}},
	"write_stdin":               {Variants: []string{"success"}},
	"terminate_session":         {Variants: []string{"success"}},
	"device_mcp_list_tools":     {Variants: []string{"success"}},
	"device_mcp_search_tools":   {Variants: []string{"success"}},
	"device_mcp_describe_tools": {Variants: []string{"success"}},
	"device_mcp_call":           {Variants: []string{"success"}},
	"continue_tool_result":      {Variants: []string{"success"}},
	"task__create":              {Variants: []string{"success"}},
	"task__checkpoint":          {Variants: []string{"success"}},
	"task__final_review":        {Variants: []string{"success"}},
	"task__complete":            {Variants: []string{"success"}},
	"task__archive":             {Variants: []string{"success"}},
	"task__block":               {Variants: []string{"success"}},
	"task__get":                 {Variants: []string{"success"}},
	"task__list":                {Variants: []string{"success"}},
	"task__resume":              {Variants: []string{"success"}},
	"task__set_current":         {Variants: []string{"success"}},
	"task__thread_create":       {Variants: []string{"success"}},
	"task__thread_get":          {Variants: []string{"success"}},
	"task__thread_list":         {Variants: []string{"success"}},
	"task__thread_switch":       {Variants: []string{"success"}},
	"update_plan":               {Variants: []string{"success"}},
	// Real Runtime calls in android_device_test.go validate these output variants.
	"android_device_read": {Variants: []string{"status", "packages"}},
	"android_device_act":  {Variants: []string{"keyevent"}},
	"session_observe":     {Variants: []string{"list"}},
	"session_act":         {Variants: []string{"kill_all"}},
	"task_manage":         {Variants: []string{"list"}},
	// All four variants are validated by real calls in workspace_integration_test.go.
	"workspace__list":     {Variants: []string{"success"}},
	"workspace__register": {Variants: []string{"success"}},
	"workspace__update":   {Variants: []string{"success"}},
	"workspace__remove":   {Variants: []string{"success"}},
	"workspace_manage":    {Variants: []string{"list", "get", "register", "resolve"}},
	"acp_session":         {Variants: []string{"info", "list", "new", "open", "update"}},
	"acp_prompt":          {Variants: []string{"start", "events"}},
	"acp_interaction":     {Variants: []string{"list"}},
	"plugin_manage":       {Variants: []string{"list", "inspect", "validate", "install", "update", "enable", "disable", "member_enable", "member_disable", "remove"}},
	"plugin_load":         {Variants: []string{"success"}},
	"skill_package":       {Variants: []string{"validate", "install", "uninstall", "enable", "disable", "env_list"}},
	"mcp_manage":          {Variants: []string{"list", "add"}},
	"mcp_tool_search":     {Variants: []string{"success"}},
	"mcp_tool_list":       {Variants: []string{"success"}},
	"mcp_tool_inspect":    {Variants: []string{"success"}},
	"mcp_tool_call":       {Variants: []string{"success"}},
	"mcp_result_continue": {Variants: []string{"success"}},
	"mcp_result_raw":      {Variants: []string{"success"}},
	"view_image":          {Variants: []string{"success"}},
	"recall_search":       {Variants: []string{"success"}},
	"recall_read":         {Variants: []string{"success"}},
	"recall_write":        {Variants: []string{"create", "replace", "append", "patch", "update_fact", "delete"}},
	"recall_maintain":     {Variants: []string{"status", "versions"}},
	"recall_query_tasks":  {Variants: []string{"success"}},
	"private_note_manage": {Variants: []string{"search", "read", "write", "delete", "status"}},
	"browser_inspect":     {Variants: []string{"success"}, IntegrationOnly: true},
	"file_publish":        {Variants: []string{"success"}},
	"expose_port":         {Variants: []string{"start", "list", "stop"}},
}

func TestOutputContractCoverageMatchesPublicTools(t *testing.T) {
	if findings := outputContractCoverageFindings(ToolDefinitions(), outputContractCoverageInventory); len(findings) > 0 {
		t.Fatalf("output contract coverage guard failed:\n- %s", strings.Join(findings, "\n- "))
	}
}

func TestOutputContractCoverageGuardDetectsMissingAndInvalidEntries(t *testing.T) {
	inventory := make(map[string]outputContractCoverageEntry, len(outputContractCoverageInventory))
	for name, entry := range outputContractCoverageInventory {
		inventory[name] = entry
	}
	delete(inventory, "workspace_context")
	inventory["mcp_manage"] = outputContractCoverageEntry{Variants: []string{"future_action"}}

	findings := strings.Join(outputContractCoverageFindings(ToolDefinitions(), inventory), "\n")
	for _, want := range []string{
		"workspace_context: missing coverage",
		`mcp_manage: variant "future_action" is not in action enum`,
	} {
		if !strings.Contains(findings, want) {
			t.Fatalf("coverage guard findings missing %q:\n%s", want, findings)
		}
	}
}

func outputContractCoverageFindings(definitions []ToolDefinition, inventory map[string]outputContractCoverageEntry) []string {
	known := make(map[string]ToolDefinition, len(definitions))
	findings := make([]string, 0)
	for _, definition := range definitions {
		known[definition.Name] = definition
		if len(definition.ValidationOutputSchema) == 0 {
			findings = append(findings, definition.Name+": missing validation output schema")
		}
		entry, ok := inventory[definition.Name]
		if !ok {
			findings = append(findings, definition.Name+": missing coverage")
			continue
		}
		if len(entry.Variants) == 0 {
			findings = append(findings, definition.Name+": coverage has no success variants")
			continue
		}
		// 默认 CI 不允许随意把普通工具降级成 integration-only；当前唯一合理例外是需要真实 Chromium 的 Browser 工具。
		if entry.IntegrationOnly && !strings.HasPrefix(definition.Name, "browser_") {
			findings = append(findings, definition.Name+": integration-only coverage is only allowed for browser tools")
		}
		findings = append(findings, outputContractVariantFindings(definition.Name, entry.Variants)...)
	}
	for name := range inventory {
		if _, ok := known[name]; !ok {
			findings = append(findings, name+": stale coverage for removed tool")
		}
	}
	sort.Strings(findings)
	return findings
}

func outputContractVariantFindings(name string, variants []string) []string {
	selector, allowed := outputContractSelectorEnum(name)
	if len(allowed) == 0 {
		if len(variants) != 1 || variants[0] != "success" {
			return []string{fmt.Sprintf("%s: actionless tool must use the success variant, got %v", name, variants)}
		}
		return nil
	}

	allowedSet := make(map[string]struct{}, len(allowed))
	for _, value := range allowed {
		allowedSet[value] = struct{}{}
	}
	findings := make([]string, 0)
	for _, variant := range variants {
		if _, ok := allowedSet[variant]; !ok {
			findings = append(findings, fmt.Sprintf("%s: variant %q is not in %s enum %v", name, variant, selector, allowed))
		}
	}
	return findings
}

func outputContractSelectorEnum(name string) (string, []string) {
	properties, _ := testInputSchema(name)["properties"].(map[string]any)
	for _, selector := range []string{"action", "intent"} {
		property, _ := properties[selector].(map[string]any)
		if values, ok := property["enum"].([]string); ok && len(values) > 0 {
			return selector, values
		}
	}
	return "", nil
}
