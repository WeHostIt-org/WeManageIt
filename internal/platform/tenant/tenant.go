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
	"time"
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

// ArchivedQuery reads whether tenant $1 is archived (stage 8,
// docs/TENANTS.md "Archive"): an archived tenant's work does not run,
// whatever starts it. Run it as the platform; a failed read counts as
// archived, so work errs toward not running. The platform is never
// archived.
const ArchivedQuery = `SELECT COALESCE((SELECT status='archived' FROM tenants WHERE id=$1 AND id<>1),false)`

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

type confinedKey struct{}

// Confine marks ctx's database work as confined to its tenant: every
// pooled connection it takes runs as the application role, which cannot
// bypass row-level security, so the database itself keeps the work inside
// its tenant whatever the query says (docs/TENANCY.md, "Confined work").
// The tenancy gate confines requests to the modules it opens inside a
// tenant (phase TN3). Work in the platform tenant is never confined.
func Confine(ctx context.Context) context.Context {
	return context.WithValue(ctx, confinedKey{}, true)
}

// Confined reports whether ctx's work is confined to a tenant other than
// the platform.
func Confined(ctx context.Context) bool {
	if ctx == nil || ctx.Value(confinedKey{}) != true {
		return false
	}
	id, ok := From(ctx)
	return ok && id != Platform
}

type scopedKey struct{}

// Scope marks ctx's database work as seeing only the rows of the tenant it
// acts for, the platform included: every pooled connection it takes runs
// as the scoped role, which may do anything Core may to rows but is
// filtered by row-level security. It is for a module whose queries do not
// all name a tenant: its pages on the platform, and its background work,
// done once for each tenant (platform.EachTenant). Requests inside a tenant
// are confined instead (Confine), which allows less (docs/TENANCY.md,
// "Scoped work").
func Scope(ctx context.Context) context.Context {
	return context.WithValue(ctx, scopedKey{}, true)
}

// Scoped reports whether ctx's work sees only its own tenant's rows.
func Scoped(ctx context.Context) bool {
	return ctx != nil && ctx.Value(scopedKey{}) == true
}

// AsPlatform returns ctx acting for the platform and not confined, keeping
// its deadline and values otherwise. Work a tenant's request causes but
// that belongs to the platform uses it: filling a process-wide cache from
// platform tables, queueing a search document whose tenant the indexer
// reads from the row, publishing a live event that names its tenant.
func AsPlatform(ctx context.Context) context.Context {
	return context.WithValue(context.WithValue(context.WithValue(ctx, key{}, Platform), confinedKey{}, false), scopedKey{}, false)
}

type roleKey struct{}

// WithRole records the person's role in the request's tenant (owner,
// admin, operator, billing or viewer). The tenancy gate sets it on every
// request inside a tenant other than the platform.
func WithRole(ctx context.Context, role string) context.Context {
	return context.WithValue(ctx, roleKey{}, role)
}

// Role is the person's tenant role, "" in the platform tenant and for work
// no gate decided.
func Role(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	r, _ := ctx.Value(roleKey{}).(string)
	return r
}

// Manages reports whether a person with this instance role runs a module's
// settings where the request acts: an administrator on the platform, an
// Owner or Admin inside a tenant.
func Manages(ctx context.Context, instanceRole string) bool {
	if Of(ctx) == Platform {
		return instanceRole == "admin"
	}
	r := Role(ctx)
	return r == "owner" || r == "admin"
}

// WithServers limits the request to some of the tenant's servers: what the
// person's groups give holds on those only.
func WithServers(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, serversKey{}, ids)
}

// Servers are the servers the request is limited to; ok is false when it
// is not limited.
func Servers(ctx context.Context) (ids []string, ok bool) {
	ids, ok = ctx.Value(serversKey{}).([]string)
	return ids, ok
}

type serversKey struct{}

// Key is what a personal API key brings to the tenancy gate: the tenant it
// was made in (it acts there and nowhere else), its role and whether the
// session that made it had a second factor.
type Key struct {
	Tenant       ID
	Role         string
	SecondFactor bool
	// Created is when the key was made.
	Created time.Time
}

type keyKey struct{}

// WithKey records the API key a request authenticated with.
func WithKey(ctx context.Context, k Key) context.Context {
	return context.WithValue(ctx, keyKey{}, k)
}

// KeyOf is the API key a request authenticated with, if any.
func KeyOf(ctx context.Context) (Key, bool) {
	if ctx == nil {
		return Key{}, false
	}
	k, ok := ctx.Value(keyKey{}).(Key)
	return k, ok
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
