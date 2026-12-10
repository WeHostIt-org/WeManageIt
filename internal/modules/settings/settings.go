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
}
type Module struct{ DB *pgxpool.Pool }

var rank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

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
