package file

import (
	"context"
	"strings"
	"testing"
)

func TestGitInspectValidatesActionAndRejectsFlagInjection(t *testing.T) {
	ctx := context.Background()
	if _, err := GitInspect(ctx, ".", GitInspectRequest{Action: "push"}); err == nil {
		t.Fatal("expected unsupported git_inspect action 'push' to fail")
	}
	if _, err := GitInspect(ctx, ".", GitInspectRequest{Action: "diff", Ref: "--upload-pack=evil"}); err == nil || !strings.Contains(err.Error(), "must not start with '-'") {
		t.Fatalf("expected flag injection in ref to fail, got %v", err)
	}
	if _, err := GitInspect(ctx, ".", GitInspectRequest{Action: "status", Path: "-c"}); err == nil {
		t.Fatal("expected flag injection in path to fail")
	}
}
