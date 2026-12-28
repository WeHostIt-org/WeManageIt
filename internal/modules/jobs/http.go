package jobs

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/platform"
)

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/jobs", m.history)
	mux.HandleFunc("GET /api/jobs/{id}", m.get)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", m.cancel)
	mux.HandleFunc("GET /api/jobs/{id}/details", m.details)
	mux.HandleFunc("POST /api/jobs/{id}/resolve", m.resolve)
	mux.HandleFunc("GET /api/jobs/health", m.health)
	mux.HandleFunc("GET /api/jobs/summary", m.summary)
	mux.HandleFunc("GET /api/jobs/groups", m.groups)
	mux.HandleFunc("GET /api/jobs/settings", m.settings)
	mux.HandleFunc("PUT /api/jobs/settings", m.settings)
	mux.HandleFunc("POST /api/jobs/prune", m.pruneNow)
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
	if hidden(w, r, j.Kind) {
		return
	}
	if j.State == "pending" {
		why := m.Why(r.Context(), j)
		j.Waiting = &why
	}
	platform.JSON(w, 200, j)
}

// DispatcherStatus is the dispatcher's health with what is wrong, if
// anything, and what to do about it.
type DispatcherStatus struct {
	Health
	OK      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
	Action  string `json:"action,omitempty"`
}

// Status reports the dispatcher's health; stale is how long it may go
// without looking for work.
func (m *Module) Status(stale time.Duration) DispatcherStatus {
	problem, action := m.Problem(stale)
	return DispatcherStatus{Health: m.Health(), OK: problem == "", Problem: problem, Action: action}
}

func (m *Module) health(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, m.Status(max(3*m.PollInterval, 15*time.Second)))
}
func (m *Module) cancel(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if current, err := m.Get(r.Context(), r.PathValue("id")); err == nil && hidden(w, r, current.Kind) {
		return
	}
	j, err := m.Cancel(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if errors.Is(err, ErrFinished) || errors.Is(err, ErrNotCancellable) {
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
	if s.Concurrency < 1 || s.Concurrency > 32 || s.TimeoutMinutes < 1 || s.TimeoutMinutes > 1440 || s.RetentionDays < 0 || s.RetentionDays > 3650 || s.problemDays() < 0 || s.problemDays() > 3650 || len(s.CoreTags) > 20 || s.FlowSlots < 0 || s.FlowSlots > MaxFlowSlots {
		platform.Error(w, 400, "Choose 1–32 workers, a 1–1440 minute timeout, up to 20 tags, retentions of 0–3650 days and up to 256 Flow coordinator slots")
		return
	}
	for _, t := range s.CoreTags {
		if len(t) > 50 || strings.ContainsAny(t, " ,") {
			platform.Error(w, 400, "Tags are up to 50 characters without spaces or commas")
			return
		}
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

// pruneNow applies the retention periods now, as the hourly pruning does.
func (m *Module) pruneNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var total int64
	for {
		n, err := m.Prune(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not prune executions")
			return
		}
		total += n
		if n < 5000 {
			break
		}
	}
	platform.Audit(m.DB, r, "jobs.prune", "jobs", strconv.FormatInt(total, 10))
	platform.JSON(w, 200, map[string]int64{"pruned": total})
}

func Accepted(w http.ResponseWriter, j Job, err error) {
	if errors.Is(err, ErrBusy) {
		platform.Error(w, 409, err.Error())
		return
	}
	var stopped *StoppedError
	if errors.As(err, &stopped) {
		platform.Error(w, 423, stopped.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not queue execution")
		return
	}
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, j)
}
