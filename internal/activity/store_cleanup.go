package activity

import (
	"context"
	"errors"
	"os"
	"time"
)

// Cleanup removes whole expired segments and advances the replay retention floor.
// The current segment is kept so concurrent writers retain a stable append target.
func (s *Store) Cleanup(ctx context.Context, before time.Time) (int, error) {
	if before.IsZero() || before.After(time.Now()) {
		return 0, errors.New("cleanup cutoff must be in the past")
	}
	release, err := s.lock(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	files, err := s.segments()
	if err != nil {
		return 0, err
	}
	state, err := s.state(files)
	if err != nil {
		return 0, err
	}
	count := 0
	for i := 0; i+1 < len(files); i++ {
		info, err := os.Stat(files[i])
		if err != nil {
			return count, err
		}
		if !info.ModTime().Before(before) {
			break
		}
		next, _ := segmentSequence(files[i+1])
		state.PrunedThrough = next - 1
		if err = s.saveState(state); err != nil {
			return count, err
		}
		if err = os.Remove(files[i]); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}
