package protocol

const UIResourcePrefix = "ui://actovo/"

const (
	ContextUIResourceURI      = "ui://actovo/context"
	WorkspaceUIResourceURI    = "ui://actovo/workspace-context"
	TaskProgressUIResourceURI = "ui://actovo/task-progress"
	FileChangeUIResourceURI   = "ui://actovo/file-change"
	RecallUIResourceURI       = "ui://actovo/recall"
	WorkflowUIResourceURI     = "ui://actovo/workflow"
	DynamicMCPUIResourceURI   = "ui://actovo/dynamic-mcp"
	ArtifactUIResourceURI     = "ui://actovo/artifact"
	ACPStatusUIResourceURI    = "ui://actovo/acp-status"
	ACPPromptUIResourceURI    = "ui://actovo/acp-prompt"
	ImageUIResourceURI        = "ui://actovo/view-image/v1.html"
)

const (
	ContextUIContract      = "actovo.context.v1"
	WorkspaceUIContract    = "actovo.workspace-context.v1"
	TaskProgressUIContract = "actovo.task-progress.v1"
	FileChangeUIContract   = "actovo.file-change.v1"
	RecallUIContract       = "actovo.recall.v1"
	WorkflowUIContract     = "actovo.workflow.v1"
	DynamicMCPUIContract   = "actovo.dynamic-mcp.v1"
	ArtifactUIContract     = "actovo.artifact.v1"
	ACPStatusUIContract    = "actovo.acp-status.v1"
	ACPPromptUIContract    = "actovo.acp-prompt.v1"
	ImageUIContract        = "actovo.view-image.v1"
)

const MCPAppMIMEType = "text/html;profile=mcp-app"

// UIResourceContract returns the renderer contract bound to one ACTOVO MCP App URI.
// URIs identify resources and remain stable; renderer compatibility evolves through the contract string.
func UIResourceContract(uri string) (string, bool) {
	switch uri {
	case ImageUIResourceURI:
		return ImageUIContract, true
	case ContextUIResourceURI:
		return ContextUIContract, true
	case WorkspaceUIResourceURI:
		return WorkspaceUIContract, true
	case TaskProgressUIResourceURI:
		return TaskProgressUIContract, true
	case FileChangeUIResourceURI:
		return FileChangeUIContract, true
	case RecallUIResourceURI:
		return RecallUIContract, true
	case WorkflowUIResourceURI:
		return WorkflowUIContract, true
	case DynamicMCPUIResourceURI:
		return DynamicMCPUIContract, true
	case ArtifactUIResourceURI:
		return ArtifactUIContract, true
	case ACPStatusUIResourceURI:
		return ACPStatusUIContract, true
	case ACPPromptUIResourceURI:
		return ACPPromptUIContract, true
	default:
		return "", false
	}
}

// UIResourceCapability describes an MCP App resource and its renderer contract.
type UIResourceCapability struct {
	URI      string `json:"uri"`
	Contract string `json:"contract"`
	MIMEType string `json:"mime_type"`
}

// MaxArtifactChunkBytes bounds one response from the public artifact service.
const MaxArtifactChunkBytes = 512 << 10
