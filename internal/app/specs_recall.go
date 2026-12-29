package app

import (
	"context"
	"errors"
	"strings"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
)

const recallQueryTasksTool = mcpcontract.ToolRecallQueryTasks
const saveCheckpointTool = "save_session_checkpoint"
const loadCheckpointTool = "load_session_checkpoint"

func (r *Runtime) RecallRouter() *recall.Router { return r.recallRouter }

func (r *Runtime) captureTaskCompletion(ctx context.Context, task taskstate.Task) error {
	if task.FinalReview == nil || task.Completion == nil {
		return errors.New("missing task completion review")
	}
	var body strings.Builder
	body.WriteString(task.FinalReview.Summary)
	if len(task.FinalReview.VerifiedFacts) > 0 {
		body.WriteString("\n\n## Verified facts\n\n- ")
		body.WriteString(strings.Join(task.FinalReview.VerifiedFacts, "\n- "))
	}
	draft := recall.WriteRequest{
		Action: "create", Path: "task-completions/" + task.ID + ".md", Kind: "document", Scope: "task",
		Title: task.Title, Content: body.String(), Metadata: &recall.EntryMetadata{Task: task.ID, Workspace: task.WorkspaceID},
	}
	_, err := r.recallRouter.Inbox(ctx, recall.CaptureRequest{Action: "submit", Draft: &draft}, "task-completion:"+task.Completion.ID)
	return err
}

func recallToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: recallQueryTasksTool, Contract: recallAuthorityContract, Title: "Query device tasks through Recall",
			Description: "Query authorized task summaries from the Recall authority. Continue a directory query with its next_cursor using this tool.",
			Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(recallQueryTasksTool, func(ctx context.Context, r *Runtime, input recall.TaskQuery) (Result, error) {
				response, err := r.recallRouter.QueryTasks(ctx, "", input)
				if err != nil {
					return recallAuthorityResult(response, err)
				}
				var result Result
				err = remarshal(response.TaskDirectory, &result)
				return result, err
			})},
		{Name: "recall_search", Contract: recallAuthorityContract, Title: "Search Recall", Description: "Search indexed knowledge by query, scope, wiki links and backlinks, kind, tags, associated work, or update time. Results carry a revision-specific citation.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("recall_search", func(ctx context.Context, r *Runtime, request recall.SearchRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Search(ctx, request))
		})},
		{Name: "recall_read", Contract: recallAuthorityContract, Title: "Read Recall entry", Description: "Read an entry by path or use its entry ID and revision to resolve a citation.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("recall_read", func(ctx context.Context, r *Runtime, request recall.ReadRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Read(ctx, request))
		})},
		{Name: saveCheckpointTool, Contract: checkpointToolContract, Title: "Save session checkpoint", Description: "Save a Markdown handoff in this conversation's native workspace.", Annotations: mutatingToolAnnotations(true, false), Handler: typedToolHandler(saveCheckpointTool, saveSessionCheckpoint)},
		{Name: loadCheckpointTool, Contract: checkpointToolContract, Title: "Load session checkpoint", Description: "Read the saved handoff in this conversation's native workspace.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(loadCheckpointTool, loadSessionCheckpoint)},
		{Name: "recall_write", Contract: recallAuthorityContract, Title: "Write Recall entry", Description: "Choose an action for an entry path. Use update_fact to update a single fact, or capture to submit an inbox proposal. Preview the change and use the current entry revision for updates.", Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler("recall_write", func(ctx context.Context, r *Runtime, request recall.WriteRequest) (Result, error) {
			callID := activity.FromContext(ctx).CallID
			if request.Action == "capture" {
				request.Action = "create"
				return recallAuthorityResult(r.recallRouter.Inbox(ctx, recall.CaptureRequest{Action: "submit", Draft: &request}, callID))
			}
			return recallAuthorityResult(r.recallRouter.Write(ctx, request, callID))
		})},
		{Name: "recall_maintain", Contract: recallAuthorityContract, Title: "Maintain Recall", Description: "Inspect authority status or entry versions, restore a previous revision, rebuild the search index, or create a local snapshot.", Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler("recall_maintain", func(ctx context.Context, r *Runtime, input recall.MaintenanceRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Maintain(ctx, input, activity.FromContext(ctx).CallID))
		})},
		{Name: "private_note_manage", Contract: recallAuthorityContract, Title: "Manage private notes", Description: "Search metadata, read explicitly selected pages, or update encrypted Recall private notes. Writes require the current revision, or zero for a new note.", Handler: typedToolHandler("private_note_manage", func(ctx context.Context, r *Runtime, request recall.PrivateRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.PrivateNote(ctx, request))
		})},
	}
}

