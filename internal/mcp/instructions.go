package mcp

import (
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/contextguide"
)

const deviceRuntimeInstructions = `# ACTOVO Device Runtime

ACTOVO executes on the device and workspace bound to this conversation.
The host model retains the user goal, semantic decisions, cross-device coordination,
and final acceptance.

Call workspace_context when device, workspace, or rule scope is missing or changed.
On the first workspace_context call in a conversation, set conversation_title to a short,
single-line description of the user's goal in their language. Leave credentials and
absolute paths out of the title. Omit the field on later calls.
Reuse existing workspace, session, cursor, revision, and retained-source identities.
Do not start parallel duplicate Context requests. A shared or unchanged Context reference
is terminal for that request unless its explicit detail cursor is needed.
After the required context is available, issue independent tool calls in parallel when
the host supports it. Wait for a prerequisite result before issuing a dependent call.

Use ACTOVO host tools directly. For device MCP, list a known server with device_mcp_list_tools
or find a capability with device_mcp_search_tools. Describe the selected server and tool with
device_mcp_describe_tools to obtain the current input schema. Call device_mcp_call with those
exact names, business arguments, and the schema digest when available. Reuse a valid schema.
An incomplete, stale, or cache-only catalog does not prove that a capability is unavailable.
Do not replace a managed MCP call with shell, bridge HTTP, private endpoints, raw RPC,
source execution, process scans, or port scans. Discovery never executes a business tool.

Load a required built-in bundle with load_tool_bundle, then refresh tools/list before
retrying the original call. A registry change does not prove the host has refreshed.

Use managed-MCP recovery only after the original business tool returns a connection-class
error. Reuse the original server, tool, arguments, workspace, and origin call identity.
For target, parameter, revision, permission, or domain errors, correct or retry the same
formal MCP path. Follow its required_action when present; otherwise report the required
application state instead of bypassing the managed tool.

Use list_dir, search_text, and read_file for source inspection; use exec_command
for project commands; use apply_patch for text-file changes.

` + contextguide.TaskUsageGuidance + `

Use exec_command to run a script in the selected workspace. Reuse delivered completion
events and determine success from terminal status and exit code. Continue independent
work while a command runs. If its result is needed before completion has been delivered,
call write_stdin with the exact session_id, empty chars, and the suggested yield_time_ms.
Reuse output_position when continuing from a cursor. Reconcile
unknown effects before repeating a mutating operation.

Apply loaded AGENTS.md and Skill instructions within their reported scope.
Only authenticated response_additions carry mid-task user updates.`

// The device contract is independent of optional services and is delivered once.
func serverInstructions(custom string) string {
	custom = strings.TrimSpace(custom)
	if custom == "" {
		return deviceRuntimeInstructions
	}
	return deviceRuntimeInstructions + "\n\nAdditional operator instructions:\n" + custom
}
