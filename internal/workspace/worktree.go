package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var validTaskWorktreeID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// TaskWorktree 描述一个隔离任务的独立 Git Worktree 状态。
type TaskWorktree struct {
	TaskID     string `json:"task_id"`
	RepoRoot   string `json:"repo_root"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	BaseBranch string `json:"base_branch"`
}

func taskWorktreeRoot(repoRoot, taskID string) (string, error) {
	if !validTaskWorktreeID.MatchString(taskID) {
		return "", fmt.Errorf("invalid task worktree id %q", taskID)
	}
	absRepo, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(absRepo)
	return filepath.Join(parent, ".actovo-worktrees", taskID), nil
}

// CreateTaskWorktree 为并发任务派生独立 Git Worktree，路径放在 <repo_parent>/.actovo-worktrees/<task-id>。
func CreateTaskWorktree(ctx context.Context, repoRoot, taskID, baseBranch string) (TaskWorktree, error) {
	wtPath, err := taskWorktreeRoot(repoRoot, taskID)
	if err != nil {
		return TaskWorktree{}, err
	}
	if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
		return TaskWorktree{}, fmt.Errorf("create worktree parent: %w", err)
	}
	if strings.TrimSpace(baseBranch) == "" {
		out, err := runSafeGit(ctx, repoRoot, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return TaskWorktree{}, fmt.Errorf("detect base branch: %w", err)
		}
		baseBranch = strings.TrimSpace(out)
	}
	branch := "actovo/task-" + taskID
	if _, err := runSafeGit(ctx, repoRoot, "worktree", "add", "-b", branch, wtPath, baseBranch); err != nil {
		return TaskWorktree{}, fmt.Errorf("git worktree add: %w", err)
	}
	return TaskWorktree{
		TaskID:     taskID,
		RepoRoot:   repoRoot,
		Path:       wtPath,
		Branch:     branch,
		BaseBranch: baseBranch,
	}, nil
}

// DiffTaskWorktree 返回任务 Worktree 相对于基线分支的汇总 Diff。
func DiffTaskWorktree(ctx context.Context, wt TaskWorktree) (string, error) {
	if strings.TrimSpace(wt.Path) == "" {
		return "", errors.New("worktree path is required")
	}
	if strings.TrimSpace(wt.BaseBranch) != "" {
		return runSafeGit(ctx, wt.Path, "diff", wt.BaseBranch)
	}
	return runSafeGit(ctx, wt.Path, "diff")
}

// MergeTaskWorktree 将任务分支合并回主工作区（支持 ff-only、no-ff、squash）。
func MergeTaskWorktree(ctx context.Context, wt TaskWorktree, strategy string) (string, error) {
	if strings.TrimSpace(wt.RepoRoot) == "" || strings.TrimSpace(wt.Branch) == "" {
		return "", errors.New("worktree repo_root and branch are required")
	}
	args := []string{"merge"}
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case "squash":
		args = append(args, "--squash")
	case "ff-only":
		args = append(args, "--ff-only")
	default:
		args = append(args, "--no-ff")
	}
	args = append(args, wt.Branch)
	return runSafeGit(ctx, wt.RepoRoot, args...)
}

// CleanupTaskWorktree 移除任务 Worktree 目录并清理对应临时分支。
func CleanupTaskWorktree(ctx context.Context, wt TaskWorktree) error {
	if strings.TrimSpace(wt.RepoRoot) == "" || strings.TrimSpace(wt.Path) == "" {
		return errors.New("worktree repo_root and path are required")
	}
	if _, err := runSafeGit(ctx, wt.RepoRoot, "worktree", "remove", "--force", wt.Path); err != nil {
		_ = os.RemoveAll(wt.Path)
		_, _ = runSafeGit(ctx, wt.RepoRoot, "worktree", "prune")
	}
	if strings.TrimSpace(wt.Branch) != "" {
		_, _ = runSafeGit(ctx, wt.RepoRoot, "branch", "-D", wt.Branch)
	}
	return nil
}

func runSafeGit(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}
