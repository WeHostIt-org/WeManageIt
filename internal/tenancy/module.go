package tenancy

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Module is the tenancy module.
type Module struct {
	DB *pgxpool.Pool
	// Limits counts billing signals and requests without sign-in on
	// tenants' domains for every Core (docs/PERFORMANCE.md); nil counts
	// on this Core alone, with the fixed limits.
	Limits *perfcache.Limiter
	// API is Core's API behind sign-in, the gate, roles and the audit
	// trail, for a search inside a tenant (search.go).
	API http.Handler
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
	// Notify raises a platform notice (an alert of type tenant_quota, which
	// reaches platform staff through Notifications); the server sets it.
	Notify func(ctx context.Context, key, level, title, message string, details map[string]string) error
	// NodeContainers lists every container on a server, asked of its agent
	// as the platform (nodes.go); the server sets it from the agents
	// module.
	NodeContainers func(ctx context.Context, id string) ([]NodeContainer, error)
	// ImageDigests are the registry digests of an image on a server, or
	// ErrNoImage; PullImage pulls one there, as Core and without any
	// credential (pulls.go).
	ImageDigests func(ctx context.Context, server, image string) ([]string, error)
	PullImage    func(ctx context.Context, server, image string, out io.Writer) error
	// ImageTags and RemoteDigest read a registry, without a credential when
	// ctx is a tenant's.
	ImageTags    func(ctx context.Context, server, image string) ([]string, error)
	RemoteDigest func(ctx context.Context, server, image string) (string, error)
	// Enrolment makes and revokes a tenant's install commands and removes
	// its servers (enrol.go); the server sets it from the agents module.
	Enrolment ServerEnrolment
	// StopContainer stops one container on a server, asked of its agent as
	// the platform: an archived tenant's work (archive.go).
	StopContainer func(ctx context.Context, server, id string) error
	// TenantContainers lists the containers of the context's tenant on a
	// server, asked of its agent as the tenant (servers.go); the server sets
	// it from the agents module. Its error is "Server not found" for a
	// server not offered to the tenant.
	TenantContainers func(ctx context.Context, id string) (any, error)
	// TenantDocker sends one Docker Engine API request, and TenantCompose
	// one Compose action on an inline file, to a server's agent as the
	// context's tenant (workloads.go); the server sets both from the agents
	// module, whose one gate prepares and checks every tenant task against
	// the workload policy, and the agent checks it again.
	TenantDocker func(ctx context.Context, server, method, path string, body []byte) (int, []byte, error)
	// TenantDisk is the disk tenant t's containers (writable layers) and
	// volumes take on server, as its Docker measures it (stage 8).
	TenantDisk func(ctx context.Context, server string, t tenant.ID) (int64, error)
	// disk caches TenantDisk readings for diskFresh (caps.go).
	disk          diskCache
	TenantCompose func(ctx context.Context, server, action, project, definition string) (string, error)
	// Apps lists the catalog apps a tenant may install, and AppDefinition
	// renders one as a Compose file (apps.go); nil without the app catalog.
	Apps          func(ctx context.Context, t int64) (any, error)
	AppDefinition func(ctx context.Context, t int64, source, app, sha256, name, address string, values map[string]string) (string, error)
	// StartPage reads a tenant's Start page and SaveStartPage changes it
	// (startpage.go); failed says an error is not the person's mistake. Nil
	// without the Start page.
	StartPage     func(ctx context.Context, t int64) (any, error)
	SaveStartPage func(ctx context.Context, t int64, in json.RawMessage, by string) (out any, failed bool, err error)
	// ChangeAllowed asks the Change Calendar whether a tenant's change on a
	// server may happen now; its error is the refusal the tenant sees.
	ChangeAllowed func(ctx context.Context, kind, server, label string) error
	// Seal and Open seal and open a Stack's Compose file as the Stacks
	// module stores it (the platform's vault).
	Seal func(string) string
	Open func(string) (string, error)
	// SealFor and OpenFor seal and open a tenant's secret for its own row
	// (secrets.go), so that a value copied to another row, or sealed for no
	// row, does not open.
	SealFor func(ctx context.Context, t tenant.ID, purpose, id, s string) (string, error)
	OpenFor func(ctx context.Context, t tenant.ID, purpose, id, s string) (string, error)
	// SendAs sends an email as a tenant, HasMail says the platform has a
	// mail server and PublicURL is Core's public address (mail.go).
	SendAs    func(ctx context.Context, s Sender, id tenant.ID, to, subject, body string, words map[string]string) error
	HasMail   func(ctx context.Context) bool
	PublicURL func(ctx context.Context) string
	// SigningSeed is the seed of the key copies of tenants' data and reports
	// of erasures are signed with (portability.go), and BlankActivity takes
	// the words out of a tenant's Activity, keeping the sealed chain.
	SigningSeed   []byte
	BlankActivity func(ctx context.Context, t int64) (int64, error)
	// Logs and Metrics answer the tenant's log and metric queries; the
	// server sets them from the observability module, which builds the
	// tenant's scope itself.
	Logs, Metrics http.HandlerFunc
	// Telemetry is the store of logs and metrics and TelemetryExport the
	// download of a tenant's own; nil while there is none.
	Telemetry       TelemetryStore
	TelemetryExport http.HandlerFunc

	// LookupTXT asks DNS for a tenant domain's proof record (domains.go);
	// nil uses the system resolver. Tests set it.
	LookupTXT func(ctx context.Context, name string) ([]string, error)
	// CoreNames are Core's own names, and HostTaken reports a name a status
	// page or File Sharing serves: neither may become a tenant's domain.
	CoreNames func() []string
	HostTaken func(ctx context.Context, host string) bool

	// A tenant's own identity provider (identity.go): checking and sealing
	// its settings, what to enter at the provider, starting a sign-in, and
	// the platform's own address.
	PrepareProvider   func(ctx context.Context, p tenant.Provider, in SignInInput) (tenant.Provider, error)
	ProviderAddresses func(ctx context.Context, p tenant.Provider) (redirect, metadata string)
	StartProvider     func(w http.ResponseWriter, r *http.Request, id string, s SignInStart)
	PublicAddress     func(ctx context.Context) string

	// domains caches verified tenant domains for DomainHosts (domains.go).
	domains domainCache
	// kinds are the metered kinds whose tables this Core has (quota.go).
	kinds map[string]bool
	// rates counts API requests per tenant and minute (rate.go).
	rates rateCounter
	// signals counts billing signals per address and minute (signal.go).
	signals signalLimiter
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
	if _, err := db.Exec(ctx, flowColumns); err != nil {
		slog.WarnContext(ctx, "Tenancy: tenants cannot save Flows yet; Core tries again on its next start", "error", err)
	}
	enforceOpened(ctx, db)
	m.kinds = installQuotas(ctx, db)
	// Work confined to a tenant runs as the application role; until it is
	// ready the gate serves no confined module inside a tenant.
	if r.AppRoleReady {
		platform.SetAppRole(r.AppRole)
	} else {
		platform.SetAppRole("")
	}
	platform.SetScopedRole(r.ScopedRole)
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

// AppRoleWarning is the Health warning for an application role that is not
// ready while tenancy is on or a tenant exists: inside a tenant, the pages
// whose work is confined (Notifications, API keys) answer 503 until it is.
// ok is false when there is nothing to warn about.
func (m *Module) AppRoleWarning(ctx context.Context) (detail, action string, ok bool) {
	if m == nil || platform.AppRole() != "" {
		return "", "", false
	}
	var used bool
	if err := m.DB.QueryRow(ctx, `SELECT (SELECT enabled FROM tenancy_settings) OR EXISTS(SELECT 1 FROM tenants WHERE id<>1)`).Scan(&used); err != nil || !used {
		return "", "", false
	}
	role := AppRoleName()
	detail = "Core could not prepare the database role " + role + " that work inside a tenant runs as, so tenant members' Notifications and API Keys pages are unavailable."
	action = "As a database superuser, run: CREATE ROLE " + role + " NOLOGIN NOINHERIT; GRANT " + role + " TO <the role Core signs in as>; and the same for " + ScopedRoleName() + "."
	if p := m.Report.AppRoleProblem; p != "" {
		action = strings.TrimRight(p, ".; ") + "."
	}
	action += " Then restart Core (docs/TENANCY.md, \"Database roles\")."
	return detail, action, true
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
