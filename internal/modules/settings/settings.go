package settings

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strings"
	"wemanageit/internal/platform"
	"wemanageit/internal/quickaccess"
)

type General struct {
	InstanceName          string `json:"instanceName"`
	RefreshSeconds        int    `json:"refreshSeconds"`
	AllowContainerRemoval bool   `json:"allowContainerRemoval"`
	// LogsRole is the lowest role that may read container and service logs
	// (viewer, operator or admin; operator by default).
	LogsRole string `json:"logsRole"`
	// InspectRole is the lowest role that may read Docker inspect data
	// (admin by default). Environment values are masked in inspections.
	InspectRole string `json:"inspectRole"`
	// MaskEnvironment stops administrators from revealing environment
	// values in inspections.
	MaskEnvironment bool `json:"maskEnvironment"`
	// QuickAccessLimit is the most Quick Access entries one person may keep
	// (10–1000); 0 is the default, 100.
	QuickAccessLimit int `json:"quickAccessLimit,omitempty"`
	// Switcher is the workspace switcher of people who did not choose
	// their own: new, menu or classic; empty is new.
	Switcher string `json:"switcher,omitempty"`
	// HealthTimeoutSeconds is how long a Server or cluster may take to
	// answer the app's background health check (2 to 30; 0 is the default,
	// 5). HealthRetrySeconds is the wait before one that did not answer is
	// tried again (10 to 600; 0 is 30); it doubles after each failure up to
	// HealthRetryMaxSeconds (30 to 3600; 0 is 300).
	HealthTimeoutSeconds  int `json:"healthTimeoutSeconds,omitempty"`
	HealthRetrySeconds    int `json:"healthRetrySeconds,omitempty"`
	HealthRetryMaxSeconds int `json:"healthRetryMaxSeconds,omitempty"`
}
type Module struct {
	DB *pgxpool.Pool
	// Cache says whether Core has a cache, and whether it answers.
	Cache func(ctx context.Context) (configured, answers bool)
	// CertificateProblem is what is wrong with the certificate Core serves,
	// or empty.
	CertificateProblem func(ctx context.Context) string
}

var rank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

// or is v, or d when v is not set.
func or(v, d int) int {
	if v == 0 {
		return d
	}
	return v
}

// healthProblem says what is wrong with the health check settings, or "".
func (g General) healthProblem() string {
	timeout, retry, longest := or(g.HealthTimeoutSeconds, 5), or(g.HealthRetrySeconds, 30), or(g.HealthRetryMaxSeconds, 300)
	switch {
	case timeout < 2 || timeout > 30:
		return "The health check timeout must be from 2 to 30 seconds"
	case retry < 10 || retry > 600:
		return "The first retry of an unreachable environment must be after 10 to 600 seconds"
	case longest < 30 || longest > 3600:
		return "The longest retry wait of an unreachable environment must be from 30 to 3600 seconds"
	case longest < retry:
		return "The longest retry wait cannot be shorter than the first"
	}
	return ""
}

// Load reads the general settings with defaults for fields saved by older
// versions.
func Load(ctx context.Context, db *pgxpool.Pool) (General, error) {
	var b []byte
	g := General{}
	if err := db.QueryRow(ctx, "SELECT value FROM settings WHERE key='general'").Scan(&b); err != nil {
		return g, err
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return g, err
	}
	if rank[g.LogsRole] == 0 {
		g.LogsRole = "operator"
	}
	if rank[g.InspectRole] == 0 {
		g.InspectRole = "admin"
	}
	return g, nil
}

// Allows reports whether role is at least minimum.
func Allows(role, minimum string) bool { return rank[role] > 0 && rank[role] >= rank[minimum] }

// Require answers 403 unless the signed-in user's role is at least the
// configured minimum, read with read. what names the data for the message.
func Require(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, read func(General) string, what string) (General, bool) {
	g, err := Load(r.Context(), db)
	if err != nil {
		platform.Error(w, 500, "Could not load settings")
		return g, false
	}
	minimum := read(g)
	if !Allows(platform.CurrentUser(r).Role, minimum) {
		platform.Error(w, 403, what+" are limited to "+minimum+"s and above in Settings")
		return g, false
	}
	return g, true
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", m.get)
	mux.HandleFunc("PUT /api/settings", m.put)
	m.registerDateTime(mux)
	m.registerSections(mux)
	m.registerQuickAccess(mux)
	m.registerOnboarding(mux)
}
func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	g, err := Load(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load settings")
		return
	}
	platform.JSON(w, 200, g)
}
func (m *Module) put(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in General
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(strings.TrimSpace(in.InstanceName)) == 0 || len(in.InstanceName) > 80 || in.RefreshSeconds < 5 || in.RefreshSeconds > 300 {
		platform.Error(w, 400, "Provide a name up to 80 characters and refresh interval from 5 to 300 seconds")
		return
	}
	if in.LogsRole == "" {
		in.LogsRole = "operator"
	}
	if in.InspectRole == "" {
		in.InspectRole = "admin"
	}
	if rank[in.LogsRole] == 0 || rank[in.InspectRole] == 0 {
		platform.Error(w, 400, "Log and inspect access must be viewer, operator or admin")
		return
	}
	if in.QuickAccessLimit != 0 && (in.QuickAccessLimit < quickaccess.MinLimit || in.QuickAccessLimit > quickaccess.MaxLimit) {
		platform.Error(w, 400, "The Quick Access limit must be from 10 to 1000 entries")
		return
	}
	if in.Switcher != "" && in.Switcher != "new" && in.Switcher != "menu" && in.Switcher != "classic" {
		platform.Error(w, 400, "The workspace switcher must be new, menu or classic")
		return
	}
	if problem := in.healthProblem(); problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	b, _ := json.Marshal(in)
	// The change and its audit entry, with the values before and after,
	// commit together.
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	defer tx.Rollback(r.Context())
	var before json.RawMessage
	if err = tx.QueryRow(r.Context(), "SELECT value FROM settings WHERE key='general' FOR UPDATE").Scan(&before); err == nil {
		_, err = tx.Exec(r.Context(), "UPDATE settings SET value=$1 WHERE key='general'", b)
	}
	if err == nil {
		err = platform.AuditTx(r.Context(), tx, r, "settings.update", "general", "success", before, in)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	platform.JSON(w, 200, in)
}
