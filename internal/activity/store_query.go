package activity

import (
	"context"
	"path/filepath"
	"strings"
)

func (s *Store) Query(ctx context.Context, q Query) (Page, error) {
	page := Page{Events: []Event{}, NextSeq: q.After}
	if q.Limit <= 0 || q.Limit > MaxQueryEvents {
		q.Limit = MaxQueryEvents
	}
	if err := (Binding{TaskID: q.TaskID, ThreadID: q.ThreadID, ConversationID: q.ConversationID, CallID: q.CallID}).Validate(); err != nil {
		return page, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return page, err
	}
	defer release()
	files, err := s.segments()
	if err != nil {
		return page, err
	}
	state, err := s.state(files)
	if err != nil {
		return page, err
	}
	page.LatestSeq, page.PrunedThrough = state.Seq, state.PrunedThrough
	page.Gap = q.After > 0 && q.After < state.PrunedThrough
	if q.After >= state.Seq {
		return page, nil
	}
	for i, path := range files {
		if i+1 < len(files) {
			next, _ := segmentSequence(files[i+1])
			if next <= q.After {
				continue
			}
		}
		if err = ctx.Err(); err != nil {
			return page, err
		}
		warning := false
		err = scanEvents(path, func(e Event) bool {
			if e.Seq <= q.After || e.Seq <= page.PrunedThrough {
				return true
			}
			if q.TaskID != "" && e.TaskID != q.TaskID || q.ThreadID != "" && e.ThreadID != q.ThreadID || q.ConversationID != "" && e.ConversationID != q.ConversationID || q.CallID != "" && e.CallID != q.CallID {
				page.NextSeq = e.Seq
				return true
			}
			if q.MilestonesOnly && !(strings.HasPrefix(e.Kind, "task.") || strings.HasPrefix(e.Kind, "step.") || strings.HasPrefix(e.Kind, "review.") || strings.HasPrefix(e.Kind, "thread.")) {
				page.NextSeq = e.Seq
				return true
			}
			if len(page.Events) == q.Limit {
				page.HasMore = true
				return false
			}
			page.Events = append(page.Events, e)
			page.NextSeq = e.Seq
			return true
		}, &warning)
		if err != nil {
			return page, err
		}
		if warning && len(page.Warnings) < 8 {
			page.Warnings = append(page.Warnings, "Skipped incomplete or damaged activity records in "+filepath.Base(path))
		}
		if page.HasMore {
			break
		}
	}
	if !page.HasMore {
		page.NextSeq = state.Seq
	}
	return page, nil
}
