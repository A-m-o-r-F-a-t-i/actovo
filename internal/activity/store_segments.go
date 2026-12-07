package activity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type sequenceState struct {
	Seq           uint64 `json:"seq"`
	PrunedThrough uint64 `json:"pruned_through"`
}

func (s *Store) segments() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, entry := range entries {
		if _, ok := segmentSequence(entry.Name()); ok {
			path := filepath.Join(s.root, entry.Name())
			if err := regularPath(path, false); err != nil {
				return nil, err
			}
			files = append(files, path)
		}
	}
	if len(files) > 128 {
		return nil, errors.New("activity segment inventory exceeds safety limit")
	}
	sort.Strings(files)
	return files, nil
}

func segmentSequence(path string) (uint64, bool) {
	name := filepath.Base(path)
	if len(name) != 26 || !strings.HasSuffix(name, ".jsonl") {
		return 0, false
	}
	n, err := strconv.ParseUint(name[:20], 10, 64)
	return n, err == nil && n > 0
}

func regularPath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) && !directory {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || directory != info.IsDir() || !directory && !info.Mode().IsRegular() {
		return errors.New("activity storage requires regular files and directories")
	}
	return nil
}

func scanEvents(path string, visit func(Event) bool, warning *bool) error {
	var event Event
	return scanEventLines(path, func(line []byte) bool {
		event = Event{}
		if !decodeJournalEvent(line, &event) {
			if warning != nil {
				*warning = true
			}
			return true
		}
		return visit(event)
	}, warning)
}

func decodeJournalEvent(line []byte, event *Event) bool {
	return json.Unmarshal(line, event) == nil && event.SchemaVersion == SchemaVersion &&
		event.Seq > 0 && event.Binding.Validate() == nil && validKind(event.Kind)
}

func scanEventLines(path string, visit func([]byte) bool, warning *bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	reader := bufio.NewReaderSize(f, MaxEventBytes+1)
	for {
		line, readErr := reader.ReadSlice('\n')
		if len(line) > MaxEventBytes || errors.Is(readErr, bufio.ErrBufferFull) {
			// A damaged oversized line is skipped in bounded chunks. A later valid
			// record and other tasks remain readable; original bytes stay intact.
			if warning != nil {
				*warning = true
			}
			for errors.Is(readErr, bufio.ErrBufferFull) {
				_, readErr = reader.ReadSlice('\n')
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				return readErr
			}
			continue
		}
		if len(bytes.TrimSpace(line)) > 0 && !visit(line) {
			return nil
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
