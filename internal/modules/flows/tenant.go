package flows

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/tenant"
)

// A Flow's runs are its tenant's work (TN5, docs/TENANCY.md "Background
// work"): every run is queued, and runs, with the Flow's own tenant in its
// context, read from its row, whatever started it (a request, a Schedule,
// an event, a listener, a poll, a retry, a sub-Flow call). The tenant gate
// in front of the agents then treats its server work as that tenant's.
// The platform may start a tenant's Flow, which then runs as that tenant;
// work of one tenant never starts another tenant's Flow or the platform's.

// errFlowElsewhere is the one answer for a Flow of another tenant, which
// a tenant's work cannot tell from a missing one.
var errFlowElsewhere = errors.New("Flow not found")

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// asFlowTenant is ctx for work of Flow id: its tenant set to the Flow's.
// Work of a tenant other than the platform reaches only its own tenant's
// Flows. A Flow that no longer exists keeps ctx as it is.
func asFlowTenant(ctx context.Context, q rowQuerier, id string) (context.Context, error) {
	if id == "" {
		return ctx, nil
	}
	var of tenant.ID
	if err := q.QueryRow(tenant.AsPlatform(ctx), `SELECT tenant_id FROM flows WHERE id::text=$1`, id).Scan(&of); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ctx, nil
		}
		return ctx, err
	}
	if caller := tenant.Of(ctx); caller != tenant.Platform && caller != of {
		return ctx, errFlowElsewhere
	}
	return tenant.With(ctx, of), nil
}

// runsAsItsTenant refuses a run whose context's tenant is not its Flow's:
// the last check before a run starts, whichever path queued it.
func runsAsItsTenant(ctx context.Context, q rowQuerier, id string) error {
	if id == "" {
		return nil
	}
	var of tenant.ID
	err := q.QueryRow(tenant.AsPlatform(ctx), `SELECT tenant_id FROM flows WHERE id::text=$1`, id).Scan(&of)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if of != tenant.Of(ctx) {
		return errors.New("This run is not its Flow's tenant's, so it was not started")
	}
	return nil
}
