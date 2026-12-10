package tenancy

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform/tenant"
)

// Module is the tenancy module.
type Module struct {
	DB *pgxpool.Pool
	// Report is what Adopt did when Core started.
	Report  Report
	enabled atomic.Bool
}

// New adopts the tables (Adopt) and reads the capability switch. Call it
// once every other module has created its tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	r, err := Adopt(ctx, db)
	if err != nil {
		return nil, err
	}
	m := &Module{DB: db, Report: r}
	var on bool
	if err := db.QueryRow(ctx, `SELECT enabled FROM tenancy_settings`).Scan(&on); err != nil {
		return nil, err
	}
	m.enabled.Store(on)
	return m, nil
}

// Enabled reports the tenancy capability switch (tenancy_settings.enabled,
// off by default). It has no page or API in TN1, is read when Core starts,
// and changes nothing yet: requests resolve to the platform tenant either
// way. TN2 builds the Tenants pages behind it.
func (m *Module) Enabled() bool { return m != nil && m.enabled.Load() }

// Middleware gives every request a tenant before anything else runs. In
// TN1 that is always the platform tenant: there is no other tenant, and no
// header, domain or session chooses one. A request already carrying a
// tenant (an in-process call made by a job or Flow run) keeps it.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := tenant.From(r.Context()); !ok {
			r = r.WithContext(tenant.With(r.Context(), resolve(r)))
		}
		next.ServeHTTP(w, r)
	})
}

// resolve chooses a request's tenant. TN2 adds the signed-in person's
// tenant, the X-WMI-Tenant header for platform staff and the domain.
func resolve(*http.Request) tenant.ID { return tenant.Platform }
