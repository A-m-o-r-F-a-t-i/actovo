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
	"runtime"
	"slices"
	"strings"

	processcontrol "github.com/A-m-o-r-F-a-t-i/actovo/internal/process"
)

var validTaskWorktreeID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// TaskWorktree 描述一个隔离任务的独立 Git Worktree 状态。
type TaskWorktree struct {
	TaskID       string `json:"task_id"`
	RepoRoot     string `json:"repo_root"`
	Path         string `json:"path"`
	Branch       string `json:"branch"`
	BaseBranch   string `json:"base_branch"`
	BaseCommit   string `json:"base_commit"`
	TargetBranch string `json:"target_branch"`
}

func taskWorktreeRoot(repoRoot, taskID string) (string, error) {
	if !validTaskWorktreeID.MatchString(taskID) || taskID == "." || taskID == ".." {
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
	repoRoot, err := filepath.EvalSymlinks(repoRoot)
	if err != nil {
		return TaskWorktree{}, err
	}
	top, err := runSafeGit(ctx, repoRoot, "rev-parse", "--show-toplevel")
	if err != nil || !sameWorktreePath(filepath.FromSlash(strings.TrimSpace(top)), repoRoot) {
		return TaskWorktree{}, errors.New("task worktree requires the selected workspace to be a Git repository root")
	}
	wtPath, err := taskWorktreeRoot(repoRoot, taskID)
	if err != nil {
		return TaskWorktree{}, err
	}
	if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
		return TaskWorktree{}, fmt.Errorf("create worktree parent: %w", err)
	}
	parent := filepath.Dir(wtPath)
	if real, err := filepath.EvalSymlinks(parent); err != nil || !sameWorktreePath(real, parent) {
		return TaskWorktree{}, errors.New("worktree parent must be a real directory beside the repository")
	}
	baseBranch = strings.TrimSpace(baseBranch)
	if baseBranch == "" {
		baseBranch = "HEAD"
	}
	commit, err := runSafeGit(ctx, repoRoot, "rev-parse", "--verify", "--end-of-options", baseBranch+"^{commit}")
	if err != nil {
		return TaskWorktree{}, fmt.Errorf("resolve worktree base: %w", err)
	}
	commit = strings.TrimSpace(commit)
	targetBranch, err := runSafeGit(ctx, repoRoot, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return TaskWorktree{}, errors.New("the source repository must have a checked-out branch")
	}
	branch := "actovo/task-" + taskID
	if _, err := runSafeGit(ctx, repoRoot, "worktree", "add", "-b", branch, "--", wtPath, commit); err != nil {
		return TaskWorktree{}, fmt.Errorf("git worktree add: %w", err)
	}
	return TaskWorktree{
		TaskID:       taskID,
		RepoRoot:     repoRoot,
		Path:         wtPath,
		Branch:       branch,
		BaseBranch:   baseBranch,
		BaseCommit:   commit,
		TargetBranch: strings.TrimSpace(targetBranch),
	}, nil
}

func sameWorktreePath(a, b string) bool {
	return a == b || (runtime.GOOS == "windows" && strings.EqualFold(a, b))
}

