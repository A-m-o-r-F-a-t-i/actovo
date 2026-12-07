package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemovedNexusCommandsLeaveStateUntouched(t *testing.T) {
	state := t.TempDir()
	t.Setenv("ACTOVO_HOME", state)
	for _, subcommand := range []string{"pair", "status"} {
		var output bytes.Buffer
		err := run(t.Context(), []string{"nexus", subcommand}, &output, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "nexus") || output.Len() != 0 {
			t.Fatalf("removed command %s returned %q, %v", subcommand, output.String(), err)
		}
	}
	if _, err := os.Stat(filepath.Join(state, "nexus")); !os.IsNotExist(err) {
		t.Fatalf("removed commands accessed Nexus state: %v", err)
	}
}
