package settings

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"strconv"
	"strings"
	"wemanageit/internal/platform"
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
	mux.HandleFunc("GET /api/audit", m.audit)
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
	b, _ := json.Marshal(in)
	_, err := m.DB.Exec(r.Context(), "UPDATE settings SET value=$1 WHERE key='general'", b)
	if err != nil {
		platform.Error(w, 500, "Could not save settings")
		return
	}
	platform.Audit(m.DB, r, "settings.update", "general", "success")
	platform.JSON(w, 200, in)
}
func (m *Module) audit(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// Pages of 200, newest first; before=<id> continues from an entry.
	before := int64(0)
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		if before, err = strconv.ParseInt(raw, 10, 64); err != nil || before < 1 {
			platform.Error(w, 400, "before must be an audit entry ID")
			return
		}
	}
	rows, err := m.DB.Query(r.Context(), "SELECT id,actor,action,resource,outcome,created_at::text FROM audit WHERE $1::bigint=0 OR id<$1 ORDER BY id DESC LIMIT 200", before)
	if err != nil {
		platform.Error(w, 500, "Could not load audit history")
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id int64
		var actor, action, resource, outcome, at string
		if rows.Scan(&id, &actor, &action, &resource, &outcome, &at) != nil {
			platform.Error(w, 500, "Could not read history")
			return
		}
		out = append(out, map[string]any{"id": id, "actor": actor, "action": action, "resource": resource, "outcome": outcome, "at": at})
	}
	platform.JSON(w, 200, out)
}
