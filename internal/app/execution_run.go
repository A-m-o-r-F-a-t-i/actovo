package app

import (
	"context"
	"errors"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/workspace"
)

func (r *Runtime) executePrepared(ctx context.Context, p *preparedExecution) (result Result, returnErr error) {
	ctx, endExecution := requesttrace.StartSpan(ctx, "tool.execute")
	defer endExecution()
	if p.modelOutput {
		ctx = WithModelProjection(ctx)
	}
	defer r.executionWG.Done()
	ctx, finishProgress := r.observeExecutionProgress(ctx, p.state.binding, p.spec.Name, r.executionRedactor(p.args))
	defer finishProgress()
	defer func() {
		// The approval response has already returned. Preserve the eventual
		// outcome of the fixed approved operation on its original root call.
		if p.approvalID != "" && !p.approvalInline {
			value := map[string]any{"result": result, "isError": returnErr != nil || resultReportsFailure(result)}
			if returnErr != nil {
				value["error"] = returnErr.Error()
				var detailed *ToolError
				if errors.As(returnErr, &detailed) {
					value["error_details"] = detailed.Details
				}
			}
			r.recordExecutionPayload(p.state.binding, p.spec.Name, "response", value, r.executionRedactor(p.args))
		}
	}()
	defer func() {
		r.executionMu.Lock()
		if live := r.activeCalls[p.state.binding.CallID]; live != nil {
			live.cancel()
			delete(r.activeCalls, p.state.binding.CallID)
		}
		r.executionMu.Unlock()
	}()
	state := p.state
	completion, reserveErr := r.activity.ReserveAppend(ctx, 1)
	if reserveErr != nil {
		return r.finishPrepared(p, Result{"executed": false}, reserveErr, "failed")
	}
	p.completion = completion
	completionTransferred := false
	defer func() {
		if !completionTransferred {
			completion.Close()
		}
	}()
	defer func() {
		if recover() != nil {
			failure := toolError("TOOL_PANIC", "The tool terminated unexpectedly. Inspect its side-effect state before retrying.", "runtime")
			result, returnErr = r.finishPrepared(p, nil, failure, "unknown")
		}
	}()
	ctx = activity.WithSource(ctx, p.source)
	ctx = activity.WithBinding(ctx, state.binding)
	ctx = context.WithValue(ctx, outputPolicyContextKey{}, p.outputPolicy)
	if p.decision.Settings.Profile.Restricted() {
		ctx = toolfile.WithRestrictedFileTools(ctx)
	}
	ctx = bindPreparedMCPExecution(ctx, p)
	started := activity.Event{Binding: state.binding, Kind: "call.started", Status: "running", ToolName: p.spec.Name, Title: r.describeExecution(p.spec.Name, p.args, state), ApprovalID: p.approvalID, RuleID: p.decision.RuleID, PermissionMode: p.decision.Mode, ParameterSummary: preparedMCPExecutionSummary(p)}
	if err := ctx.Err(); err != nil {
		return r.finishPrepared(p, nil, err, "cancelled")
	}
	if err := r.appendExecution(started); err != nil {
		return r.finishPrepared(p, nil, err, "failed")
	}
	// Only execution tools persist a branch binding. Inspecting a completed task
	// or switching the viewed branch must not change its continuation point.
	if state.binding.TaskID != "" && (isCommandExecutionTool(p.spec.Name) || p.spec.Name == "apply_patch" || isDeviceMCPBusinessTool(p.spec.Name)) {
		if _, err := r.taskTools.ResolveBinding(state.binding, true); err != nil {
			return r.finishPrepared(p, nil, err, "failed")
		}
	}
	if err := r.revalidatePrepared(ctx, p); err != nil {
		return r.finishPrepared(p, nil, err, "failed")
	}
	commandText := ""
	switch p.spec.Name {
	case "exec_command":
		commandText = stringArg(p.args, "cmd")
	case deviceMCPCall:
		toolName := stringArg(p.args, "tool")
		if toolName == "exec_command" || toolName == "execute_command" || toolName == "run_command" {
			input := modelObject(p.args["arguments"])
			commandText = stringArg(input, "command")
			if commandText == "" {
				commandText = stringArg(input, "cmd")
			}
		}
	}
	if operation := permission.ProtectedCommand(commandText); r.systemProtectionEnabled(operation) {
		return r.finishPrepared(p, nil, toolErrorDetails("PROTECTED_SYSTEM_OPERATION",
			"The command targets a protected system operation.", "permission", map[string]any{"operation": operation, "executed": false}), "failed")
	}

	if state.target != nil && p.spec.Name == "exec_command" {
		target, err := workspace.ResolveCommandDirectory(*state.selected, workspace.TargetRequest{Kind: state.target.Kind, Path: state.target.ResolvedPath, TaskID: state.binding.TaskID, ExternalPath: stringArg(p.args, "external_path")})
		if err != nil {
			return r.finishPrepared(p, nil, err, "failed")
		}
		if target.ResolvedPath != state.target.ResolvedPath {
			return r.finishPrepared(p, nil, errors.New("the execution target changed after approval"), "failed")
		}
	}
	var err error
	handlerStarted := time.Now()
	waitMS := handlerStarted.Sub(p.state.started).Milliseconds()
	p.state.waitMS, p.state.executed = &waitMS, true
	requesttrace.Dispatched(ctx, p.state.binding.CallID)
	if p.spec.Name == continueResultTool {
		result, err = r.continueToolResult(ctx, p)
	} else if stringArg(p.args, "cursor") != "" && p.spec.Name != toolmcp.ToolResultContinue && p.spec.Name != deviceMCPList && p.spec.Name != recallQueryTasksTool {
		result, p.structuredResume, err = r.resumeStructuredOutput(ctx, p)
	} else if p.spec.Name == "session_act" && stringArg(p.args, "action") == "kill_all" {
		result, err = r.executeSessionSelection(ctx, p)
	} else {
		// Context detail pages are resumed only by an explicit cursor above.
		// A revision selector may return a compact unchanged reference, but an
		// empty request always performs the normal Context handler path.
		if contextReferenceRequested(p.args) {
			result, p.structuredResume, err = r.resumeContextOutput(ctx, p)
		}
		if result == nil && err == nil {
			result, err = r.executeContextHandler(context.WithValue(ctx, toolResultPermissionRevision{}, p.decision.Revision), p)
		}
	}
	executionMS := time.Since(handlerStarted).Milliseconds()
	p.state.executionMS = &executionMS
	if p.spec.Name == "apply_patch" && result["changed"] == true {
		r.recordFileChanges(p.args, result, state)
	}
	if err == nil && !resultReportsFailure(result) && p.structuredResume == nil {
		if isContextTool(p.spec.Name) {
			err = r.finalizeContextBinding(ctx, p, result)
		} else {
			r.commitConversationState(ctx, p, result)
		}
		if err == nil {
			r.updateConversationName(ctx, state.binding.ConversationID, p.spec.Name, p.args)
		}
	}
	if p.spec.Name == listSessionsTool || p.spec.Name == "session_observe" && (stringArg(p.args, "action") == "list" || stringArg(p.args, "action") == "") {
		_, isSessionListResult := result["sessions"]
		result = r.filterSessionList(ctx, result, p.state.binding)
		if isSessionListResult {
			r.emptySessionLists.record(p.state.binding, result)
		}
	}
	var outputErr error
	if err == nil && !businessOutcomeFailure(p.spec.Name, result) && p.structuredResume == nil {
		outputErr = r.validateExecutionResult(p, result)
		p.outputFailure = outputFailureFromError(outputErr)
	}
	if p.spec.Name == "workspace_context" && err == nil && outputErr == nil && !resultReportsFailure(result) {
		r.saveWorkspaceContextTitle(ctx, p)
	}
	if err == nil && outputErr == nil && p.spec.Name == "actovo_context" && p.contextShared {
		// Compact only after the complete canonical Context has passed binding
		// coordination and output validation. The reference is a projection of
		// that validated immutable result, not a second canonical build.
		result = r.compactSharedContext(ctx, result, p.contextSharedWorkdir, p.state.binding, p.contextSharedInfo)
	}
	if isCommandExecutionTool(p.spec.Name) && err == nil && stringArg(result, "session_id") != "" {
		sessionID := stringArg(result, "session_id")
		if stringArg(result, "status") == "running" {
			r.emptySessionLists.clear(state.binding)
		}
		phase := activity.Event{Binding: state.binding, Kind: "call.phases", ToolName: p.spec.Name}
		phase.ExecutionElapsedMS, phase.WaitElapsedMS = &executionMS, &waitMS
		if auditErr := r.appendExecution(phase); auditErr != nil {
			result["activity_warning"] = "Command returned but dispatch phase measurements could not be persisted."
		}
		// Command activity owns stdout/stderr and publishes one terminal Future only
		// after command.completed has made the root call terminal. Transfer the
		// reserved fallback completion to the event-driven settlement owner.
		decorated := compactExecutionSuccess(r.decorateExecution(result, p), p)
		completionTransferred = true
		p.completion = nil
		if !r.startCommandTerminalSettlement(p, sessionID, completion, stringArg(result, "status") == "running") {
			decorated["activity_warning"] = "The command started, but its terminal subscription was unavailable. The root call will settle as unknown."
		}
		// A malformed receipt cannot cancel or orphan an already started command.
		// Its terminal owner still settles the actual operation independently of
		// this RPC's output-contract failure.
		if outputErr != nil {
			return decorated, r.executionError(outputErr, p.state)
		}
		return decorated, nil
	}
	if err == nil {
		err = outputErr
	}
	status := "succeeded"
	if err != nil || resultReportsFailure(result) {
		status = "failed"
	}
	if result != nil && stringArg(result, "status") == "partial" {
		status = "partial"
	}
	if errors.Is(err, context.Canceled) {
		status = "cancelled"
	}
	return r.finishPrepared(p, result, err, status)
}
