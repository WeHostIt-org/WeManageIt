package delivery

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Run links share one run's state, output and result with anyone who has
// the link, until it expires or is revoked. A workspace can forbid them.

func (m *Module) registerLinks(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/jobs/{id}/links", m.links)
	private.HandleFunc("POST /api/jobs/{id}/links", m.share)
	private.HandleFunc("DELETE /api/jobs/{id}/links", m.unshare)
	public.HandleFunc("GET /run-links/{token}", m.sharedRun)
}

// jobWorkspace finds the workspace of the Action or Flow a job ran.
func (m *Module) jobWorkspace(ctx context.Context, job string) string {
	var ws string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(
 (SELECT a.workspace_id::text FROM action_results r JOIN actions a ON a.id=r.action_id WHERE r.job_id::text=$1),
 (SELECT f.workspace_id::text FROM flow_runs r JOIN flows f ON f.id=r.flow_id WHERE r.job_id::text=$1),
 (SELECT a.workspace_id::text FROM jobs j JOIN actions a ON 'action:'||a.id=j.resource WHERE j.id::text=$1),
 (SELECT f.workspace_id::text FROM jobs j JOIN flows f ON 'flow:'||f.id=split_part(j.resource,'#',1) WHERE j.id::text=$1),'')`, job).Scan(&ws)
	return ws
}

// Link is a shared run link.
type Link struct {
	URL       string    `json:"url,omitempty"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (m *Module) links(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT created_by,created_at,expires_at FROM run_links WHERE job_id::text=$1 AND expires_at>now() ORDER BY created_at DESC`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load links")
		return
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		if rows.Scan(&l.CreatedBy, &l.CreatedAt, &l.ExpiresAt) == nil {
			out = append(out, l)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) share(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Hours int `json:"hours"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	if in.Hours < 1 || in.Hours > 720 {
		platform.Error(w, 400, "Share a run for 1 hour to 30 days")
		return
	}
	job := r.PathValue("id")
	var kind string
	if err := m.DB.QueryRow(r.Context(), `SELECT kind FROM jobs WHERE id::text=$1`, job).Scan(&kind); err != nil || !jobs.Visible(r.Context(), kind) {
		platform.Error(w, 404, "Execution unavailable")
		return
	}
	if jobs.IsAdminOnly(kind) {
		platform.Error(w, 403, "This kind of run is not shared by link")
		return
	}
	u := platform.CurrentUser(r)
	if ws := m.jobWorkspace(r.Context(), job); ws != "" {
		rules, err := m.rules(r.Context(), ws)
		if err == nil && rules.RestrictPublicLinks && !m.bypasses(r.Context(), rules, u) {
			platform.Error(w, 403, "This workspace does not allow public links to runs")
			return
		}
	}
	tok := "wmr_" + token()
	expires := time.Now().Add(time.Duration(in.Hours) * time.Hour)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO run_links(digest,job_id,created_by,expires_at) VALUES($1,$2,$3,$4)`, digest(tok), job, u.ID, expires); err != nil {
		platform.Error(w, 500, "Could not share the run")
		return
	}
	platform.Audit(m.DB, r, "run.link.create", job, expires.UTC().Format(time.RFC3339))
	base := ""
	if m.Base != nil {
		base = strings.TrimRight(m.Base(r.Context()), "/")
	}
	platform.JSON(w, 200, Link{URL: base + "/#/shared/run/" + tok, CreatedBy: u.Username, CreatedAt: time.Now(), ExpiresAt: expires})
}

func (m *Module) unshare(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, _ := m.DB.Exec(r.Context(), `DELETE FROM run_links WHERE job_id::text=$1`, r.PathValue("id"))
	platform.Audit(m.DB, r, "run.link.revoke", r.PathValue("id"), "")
	platform.JSON(w, 200, map[string]int64{"revoked": tag.RowsAffected()})
}

// SharedRun is what a run link shows.
type SharedRun struct {
	Label      string          `json:"label"`
	State      string          `json:"state"`
	CreatedAt  time.Time       `json:"createdAt"`
	StartedAt  *time.Time      `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
	Output     string          `json:"output"`
	Result     json.RawMessage `json:"result,omitempty"`
	ExpiresAt  time.Time       `json:"expiresAt"`
}

func (m *Module) sharedRun(w http.ResponseWriter, r *http.Request) {
	var job, creator string
	var expires time.Time
	err := m.DB.QueryRow(r.Context(), `SELECT job_id::text,created_by::text,expires_at FROM run_links WHERE digest=$1 AND expires_at>now()`, digest(r.PathValue("token"))).
		Scan(&job, &creator, &expires)
	if err != nil {
		platform.Error(w, 404, "This link expired or was revoked")
		return
	}
	// The run is read as whoever shared it, while they still may.
	u, err := m.user(r.Context(), creator)
	if err != nil {
		platform.Error(w, 404, "This link expired or was revoked")
		return
	}
	var out SharedRun
	if err = m.call(r.Context(), u, "GET", "/api/jobs/"+job, nil, &out); err != nil {
		platform.Error(w, 404, "The run is no longer available")
		return
	}
	var details struct {
		Result json.RawMessage `json:"result"`
	}
	if m.call(r.Context(), u, "GET", "/api/jobs/"+job+"/details", nil, &details) == nil {
		out.Result = details.Result
	}
	out.ExpiresAt = expires
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	platform.JSON(w, 200, out)
}
