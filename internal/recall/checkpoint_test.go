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
