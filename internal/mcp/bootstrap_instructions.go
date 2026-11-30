package mcp

import (
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/app"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
)

func initialServerInstructions(runtime *app.Runtime, cfg config.Config) string {
	custom := cfg.Instructions
	if runtime != nil && cfg.InstructionsFile != "" {
		// Configured instruction files and AGENTS.md have a single authoritative
		// delivery path through agentdock_context, with scope and revision.
		custom = ""
	}
	return serverInstructions(cfg.NexusEndpoint != "", custom)
}
