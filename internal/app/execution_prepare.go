package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/config"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/requesttrace"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/snapshot"
	toolfile "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/file"
	toolmcp "github.com/A-m-o-r-F-a-t-i/actovo/internal/tool/mcp"
)

type liveExecution struct {
	binding   activity.Binding
	cancel    context.CancelFunc
	sessionID string
	source    activity.Source
	readOnly  bool
}
type preparedExecution struct {
	patchPreview         Result
	modelOutput          bool
	readOnly             bool
	spec                 ToolSpec
	args                 map[string]any
	state                executionObservation
	source               activity.Source
	decision             permission.Decision
	approvalInline       bool
	approvalID           string
	approvalRequestedAt  time.Time
	executionStartedAt   time.Time
	sessionIDs           []string
	mcpCall              *toolmcp.PreparedCall
	outputPolicy         config.ToolOutputSettings
	completion           *activity.AppendReservation
	structuredResume     *structuredOutputResume
	continuation         *activity.ContinuationPage
	outputFailure        *ToolError
	contextShared        bool
	contextSharedInfo    snapshot.Info
	contextSharedWorkdir string
}

func (r *Runtime) callObserved(ctx context.Context, spec ToolSpec, original map[string]any) (result Result, returnErr error) {
	outputPolicy := r.MCPPresentationSettings().ToolOutput
	received := time.Now()
	callID, err := activity.NewExecutionID("call_")
	if err != nil {
		return nil, err
	}
	parent := activity.FromContext(ctx)
	snapshot, resolveErr := r.resolveExecutionScope(ctx)
	snapshot.CallID, snapshot.ParentCallID, snapshot.RetryOfCallID = callID, parent.CallID, ""
	if resolveErr == nil && snapshot.ParentCallID == "" {
		snapshot.ParentCallID = r.mcpResultActivityParent(ctx, spec.Name, original, snapshot)
	}
	if snapshot.ParentCallID == "" {
		requesttrace.BindCall(ctx, callID)
		requesttrace.Stage(ctx, "runtime_admission")
	}
	initial := snapshot
	// Audit the trusted origin before validating optional business overrides.
	initial.TaskID, initial.ThreadID, initial.StepID, initial.WorkspaceID = "", "", "", ""
	state := executionObservation{binding: snapshot, entryBinding: snapshot, started: received, originals: map[string]string{}}
	created := activity.Event{Binding: initial, Kind: "call.created", Status: "created", ToolName: spec.Name, Title: spec.Title}
	if initial.ParentCallID == "" {
		created.Request = &activity.Payload{State: "pending"}
		created.Response = &activity.Payload{State: "pending"}
	}
	if initial.ParentCallID == "" && resolveErr == nil && !activity.IsDiagnostic(ctx) && !activity.IsLocalManagement(ctx) && initial.ConversationID != "" {
		stamp := received.UTC()
		created.RequestReceivedAt = &stamp
	}
	initialEvents := []activity.Event{created}
	if resolveErr == nil {
		payloadCtx, payloadCancel := context.WithTimeout(context.Background(), 2*time.Second)
		if payloadEvent, ok := r.executionPayloadEvent(payloadCtx, initial, spec.Name, "request", original, r.executionRedactor(original)); ok {
			initialEvents = append(initialEvents, payloadEvent)
		}
		payloadCancel()
	}
	if err = r.appendExecutions(initialEvents...); err != nil {
		if errors.Is(err, activity.ErrAppendCapacity) {
			return nil, r.executionError(err, state)
		}
		return nil, toolError("AUDIT_UNAVAILABLE", "The execution journal is unavailable; the tool was not dispatched.", "runtime")
	}
	defer func() {
		binding := state.binding
		if binding.Validate() != nil {
			binding = initial
		}
		if recovered := recover(); recovered != nil {
			result = nil
			returnErr = r.executionError(toolError("TOOL_PANIC", "Tool handler panicked; the side-effect result is unknown. Verify it before retrying.", "runtime"), state)
			if auditErr := r.appendExecution(activity.Event{Binding: binding, Kind: "call.completed", ToolName: spec.Name, Status: "unknown", ErrorCode: "TOOL_PANIC", Summary: returnErr.Error()}); auditErr != nil {
				returnErr = errors.Join(returnErr, fmt.Errorf("panic outcome could not be persisted: %w", auditErr))
			}
		}
		redactor := r.executionRedactor(original)
		// SDK and Bridge adapters persist the final envelope once, after adding the
		// service catalog and trusted user insertions. Direct Runtime callers have
		// no adapter and retain their actual returned result here.
		if !bindResponseAudit(ctx, binding, spec.Name, redactor, received, rpcReturnStatus(result, returnErr)) {
			if returnErr == nil {
				r.commitStructuredDelivery(binding, result)
			}
			value := map[string]any{"result": result, "isError": returnErr != nil || resultReportsFailure(result)}
			if returnErr != nil {
				value["error"] = returnErr.Error()
				var detailed *ToolError
				if errors.As(returnErr, &detailed) {
					value["error_details"] = detailed.Details
				}
			}
			r.recordExecutionPayload(binding, spec.Name, "response", value, redactor)
			if auditErr := r.recordRPCReturn(binding, spec.Name, received, result, returnErr); auditErr != nil {
				if returnErr != nil {
					returnErr = errors.Join(returnErr, fmt.Errorf("RPC audit persistence failed; verify side effects before retrying: %w", auditErr))
				} else {
					if result == nil {
						result = Result{}
					}
					result["activity_warning"] = "RPC returned, but its timing record could not be saved. Verify side effects before retrying."
				}
			}
		}
	}()
	fail := func(failure error) (Result, error) {
		_, failure, metadata := r.executionOutcome(spec.Name, original, nil, failure, state, nil)
		event := activity.Event{Binding: state.binding, Kind: "call.completed", Status: "failed", ToolName: spec.Name, Title: spec.Title, ElapsedMS: time.Since(state.started).Milliseconds(), Summary: r.executionRedactor(original).Text(failure.Error(), 4096)}
		if event.Binding.Validate() != nil {
			event.Binding = initial
		}
		event.ToolExecution = metadata
		event.Title = executionErrorTitle(spec.Name, spec.Title, failure)
		if errors.Is(failure, context.Canceled) {
			event.Status = "cancelled"
		}
		var toolErr *ToolError
		if errors.As(failure, &toolErr) {
			event.ErrorCode = toolErr.Code
		}
		if spec.Name == "apply_patch" {
			event.FileEdit = r.fileEditDetails(original, nil, state, failure)
		}
		if auditErr := r.appendExecution(event); auditErr != nil {
			failure = errors.Join(failure, fmt.Errorf("rejected call could not be persisted: %w", auditErr))
		}
		if spec.Name == "mcp_tool_call" {
			r.finishManagedMCPRetry(state.binding, original, event.Status)
		}
		return nil, r.executionError(failure, state)
	}
	if resolveErr != nil {
		if errors.Is(resolveErr, activity.ErrConversationDeleted) {
			return fail(toolError("CONVERSATION_TERMINATED", activity.ConversationTerminatedMessage, "permission"))
		}
		return fail(toolError("CONVERSATION_BINDING_ERROR", resolveErr.Error(), "validation"))
	}
	if err = r.checkConversationGate(ctx, snapshot.ConversationID); err != nil {
		return fail(err)
	}
	if _, supplied := original["conversation_id"]; supplied {
		return fail(toolError("INVALID_ARGUMENT", "conversation_id is transport-owned and is not a tool argument", "validation"))
	}
	if rejection, _ := ctx.Value(rejectedExecutionKey{}).(string); rejection != "" {
		return fail(toolError("INVALID_ARGUMENT", rejection, "validation"))
	}
	if err = r.requireBuiltinToolVisible(ctx, spec.Name); err != nil {
		return fail(err)
	}
	if err = r.validateToolArguments(spec.Name, original); err != nil {
		return fail(err)
	}
	if spec.Handler == nil {
		return fail(toolError("UNKNOWN_TOOL", "tool has no handler", "validation"))
	}
	args, err := cloneExecutionArguments(original)
	if err != nil {
		return fail(toolError("INVALID_ARGUMENT", "tool arguments must be JSON-compatible", "validation"))
	}
	if spec.Name != "insertion_ack" {
		r.reserveInsertion(ctx, snapshot, received)
	}
	if isTaskLifecycleTool(spec.Name) && (taskLifecycleAction(spec.Name, stringArg(args, "action")) == "create" || stringArg(args, "workspace_id") != "") {
		workspaceID := stringArg(args, "workspace_id")
		if workspaceID == "" && stringArg(args, "project") == "" {
			workspaceID = snapshot.WorkspaceID
		}
		selected, selectErr := r.workspaceRegistry.Select(ctx, workspaceID, stringArg(args, "project"))
		if selectErr != nil {
			return fail(workspaceFailure(selectErr, initial, nil))
		}
		args["workspace_id"] = selected.ID
	}
	snapshot.RetryOfCallID = stringArg(args, "retry_of_call_id")
	if snapshot.RetryOfCallID != "" {
		previous, lookupErr := r.activity.Call(ctx, snapshot.RetryOfCallID)
		if lookupErr != nil {
			return fail(toolError("INVALID_RETRY", "retry_of_call_id was not found", "validation"))
		}
		if previous.ConversationID != initial.ConversationID || previous.SourceOwnerKey != "" && previous.SourceOwnerKey != initial.SourceOwnerKey || previous.Status == "unknown" || !activity.CallTerminal(previous.Status) {
			return fail(toolError("INVALID_RETRY", "Retry must reference a terminal, confirmed call in the same conversation. Verify unknown side effects before issuing a new request.", "validation"))
		}
	}
	ctx = activity.WithExecutionScope(ctx, snapshot)
	state, err = r.prepareObservedExecution(ctx, spec.Name, args)
	state.started = received
	if err != nil {
		return fail(err)
	}
	r.verifyInsertionTarget(ctx, state.binding)
	if state.binding.Label == "" {
		state.binding.Label = spec.Title
	}
	if err = r.validateSessionOwnership(ctx, spec.Name, args, state.binding); err != nil {
		return fail(err)
	}
	if err = r.conversations.Link(ctx, state.binding.ConversationID, state.binding.TaskID, state.binding.WorkspaceID); err != nil {
		return fail(err)
	}
	r.updateConversationName(ctx, state.binding.ConversationID, spec.Name, args)
	description := r.describeExecution(spec.Name, args, state)
	if err = r.appendExecution(activity.Event{Binding: state.binding, Kind: "call.bound", ToolName: spec.Name, Title: description, ParameterSummary: r.executionParameters(spec.Name, args), DisplayCommand: r.executionRedactor(args).Text(stringArg(args, "cmd"), 4096), Summary: description}); err != nil {
		return fail(err)
	}
	if err = r.emptySessionLists.reject(state.binding, spec.Name, args); err != nil {
		return fail(err)
	}
	if spec.Name == "apply_patch" {
		if err = r.appendExecution(activity.Event{Binding: state.binding, Kind: "file.requested", ToolName: spec.Name, FileEdit: r.fileEditDetails(args, nil, state, nil)}); err != nil {
			return fail(err)
		}
	}
	r.executionMu.Lock()
	if err = r.executionAdmissionLocked(ctx, state.binding, spec.Name, stringArg(args, "action"), callID); err != nil {
		r.executionMu.Unlock()
		return fail(err)
	}
	facts := r.executionFacts(spec.Name, args, state)
	if err = r.emergencyWriteAdmissionLocked(facts.ReadOnly); err != nil {
		r.executionMu.Unlock()
		return fail(err)
	}
	permissionCtx, endPermission := requesttrace.StartSpan(ctx, "permission.check")
	decision, err := r.permissions.Decide(permissionCtx, facts)
	endPermission()
	if err != nil {
		r.executionMu.Unlock()
		return fail(err)
	}
	if local, _ := ctx.Value(localUserActionKey{}).(bool); local && decision.Effect == permission.Ask {
		decision.Effect, decision.RuleID, decision.Reason = permission.Allow, "local-user-action", "已认证本地控制面板明确发起的固定管理操作。"
	}
	prepared := &preparedExecution{modelOutput: modelProjectionRequested(ctx) || args["max_response_bytes"] != nil || args["cursor"] != nil, readOnly: facts.ReadOnly, spec: spec, args: args, state: state, source: activity.SourceFromContext(ctx), decision: decision, outputPolicy: outputPolicy}
	if decision.Effect == permission.Deny {
		r.executionMu.Unlock()
		return fail(toolErrorDetails("PERMISSION_DENIED", decision.Reason, "permission", map[string]any{"rule_id": decision.RuleID, "mode": decision.Mode, "permission": decision, "executed": false}))
	}
	if spec.Name == "apply_patch" {
		// Never hold the global admission lock while reading a multi-file patch.
		// Approval binds this preflight revision; ApplyPatch rechecks it under
		// the same ordered path locks before its first filesystem mutation.
		r.executionMu.Unlock()
		var request toolfile.ApplyPatchRequest
		decodeErr := decodeToolInput(spec.Name, args, &request)
		if decodeErr != nil {
			return fail(decodeErr)
		}
		request.Binding = state.binding
		preview, previewErr := r.files.PreviewApplyPatch(ctx, request)
		if previewErr != nil {
			var original *ToolError
			if errors.As(previewErr, &original) {
				copy := *original
				copy.Details = maps.Clone(original.Details)
				if copy.Details == nil {
					copy.Details = map[string]any{}
				}
				copy.Details["operation_status"], copy.Details["effect_state"], copy.Details["executed"] = "failed", "none", false
				copy.Details["retry_safe"] = original.Category == "validation" || original.Category == "conflict"
				return fail(errors.Join(&copy, previewErr))
			}
			return fail(errors.Join(toolErrorDetails("PATCH_PREFLIGHT_FAILED", previewErr.Error(), "runtime", map[string]any{"operation_status": "failed", "effect_state": "none", "retry_safe": false, "executed": false}), previewErr))
		}
		prepared.patchPreview = preview
		args["expected_patch_revision"] = preview["source_revision"]
		r.executionMu.Lock()
		if err = r.executionAdmissionLocked(ctx, state.binding, spec.Name, stringArg(args, "action"), callID); err != nil {
			r.executionMu.Unlock()
			return fail(err)
		}
		if err = r.revalidatePermission(ctx, prepared); err != nil {
			r.executionMu.Unlock()
			return fail(err)
		}
	}
	if isDeviceMCPBusinessTool(spec.Name) {
		// Catalog discovery may start a third-party transport. Do not hold the
		// global execution lock while preparing the fixed request.
		r.executionMu.Unlock()
		err = r.prepareMCPExecution(ctx, prepared)
		if err != nil {
			return fail(err)
		}
		r.executionMu.Lock()
		if err = r.executionAdmissionLocked(ctx, state.binding, spec.Name, stringArg(args, "action"), callID); err != nil {
			r.executionMu.Unlock()
			return fail(err)
		}
		if err = r.revalidatePermission(ctx, prepared); err != nil {
			r.executionMu.Unlock()
			return fail(err)
		}
	}
	if err = r.emergencyWriteAdmissionLocked(prepared.readOnly); err != nil {
		r.executionMu.Unlock()
		return fail(err)
	}
	if err = r.freezeSessionSelection(ctx, prepared); err != nil {
		r.executionMu.Unlock()
		return fail(err)
	}
	if decision.Effect == permission.Ask {
		if len(r.pendingCalls) >= 128 {
			r.executionMu.Unlock()
			return fail(toolError("APPROVAL_LIMIT", "Too many pending approvals; resolve or reject existing requests first.", "resource_limit"))
		}
		operation := description
		if prepared.patchPreview != nil {
			operation += "\n" + stringArg(prepared.patchPreview, "diff")
		}
		if command := stringArg(args, "cmd"); command != "" {
			operation = command
		}
		redactor := r.executionRedactor(args)
		a := permission.Approval{Reviewer: decision.Settings.Reviewer, Settings: &decision.Settings, Binding: state.binding, Tool: spec.Name, Action: stringArg(args, "action"), Operation: redactor.Text(operation, 16384), ScopeDescription: redactor.Text(r.executionScope(prepared), 4096), RuleID: decision.RuleID, Reason: decision.Reason, Mode: decision.Mode, PolicyRevision: decision.Revision}
		if state.selected != nil {
			a.WorkspaceRevision = state.selected.RulesRevision
		}
		approval, createErr := r.permissions.Create(ctx, a)
		if createErr != nil {
			r.executionMu.Unlock()
			return fail(createErr)
		}
		prepared.approvalID = approval.ID
		r.pendingCalls[approval.ID] = prepared
		err = r.appendExecution(activity.Event{Binding: state.binding, Kind: "call.pending", Status: "pending_approval", ToolName: spec.Name, Title: description, ApprovalID: approval.ID, RuleID: decision.RuleID, PermissionMode: decision.Mode, ParameterSummary: preparedMCPExecutionSummary(prepared), Summary: decision.Reason})
		if err != nil {
			delete(r.pendingCalls, approval.ID)
			_, _ = r.permissions.Settle(ctx, approval.ID, "expired", "执行日志不可写，原操作未派发。")
		}
		r.executionMu.Unlock()
		if err != nil {
			return fail(err)
		}
		if decision.Settings.Reviewer == permission.ReviewerAuto {
			return r.autoReviewPrepared(ctx, prepared, approval)
		}
		return r.decorateExecution(Result{"status": "pending_approval", "executed": false, "approval_id": approval.ID, "approval": approval, "next_required_action": "Wait for the local user to approve or reject this fixed request. Do not change arguments or retry to bypass approval."}, prepared), nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	r.activeCalls[callID] = &liveExecution{binding: state.binding, cancel: cancel, source: prepared.source, readOnly: prepared.readOnly}
	r.executionWG.Add(1)
	r.executionMu.Unlock()
	return r.executePrepared(runCtx, prepared)
}

func cloneExecutionArguments(input map[string]any) (map[string]any, error) {
	var result map[string]any
	if err := remarshal(input, &result); err != nil {
		return nil, err
	}
	if result == nil {
		result = map[string]any{}
	}
	return result, nil
}

type rejectedExecutionKey struct{}

// RejectToolCall lets the transport retain malformed parameter attempts before
// any valid business arguments exist. It can never reach a tool handler.
func (r *Runtime) RejectToolCall(ctx context.Context, name, message string) (Result, error) {
	return r.Call(context.WithValue(ctx, rejectedExecutionKey{}, message), name, map[string]any{})
}
