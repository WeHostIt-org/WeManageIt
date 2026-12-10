// Package tenant carries the tenant a piece of work acts for, from the
// request, job or event that started it down to every database connection
// it uses (docs/TENANCY.md).
//
// It has no dependencies, so every module can import it. The tenancy
// module (internal/tenancy) owns the tables, the policies and the request
// middleware; this package only says which tenant a context belongs to.
//
// Phase TN1 has one tenant, the platform tenant (ID 1), which owns every
// existing row. Work that names no tenant is "ambient": it still runs as
// the platform tenant, exactly as before, and is counted (Stats) so the
// paths that do not yet carry a tenant can be found before enforcement
// makes ambient work see nothing.
package tenant

import (
	"context"
	"strconv"
	"sync/atomic"
)

// ID identifies a tenant. 0 is no tenant.
type ID int64

// Platform is the operator's own tenant: the install itself, which owns
// every row that existed before tenancy.
const Platform ID = 1

// Setting is the PostgreSQL setting that holds the tenant of the current
// session. Row-level security policies read it with
// current_setting('app.tenant_id', true).
const Setting = "app.tenant_id"

// String is the ID in decimal, as the setting holds it.
func (id ID) String() string { return strconv.FormatInt(int64(id), 10) }

// Valid reports whether id names a tenant.
func (id ID) Valid() bool { return id > 0 }

type key struct{}

// With returns ctx acting for tenant id. An invalid id leaves ctx as it is.
func With(ctx context.Context, id ID) context.Context {
	if !id.Valid() {
		return ctx
	}
	return context.WithValue(ctx, key{}, id)
}

// From returns the tenant ctx acts for, and whether one was set.
func From(ctx context.Context) (ID, bool) {
	if ctx == nil {
		return 0, false
	}
	id, ok := ctx.Value(key{}).(ID)
	return id, ok && id.Valid()
}

// Of returns the tenant ctx acts for: the one set with With, or, for
// ambient work, the platform tenant (phase TN1; see the package comment).
func Of(ctx context.Context) ID {
	if id, ok := From(ctx); ok {
		return id
	}
	return Platform
}

type staffKey struct{}

// WithStaff records whether the person a request acts for is platform
// staff: someone who may act in the platform tenant (docs/TENANCY.md,
// "Platform staff and tenant members"). The tenancy gate sets it on every
// authenticated request.
func WithStaff(ctx context.Context, staff bool) context.Context {
	return context.WithValue(ctx, staffKey{}, staff)
}

// Staff reports whether ctx's person is platform staff. Work no gate has
// decided (jobs, schedules, unauthenticated requests) counts as staff, as
// everything did before tenants.
func Staff(ctx context.Context) bool {
	v, ok := ctx.Value(staffKey{}).(bool)
	return !ok || v
}

// Counters of database connections handed out, by whether the work that
// took them carried a tenant. They are process-wide and only grow.
var explicit, ambient atomic.Int64

// Counts are the connection counters (see Note).
type Counts struct {
	// Explicit connections were taken by work that carried a tenant.
	Explicit int64 `json:"explicit"`
	// Ambient connections were taken by work that carried none; they ran
	// as the platform tenant.
	Ambient int64 `json:"ambient"`
}

// Note records that a database connection was taken for ctx and returns
// the tenant it runs as.
func Note(ctx context.Context) ID {
	if id, ok := From(ctx); ok {
		explicit.Add(1)
		return id
	}
	ambient.Add(1)
	return Platform
}

// Stats returns the connection counters.
func Stats() Counts { return Counts{Explicit: explicit.Load(), Ambient: ambient.Load()} }
