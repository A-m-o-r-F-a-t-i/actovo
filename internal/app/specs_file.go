package app

import (
	"context"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
)

func fileToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: "read_file", DefaultVisible: true, Contract: fileToolContract, Title: "Read file", Description: "Read a bounded UTF-8 source slice or an exact host-issued skill:// or activity:// reference returned by workspace_context. Reuse returned Skill URIs. Continue retained output with continue_tool_result.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("read_file", func(ctx context.Context, r *Runtime, request toolfile.ReadRequest) (Result, error) {
			request.Binding = activity.FromContext(ctx)
			return r.readFileWithOutputSource(ctx, request)
		})},
		{Name: "list_dir", DefaultVisible: true, Contract: fileToolContract, Title: "List directory", Description: "List directory entries, by default one level, with relative glob and entry-type filters. Follow continuation for large directories.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("list_dir", func(ctx context.Context, r *Runtime, request toolfile.ListRequest) (Result, error) {
			request.Binding = activity.FromContext(ctx)
			return r.files.ListDir(ctx, request)
		})},
		{Name: "search_text", DefaultVisible: true, Contract: fileToolContract, Title: "Search text", Description: "Search UTF-8 files for literal or regex matches, returning paths, line numbers and short excerpts. No matches is a successful search.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("search_text", func(ctx context.Context, r *Runtime, request toolfile.SearchRequest) (Result, error) {
			request.Binding = activity.FromContext(ctx)
			return r.files.SearchText(ctx, request)
		})},
		{Name: "apply_patch", DefaultVisible: true, Contract: fileToolContract, Title: "Apply patch", Description: "Apply a Codex V4A text patch to add, update, delete or move files. Preflight conflicts write no targets. Application failures report actual effects without rollback or replay; inspect partial or unknown effects before another mutation. Success returns the actual written diff.", Annotations: mutatingToolAnnotations(true, false), Handler: typedToolHandler("apply_patch", func(ctx context.Context, r *Runtime, request toolfile.ApplyPatchRequest) (Result, error) {
			request.Binding = activity.FromContext(ctx)
			return r.files.ApplyPatch(ctx, request)
		})},
	}
}
