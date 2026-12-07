package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

func (r *Runtime) appendExecution(event activity.Event) error {
	return r.appendExecutions(event)
}
func (r *Runtime) appendExecutions(events ...activity.Event) error {
	for index := range events {
		if events[index].OwnerInstance == "" {
			events[index].OwnerPID = os.Getpid()
			events[index].OwnerInstance = r.executionInstance
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := r.activity.AppendBatch(ctx, events)
	return err
}
func (r *Runtime) executionError(err error, state executionObservation) error {
	var toolErr *ToolError
	if errors.Is(err, activity.ErrAppendCapacity) {
		message := "The activity journal has no admission capacity. No tool handler was dispatched."
		if state.executed {
			message = "Activity capacity was exhausted after dispatch. Inspect the recorded outcome before retrying."
		}
		toolErr = &ToolError{Code: "ACTIVITY_CAPACITY", Message: message, Category: "resource_limit", Details: map[string]any{"executed": state.executed}}
	}
	if toolErr == nil && !errors.As(err, &toolErr) {
		toolErr = &ToolError{Code: "EXECUTION_FAILED", Message: err.Error(), Category: "runtime"}
	}
	copy := *toolErr
	copy.Details = maps.Clone(toolErr.Details)
	if copy.Details == nil {
		copy.Details = map[string]any{}
	}
	copy.Details["call_id"] = state.binding.CallID
	if state.binding.RequestID != "" {
		copy.Details["request_id"] = state.binding.RequestID
	}
	if state.binding.ConversationID != "" {
		copy.Details["conversation_id"] = state.binding.ConversationID
	}
	if copy.Details["required_action"] == nil && (toolErr.Category != "validation" || toolErr.Code == "TOOL_BUNDLE_REQUIRED" || state.binding.TaskID != "" || state.binding.WorkspaceID != "" || toolmcp.IsBuiltinDiscoveryError(err)) {
		if guidance := r.executionErrorGuidance(state, err); len(guidance) > 0 {
			copy.Details["agentdock_guidance"] = guidance
		}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return errors.Join(&copy, err)
	}
	return &copy
}

func (r *Runtime) finishPrepared(p *preparedExecution, result Result, err error, status string) (Result, error) {
	result, err, metadata := r.executionOutcome(p.spec.Name, p.args, result, err, p.state, p.mcpCall)
	p.outputFailure = outputFailureFromError(err)
	// executionOutcome can turn one locally authenticated discovery error into a
	// successful terminal host-tool handoff. Persist the normalized outcome, not
	// the pre-normalization handler error, so Activity and the returned envelope
	// agree that routing completed without executing a business action.
	if err == nil && status == "failed" && !businessOutcomeFailure(p.spec.Name, result) {
		status = "succeeded"
	}
	if businessOutcomeFailure(p.spec.Name, result) && status == "succeeded" {
		status = "failed"
	}
	title := executionResultTitle(p.spec.Name, r.describeExecution(p.spec.Name, p.args, p.state), result)
	if err != nil {
		title = executionErrorTitle(p.spec.Name, title, err)
	}
	summary := title
	if err != nil {
		summary = r.executionRedactor(p.args).Text(err.Error(), 4096)
	} else {
		if isTaskLifecycleTool(p.spec.Name) && stringArg(p.args, "summary") != "" {
			summary = r.executionRedactor(p.args).Text(stringArg(p.args, "summary"), 4096)
		}
		for _, key := range []string{"count", "matches", "total_matches", "files_changed", "insertions", "deletions"} {
			if key == "count" && suppressResultCounts(p.spec.Name, result) {
				continue
			}
			if value, ok := result[key]; ok {
				switch v := value.(type) {
				case int, int64, float64:
					summary += fmt.Sprintf(" · %s=%v", key, v)
				}
			}
		}
	}
	event := activity.Event{Binding: p.state.binding, Kind: "call.completed", Status: status, ToolName: p.spec.Name, Title: title, ApprovalID: p.approvalID, PermissionMode: p.decision.Mode, RuleID: p.decision.RuleID, ParameterSummary: preparedMCPExecutionSummary(p), ElapsedMS: time.Since(p.state.started).Milliseconds(), Summary: summary}
	event.ToolExecution = metadata
	event.Continuation = p.continuation
	event.ErrorCode = stringArg(result, "error_code")
	event.OperationElapsedMS = &event.ElapsedMS
	event.CommandObservation = r.commandObservation(p, result, err)
	event.ExecutionElapsedMS, event.WaitElapsedMS = p.state.executionMS, p.state.waitMS
	if p.spec.Name == "apply_patch" {
		event.FileEdit = r.fileEditDetails(p.args, result, p.state, err)
	}
	var te *ToolError
	if errors.As(err, &te) {
		event.ErrorCode = te.Code
	}
	if p.state.target != nil {
		event.Workdir = p.state.target.ResolvedPath
		event.Runtime = p.state.target.Runtime
	}
	if persistErr := r.appendReservedExecution(p.completion, event); persistErr != nil {
		if result == nil {
			result = Result{}
		}
		result["activity_warning"] = "The actual tool returned, but its final journal event could not be persisted. Verify side effects before retrying."
	} else if p.spec.Name == "exec_command" {
		if recoveryErr := r.settleManagedMCPRecoverySkill(p.state.binding, p.args, status); recoveryErr != nil {
			if result == nil {
				result = Result{}
			}
			result["activity_warning"] = "The command outcome was retained, but its recovery failure could not be finalized. Inspect the original MCP activity before another recovery."
		}
	}
	if p.spec.Name == "mcp_tool_call" {
		r.finishManagedMCPRetry(p.state.binding, p.args, status)
	}
	if p.approvalID != "" {
		final := status
		if final == "partial" {
			final = "failed"
		}
		_, _ = r.permissions.Settle(context.Background(), p.approvalID, final, summary)
	}
	if err != nil {
		if result != nil {
			return r.decorateExecution(result, p), r.executionError(err, p.state)
		}
		return nil, r.executionError(err, p.state)
	}
	return compactExecutionSuccess(r.decorateExecution(result, p), p), nil
}
