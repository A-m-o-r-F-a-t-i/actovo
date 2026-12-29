package file

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	processcontrol "github.com/A-m-o-r-F-a-t-i/actovo/internal/process"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

// GitInspectRequest 定义免审批只读 git_inspect 工具的入参。
type GitInspectRequest struct {
	Action   string `json:"action"`              // status | diff | log | branches | show | blame
	Path     string `json:"path,omitempty"`      // 可选文件或子目录路径
	Ref      string `json:"ref,omitempty"`       // 可选提交哈希或分支名（用于 show / diff / log）
	Limit    int    `json:"limit,omitempty"`     // log 最大条数，默认 20，上限 100
	MaxBytes int    `json:"max_bytes,omitempty"` // 返回字节上限，默认 4 KiB
}

var gitInspectActions = []string{"status", "diff", "log", "branches", "show", "blame"}

// GitInspect 通过固定参数白名单直接调用 git 二进制（不经过 Shell），并禁用 fsmonitor 与 hooks。
func GitInspect(ctx context.Context, workspaceRoot string, req GitInspectRequest) (map[string]any, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !slices.Contains(gitInspectActions, action) {
		return nil, fmt.Errorf("unsupported git_inspect action %q (allowed: status, diff, log, branches, show, blame)", req.Action)
	}
	if err := validateSafeGitArg(req.Ref); err != nil {
		return nil, fmt.Errorf("invalid ref: %w", err)
	}
	if err := validateSafeGitArg(req.Path); err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}
	if err := workspace.ValidatePathSafety(req.Path); err != nil {
		return nil, err
	}
	if req.Path != "" && !filepath.IsLocal(filepath.FromSlash(strings.ReplaceAll(req.Path, "\\", "/"))) {
		return nil, fmt.Errorf("path must be within the workspace repository")
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 || maxBytes > 4096 {
		maxBytes = 4096
	}

	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, err
	}
	args := []string{
		"-C", root, "--git-dir=" + filepath.Join(root, ".git"), "--work-tree=" + root,
		"--no-pager", "--literal-pathspecs",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "protocol.ext.allow=never",
	}
	if action == "status" || action == "diff" || action == "blame" {
		// 检视未暂存改动时，Git 可能运行仓库或用户配置的工作区内容过滤器。
		cmd := newGitInspectCommand(ctx, append(slices.Clone(args), "config", "-z", "--name-only", "--get-regexp", "^filter\\..*\\.(clean|process|required)$"))
		keys, err := cmd.Output()
		var exitErr *exec.ExitError
		if err != nil && (!errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || len(exitErr.Stderr) != 0 || ctx.Err() != nil) {
			return nil, fmt.Errorf("read Git filter configuration: %w", err)
		}
		for key := range strings.SplitSeq(string(keys), "\x00") {
			if key != "" {
				value := ""
				if strings.HasSuffix(key, ".required") {
					value = "false"
				}
				args = append(args, "-c", key+"="+value)
			}
		}
	}
	switch action {
	case "status":
		args = append(args, "status", "--short", "--branch", "--ignore-submodules=all")
		if req.Path != "" {
			args = append(args, "--", req.Path)
		}
	case "diff":
		args = append(args, "diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all")
		if req.Ref != "" {
			args = append(args, req.Ref)
		}
		if req.Path != "" {
			args = append(args, "--", req.Path)
		}
	case "log":
		args = append(args, "log", "-n", strconv.Itoa(limit), "--oneline", "--decorate")
		if req.Ref != "" {
			args = append(args, req.Ref)
		}
		if req.Path != "" {
			args = append(args, "--", req.Path)
		}
	case "branches":
		args = append(args, "branch", "-vv", "--all")
	case "show":
		ref := strings.TrimSpace(req.Ref)
		if ref == "" {
			ref = "HEAD"
		}
		args = append(args, "show", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--stat", "--patch", ref)
		if req.Path != "" {
			args = append(args, "--", req.Path)
		}
	case "blame":
		if strings.TrimSpace(req.Path) == "" {
			return nil, fmt.Errorf("path is required for git_inspect blame")
		}
		args = append(args, "blame", "--no-textconv", "--line-porcelain", "HEAD", "--", req.Path)
	}

	cmd := newGitInspectCommand(ctx, args)
	stdout, stderr := gitInspectOutput{limit: maxBytes}, gitInspectOutput{limit: 4096}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s failed: %s", action, msg)
	}
	return map[string]any{
		"action":    action,
		"output":    strings.ToValidUTF8(stdout.String(), ""),
		"truncated": stdout.truncated,
		"read_only": true,
	}, nil
}

type gitInspectOutput struct {
	bytes.Buffer
	limit     int
	truncated bool
}

func (out *gitInspectOutput) Write(data []byte) (int, error) {
	remaining := out.limit - out.Len()
	out.truncated = out.truncated || len(data) > remaining
	_, _ = out.Buffer.Write(data[:min(len(data), remaining)])
	return len(data), nil
}

func newGitInspectCommand(ctx context.Context, args []string) *exec.Cmd {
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

func validateSafeGitArg(arg string) error {
	trimmed := strings.TrimSpace(arg)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("argument %q must not start with '-'", trimmed)
	}
	if strings.ContainsAny(trimmed, "\x00\r\n") {
		return fmt.Errorf("argument contains control characters")
	}
	return nil
}
