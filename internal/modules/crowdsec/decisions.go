package crowdsec

import (
	"context"

	"wemanageit/internal/platform"
)

// DecisionService is CrowdSec decisions for other parts of WeManageIt (the
// firewall pages use it to show and lift what CrowdSec blocks). It goes
// through the same checks as the HTTP API: AddDecision and RemoveDecision
// need the Block and Unblock Addresses right, refuse protected addresses,
// wait for an approval when the CrowdSec policy asks, and are audited and
// kept as requests. They do not ask for a recent sign-in; callers acting
// on several places at once should ask for one first.
type DecisionService interface {
	// ActiveDecisions lists active decisions, newest first, across every
	// Server and connection (callers filter by what a person reads, or pass
	// a user to have it done).
	ActiveDecisions(ctx context.Context, u *platform.User, f DecisionFilter) ([]Decision, error)
	// AddDecision bans in.Value on in.Servers and in.Connections; client
	// is the requester's address, which is never banned. in.Confirm must
	// repeat in.Value.
	AddDecision(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error)
	// RemoveDecision unbans in.Value on in.Servers and in.Connections, or
	// everywhere a decision on it is held when both are empty.
	RemoveDecision(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error)
}

var _ DecisionService = (*Module)(nil)

// ActiveDecisions implements DecisionService.
func (m *Module) ActiveDecisions(ctx context.Context, u *platform.User, f DecisionFilter) ([]Decision, error) {
	return m.activeDecisions(ctx, u, f)
}

// AddDecision implements DecisionService.
func (m *Module) AddDecision(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error) {
	return m.submit(ctx, u, client, "ban", in)
}

// RemoveDecision implements DecisionService.
func (m *Module) RemoveDecision(ctx context.Context, u platform.User, client string, in ActionInput) (Request, error) {
	return m.submit(ctx, u, client, "unban", in)
}

func (m *Module) submit(ctx context.Context, u platform.User, client, op string, in ActionInput) (Request, error) {
	sub, err := m.prepare(ctx, u, client, op, in, true)
	if err != nil {
		return Request{}, err
	}
	return m.record(ctx, nil, sub)
}
