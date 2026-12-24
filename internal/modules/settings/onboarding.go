package settings

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/datetime"
	"wemanageit/internal/onboarding"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/version"
)

// Onboarding (docs/ONBOARDING.md): the welcome page, the setup checklist,
// tours and What's New. The /api/me routes read and write only the
// signed-in person's own state; there is no way to name another person.
// Tenants have their own routes (internal/tenancy/welcome.go).
func (m *Module) registerOnboarding(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/me/onboarding", m.myOnboarding)
	mux.HandleFunc("PUT /api/me/onboarding", m.saveMyOnboarding)
	mux.HandleFunc("DELETE /api/me/onboarding", m.resetMyOnboarding)
	mux.HandleFunc("PUT /api/me/onboarding/items/{key}", m.setMyOnboardingItem)
	mux.HandleFunc("PUT /api/me/onboarding/tours/{id}", m.setMyTour)
	mux.HandleFunc("GET /api/me/onboarding/whats-new", m.myWhatsNew)
	mux.HandleFunc("GET /api/onboarding/health", m.installHealth)
	mux.HandleFunc("GET /api/onboarding/settings", m.onboardingSettings)
	mux.HandleFunc("PUT /api/onboarding/settings", m.saveOnboardingSettings)
	mux.HandleFunc("POST /api/onboarding/reset", m.resetOnboarding)
}

func onboardingPerson(r *http.Request) onboarding.Person {
	u := platform.CurrentUser(r)
	return onboarding.Person{ID: u.ID, Role: u.Role, Tenant: tenant.Platform}
}

func (m *Module) myOnboarding(w http.ResponseWriter, r *http.Request) {
	s, err := onboarding.Load(r.Context(), m.DB, onboardingPerson(r))
	if err != nil {
		platform.Error(w, 500, "Could not load your onboarding")
		return
	}
	platform.JSON(w, 200, s)
}

// changeOnboarding runs one change to the person's own state and answers
// with all of it. Like Sections, these are preferences, so not audited.
func (m *Module) changeOnboarding(w http.ResponseWriter, r *http.Request, fn func(pgx.Tx, onboarding.Person) error) {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save your onboarding")
		return
	}
	defer tx.Rollback(ctx)
	if err = fn(tx, onboardingPerson(r)); err == nil {
		err = tx.Commit(ctx)
	}
	switch {
	case err == nil:
		m.myOnboarding(w, r)
	case onboarding.Invalid(err):
		platform.Error(w, 400, err.Error())
	default:
		platform.Error(w, 500, "Could not save your onboarding")
	}
}

func (m *Module) saveMyOnboarding(w http.ResponseWriter, r *http.Request) {
	var in onboarding.Change
	if !platform.Decode(w, r, &in) {
		return
	}
	m.changeOnboarding(w, r, func(tx pgx.Tx, p onboarding.Person) error { return onboarding.Apply(r.Context(), tx, p, in) })
}

func (m *Module) resetMyOnboarding(w http.ResponseWriter, r *http.Request) {
	m.changeOnboarding(w, r, func(tx pgx.Tx, p onboarding.Person) error { return onboarding.Reset(r.Context(), tx, p) })
}

func (m *Module) setMyOnboardingItem(w http.ResponseWriter, r *http.Request) {
	var in OnboardingItemInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.changeOnboarding(w, r, func(tx pgx.Tx, p onboarding.Person) error {
		return onboarding.SetItem(r.Context(), tx, p, r.PathValue("key"), in.State)
	})
}

func (m *Module) setMyTour(w http.ResponseWriter, r *http.Request) {
	var in onboarding.TourInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.changeOnboarding(w, r, func(tx pgx.Tx, p onboarding.Person) error {
		return onboarding.SaveTour(r.Context(), tx, p, r.PathValue("id"), in.Version, in.Outcome)
	})
}

// OnboardingItemInput marks a checklist item.
type OnboardingItemInput struct {
	// State is done, skipped or auto.
	State string `json:"state"`
}

func (m *Module) myWhatsNew(w http.ResponseWriter, r *http.Request) {
	n, err := onboarding.LoadNews(r.Context(), m.DB, onboardingPerson(r), version.Version)
	if err != nil {
		platform.Error(w, 500, "Could not load What's New")
		return
	}
	platform.JSON(w, 200, n)
}

