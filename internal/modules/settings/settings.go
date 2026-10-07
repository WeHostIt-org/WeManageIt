package settings

import (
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
}
type Module struct{ DB *pgxpool.Pool }

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", m.get)
	mux.HandleFunc("PUT /api/settings", m.put)
	mux.HandleFunc("GET /api/audit", m.audit)
}
func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	var b []byte
	if err := m.DB.QueryRow(r.Context(), "SELECT value FROM settings WHERE key='general'").Scan(&b); err != nil {
		platform.Error(w, 500, "Could not load settings")
		return
	}
	platform.JSON(w, 200, json.RawMessage(b))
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
