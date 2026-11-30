package app

import (
	"context"
	"errors"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/recall"
	toolcontract "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/contract"
)

const recallQueryTasksTool = "recall_query_tasks"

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
		{Name: "recall_search", Contract: recallAuthorityContract, Title: "Search Recall", Description: "Search indexed Markdown documents and cards on the configured Recall authority.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("recall_search", func(ctx context.Context, r *Runtime, request recall.SearchRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Search(ctx, request))
		})},
		{Name: "recall_read", Contract: recallAuthorityContract, Title: "Read Recall entry", Description: "Read a Recall document or card by path.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("recall_read", func(ctx context.Context, r *Runtime, request recallEntryRequest) (Result, error) {
			return recallAuthorityResult(r.recallRouter.Read(ctx, request.Path))
		})},
		{Name: "recall_write", Contract: recallAuthorityContract, Title: "Write Recall entry", Description: "Create, replace, append, patch, delete or submit a proposal to the Recall inbox. Preview the change before committing and use the current entry revision for updates.", Annotations: mutatingToolAnnotations(false, false), Handler: typedToolHandler("recall_write", func(ctx context.Context, r *Runtime, request recall.WriteRequest) (Result, error) {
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
	stringProperty := map[string]any{"type": "string"}
	booleanProperty := map[string]any{"type": "boolean"}
	fields := map[string]any{}
	var required []string
	switch name {
	case recallQueryTasksTool:
		fields = map[string]any{
			"query": stringProperty, "status": stringProperty, "cursor": stringProperty, "refresh": booleanProperty,
			"limit":      toolcontract.BoundedInteger("Maximum task summaries in this directory page.", 1, 100),
			"device_ids": map[string]any{"type": "array", "items": stringProperty},
		}
	case "recall_search":
		fields = map[string]any{"query": stringProperty, "scope": stringProperty, "kind": stringProperty, "max_results": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "include_snippet": booleanProperty}
		required = []string{"query"}
	case "recall_read":
		fields["path"] = stringProperty
		required = []string{"path"}
	case "private_note_manage":
		fields = map[string]any{"path": stringProperty, "query": stringProperty, "title": stringProperty, "content": stringProperty}
		fields["action"] = map[string]any{"type": "string", "enum": []string{"status", "search", "read", "write", "delete"}}
		fields["offset"] = map[string]any{"type": "integer", "minimum": 0}
		fields["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
		required = []string{"action"}
	case "recall_maintain":
		fields["action"] = map[string]any{"type": "string", "enum": []string{"status", "versions", "restore", "reindex", "snapshot"}}
		fields["path"] = stringProperty
		fields["revision"] = map[string]any{"type": "integer", "minimum": 1}
		fields["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
	case "recall_write":
		for _, field := range []string{"path", "kind", "scope", "title", "content", "old", "new"} {
			fields[field] = stringProperty
		}
		fields["action"] = map[string]any{"type": "string", "enum": []string{"create", "replace", "append", "patch", "delete", "capture"}}
		fields["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
		fields["preview"] = booleanProperty
		required = []string{"path", "action"}
	}
	output := toolcontract.OpenObject("Recall authority response.")
	if name == "recall_search" {
		entry := toolcontract.OpenObject("Indexed entry and its revision-specific citation.")
		entry["properties"] = map[string]any{
			"id": stringProperty, "path": stringProperty, "title": stringProperty,
			"kind": stringProperty, "scope": stringProperty, "citation": stringProperty,
			"revision": map[string]any{"type": "integer", "minimum": 1}, "snippet": stringProperty,
		}
		entry["required"] = []string{"id", "path", "title", "revision", "citation"}
		output["properties"] = map[string]any{"entries": map[string]any{"type": "array", "items": entry}}
	}
	return newToolContract(name, toolcontract.InputObject(fields, required...), output), true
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
