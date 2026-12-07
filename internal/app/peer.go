package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/peer"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/taskstate"
	wire "github.com/A-m-o-r-F-a-t-i/actovo/protocol/peer"
)

func (r *Runtime) PeerMonitor() *peer.Service { return r.peerMonitor }

func (r *Runtime) PeerTasks(ctx context.Context) ([]wire.Task, error) {
	conversations, err := r.conversations.List(ctx)
	if err != nil {
		return nil, err
	}
	targets := make(map[string]string)
	for _, conversation := range conversations {
		if conversation.State.ActiveTaskID != "" && conversation.TerminatedAt == nil && conversation.TrashedAt == nil {
			targets[conversation.State.ActiveTaskID] = conversation.ID
		}
	}
	tasks, err := r.tasks.ListDirectory()
	if err != nil {
		return nil, err
	}
	out := make([]wire.Task, 0, len(tasks))
	for _, task := range tasks {
		completed := 0
		for _, step := range task.Steps {
			if step.Status == taskstate.StepCompleted {
				completed++
			}
		}
		out = append(out, wire.Task{
			TaskID: task.ID, Title: task.Title, Status: string(task.Status), UpdatedAt: task.UpdatedAt,
			ConversationID: targets[task.ID], WorkspaceID: task.WorkspaceID, Project: task.Project,
			PlanCompleted: completed, PlanTotal: len(task.Steps),
		})
	}
	return out, ctx.Err()
}

func (r *Runtime) PeerConversation(ctx context.Context, id string) (wire.Conversation, error) {
	conversation, err := r.conversations.Get(ctx, id)
	if err != nil {
		return wire.Conversation{}, err
	}
	if conversation.TrashedAt != nil || conversation.TerminatedAt != nil {
		return wire.Conversation{}, errors.New("conversation is unavailable")
	}
	return wire.Conversation{
		ID: conversation.ID, Title: conversation.Title, TaskID: conversation.State.ActiveTaskID,
		ThreadID: conversation.State.ActiveTaskThreadID, UpdatedAt: conversation.UpdatedAt, WorkspaceID: conversation.State.WorkspaceID,
	}, nil
}

func (r *Runtime) PeerConversationCalls(ctx context.Context, id string, before uint64) (wire.ConversationCalls, error) {
	if _, err := r.PeerConversation(ctx, id); err != nil {
		return wire.ConversationCalls{}, err
	}
	page, err := r.activity.Calls(ctx, activity.CallQuery{ConversationID: id, Before: before, Limit: 50, TopLevel: true})
	if err != nil {
		return wire.ConversationCalls{}, err
	}
	result := wire.ConversationCalls{Calls: make([]wire.Call, 0, len(page.Calls)), NextBefore: page.NextBefore, Latest: page.LatestSeq, HasMore: page.HasMore}
	for _, call := range page.Calls {
		if !peer.AllowsWorkspace(ctx, call.WorkspaceID) {
			continue
		}
		result.Calls = append(result.Calls, wire.Call{ID: call.CallID, Tool: call.ToolName, Title: call.ToolName, Status: call.Status, UpdatedAt: call.UpdatedAt, Sequence: call.UpdatedSeq})
	}
	return result, nil
}

func (r *Runtime) PeerInsert(ctx context.Context, subject, taskID string, request wire.Insertion) (wire.InsertionReceipt, error) {
	identity := sha256.Sum256([]byte(subject + "\x00" + request.SubmissionID))
	submissionID := fmt.Sprintf("peer-%x", identity[:16])
	out, err := r.enqueueConversationInsertion(activity.WithLocalManagement(ctx), request.ConversationID,
		InsertionRequest{Text: request.Text, SubmissionID: submissionID}, taskID, request.ThreadID)
	if err != nil {
		return wire.InsertionReceipt{}, err
	}
	var receipt struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		State  string `json:"state"`
	}
	if err := remarshal(out["insertion"], &receipt); err != nil {
		return wire.InsertionReceipt{}, err
	}
	if receipt.Status == "" {
		receipt.Status = receipt.State
	}
	return wire.InsertionReceipt{ID: receipt.ID, Status: receipt.Status}, nil
}
