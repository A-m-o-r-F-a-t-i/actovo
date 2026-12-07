package activity

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/fs/atomicfile"
)

func (s *Store) state(files []string) (sequenceState, error) {
	var state sequenceState
	path := filepath.Join(s.root, "sequence.json")
	if err := regularPath(path, false); err != nil {
		return state, err
	}
	f, err := os.Open(path)
	if err == nil {
		data, readErr := io.ReadAll(io.LimitReader(f, 4097))
		closeErr := f.Close()
		if readErr != nil || closeErr != nil {
			return state, errors.Join(readErr, closeErr)
		}
		if len(data) > 4096 || json.Unmarshal(data, &state) != nil {
			return state, errors.New("activity sequence state is damaged; preserve it before repair")
		}
	} else if !os.IsNotExist(err) {
		return state, err
	}
	if len(files) > 0 {
		first, _ := segmentSequence(files[0])
		if first > 1 && state.PrunedThrough < first-1 {
			state.PrunedThrough = first - 1
		}
		// The append-only journal is authoritative for committed events. Read the
		// newest valid record from the tail even when sequence.json exists: normal
		// appends deliberately avoid a second atomic fsync for that derived value.
		// Walk older segments only when a damaged final segment contains no valid
		// record at all.
		for i := len(files) - 1; i >= 0; i-- {
			seq, found, tailErr := latestSegmentSequence(files[i])
			if tailErr != nil {
				return state, tailErr
			}
			if !found {
				continue
			}
			if seq > state.Seq {
				state.Seq = seq
			}
			break
		}
	}
	return state, nil
}

// latestSegmentSequence reads the bounded final record in the common case and
// falls back to a complete segment scan only when newline-terminated damage
// follows the last valid event. Segments are size bounded by Store options.
func latestSegmentSequence(path string) (uint64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return 0, false, err
	}
	if info.Size() == 0 {
		return 0, false, f.Close()
	}
	start := max(int64(0), info.Size()-int64(MaxEventBytes+1))
	if _, err = f.Seek(start, io.SeekStart); err != nil {
		_ = f.Close()
		return 0, false, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, int64(MaxEventBytes+1)))
	closeErr := f.Close()
	if err = errors.Join(readErr, closeErr); err != nil {
		return 0, false, err
	}
	if start > 0 {
		if boundary := bytes.IndexByte(data, '\n'); boundary >= 0 {
			data = data[boundary+1:]
		} else {
			data = nil
		}
	}
	lines := bytes.Split(data, []byte{'\n'})
	for i := len(lines) - 1; i >= 0; i-- {
		line := bytes.TrimSpace(lines[i])
		if len(line) == 0 || len(line) > MaxEventBytes {
			continue
		}
		var event Event
		if json.Unmarshal(line, &event) == nil && event.SchemaVersion == SchemaVersion && event.Seq > 0 && event.Binding.Validate() == nil && validKind(event.Kind) {
			return event.Seq, true, nil
		}
	}
	var latest uint64
	if err = scanEvents(path, func(event Event) bool {
		if event.Seq > latest {
			latest = event.Seq
		}
		return true
	}, nil); err != nil {
		return 0, false, err
	}
	return latest, latest > 0, nil
}

func (s *Store) saveState(state sequenceState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.root, "sequence.json"), data, 0600)
}

func repairTail(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	start := max(int64(0), info.Size()-MaxEventBytes-1)
	if _, err = f.Seek(start, io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxEventBytes+1))
	if err != nil {
		return err
	}
	if data[len(data)-1] == '\n' {
		return nil
	}
	last := bytes.LastIndexByte(data, '\n')
	if last < 0 && start > 0 {
		return errors.New("activity tail exceeds recovery limit")
	}
	var e Event
	if json.Unmarshal(data[last+1:], &e) == nil && e.SchemaVersion == SchemaVersion && e.Seq > 0 {
		if _, err = f.Seek(0, io.SeekEnd); err == nil {
			_, err = f.Write([]byte{'\n'})
		}
	} else {
		err = f.Truncate(start + int64(last+1))
	}
	if err != nil {
		return err
	}
	return f.Sync()
}
