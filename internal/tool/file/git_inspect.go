package file

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// GitInspectRequest 定义免审批只读 git_inspect 工具的入参。
type GitInspectRequest struct {
	Action   string `json:"action"`             // status | diff | log | branches | show | blame
	Path     string `json:"path,omitempty"`     // 可选文件或子目录路径
	Ref      string `json:"ref,omitempty"`      // 可选提交哈希或分支名（用于 show / diff / log）
	Limit    int    `json:"limit,omitempty"`    // log 最大条数，默认 20，上限 100
	MaxBytes int    `json:"max_bytes,omitempty"` // 返回字节上限，默认 32 KiB
}

var allowedGitInspectActions = map[string]bool{
	"status":   true,
	"diff":     true,
	"log":      true,
	"branches": true,
	"show":     true,
	"blame":    true,
}

// GitInspect 通过固定参数白名单直接调用 git 二进制（不经过 Shell），并禁用 fsmonitor 与 hooks。
func GitInspect(ctx context.Context, workspaceRoot string, req GitInspectRequest) (map[string]any, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !allowedGitInspectActions[action] {
		return nil, fmt.Errorf("unsupported git_inspect action %q (allowed: status, diff, log, branches, show, blame)", req.Action)
	}
	if err := validateSafeGitArg(req.Ref); err != nil {
		return nil, fmt.Errorf("invalid ref: %w", err)
	}
	if err := validateSafeGitArg(req.Path); err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 || maxBytes > 256*1024 {
		maxBytes = 32 * 1024
	}

	args := []string{
		"-C", workspaceRoot,
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"-c", "protocol.ext.allow=never",
	}
	switch action {
	case "status":
		args = append(args, "status", "--short", "--branch")
		if req.Path != "" {
			args = append(args, "--", req.Path)
		}
	case "diff":
		args = append(args, "diff", "--no-ext-diff")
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
		args = append(args, "show", "--stat", "--patch", ref)
		if req.Path != "" {
			args = append(args, "--", req.Path)
		}
	case "blame":
		if strings.TrimSpace(req.Path) == "" {
			return nil, fmt.Errorf("path is required for git_inspect blame")
		}
		args = append(args, "blame", "--line-porcelain", "--", req.Path)
	}

	cmd := exec.CommandContext(ctx, "git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git %s failed: %s", action, msg)
	}
	out := stdout.String()
	truncated := false
	if len(out) > maxBytes {
		out = out[:maxBytes]
		truncated = true
	}
	return map[string]any{
		"action":    action,
		"output":    out,
		"truncated": truncated,
		"read_only": true,
	}, nil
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
