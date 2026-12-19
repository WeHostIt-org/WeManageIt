package platform

import "context"

type flowRunKey struct{}

// WithFlowRun marks ctx as a call a Flow run makes into Core's own API
// (WeManageIt nodes, the MCP Client's This WeManageIt), for the Flow
// flowID. Only the Flows engine sets it, in process: no request from
// outside carries it. Routes that are otherwise for administrators, such as
// sending a Flow alert, let a run's owner through when it is there.
func WithFlowRun(ctx context.Context, flowID string) context.Context {
	return context.WithValue(ctx, flowRunKey{}, flowID)
}

// WithoutFlowRun drops the mark, for calls made on the run's behalf that
// must be checked as the user alone.
func WithoutFlowRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, flowRunKey{}, "")
}

// FlowRun is the Flow whose run made the call under ctx, if one did.
func FlowRun(ctx context.Context) (string, bool) {
	id, _ := ctx.Value(flowRunKey{}).(string)
	return id, id != ""
}

type approvedStepKey struct{}

// ApprovedStepInfo is an Approval that allowed a Flow node's call: who
// approved it (name and account) and the fingerprint of what it showed,
// which the route compares with what it would do now.
type ApprovedStepInfo struct {
	By, ByID, Fingerprint string
}

// WithApprovedStep marks ctx as a Flow node's call that an Approval of
// exactly this call allowed. Only a Flows node that asked for that
// Approval (with a recent sign-in) sets it, in process. A route that
// otherwise needs the person's recent sign-in, which a run cannot give,
// may take it instead, after checking the approver and the fingerprint.
func WithApprovedStep(ctx context.Context, s ApprovedStepInfo) context.Context {
	return context.WithValue(ctx, approvedStepKey{}, s)
}

// ApprovedStep is the Approval behind the Flow node's call under ctx, if
// any. It is only there together with WithFlowRun, an approver's account
// and a fingerprint.
func ApprovedStep(ctx context.Context) (ApprovedStepInfo, bool) {
	s, _ := ctx.Value(approvedStepKey{}).(ApprovedStepInfo)
	_, flow := FlowRun(ctx)
	return s, s.ByID != "" && s.Fingerprint != "" && flow
}
