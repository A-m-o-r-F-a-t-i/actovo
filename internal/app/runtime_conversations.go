package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
)

type ExecutionListQuery struct {
	snapshot    bool // Internal grouped projection only; never exposed as an unbounded HTTP list.
	Selection   bool
	View        string
	Search      string
	WorkspaceID string
	Tag         string
	Offset      int
	Limit       int
}
type ConversationItem struct {
	InFlight             bool       `json:"in_flight"`
	RecentlyActive       bool       `json:"recently_active"`
	LastActivityAt       time.Time  `json:"last_activity_at"`
	LastInteractionAt    *time.Time `json:"last_interaction_at,omitempty"`
	InteractionExpiresAt *time.Time `json:"interaction_expires_at,omitempty"`
	activity.Conversation
	Statistics     activity.CallStats `json:"statistics"`
	IsUnattributed bool               `json:"is_unattributed,omitempty"`
}
type ConversationPage struct {
	ServerNow     time.Time          `json:"server_now"`
	SelectedIDs   []string           `json:"selected_ids,omitempty"`
	Conversations []ConversationItem `json:"conversations"`
	Total         int                `json:"total"`
	NextOffset    int                `json:"next_offset"`
	HasMore       bool               `json:"has_more"`
}

func (r *Runtime) RuntimeConversations(ctx context.Context, query ExecutionListQuery) (ConversationPage, error) {
	page := ConversationPage{Conversations: []ConversationItem{}, ServerNow: time.Now().UTC()}
	if query.Offset < 0 || query.Offset > 20000 || len(query.Search) > 512 {
		return page, errors.New("invalid conversation query")
	}
	if query.Limit <= 0 || query.Limit > 200 {
		query.Limit = 100
	}
	if query.View != "" && query.View != "active" && query.View != "archived" && query.View != "trash" && query.View != "all" {
		return page, errors.New("invalid conversation view")
	}
	items, err := r.conversations.List(ctx)
	if err != nil {
		return page, err
	}
	_, stats, err := r.activity.CallStatistics(ctx)
	if err != nil {
		return page, err
	}
	workspaceNames := map[string]string{}
	workspaces, _, err := r.workspaceRegistry.List(ctx)
	if err != nil {
		return page, err
	}
	for _, workspace := range workspaces {
		workspaceNames[workspace.ID] = workspace.Name
	}
	items, err = r.nameConversationSnapshot(ctx, items, workspaceNames)
	if err != nil {
		return page, err
	}
	candidates := []ConversationItem{}
	inFlight := r.confirmedConversationActivity()
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return page, err
		}
		switch query.View {
		case "trash":
			if item.TrashedAt == nil {
				continue
			}
		case "archived":
			if item.TrashedAt != nil || item.ArchivedAt == nil {
				continue
			}
		case "all":
		default:
			if item.TrashedAt != nil || item.ArchivedAt != nil {
				continue
			}
		}
		workspaceText := ""
		for _, id := range item.WorkspaceIDs {
			workspaceText += " " + workspaceNames[id]
		}
		if query.Search != "" && !strings.Contains(strings.ToLower(item.Title+" "+item.Source+" "+strings.Join(item.Tags, " ")+workspaceText), strings.ToLower(query.Search)) {
			continue
		}
		if query.Tag != "" {
			found := false
			for _, tag := range item.Tags {
				if tag == query.Tag {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		if query.WorkspaceID != "" {
			found := false
			for _, id := range item.WorkspaceIDs {
				if id == query.WorkspaceID {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		summary := stats[item.ID]
		if summary.LatestAt.After(item.UpdatedAt) {
			item.UpdatedAt = summary.LatestAt
		}
		lastActivity := time.Time{}
		if summary.LastActivityAt != nil && summary.LastActivityAt.After(lastActivity) {
			lastActivity = *summary.LastActivityAt
		}
		lastInteraction, interactionExpires, recentlyActive := projectedConversationInteraction(summary, page.ServerNow,
			item.TerminatedAt != nil || item.TrashedAt != nil || item.ArchivedAt != nil)
		candidates = append(candidates, ConversationItem{Conversation: item, Statistics: summary, LastActivityAt: lastActivity,
			LastInteractionAt: lastInteraction, InteractionExpiresAt: interactionExpires, RecentlyActive: recentlyActive, InFlight: inFlight[item.ID]})
	}
	if unknown := stats[""]; unknown.Total > 0 && query.View != "trash" && query.View != "archived" && query.Tag == "" && query.WorkspaceID == "" && (query.Search == "" || strings.Contains("未识别对话", query.Search)) {
		// This is a navigation group, not a minted Conversation. Its ID is empty and
		// calls are queried with unattributed=true, never conversation_id=unknown.
		lastInteraction, interactionExpires, _ := projectedConversationInteraction(unknown, page.ServerNow, true)
		candidates = append(candidates, ConversationItem{Conversation: activity.Conversation{Title: "未识别对话 · 独立调用", Source: "unknown", UpdatedAt: unknown.LatestAt},
			Statistics: unknown, IsUnattributed: true, LastActivityAt: unknown.LatestAt, LastInteractionAt: lastInteraction, InteractionExpiresAt: interactionExpires})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Pinned != candidates[j].Pinned {
			return candidates[i].Pinned
		}
		if candidates[i].LastActivityAt.Equal(candidates[j].LastActivityAt) {
			return candidates[i].ID < candidates[j].ID
		}
		return candidates[i].LastActivityAt.After(candidates[j].LastActivityAt)
	})
	page.Total = len(candidates)
	if query.Selection {
		page.SelectedIDs = []string{}
		for _, item := range candidates {
			if item.ID != "" {
				page.SelectedIDs = append(page.SelectedIDs, item.ID)
			}
		}
		return page, nil
	}
	if query.snapshot {
		page.Conversations = candidates
		page.NextOffset = len(candidates)
		return page, nil
	}
	start := min(query.Offset, len(candidates))
	end := min(start+query.Limit, len(candidates))
	page.NextOffset = end
	page.HasMore = end < len(candidates)
	page.Conversations = append(page.Conversations, candidates[start:end]...)
	return page, nil
}
func (r *Runtime) RuntimeConversation(ctx context.Context, id string) (Result, error) {
	item, err := r.conversations.Get(ctx, id)
	if err != nil {
		if errors.Is(err, activity.ErrConversationNotFound) {
			if deleted, lookupErr := r.conversations.IsDeleted(ctx, id); lookupErr != nil {
				return nil, lookupErr
			} else if deleted {
				return nil, activity.ErrConversationDeleted
			}
		}
		return nil, err
	}
	effective, err := r.permissions.Effective(ctx, activity.Binding{ConversationID: id, WorkspaceID: item.State.WorkspaceID})
	if err != nil {
		return nil, err
	}
	return Result{"conversation": item, "permission": effective}, nil
}

func (r *Runtime) conversationHasActivityLocked(ctx context.Context, id, exclude string) bool {
	for callID, live := range r.activeCalls {
		if callID != exclude && live.binding.ConversationID == id {
			return true
		}
	}
	for _, pending := range r.pendingCalls {
		if pending.state.binding.CallID != exclude && pending.state.binding.ConversationID == id {
			return true
		}
	}
	for _, status := range []string{"created", "running", "pending_approval"} {
		page, err := r.activity.Calls(ctx, activity.CallQuery{ConversationID: id, Status: status, Limit: 2})
		if err != nil {
			return true
		}
		for _, call := range page.Calls {
			if call.CallID != exclude {
				return true
			}
		}
	}
	return false
}
