package file

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	processcontrol "github.com/A-m-o-r-F-a-t-i/actovo/internal/process"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

const ToolFindFiles = "find_files"

type FindFilesRequest struct {
	Query string `json:"query"`
	Path  string `json:"path,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

func FindFiles(ctx context.Context, root string, request FindFilesRequest) (Result, error) {
	if request.Path == "" {
		request.Path = "."
	}
	if err := workspace.ValidatePathSafety(request.Path); err != nil {
		return nil, err
	}
	scope := filepath.FromSlash(request.Path)
	if filepath.IsAbs(scope) {
		var err error
		scope, err = filepath.Rel(root, scope)
		if err != nil {
			return nil, err
		}
	}
	if !filepath.IsLocal(scope) {
		return nil, errors.New("file search requires a directory within the selected workspace")
	}
	directory := filepath.Join(root, scope)
	if !searchPathHasPlainParents(root, directory) {
		return nil, errors.New("file search requires a directory without symbolic links")
	}
	if info, err := os.Lstat(directory); err != nil || !info.IsDir() {
		return nil, errors.New("file search requires an existing workspace directory")
	}
	query := strings.ToLower(strings.TrimSpace(request.Query))
	if query == "" || len(query) > 256 || strings.ContainsAny(query, "/\\\x00\r\n") {
		return nil, errors.New("file search requires a filename substring of at most 256 bytes")
	}
	limit := request.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	paths := []string{}
	seen := map[string]bool{}
	accept := func(candidate string) bool {
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(directory, candidate)
		}
		if !strings.Contains(strings.ToLower(filepath.Base(candidate)), query) {
			return true
		}
		relative, err := filepath.Rel(directory, candidate)
		if err != nil || !filepath.IsLocal(relative) || workspace.ValidatePathSafety(relative) != nil || !searchPathHasPlainParents(root, filepath.Dir(candidate)) {
			return true
		}
		info, err := os.Lstat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			return true
		}
		path, err := filepath.Rel(root, candidate)
		if err == nil && !seen[patchPathIdentity(path)] {
			seen[patchPathIdentity(path)] = true
			paths = append(paths, filepath.ToSlash(path))
		}
		return len(paths) <= limit
	}
	result := func(engine string, indexed bool) Result {
		sort.Strings(paths)
		return Result{"paths": paths[:min(len(paths), limit)], "engine": engine, "indexed": indexed, "truncated": len(paths) > limit}
	}
	if !restrictedFileTools(ctx) {
		if engine := searchFilenameIndex(ctx, directory, query, limit, accept); engine != "" && len(paths) > 0 {
			return result(engine, true), nil
		}
		if runFilenameSearch(ctx, directory, "fd", []string{"--fixed-strings", "--ignore-case", "--type", "f", "--print0", "--", query, "."}, accept) {
			return result("fd", false), nil
		}
		if runFilenameSearch(ctx, directory, "rg", []string{"--no-config", "--files", "--null", "--", "."}, accept) {
			return result("rg", false), nil
		}
	}
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, failure error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if failure != nil {
			return failure
		}
		if entry.IsDir() {
			if path != directory && shouldSkipDir(entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !accept(path) {
			return fs.SkipAll
		}
		return nil
	})
	return result("native", false), err
}

func searchFilenameIndex(ctx context.Context, directory, query string, limit int, accept func(string) bool) string {
	switch runtime.GOOS {
	case "windows":
		if searchWindowsFilenameIndex(ctx, directory, query, limit, accept) {
			return "windows-search"
		}
	case "darwin":
		if runFilenameSearch(ctx, directory, "mdfind", []string{"-0", "-onlyin", directory, "-name", query}, accept) {
			return "spotlight"
		}
	}
	return ""
}

func runFilenameSearch(ctx context.Context, directory, program string, args []string, accept func(string) bool) bool {
	executable, err := exec.LookPath(program)
	if err != nil {
		return false
	}
	search, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(search, executable, args...)
	cmd.Dir = directory
	processcontrol.Configure(cmd)
	return scanFilenameSearch(cmd, cancel, splitFilenameNull, accept)
}

func scanFilenameSearch(cmd *exec.Cmd, cancel context.CancelFunc, split bufio.SplitFunc, accept func(string) bool) bool {
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return false
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Split(split)
	for scanner.Scan() {
		if !accept(scanner.Text()) {
			cancel()
			_ = cmd.Wait()
			return true
		}
	}
	if scanner.Err() != nil {
		cancel()
	}
	return cmd.Wait() == nil && scanner.Err() == nil
}

func splitFilenameNull(data []byte, eof bool) (int, []byte, error) {
	if end := bytes.IndexByte(data, 0); end >= 0 {
		return end + 1, data[:end], nil
	}
	if eof && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
