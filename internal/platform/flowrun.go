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