func saveSessionCheckpoint(ctx context.Context, r *Runtime, input recall.SessionCheckpoint) (Result, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Summary) == "" {
		return nil, toolError("INVALID_INPUT", "A checkpoint summary is required.", "validation")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	input.WorkspaceRoot = root
	redactor := r.executionRedactor(nil)
	for i, result := range input.CommandResults {
		input.CommandResults[i] = redactor.Text(result, 4096)
	}
	if _, err := recall.SaveSessionCheckpoint(input); err != nil {
		return nil, err
	}
	return Result{"path": recall.SessionCheckpointFile, "saved": true}, nil
}

func loadSessionCheckpoint(ctx context.Context, r *Runtime, _ struct{}) (Result, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	cp, err := recall.LoadSessionCheckpoint(root)
	if err != nil {
		return nil, err
	}
	var result Result
	if err := remarshal(cp, &result); err != nil {
		return nil, err
	}
	delete(result, "workspace_root")
	result["path"] = recall.SessionCheckpointFile
	return result, nil
}

func checkpointToolContract(name string, _ config.Config) (ToolContract, bool) {
	details := map[string]any{
		"summary":         toolcontract.String("Session progress."),
		"modified_files":  toolcontract.StringArray("Files changed in this workspace."),
		"pending_tasks":   toolcontract.StringArray("Remaining work."),
		"key_decisions":   toolcontract.StringArray("Decisions and their context."),
		"command_results": toolcontract.StringArray("Key command results, exit status, and verification evidence."),
	}
	path := toolcontract.String("Workspace-relative checkpoint file.")
	switch name {
	case saveCheckpointTool:
		return newToolContract(name, toolcontract.InputObject(details, "summary"),
			toolcontract.OutputObject(map[string]any{"path": path, "saved": toolcontract.Boolean("Checkpoint saved.")}, "path", "saved")), true
	case loadCheckpointTool:
		details["path"] = path
		details["updated_at"] = toolcontract.String("Time the checkpoint was saved, in RFC3339.")
		return newToolContract(name, toolcontract.InputObject(map[string]any{}), toolcontract.OutputObject(details, "path", "summary")), true
	default:
		return ToolContract{}, false
	}
}

func recallAuthorityContract(name string, _ config.Config) (ToolContract, bool) {
	return staticToolContract(name, mcpcontract.InputSchema, mcpcontract.OutputSchema)
}

func recallAuthorityResult(response recall.Response, err error) (Result, error) {
	for _, known := range []error{recall.ErrDisabled, recall.ErrHostUnavailable, recall.ErrAuthorityChanged, recall.ErrAuthorityFrozen, recall.ErrEntryNotFound, recall.ErrRequestConflict, recall.ErrRevisionConflict, recall.ErrPrivateKeyUnavailable, recall.ErrTaskDirectoryUnavailable, recall.ErrTaskDirectoryCursor, recall.ErrInvalidTaskQuery, recall.ErrStorageQuota} {
		if errors.Is(err, known) {
			return nil, toolError(known.Error(), known.Error(), "recall")
		}
	}
	if err != nil {
		return nil, err
	}
	var result Result
	err = remarshal(response, &result)
	return result, err
}
