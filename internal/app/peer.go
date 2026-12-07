package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"time"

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
	type taskScope struct{ task, workspace string }
	active := make(map[taskScope]string)
	history := make(map[taskScope]string)
	slices.SortFunc(conversations, func(a, b activity.Conversation) int {
		if order := b.UpdatedAt.Compare(a.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	for _, conversation := range conversations {
		if conversation.TrashedAt != nil {
			continue
		}
		scope := taskScope{conversation.State.ActiveTaskID, conversation.State.WorkspaceID}
		if scope.task != "" && conversation.TerminatedAt == nil && active[scope] == "" {
			active[scope] = conversation.ID
		}
		for _, taskID := range conversation.TaskIDs {
			scope := taskScope{taskID, conversation.State.WorkspaceID}
			if history[scope] == "" {
				history[scope] = conversation.ID
			}
		}
	}
	tasks, err := r.tasks.ListDirectory()
	if err != nil {
		return nil, err
	}
	out := make([]wire.Task, 0, len(tasks))
	for _, task := range tasks {
		scope := taskScope{task.ID, task.WorkspaceID}
		completed := 0
		for _, step := range task.Steps {
			if step.Status == taskstate.StepCompleted {
				completed++
			}
		}
		out = append(out, wire.Task{
			TaskID: task.ID, Title: task.Title, Status: string(task.Status), UpdatedAt: task.UpdatedAt,
			ConversationID: cmp.Or(active[scope], history[scope]), WorkspaceID: task.WorkspaceID, Project: task.Project,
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
	if conversation.TrashedAt != nil || !peer.AllowsWorkspace(ctx, conversation.State.WorkspaceID) {
		return wire.Conversation{}, errors.New("conversation is unavailable")
	}
	redactor := r.executionRedactor(nil)
	view := wire.Conversation{
		ID: conversation.ID, Title: redactor.Text(conversation.Title, 256), UpdatedAt: conversation.UpdatedAt,
		WorkspaceID: conversation.State.WorkspaceID,
	}
	if view.WorkspaceID != "" {
		if record, err := r.workspaceRegistry.Select(ctx, view.WorkspaceID, ""); err == nil {
			view.WorkspaceName = redactor.Text(record.Name, 128)
		}
	}
	if conversation.TerminatedAt == nil {
		view.TaskID, view.ThreadID = conversation.State.ActiveTaskID, conversation.State.ActiveTaskThreadID
	}
	taskID := view.TaskID
	if taskID == "" && len(conversation.TaskIDs) > 0 {
		taskID = conversation.TaskIDs[len(conversation.TaskIDs)-1]
	}
	if taskID == "" {
		return view, nil
	}
	task, err := r.tasks.Get(taskID)
	if err != nil || task.WorkspaceID != view.WorkspaceID || task.TrashedAt != nil {
		view.TaskID, view.ThreadID = "", ""
		return view, nil
	}
	view.SummaryTaskID, view.TaskTitle, view.TaskStatus = task.ID, redactor.Text(task.Title, 256), string(task.Status)
	threadID := cmp.Or(view.ThreadID, task.ActiveThreadID, taskstate.MainThreadID)
	thread, err := r.tasks.GetThread(taskID, threadID)
	if err == nil && thread.WorkspaceID == view.WorkspaceID {
		view.RunStatus = thread.Status
		view.UpdatedAt = maxPeerTime(view.UpdatedAt, task.UpdatedAt, thread.UpdatedAt)
		for _, step := range thread.Plan {
			view.Plan = append(view.Plan, wire.PlanStep{Title: redactor.Text(step.Step, 160), Status: step.Status})
		}
		if len(view.Plan) == 0 {
			for _, step := range thread.Steps[:min(len(thread.Steps), taskstate.MaxPlanSteps)] {
				view.Plan = append(view.Plan, wire.PlanStep{Title: redactor.Text(step.Title, 160), Status: step.Status})
			}
		}
	}
	if task.Status != taskstate.StatusActive || view.RunStatus != "open" {
		view.ThreadID = ""
	}
	return view, nil
}

func maxPeerTime(a, b, c time.Time) time.Time {
	if b.After(a) {
		a = b
	}
	if c.After(a) {
		return c
	}
	return a
}

func (r *Runtime) PeerConversationCalls(ctx context.Context, id string, before uint64) (wire.ConversationCalls, error) {
	if _, err := r.PeerConversation(ctx, id); err != nil {
		return wire.ConversationCalls{}, err
	}
	page, err := r.activity.Calls(ctx, activity.CallQuery{ConversationID: id, Before: before, Limit: 50, TopLevel: true, IncludeContinuations: true})
	if err != nil {
		return wire.ConversationCalls{}, err
	}
	result := wire.ConversationCalls{Calls: make([]wire.Call, 0, len(page.Calls)), NextBefore: page.NextBefore, Latest: page.LatestSeq, HasMore: page.HasMore}
	for _, call := range page.Calls {
		if !peer.AllowsWorkspace(ctx, call.WorkspaceID) {
			continue
		}
		view := wire.Call{ID: call.CallID, Tool: call.ToolName, Title: call.ToolName, Status: call.Status,
			UpdatedAt: call.UpdatedAt, StartedAt: call.StartedAt, Sequence: call.UpdatedSeq, ElapsedMS: call.ElapsedMS,
			FileMutation: call.FileMutation}
		if call.Continuation != nil {
			page := wire.ContinuationPage(*call.Continuation)
			view.Continuation = &page
		}
		if call.ToolExecution != nil {
			view.Server = call.ToolExecution.Server
			view.ToolRoute = call.ToolExecution.QualifiedName
			view.Outcome = call.ToolExecution.OperationStatus
		}
		result.Calls = append(result.Calls, view)
	}
	if before == 0 {
		result.Insertions, err = r.peerSupplements(ctx, id)
		if err != nil {
			return wire.ConversationCalls{}, err
		}
	}
	return result, nil
}

func (r *Runtime) peerSupplements(ctx context.Context, conversation string) ([]wire.Supplement, error) {
	record, owner, err := r.conversations.LocalTarget(activity.WithLocalManagement(ctx), conversation)
	if err != nil || record.TrashedAt != nil || !peer.AllowsWorkspace(ctx, record.State.WorkspaceID) {
		return nil, nil
	}
	items, err := r.insertions.Views(ctx, owner, conversation)
	if err != nil {
		return nil, err
	}
	redactor := r.executionRedactor(nil)
	var messages []wire.Supplement
	for i := len(items) - 1; i >= 0 && len(messages) < 32; i-- {
		item := items[i]
		if !peer.AllowsWorkspace(ctx, item.Workspace) {
			continue
		}
		messages = append(messages, wire.Supplement{ID: item.ID, Text: redactor.Text(item.Text, 2048),
			Status: item.Status, ReceiptType: item.ReceiptType, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt})
	}
	return messages, nil
}

func (r *Runtime) PeerInsertionEligible(ctx context.Context, conversation string) (bool, error) {
	_, statistics, err := r.activity.CallStatistics(ctx)
	if err != nil {
		return false, err
	}
	return insertionEligible(statistics[conversation].LastToolCallAt, time.Now().UTC()), nil
}

func (r *Runtime) PeerInsert(ctx context.Context, subject, taskID string, request wire.Insertion) (wire.InsertionReceipt, error) {
	out, err := r.enqueueConversationInsertion(activity.WithLocalManagement(ctx), request.ConversationID,
		InsertionRequest{Text: request.Text, SubmissionID: peerSubmissionID(subject, request.SubmissionID)}, taskID, request.ThreadID)
	if err != nil {
		return wire.InsertionReceipt{}, err
	}
	var receipt wire.InsertionReceipt
	if err := remarshal(out["insertion"], &receipt); err != nil {
		return wire.InsertionReceipt{}, err
	}
	return receipt, nil
}

func (r *Runtime) PeerInsertionStatus(ctx context.Context, subject, taskID, conversation, submission string) (wire.InsertionReceipt, error) {
	record, owner, err := r.conversations.LocalTarget(activity.WithLocalManagement(ctx), conversation)
	if err != nil || !peer.AllowsWorkspace(ctx, record.State.WorkspaceID) {
		return wire.InsertionReceipt{}, activity.ErrConversationOwner
	}
	items, err := r.insertions.List(ctx, owner, conversation)
	if err != nil {
		return wire.InsertionReceipt{}, err
	}
	submissionID := peerSubmissionID(subject, submission)
	for _, item := range items {
		if item.SubmissionID == submissionID && item.Task == taskID && peer.AllowsWorkspace(ctx, item.Workspace) {
			return wire.InsertionReceipt{ID: item.ID, Status: item.Status}, nil
		}
	}
	return wire.InsertionReceipt{Status: "not_found"}, nil
}

func peerSubmissionID(subject, submission string) string {
	identity := sha256.Sum256([]byte(subject + "\x00" + submission))
	return fmt.Sprintf("peer-%x", identity[:16])
}
