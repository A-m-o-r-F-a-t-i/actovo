package activity

import (
	"context"
	"errors"
	"sort"
	"time"
)

// ImportHistory records detached conversations with fresh local identities.
func (r *ConversationRegistry) ImportHistory(ctx context.Context, source map[string]Conversation, tasks, workspaces map[string]string) (map[string]string, error) {
	ids := make(map[string]string)
	err := r.state(ctx, func(state *conversationState) (bool, error) {
		if len(state.Items) != 0 {
			return false, errors.New("conversation import requires an empty registry")
		}
		keys := make([]string, 0, len(source))
		for key := range source {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		now := time.Now().UTC()
		for _, oldID := range keys {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			item := source[oldID]
			if oldID != item.ID {
				return false, errors.New("legacy conversation identity mismatch")
			}
			if item.DeletedAt != nil {
				continue
			}
			id, err := NewExecutionID("conv_")
			if err != nil {
				return false, err
			}
			ids[oldID] = id
			if item.State.ActiveTaskID != "" {
				item.TaskIDs = append(item.TaskIDs, item.State.ActiveTaskID)
			}
			if item.State.WorkspaceID != "" {
				item.WorkspaceIDs = append(item.WorkspaceIDs, item.State.WorkspaceID)
			}
			item.TaskIDs = importReferences(item.TaskIDs, tasks)
			item.WorkspaceIDs = importReferences(item.WorkspaceIDs, workspaces)
			item.ID, item.Source, item.Attribution = id, "legacy_import", "imported"
			item.State = ConversationState{}
			item.TerminatedAt = &now
			state.Items[id] = conversationRecord{Conversation: item, OwnerKey: "legacy_import"}
		}
		return len(ids) != 0, nil
	})
	return ids, err
}

func importReferences(source []string, mapped map[string]string) []string {
	var result []string
	seen := make(map[string]bool)
	for _, old := range source {
		id := mapped[old]
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		result = append(result, id)
	}
	return result
}
