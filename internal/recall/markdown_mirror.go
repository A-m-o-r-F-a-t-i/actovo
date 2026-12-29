package recall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const mirrorPrefix = "<!-- actovo-recall:"
const mirrorBatchSize = 64

func (s *Store) scheduleMarkdownMirror(ctx context.Context, directory string) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		var cursor string
		var roundError error
		for {
			next, err := s.syncMarkdownMirror(ctx, directory, cursor)
			if err != nil {
				roundError = err
				message := err.Error()
				s.markdownIssue.Store(&message)
			}
			if next == "" {
				if roundError == nil {
					s.markdownIssue.Store(nil)
				}
				roundError = nil
			}
			cursor = next
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (s *Store) syncMarkdownMirror(ctx context.Context, directory, cursor string) (string, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	directory, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return "", err
	}
	stateRoot, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		return "", err
	}
	within := func(root, target string) bool {
		relative, err := filepath.Rel(root, target)
		return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
	}
	if within(stateRoot, directory) || within(directory, stateRoot) {
		return "", errors.New("Recall Markdown directory must be separate from the Recall state directory")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	rows, err := s.db.QueryContext(ctx, `SELECT path FROM entries WHERE path > ? AND kind IN ('markdown', 'document')
		AND lower(substr(path,-3))='.md' ORDER BY path LIMIT ?`, cursor, mirrorBatchSize)
	if err != nil {
		return "", err
	}
	var paths []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return "", err
		}
		paths = append(paths, name)
	}
	queryErr := rows.Err()
	rows.Close()
	if queryErr != nil {
		return "", queryErr
	}
	var issue error
	for _, name := range paths {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := s.syncMarkdownFile(ctx, root, name); err != nil && !errors.Is(err, ErrEntryNotFound) {
			issue = fmt.Errorf("Recall Markdown %q: %w", name, err)
		}
	}
	if len(paths) < mirrorBatchSize {
		return "", issue
	}
	return paths[len(paths)-1], issue
}

func (s *Store) syncMarkdownFile(ctx context.Context, root *os.Root, name string) error {
	entry, err := s.Read(ctx, ReadRequest{Path: name})
	if err != nil {
		return err
	}
	raw, err := readMarkdownMirror(root, name)
	if errors.Is(err, fs.ErrNotExist) {
		return writeMarkdownMirror(root, entry, nil)
	}
	if err != nil {
		return err
	}
	header, body, _ := strings.Cut(string(raw), "\n")
	header = strings.TrimSuffix(header, "\r")
	marker, valid := strings.CutPrefix(header, mirrorPrefix+entry.ID+":")
	revisionText, terminated := strings.CutSuffix(marker, " -->")
	revision, err := strconv.ParseUint(revisionText, 10, 64)
	if !valid || !terminated || err != nil || revision == 0 || revision > entry.Revision {
		return errors.New("file has no matching Recall revision")
	}
	if body != entry.Content {
		if revision != entry.Revision {
			base, err := s.Read(ctx, ReadRequest{Path: name, Revision: revision})
			if err != nil || base.ID != entry.ID || body != base.Content {
				return errors.New("both the editor and Recall changed this note")
			}
		} else {
			// 使用 Recall 的版本写入路径重新生成全文和双向链接索引。
			result, err := s.Write(ctx, WriteRequest{Path: name, Action: "replace", Content: body, ExpectedRevision: &entry.Revision}, "")
			if err != nil {
				return err
			}
			entry = result.Entry
			entry.Content = body
		}
	} else if revision == entry.Revision {
		return nil
	}
	return writeMarkdownMirror(root, entry, raw)
}

func readMarkdownMirror(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("mirror entry must be a regular Markdown file")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxEntryBytes+257))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxEntryBytes+256 || !utf8.Valid(raw) {
		return nil, errors.New("mirror entry exceeds the Markdown size limit or is not UTF-8")
	}
	return raw, nil
}

func writeMarkdownMirror(root *os.Root, entry Entry, expected []byte) error {
	dir := filepath.Dir(entry.Path)
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	id, err := randomID()
	if err != nil {
		return err
	}
	temp := filepath.Join(dir, ".actovo-"+id+".tmp")
	out, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	_, err = fmt.Fprintf(out, "%s%s:%d -->\n%s", mirrorPrefix, entry.ID, entry.Revision, entry.Content)
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	current, err := readMarkdownMirror(root, entry.Path)
	if expected == nil && !errors.Is(err, fs.ErrNotExist) || expected != nil && (err != nil || !bytes.Equal(current, expected)) {
		return errors.New("the editor changed the file during synchronization")
	}
	return root.Rename(temp, entry.Path)
}
