package tenancy

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Module is the tenancy module.
type Module struct {
	DB *pgxpool.Pool
	// Report is what Adopt did when Core started.
	Report Report

	// The auth module's helpers, which the server sets (server.go); the
	// tenancy module never imports auth.

	// Recent asks for a recent sign-in or step-up on a browser session and
	// answers the request when there is none (auth.Module.Recent).
	Recent func(w http.ResponseWriter, r *http.Request) bool
	// Limited counts an attempt under a key and reports whether it is over
	// the limit (ten a minute); LimitKey is the client address bucket.
	Limited  func(key string) bool
	LimitKey func(r *http.Request) string
	// SessionID is the request's browser session (sessions.id).
	SessionID func(ctx context.Context) string
	// AccountRoute reports routes that only read or change the person's own
	// account security, allowed in every tenant.
	AccountRoute func(r *http.Request) bool
	// SecondFactor reports whether session methods include a second factor.
	SecondFactor func(amr []string) bool
	// ValidAccount and HashPassword make local accounts for invitations.
	ValidAccount func(username, password string) bool
	HashPassword func(ctx context.Context, password string) (string, error)
	// HoldsRight reports whether the request's person holds a right
	// (tenants.manage, tenants.support).
	HoldsRight func(r *http.Request, right string) bool
}

// New adopts the tables (Adopt) and prepares the tenant audit index. Call
// it once every other module has created its tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	r, err := Adopt(ctx, db)
	if err != nil {
		return nil, err
	}
	m := &Module{DB: db, Report: r}
	auditIndex(ctx, db)
	enforceOpened(ctx, db)
	// Work confined to a tenant runs as the application role; until it is
	// ready the gate serves no confined module inside a tenant.
	if r.AppRoleReady {
		platform.SetAppRole(r.AppRole)
	} else {
		platform.SetAppRole("")
	}
	return m, nil
}

// enforceOpened enforces row-level security on the tables of every opened
// module (open.go). That changes only what the application role sees:
// with no tenant set, nothing. A table this edition does not create is
// skipped; a failure is logged and tried again on the next start.
func enforceOpened(ctx context.Context, db *pgxpool.Pool) {
	modes, err := tableModes(ctx, db)
	if err != nil {
		return
	}
	for _, t := range OpenTables() {
		mode, adopted := modes[t]
		if !adopted || mode == Enforce {
			continue
		}
		if err := SetMode(ctx, db, t, Enforce); err != nil {
			slog.WarnContext(ctx, "Tenancy: row-level security was not enforced on an opened module's table; Core tries again on its next start", "table", t, "error", err)
		}
	}
}

// auditIndex indexes the audit rows of tenants other than the platform, for
// each tenant's Activity. It holds no platform rows, so it stays small, and
// it is built concurrently so a large trail keeps taking writes; a failure
// is logged and tried again on the next start.
func auditIndex(ctx context.Context, db *pgxpool.Pool) {
	var ready bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='audit' AND column_name='tenant_id')`).Scan(&ready); err != nil || !ready {
		return
	}
	if _, err := db.Exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS audit_tenant_rows ON audit(tenant_id,id) WHERE tenant_id<>1`); err != nil {
		slog.WarnContext(ctx, "Tenancy: the tenant activity index was not built; Core tries again on its next start", "error", err)
	}
}

// Enabled reports the tenancy capability switch (tenancy_settings.enabled,
// off by default). It is read from the database each time, so a change on
// one Core holds on every Core at once.
func (m *Module) Enabled(ctx context.Context) bool {
	if m == nil {
		return false
	}
	var on bool
	_ = m.DB.QueryRow(ctx, `SELECT enabled FROM tenancy_settings`).Scan(&on)
	return on
}

type provisional struct{}

// Middleware gives every request a tenant before anything else runs: the
// platform, provisionally. For a signed-in person the gate (Gate) decides
// the real one once the person is known; requests nobody signs in for
// (sign-in itself, public pages, webhooks) stay with the platform. A
// request already carrying a tenant (an in-process call made by a job or
// Flow run) keeps it, and the gate checks the person may act in it.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := tenant.From(r.Context()); !ok {
			ctx := context.WithValue(tenant.With(r.Context(), tenant.Platform), provisional{}, true)
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}
