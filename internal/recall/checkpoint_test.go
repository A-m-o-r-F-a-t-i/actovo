package recall

import (
	"testing"
)

func TestSessionCheckpointAndWikilinkExtraction(t *testing.T) {
	ws := t.TempDir()
	path, err := SaveSessionCheckpoint(SessionCheckpoint{
		WorkspaceRoot: ws,
		Summary:       "Completed Phase 0 and Phase 1 upgrades referencing [[OAuth21]] and [[UndoStack|Undo Stack]].",
		ModifiedFiles: []string{"internal/httpx/oauth.go"},
		PendingTasks:  []string{"Run full verification"},
		KeyDecisions:  []string{"Use dual-port isolation"},
	})
	if err != nil || path == "" {
		t.Fatalf("SaveSessionCheckpoint failed: %v", err)
	}

	loaded, err := LoadSessionCheckpoint(ws)
	if err != nil {
		t.Fatalf("LoadSessionCheckpoint failed: %v", err)
	}
	if len(loaded.ModifiedFiles) != 1 || loaded.ModifiedFiles[0] != "internal/httpx/oauth.go" {
		t.Fatalf("unexpected loaded checkpoint: %+v", loaded)
	}

	links := ExtractWikilinks(loaded.Summary)
	if len(links) != 2 || links[0] != "OAuth21" || links[1] != "UndoStack" {
		t.Fatalf("ExtractWikilinks = %v, want [OAuth21 UndoStack]", links)
	}
}

func TestRecallSubstringSearchMigratesExistingEntriesAndRespectsScope(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	store, err := Open(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []WriteRequest{
		{Path: "auth.md", Scope: "global", Kind: "document", Title: "Auth", Content: "OAuth21 standards", Action: "create"},
		{Path: "other.md", Scope: "project", Kind: "document", Title: "Similar", Content: "OAuth21 standards", Action: "create"},
	} {
		if _, err := store.Write(ctx, input, input.Path); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if _, err := store.db.ExecContext(ctx, "DROP TABLE entry_substrings"); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	result, err := store.Search(ctx, SearchRequest{Query: "OAuth", Scope: "global", IncludeSnippet: true})
	if err != nil || len(result) != 1 || result[0].Path != "auth.md" || result[0].Snippet == "" {
		t.Fatalf("现有记录的部分词检索失败: %+v, %v", result, err)
	}
}
