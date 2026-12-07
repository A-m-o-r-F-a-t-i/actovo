package app

import (
	"context"
	"errors"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
	"github.com/A-m-o-r-F-a-t-i/actovo/protocol/mcpcontract"
)

const recallQueryTasksTool = mcpcontract.ToolRecallQueryTasks

type recallEntryRequest struct {
	Path string `json:"path"`
}

func (r *Runtime) RecallRouter() *recall.Router { return r.recallRouter }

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
		{Name: "recall_search", Contract: recallAuthorityContract, Title: "Search Recall", Description: "Search indexed documents and cards by query, scope, kind, tags, associated work, or update time. Results carry a revision-specific citation.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("recall_search", func(ctx context.Context, r *Runtime, request recall.SearchRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Search(ctx, request))
		})},
		{Name: "recall_read", Contract: recallAuthorityContract, Title: "Read Recall entry", Description: "Read a Recall document or card by path.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("recall_read", func(ctx context.Context, r *Runtime, request recallEntryRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Read(ctx, request.Path))
		})},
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

func recallAuthorityContract(name string, _ config.Config) (ToolContract, bool) {
	return staticToolContract(name, mcpcontract.InputSchema, mcpcontract.OutputSchema)
}

func recallAuthorityResult(response recall.Response, err error) (Result, error) {
	for _, known := range []error{recall.ErrDisabled, recall.ErrHostUnavailable, recall.ErrAuthorityChanged, recall.ErrAuthorityFrozen, recall.ErrEntryNotFound, recall.ErrRequestConflict, recall.ErrRevisionConflict, recall.ErrPrivateKeyUnavailable, recall.ErrTaskDirectoryUnavailable, recall.ErrTaskDirectoryCursor, recall.ErrInvalidTaskQuery} {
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
