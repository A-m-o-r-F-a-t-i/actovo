package mcpcontract

const (
	ToolAgentDockContext  = "agentdock_context"
	ToolWorkspaceContext  = "workspace_context"
	ToolRecallSearch      = "recall_search"
	ToolRecallRead        = "recall_read"
	ToolRecallWrite       = "recall_write"
	ToolRecallMaintain    = "recall_maintain"
	ToolPrivateNoteManage = "private_note_manage"
	ToolRecallQueryTasks  = "recall_query_tasks"
)

var toolNames = []string{
	ToolAgentDockContext,
	ToolWorkspaceContext,
	ToolRecallSearch,
	ToolRecallRead,
	ToolRecallWrite,
	ToolRecallMaintain,
	ToolPrivateNoteManage,
	ToolRecallQueryTasks,
}

// ToolNames returns the tools with shared ACTOVO protocol contracts.
func ToolNames() []string { return append([]string(nil), toolNames...) }

func IsCanonicalTool(name string) bool {
	for _, candidate := range toolNames {
		if candidate == name {
			return true
		}
	}
	return false
}

type Annotations struct {
	ReadOnlyHint    bool
	DestructiveHint *bool
	IdempotentHint  *bool
	OpenWorldHint   *bool
}

func AnnotationContract(name string) (Annotations, bool) {
	readOnly := false
	destructive := true
	switch name {
	case ToolAgentDockContext, ToolWorkspaceContext, ToolRecallSearch, ToolRecallRead, ToolRecallQueryTasks:
		readOnly = true
		destructive = false
	case ToolRecallWrite, ToolRecallMaintain, ToolPrivateNoteManage:
	default:
		return Annotations{}, false
	}
	openWorld := false
	return Annotations{
		ReadOnlyHint:    readOnly,
		DestructiveHint: boolPtr(destructive),
		OpenWorldHint:   boolPtr(openWorld),
	}, true
}

func boolPtr(value bool) *bool { return &value }
