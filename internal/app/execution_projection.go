package app

import (
	"maps"
)

func (r *Runtime) decorateExecution(result Result, p *preparedExecution) Result {
	r.retainFileOutputFailure(p, result)
	if p.structuredResume == nil && p.outputFailure == nil {
		r.rememberCapabilityAccess(p.state.binding, p.spec.Name, p.args, result)
	}
	projected := result
	if p.modelOutput {
		result = r.prepareModelOutput(p, result)
		result = compactPrerequisiteProjection(result)
		projected = r.applyStructuredOutputPolicy(p, result)
	}
	decorated := executionResultEnvelope(projected, p)
	if guidance := r.executionGuidance(p.spec.Name, p.args, p.state, projected, false); len(guidance) > 0 {
		decorated["agentdock_guidance"] = guidance
	}
	if p.modelOutput {
		decorated = r.finishModelOutput(p, r.applyToolOutputPolicy(p, decorated))
	}
	r.recordContinuationOrigin(p, decorated)
	return decorated
}

// Attach immutable execution facts without retaining, projecting, or otherwise
// consuming the result. Canonical validation and delivery share this envelope.
func executionResultEnvelope(result Result, p *preparedExecution) Result {
	decorated := maps.Clone(result)
	if decorated == nil {
		decorated = Result{}
	}
	for key, value := range bindingArguments(p.state.binding) {
		if value != "" {
			// Context reports its selected scope; the immutable root retains the
			// entry scope in the journal, even when this call changes continuation.
			if key == "workspace_id" && p.spec.Name == "agentdock_context" && stringArg(result, key) != "" {
				continue
			}
			decorated[key] = value
		}
	}
	if p.state.target != nil {
		decorated["workspace_target"] = *p.state.target
	}
	if p.approvalID != "" {
		decorated["approval_id"] = p.approvalID
	}
	decorated["permission"] = p.decision
	decorated["binding_quality"] = p.state.binding.BindingQuality
	return decorated
}
