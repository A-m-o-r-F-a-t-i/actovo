package mcp

import (
	"strings"
	"testing"
)

func TestDeviceRuntimeInstructionsEncourageTaskProgressManagement(t *testing.T) {
	for _, required := range []string{
		"load_tool_bundle", "task-lifecycle", "task__resume", "update_plan", "task__checkpoint", "next action", "task__final_review before task__complete",
	} {
		if !strings.Contains(deviceRuntimeInstructions, required) {
			t.Fatalf("device runtime instructions missing task progress guidance %q", required)
		}
	}
}
