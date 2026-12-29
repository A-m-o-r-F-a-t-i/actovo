package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvedGitCommitSurvivesMovingRef(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git executable unavailable for isolated ref-race fixture")
	}
	root := t.TempDir()
	repository := filepath.Join(root, "repository")
	checkout := filepath.Join(root, "checkout")
	if err = os.Mkdir(repository, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		config := []string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(root, "empty-hooks"), "-c", "user.name=Workflow Fixture", "-c", "user.email=fixture@example.invalid"}
		command := exec.Command(git, append(config, args...)...)
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	run(repository, "init", "-b", "main")
	path := filepath.Join(repository, "payload.txt")
	if err = os.WriteFile(path, []byte("tested-source"), 0600); err != nil {
		t.Fatal(err)
	}
	run(repository, "add", "payload.txt")
	run(repository, "commit", "-m", "tested source")
	resolved := run(repository, "rev-parse", "HEAD")
	run(repository, "branch", "candidate", resolved)
	run(repository, "tag", "v0.0.1", resolved)
	if err = os.WriteFile(path, []byte("later-unverified-source"), 0600); err != nil {
		t.Fatal(err)
	}
	run(repository, "add", "payload.txt")
	run(repository, "commit", "-m", "move input ref")
	later := run(repository, "rev-parse", "HEAD")
	run(repository, "update-ref", "refs/heads/candidate", later)
	run(repository, "tag", "-f", "v0.0.1", later)
	if run(repository, "rev-parse", "candidate") == resolved || run(repository, "rev-list", "-n", "1", "v0.0.1") == resolved {
		t.Fatal("fixture did not move both references")
	}
	run(repository, "worktree", "add", "--detach", checkout, resolved)
	if run(checkout, "rev-parse", "HEAD") != resolved {
		t.Fatal("consumer followed the moved ref")
	}
	content, err := os.ReadFile(filepath.Join(checkout, "payload.txt"))
	if err != nil || string(content) != "tested-source" {
		t.Fatalf("consumer mixed source generations: %v", err)
	}
}
