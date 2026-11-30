package workspace

import (
	"context"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

type contextWorkspace struct {
	record Record
	scope  string
}

func workspaceContextScope(ctx context.Context) string {
	scope := activity.FromContext(ctx)
	if scope.ConversationID == "" {
		return ""
	}
	return scope.ConversationID + ":" + activity.SourceOwnerKey(ctx)
}

// ContextWorkspace matches the deepest native registration, then opens a
// directory for the current conversation without adding it to the registry.
func (r *Registry) ContextWorkspace(ctx context.Context, directory string) (Record, string, error) {
	root, err := canonicalNativePath(directory)
	if err != nil {
		return Record{}, "", err
	}
	if err = directoryExists(root); err != nil {
		return Record{}, "", err
	}
	release, err := r.lock(ctx)
	if err != nil {
		return Record{}, "", err
	}
	defer release()
	state, err := r.read()
	if err != nil {
		return Record{}, "", err
	}
	var selected Record
	for _, record := range state.Records {
		if record.Runtime != HostRuntime() || len(record.Root) <= len(selected.Root) {
			continue
		}
		relative, relErr := filepath.Rel(record.Root, root)
		if relErr == nil && !filepath.IsAbs(relative) && !outsideRelative(filepath.ToSlash(relative)) {
			selected = record
		}
	}
	if selected.ID != "" {
		return selected, root, nil
	}
	scope := workspaceContextScope(ctx)
	if scope == "" {
		return Record{}, "", ErrWorkspaceRequired
	}
	for _, workspace := range r.contextWorkspaces {
		if workspace.scope == scope && workspace.record.Root == root {
			return workspace.record, root, nil
		}
	}
	if len(r.contextWorkspaces) >= maxWorkspaces {
		return Record{}, "", ErrWorkspaceLimit
	}
	record, err := r.makeRecord(RegisterInput{Root: root, Kind: "directory"}, nil)
	if err != nil {
		return Record{}, "", err
	}
	record.Kind = "ephemeral"
	if r.contextWorkspaces == nil {
		r.contextWorkspaces = make(map[string]contextWorkspace)
	}
	r.contextWorkspaces[record.ID] = contextWorkspace{record: record, scope: scope}
	return record, root, nil
}
