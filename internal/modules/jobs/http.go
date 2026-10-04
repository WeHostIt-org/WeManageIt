package jobs

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/jobs", m.list)
	mux.HandleFunc("GET /api/jobs/{id}", m.get)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", m.cancel)
	mux.HandleFunc("GET /api/jobs/settings", m.settings)
	mux.HandleFunc("PUT /api/jobs/settings", m.settings)
}
func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "", "pending", "running", "succeeded", "failed", "cancelled":
	default:
		platform.Error(w, 400, "Invalid execution state")
		return
	}
	before := int64(0)
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			platform.Error(w, 400, "Invalid page cursor")
			return
		}
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM jobs WHERE ($1='' OR state=$1) AND ($2::bigint=0 OR sequence<$2) ORDER BY sequence DESC LIMIT 50`, state, before)
	if err != nil {
		platform.Error(w, 500, "Could not load executions")
		return
	}
	defer rows.Close()
	items := []Job{}
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read executions")
			return
		}
		items = append(items, j)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read executions")
		return
	}
	next := int64(0)
	if len(items) == 50 {
		next = items[len(items)-1].Sequence
	}
	platform.JSON(w, 200, map[string]any{"items": items, "nextCursor": next})
}
func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	j, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Execution unavailable")
		return
	}
	platform.JSON(w, 200, j)
}
func (m *Module) cancel(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	j, err := m.Cancel(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if errors.Is(err, ErrFinished) {
		platform.Error(w, 409, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 404, "Execution unavailable")
		return
	}
	platform.JSON(w, 200, j)
}
func (m *Module) settings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if r.Method == "GET" {
		s, err := m.Configuration(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not load execution settings")
			return
		}
		platform.JSON(w, 200, s)
		return
	}
	var s Settings
	if !platform.Decode(w, r, &s) {
		return
	}
	if s.Concurrency < 1 || s.Concurrency > 4 || s.TimeoutMinutes < 1 || s.TimeoutMinutes > 120 {
		platform.Error(w, 400, "Choose 1–4 workers and a 1–120 minute timeout")
		return
	}
	b, _ := json.Marshal(s)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save execution settings")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `UPDATE settings SET value=$1 WHERE key='jobs'`, b)
	if err == nil {
		err = audit(r.Context(), tx, platform.CurrentUser(r).Username, "jobs.settings", "jobs", "success")
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save execution settings")
		return
	}
	platform.JSON(w, 200, s)
}
func Accepted(w http.ResponseWriter, j Job, err error) {
	if errors.Is(err, ErrBusy) {
		platform.Error(w, 409, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not queue execution")
		return
	}
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}