func (m *Module) onboardingSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := onboarding.LoadSettings(r.Context(), m.DB, tenant.Platform)
	if err != nil {
		platform.Error(w, 500, "Could not load the onboarding settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveOnboardingSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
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
	m.audited(w, r, "settings.onboarding", "Could not save the onboarding settings", func(tx pgx.Tx) (string, any, any, error) {
		before, after, err := onboarding.SaveSettings(r.Context(), tx, tenant.Platform, in)
		in = after
		return "onboarding", before, after, err
	}, func() { platform.JSON(w, 200, in) })
}

// audited runs one administrator's change and its audit entry together.
func (m *Module) audited(w http.ResponseWriter, r *http.Request, action, fallback string, fn func(pgx.Tx) (target string, before, after any, err error), answer func()) {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, fallback)
		return
	}
	defer tx.Rollback(ctx)
	target, before, after, err := fn(tx)
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, target, "success", before, after)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if errors.Is(err, onboarding.ErrChanged) {
		platform.Error(w, 409, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, fallback)
		return
	}
	answer()
}

// resetOnboarding starts onboarding again for one person or for everyone.
func (m *Module) resetOnboarding(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in onboarding.ResetInput
	if !platform.Decode(w, r, &in) {
		return
	}
	switch in.Scope {
	case "everyone":
		in.UserID = ""
	case "user":
		if !m.scopeExists(w, r, "user", in.UserID) {
			return
		}
	default:
		platform.Error(w, 400, "Reset onboarding for scope user or everyone")
		return
	}
	var out onboarding.ResetResult
	m.audited(w, r, "settings.onboarding-reset", "Could not reset onboarding", func(tx pgx.Tx) (string, any, any, error) {
		var err error
		if in.Scope == "everyone" {
			out.People, err = onboarding.ResetEveryone(r.Context(), tx, tenant.Platform)
			return in.Scope, nil, out, err
		}
		out.People = 1
		return "user:" + in.UserID, nil, out, onboarding.Reset(r.Context(), tx, onboarding.Person{ID: in.UserID, Tenant: tenant.Platform})
	}, func() { platform.JSON(w, 200, out) })
}

// HealthCheck is one check of the install.
type HealthCheck struct {
	// Key is database, cache, address, time-zone, email or core-backup.
	Key string `json:"key"`
	// State is ready, setup (nothing is wrong, it is not set up) or problem.
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// InstallHealth is the welcome page's "Is this install healthy?" strip.
type InstallHealth struct {
	Checks []HealthCheck `json:"checks"`
}

// installHealth reads each check when asked. It makes no request outside:
// the address is judged by how it is set, never by calling it.
func (m *Module) installHealth(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out := InstallHealth{Checks: []HealthCheck{}}
	add := func(key, state, detail string) {
		out.Checks = append(out.Checks, HealthCheck{Key: key, State: state, Detail: detail})
	}
	var postgres string
	if err := m.DB.QueryRow(ctx, `SELECT split_part(current_setting('server_version'),' ',1)`).Scan(&postgres); err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	add("database", "ready", "PostgreSQL "+postgres+" answers")
	configured, answers := false, false
	if m.Cache != nil {
		configured, answers = m.Cache(ctx)
	}
	switch {
	case !configured:
		add("cache", "setup", "Core runs without a cache")
	case !answers:
		add("cache", "problem", "The cache does not answer")
	default:
		add("cache", "ready", "The cache answers")
	}
	var address string
	_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&address)
	u, err := url.Parse(strings.TrimSpace(address))
	certificate := ""
	if m.CertificateProblem != nil {
		certificate = m.CertificateProblem(ctx)
	}
	switch {
	case err != nil || u.Host == "":
		add("address", "setup", "No web address is set")
	case u.Scheme != "https":
		add("address", "setup", u.Host+" is not using HTTPS")
	case certificate != "":
		add("address", "problem", certificate)
	default:
		add("address", "ready", u.Host+" uses HTTPS")
	}
	if zone := datetime.LoadInstance(ctx, m.DB).TimeZone; zone != "" && zone != "auto" {
		add("time-zone", "ready", zone)
	} else {
		add("time-zone", "setup", "Each browser's own time zone is used")
	}
	var mail bool
	_ = m.DB.QueryRow(ctx, `SELECT host<>'' FROM auth_mail`).Scan(&mail)
	if mail {
		add("email", "ready", "A mail server is set")
	} else {
		add("email", "setup", "Password resets and email alerts cannot be sent")
	}
	// Core's own backup is any schedule whose Procedure takes one. An
	// edition without Procedures has no such schedule to check.
	var procedures, backup bool
	_ = m.DB.QueryRow(ctx, `SELECT to_regclass('procedures') IS NOT NULL AND to_regclass('schedules') IS NOT NULL`).Scan(&procedures)
	if procedures {
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schedules s JOIN procedures p ON p.id=s.procedure_id WHERE s.enabled AND s.tenant_id=1 AND p.definition::text LIKE '%"database.backup"%')`).Scan(&backup)
		if backup {
			add("core-backup", "ready", "Core's configuration is backed up on a schedule")
		} else {
			add("core-backup", "setup", "No schedule backs up Core's configuration")
		}
	}
	platform.JSON(w, 200, out)
}
