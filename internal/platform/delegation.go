package platform

import "context"

// Delegation marks a request that runs with a higher role than the
// caller's own because a permission or right allows this one operation.
// Grant names what allowed it, such as "stack:<id>:execute" or
// "right:deployment.operate"; Jobs records it so the worker can check it
// again when the execution runs. Role is the caller's own role.
type Delegation struct {
	Grant string
	Role  string
}

type delegationKey struct{}

func WithDelegation(ctx context.Context, d Delegation) context.Context {
	return context.WithValue(ctx, delegationKey{}, d)
}

func DelegationFrom(ctx context.Context) (Delegation, bool) {
	d, ok := ctx.Value(delegationKey{}).(Delegation)
	return d, ok && d.Grant != ""
}

// WithoutDelegation drops a delegation from ctx, for requests made on the
// caller's behalf that must be authorized afresh (MCP tool calls).
func WithoutDelegation(ctx context.Context) context.Context {
	return context.WithValue(ctx, delegationKey{}, Delegation{})
}

// RaisedWithoutGrant reports a delegation that raised someone's role
// without naming the permission or right that allowed it. Nothing queued
// under it could be checked again, so callers refuse it. WithoutDelegation
// (no role) is not one.
func RaisedWithoutGrant(ctx context.Context) bool {
	d, ok := ctx.Value(delegationKey{}).(Delegation)
	return ok && d.Grant == "" && d.Role != ""
}
