package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/securepath"
	toolcode "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/code"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/office"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

func fileToolSpecs() []ToolSpec {
	return []ToolSpec{
		{Name: "read_file", DefaultVisible: true, Contract: fileToolContract, Title: "Read file", Description: "Read a bounded UTF-8 source slice or an exact host-issued skill:// reference returned by workspace_context. Reuse returned Skill URIs. Continue retained output with continue_tool_result.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler("read_file", func(ctx context.Context, r *Runtime, request toolfile.ReadRequest) (Result, error) {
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
		{Name: toolfile.ToolFileOutline, Contract: fileToolContract, Title: "Get file outline", Description: "Find source symbols and Markdown headings with line numbers in a native workspace file.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(toolfile.ToolFileOutline, fileOutline)},
		{Name: toolfile.ToolGitInspect, Contract: fileToolContract, Title: "Inspect Git", Description: "Read status, diff, log, branches, a revision, or file blame in the selected native workspace repository.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(toolfile.ToolGitInspect, inspectWorkspaceGit)},
		{Name: toolfile.ToolStructuredQuery, Contract: fileToolContract, Title: "Query structured data", Description: "Filter, project or aggregate rows in a native workspace CSV, TSV, JSON array, JSONL file or SQLite table. Results are bounded by row and byte limits.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(toolfile.ToolStructuredQuery, queryStructuredData)},
		{Name: toolfile.ToolFindFiles, Contract: fileToolContract, Title: "Find files by name", Description: "Find files within a native workspace by literal filename substring, using the platform index when it has matches.", Annotations: readOnlyToolAnnotations(false), Handler: typedToolHandler(toolfile.ToolFindFiles, findWorkspaceFiles)},
		{Name: "apply_patch", DefaultVisible: true, Contract: fileToolContract, Title: "Apply patch", Description: "Apply a Codex V4A text patch to add, update, delete or move files. Preflight conflicts write no targets. Application failures report actual effects without rollback or replay; inspect partial or unknown effects before another mutation. Success returns the actual written diff.", Annotations: mutatingToolAnnotations(true, false), Handler: typedToolHandler("apply_patch", func(ctx context.Context, r *Runtime, request toolfile.ApplyPatchRequest) (Result, error) {
			request.Binding = activity.FromContext(ctx)
			return r.files.ApplyPatch(ctx, request)
		})},
	}
}

type fileOutlineRequest struct {
	Path       string `json:"path"`
	MaxSymbols int    `json:"max_symbols"`
}

func fileOutline(ctx context.Context, r *Runtime, request fileOutlineRequest) (Result, error) {
	file, relative, err := r.openAnalysisFile(ctx, request.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	outline, err := toolcode.ReadFileOutline(ctx, relative, file, request.MaxSymbols)
	if err != nil {
		return nil, err
	}
	return Result{"path": outline.Path, "language": outline.Language, "total_lines": outline.TotalLines, "symbols": outline.Symbols}, nil
}

func queryStructuredData(ctx context.Context, r *Runtime, request office.StructuredQueryRequest) (Result, error) {
	file, relative, err := r.openAnalysisFile(ctx, request.Path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	request.Path = relative
	result, err := office.ReadStructuredData(ctx, request, file)
	if err != nil {
		return nil, err
	}
	if result.Columns == nil {
		result.Columns = []string{}
	}
	return Result{"path": result.Path, "format": result.Format, "columns": result.Columns,
		"total_rows": result.TotalRows, "matched_rows": result.MatchedRows, "rows": result.Rows, "truncated": result.Truncated}, nil
}

func inspectWorkspaceGit(ctx context.Context, r *Runtime, request toolfile.GitInspectRequest) (Result, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	return toolfile.GitInspect(ctx, root, request)
}

func findWorkspaceFiles(ctx context.Context, r *Runtime, request toolfile.FindFilesRequest) (Result, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, err
	}
	return toolfile.FindFiles(ctx, root, request)
}

func (r *Runtime) nativeWorkspaceRoot(ctx context.Context) (string, error) {
	root := r.ws.Root()
	if id := activity.FromContext(ctx).WorkspaceID; id != "" {
		selected, err := r.workspaceRegistry.Select(ctx, id, "")
		if err != nil {
			return "", err
		}
		if selected.Runtime == "wsl" {
			return "", toolError("UNSUPPORTED_RUNTIME", "This tool requires a native Host workspace.", "validation")
		}
		root = selected.Root
	}
	return root, nil
}

func (r *Runtime) openAnalysisFile(ctx context.Context, path string) (*os.File, string, error) {
	root, err := r.nativeWorkspaceRoot(ctx)
	if err != nil {
		return nil, "", err
	}
	return openWorkspaceAnalysisFile(root, path)
}

func openWorkspaceAnalysisFile(root, path string) (*os.File, string, error) {
	if err := workspace.ValidatePathSafety(path); err != nil {
		return nil, "", err
	}
	if filepath.IsAbs(path) {
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return nil, "", err
		}
		path = relative
	}
	file, info, err := securepath.OpenRegular(root, path)
	if err != nil {
		return nil, "", err
	}
	if info.Size() > 64<<20 {
		_ = file.Close()
		return nil, "", toolError("FILE_TOO_LARGE", "The workspace file exceeds the 64 MiB analysis limit.", "validation")
	}
	return file, filepath.ToSlash(filepath.Clean(path)), nil
}
