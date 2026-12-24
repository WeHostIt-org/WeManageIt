package tenancy

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/onboarding"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The welcome page and tours inside a tenant (docs/ONBOARDING.md, "In A
// Tenant"). Each member's state is their own in this tenant: someone in two
// tenants is welcomed in each. Tenant Admins write their own welcome
// message; the platform's message, checklist and version are never shown
// to a tenant. Getting started (onboarding.go) is the tenant's checklist.

func tenantPerson(r *http.Request, a Access) onboarding.Person {
	return onboarding.Person{ID: platform.CurrentUser(r).ID, Tenant: a.Tenant, Quiet: a.Support != nil}
}

func (m *Module) showMyOnboarding(w http.ResponseWriter, r *http.Request, a Access) {
	s, err := onboarding.Load(tenant.AsPlatform(r.Context()), m.DB, tenantPerson(r, a))
	if err != nil {
		platform.Error(w, 500, "Could not load your onboarding")
		return
	}
	platform.JSON(w, 200, s)
}

// MyOnboarding is the member's own state in the tenant.
func (m *Module) MyOnboarding(w http.ResponseWriter, r *http.Request) {
	if a, ok := inTenant(w, r); ok {
		m.showMyOnboarding(w, r, a)
	}
}

// writable refuses support access, which is read-only, and a suspended
// tenant.
func writable(w http.ResponseWriter, a Access) bool {
	if a.Support != nil {
		platform.Error(w, 403, "Support access is read-only")
		return false
	}
	if a.Status == "suspended" {
		platform.JSON(w, 403, map[string]any{"error": suspendedNotice, "suspended": true})
		return false
	}
	return true
}

func (m *Module) changeMyOnboarding(w http.ResponseWriter, r *http.Request, a Access, fn func(pgx.Tx, onboarding.Person) error) {
	ctx := tenant.AsPlatform(r.Context())
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if err = fn(tx, tenantPerson(r, a)); err == nil {
		err = tx.Commit(ctx)
	}
	switch {
	case err == nil:
		m.showMyOnboarding(w, r, a)
	case onboarding.Invalid(err):
		platform.Error(w, 400, err.Error())
	default:
		platform.Error(w, 500, "Could not save your onboarding")
	}
}

// PutMyOnboarding changes the member's own state.
func (m *Module) PutMyOnboarding(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok || !writable(w, a) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in onboarding.Change
	if !platform.Decode(w, r, &in) {
		return
	}
	m.changeMyOnboarding(w, r, a, func(tx pgx.Tx, p onboarding.Person) error {
		return onboarding.Apply(tenant.AsPlatform(r.Context()), tx, p, in)
	})
}

// ResetMyOnboarding starts the member's own onboarding again.
func (m *Module) ResetMyOnboarding(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok || !writable(w, a) {
		return
	}
	m.changeMyOnboarding(w, r, a, func(tx pgx.Tx, p onboarding.Person) error {
		return onboarding.Reset(tenant.AsPlatform(r.Context()), tx, p)
	})
}

// PutMyTour remembers what the member did with a tour.
func (m *Module) PutMyTour(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok || !writable(w, a) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in onboarding.TourInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.changeMyOnboarding(w, r, a, func(tx pgx.Tx, p onboarding.Person) error {
		return onboarding.SaveTour(tenant.AsPlatform(r.Context()), tx, p, r.PathValue("id"), in.Version, in.Outcome)
	})
}

// OnboardingSettings are the tenant's own.
func (m *Module) OnboardingSettings(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	s, err := onboarding.LoadSettings(tenant.AsPlatform(r.Context()), m.DB, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the onboarding settings")
		return
	}
	platform.JSON(w, 200, s)
}

// changeOnboarding runs one audited change by a Tenant Admin.
func (m *Module) changeOnboarding(w http.ResponseWriter, r *http.Request, a Access, action string, fn func(pgx.Tx) (details any, err error)) bool {
	ctx := tenant.AsPlatform(r.Context())
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return false
	}
	defer tx.Rollback(ctx)
	details, err := fn(tx)
	if err == nil {
		err = entry(ctx, tx, a.Tenant, platform.Entry(r, action, a.Slug, "success", details))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if errors.Is(err, onboarding.ErrChanged) {
		platform.Error(w, 409, err.Error())
		return false
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the change")
		return false
	}
	return true
}

// PutOnboardingSettings saves the tenant's own welcome message, links and
// switches.
func (m *Module) PutOnboardingSettings(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !writable(w, a) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	in := onboarding.Defaults()
	in.Version = 0 // the one read, which the save must name
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := in.Normalize()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.changeOnboarding(w, r, a, "tenancy.onboarding.settings", func(tx pgx.Tx) (any, error) {
		before, after, err := onboarding.SaveSettings(tenant.AsPlatform(r.Context()), tx, a.Tenant, in)
		in = after
		return map[string]any{"before": before, "after": after}, err
	}) {
		platform.JSON(w, 200, in)
	}
}

// ResetOnboarding starts onboarding again for everyone in the tenant.
func (m *Module) ResetOnboarding(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !writable(w, a) {
		return
	}
	var out onboarding.ResetResult
	if m.changeOnboarding(w, r, a, "tenancy.onboarding.reset", func(tx pgx.Tx) (any, error) {
		var err error
		out.People, err = onboarding.ResetEveryone(tenant.AsPlatform(r.Context()), tx, a.Tenant)
		return out, err
	}) {
		platform.JSON(w, 200, out)
	}
}
