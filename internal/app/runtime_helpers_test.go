package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
)

func newCodeToolsRuntime(t *testing.T) (*Runtime, string) {
	t.Helper()
	root := t.TempDir()
	cfg := config.Config{
		AgentDockDefaultDir: root,
		AgentDockHome:       filepath.Join(root, ".actovo"),
	}
	if err := cfg.Normalize(); err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	rt, err := newUnrestrictedTestRuntime(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return rt, root
}

// Domain regressions opt into an explicitly unrestricted test policy. Production
// defaults and approval behavior are exercised by execution_center_test.go.
func newUnrestrictedTestRuntime(cfg config.Config) (*Runtime, error) {
	r, err := NewRuntime(cfg)
	if err != nil {
		return nil, err
	}
	p, err := r.permissions.Get(context.Background())
	if err == nil {
		_, err = r.permissions.Update(context.Background(), permission.Change{Scope: "global", Mode: permission.Full, ExpectedRevision: p.Revision, ConfirmFull: true})
	}
	if err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}
