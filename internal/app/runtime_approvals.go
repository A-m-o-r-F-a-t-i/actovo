package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/A-m-o-r-F-a-t-i/actovo/internal/activity"
	"github.com/A-m-o-r-F-a-t-i/actovo/internal/permission"
)

func (r *Runtime) RuntimeApprovals(ctx context.Context, status string, offset, limit int) (Result, error) {
	r.expirePendingApprovals(ctx)
	items, err := r.permissions.Approvals(ctx)
	if err != nil {
		return nil, err
	}
	filtered := []permission.Approval{}
	for _, item := range items {
		if status == "" || status == item.Status {
			filtered = append(filtered, item)
		}
	}
	if offset < 0 || offset > 20000 {
		return nil, errors.New("invalid approval offset")
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	start := min(offset, len(filtered))
	end := min(start+limit, len(filtered))
	return Result{"approvals": filtered[start:end], "total": len(filtered), "has_more": end < len(filtered), "next_offset": end}, nil
}
func (r *Runtime) RuntimeApprovalRequest(ctx context.Context, id string) (Result, error) {
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	a, err := r.permissions.Approval(ctx, id)
	if err != nil {
		return nil, err
	}
	result := Result{"approval": a, "request_available": false}
	if p := r.pendingCalls[id]; p != nil && a.Status == "pending" {
		raw, err := json.MarshalIndent(p.args, "", "  ")
		if err != nil {
			return nil, err
		}
		result["request_available"] = true
		result["fixed_request"] = r.executionRedactor(p.args).Text(string(raw), 1<<20)
		result["rule_preview"] = permission.Rule{Tool: p.spec.Name, Action: stringArg(p.args, "action"), WorkspaceID: p.state.binding.WorkspaceID, Effect: permission.Allow, Reason: "允许当前工作区的此类工具操作。"}
	}
	return result, nil
}
func (r *Runtime) RuntimeApprovalDecision(ctx context.Context, id, action string, allowWorkspace bool) (Result, error) {
	return r.runtimeApprovalDecision(ctx, id, action, allowWorkspace, permission.ReviewerUser)
}
func (r *Runtime) runtimeApprovalDecision(ctx context.Context, id, action string, allowWorkspace bool, reviewer string) (Result, error) {
	if action != "approve" && action != "reject" {
		return nil, errors.New("invalid approval decision")
	}
	r.executionMu.Lock()
	a, err := r.permissions.Approval(ctx, id)
	if err != nil {
		r.executionMu.Unlock()
		return nil, err
	}
	if a.Status != "pending" {
		r.executionMu.Unlock()
		return Result{"approval": a, "already_decided": true, "dispatched": false}, nil
	}
	selectedReviewer := a.Reviewer
	if selectedReviewer == "" {
		selectedReviewer = permission.ReviewerUser
	}
	if action == "approve" && reviewer != selectedReviewer {
		r.executionMu.Unlock()
		return nil, errors.New("approval is assigned to another reviewer")
	}
	actor := "local_user"
	if reviewer == permission.ReviewerAuto {
		actor = permission.ReviewerAuto
	}
	p := r.pendingCalls[id]
	cancelPending := func(reason string, failure error) (Result, error) {
		settled, settleErr := r.permissions.SettleReviewed(ctx, id, "expired", reason, actor)
		delete(r.pendingCalls, id)
		result := Result{"approval": settled, "dispatched": false, "executed": false}
		var toolErr *ToolError
		if errors.As(failure, &toolErr) {
			result["code"] = toolErr.Code
			result["retryable"] = toolErr.Retryable
			result["message"] = toolErr.Message
			for key, value := range toolErr.Details {
				if _, reserved := result[key]; !reserved {
					result[key] = value
				}
			}
		}
		redactor := r.executionRedactor(nil)
		if p != nil {
			redactor = r.executionRedactor(p.args)
		}
		r.executionMu.Unlock()
		r.recordExecutionPayload(a.Binding, a.Tool, "response", map[string]any{"result": result, "isError": true}, redactor)
		_ = r.appendExecution(activity.Event{Binding: a.Binding, Kind: "call.completed", ToolName: a.Tool, ApprovalID: id, Status: "cancelled", ErrorCode: stringArg(result, "code"), Summary: reason})
		return result, settleErr
	}
	if action == "reject" {
		summary := "用户拒绝，原操作未执行。"
		if reviewer == permission.ReviewerAuto {
			summary = "自动审查拒绝，原操作未执行。"
			if a.ReviewReason != "" {
				summary = a.ReviewReason
			}
		}
		settled, settleErr := r.permissions.SettleReviewed(ctx, id, "rejected", summary, actor)
		delete(r.pendingCalls, id)
		r.executionMu.Unlock()
		_ = r.appendExecution(activity.Event{Binding: a.Binding, Kind: "call.completed", ToolName: a.Tool, ApprovalID: id, Status: "cancelled", Summary: summary})
		return Result{"approval": settled, "dispatched": false, "executed": false}, settleErr
	}
	if p == nil {
		return cancelPending("原始固定请求不在当前服务中，不能安全恢复，未自动执行。", nil)
	}
	if err = r.emergencyWriteAdmissionLocked(p.readOnly); err != nil {
		return cancelPending(err.Error(), err)
	}
	if p.state.selected != nil {
		current, lookupErr := r.workspaceRegistry.Select(ctx, p.state.selected.ID, "")
		if lookupErr != nil || current.RulesRevision != p.state.selected.RulesRevision {
			return cancelPending("工作区规则已变化，原批准失效，操作未执行。", nil)
		}
	}
	if err = r.revalidatePrepared(ctx, p); err != nil {
		return cancelPending(err.Error(), err)
	}
	if err = r.executionAdmissionLocked(ctx, p.state.binding, p.spec.Name, stringArg(p.args, "action"), p.state.binding.CallID); err != nil {
		return cancelPending(err.Error(), err)
	}
	a, claimed, claimErr := r.permissions.ClaimReviewed(ctx, id, allowWorkspace, reviewer)
	if claimErr != nil {
		if errors.Is(claimErr, permission.ErrApprovalExpired) {
			return cancelPending("审批已过期或权限策略已变化，原操作未执行。", nil)
		}
		r.executionMu.Unlock()
		return nil, claimErr
	}
	if !claimed {
		r.executionMu.Unlock()
		return Result{"approval": a, "already_decided": true, "dispatched": false}, nil
	}
	delete(r.pendingCalls, id)
	p.decision.Revision = a.PolicyRevision
	if a.GrantedRuleID != "" {
		p.decision.RuleID = a.GrantedRuleID
	}
	parentCtx := r.commandCtx
	if reviewer == permission.ReviewerAuto {
		parentCtx = ctx
		p.approvalInline = true
	}
	runCtx, cancel := context.WithCancel(parentCtx)
	r.activeCalls[p.state.binding.CallID] = &liveExecution{binding: p.state.binding, cancel: cancel, source: p.source, readOnly: p.readOnly}
	r.executionWG.Add(1)
	r.executionMu.Unlock()
	if reviewer == permission.ReviewerAuto {
		return r.executePrepared(runCtx, p)
	}
	go func() { _, _ = r.executePrepared(runCtx, p) }()
	return Result{"approval": a, "dispatched": true}, nil
}
func (r *Runtime) expirePendingApprovals(ctx context.Context) {
	r.executionMu.Lock()
	defer r.executionMu.Unlock()
	policy, err := r.permissions.Get(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for id, p := range r.pendingCalls {
		a, err := r.permissions.Approval(ctx, id)
		if err != nil {
			continue
		}
		if a.Status == "pending" && now.Before(a.ExpiresAt) && a.PolicyRevision == policy.Revision {
			continue
		}
		if a.Status == "pending" {
			a, err = r.permissions.Settle(ctx, id, "expired", "审批到期或权限策略已变化，操作未执行。")
			if err != nil {
				continue
			}
		}
		delete(r.pendingCalls, id)
		_ = r.appendExecution(activity.Event{Binding: p.state.binding, Kind: "call.completed", ToolName: p.spec.Name, ApprovalID: id, Status: "cancelled", Summary: a.Summary})
	}
}