// DiffTaskWorktree 返回任务 Worktree 相对于基线分支的汇总 Diff。
func DiffTaskWorktree(ctx context.Context, wt TaskWorktree) (string, error) {
	if strings.TrimSpace(wt.Path) == "" {
		return "", errors.New("worktree path is required")
	}
	base := strings.TrimSpace(wt.BaseCommit)
	if base == "" {
		base = strings.TrimSpace(wt.BaseBranch)
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all"}
	if base != "" {
		if strings.HasPrefix(base, "-") {
			return "", errors.New("invalid worktree base")
		}
		args = append(args, base)
	}
	return runSafeGit(ctx, wt.Path, append(args, "--")...)
}

// TaskWorktreeHead 返回审阅时的已提交版本和未提交修改状态。
func TaskWorktreeHead(ctx context.Context, wt TaskWorktree) (commit string, dirty bool, err error) {
	head, err := runSafeGit(ctx, wt.Path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", false, err
	}
	status, err := runSafeGit(ctx, wt.Path, "status", "--porcelain=v1", "--untracked-files=normal", "--ignore-submodules=all")
	return strings.TrimSpace(head), status != "", err
}

// MergeTaskWorktree 将明确审阅过的提交快进到最初选定的主工作区分支。
func MergeTaskWorktree(ctx context.Context, wt TaskWorktree, reviewedCommit string) (string, error) {
	if strings.TrimSpace(wt.RepoRoot) == "" || strings.TrimSpace(wt.Branch) == "" {
		return "", errors.New("worktree repo_root and branch are required")
	}
	commit, dirty, err := TaskWorktreeHead(ctx, wt)
	if err != nil {
		return "", err
	}
	if dirty || commit != reviewedCommit {
		return "", errors.New("commit all task changes and review the current worktree commit before merging")
	}
	branch, err := runSafeGit(ctx, wt.RepoRoot, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || strings.TrimSpace(branch) != wt.TargetBranch {
		return "", errors.New("check out the original target branch before merging the task")
	}
	return runSafeGit(ctx, wt.RepoRoot, "merge", "--ff-only", "--", commit)
}

// CleanupTaskWorktree 移除任务 Worktree 目录并清理对应临时分支。
func CleanupTaskWorktree(ctx context.Context, wt TaskWorktree) error {
	if strings.TrimSpace(wt.RepoRoot) == "" || strings.TrimSpace(wt.Path) == "" {
		return errors.New("worktree repo_root and path are required")
	}
	if strings.TrimSpace(wt.Branch) != "actovo/task-"+wt.TaskID {
		return errors.New("worktree does not own the task branch")
	}
	expected, err := taskWorktreeRoot(wt.RepoRoot, wt.TaskID)
	if err != nil || filepath.Clean(wt.Path) != expected {
		return errors.New("invalid managed worktree path")
	}
	branch, err := runSafeGit(ctx, wt.RepoRoot, "branch", "--list", "--", wt.Branch)
	if err != nil {
		return err
	}
	_, pathErr := os.Lstat(wt.Path)
	if errors.Is(pathErr, os.ErrNotExist) && strings.TrimSpace(branch) == "" {
		return nil
	}
	if pathErr != nil && !errors.Is(pathErr, os.ErrNotExist) {
		return pathErr
	}
	// Git 自身检查未提交文件。未合并分支保留，避免清理任务时丢失提交。
	if _, err := runSafeGit(ctx, wt.RepoRoot, "merge-base", "--is-ancestor", wt.Branch, "HEAD"); err != nil {
		return fmt.Errorf("task branch must be merged before cleanup: %w", err)
	}
	if pathErr == nil {
		if _, err := runSafeGit(ctx, wt.RepoRoot, "worktree", "remove", "--", wt.Path); err != nil {
			return err
		}
	}
	_, err = runSafeGit(ctx, wt.RepoRoot, "branch", "-d", "--", wt.Branch)
	return err
}

func runSafeGit(ctx context.Context, dir string, args ...string) (string, error) {
	full := []string{"-C", dir, "--no-pager", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "submodule.recurse=false"}
	if slices.Contains([]string{"worktree", "diff", "merge", "status"}, args[0]) {
		// 创建和检视隔离工作区不得启动仓库配置的外部内容转换程序。
		configCmd := worktreeGitCommand(ctx, append(slices.Clone(full), "config", "-z", "--name-only", "--get-regexp", `^filter\..*\.(clean|smudge|process|required)$`))
		keys, err := configCmd.Output()
		var exitErr *exec.ExitError
		if err != nil && (!errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || len(exitErr.Stderr) != 0 || ctx.Err() != nil) {
			return "", err
		}
		for key := range strings.SplitSeq(string(keys), "\x00") {
			if key != "" {
				value := ""
				if strings.HasSuffix(key, ".required") {
					value = "false"
				}
				full = append(full, "-c", key+"="+value)
			}
		}
	}
	cmd := worktreeGitCommand(ctx, append(full, args...))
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

func worktreeGitCommand(ctx context.Context, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	processcontrol.ConfigureConsoleTree(cmd)
	return cmd
}
