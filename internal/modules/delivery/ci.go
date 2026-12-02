package delivery

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"wemanageit/internal/platform"
)

// A test Action names what it tests with a comment line such as
//
//	// wmi:test flow/nightly-report
//
// or is associated through the API. Each deployment of a tested item runs
// its tests with {kind, name, version, workspace}.
var testLine = regexp.MustCompile(`wmi:test\s+(action|flow|app|route|schedule|trigger)/([^\s*]+)`)

// Test associates a test Action with an item.
type Test struct {
	WorkspaceID string `json:"workspaceId"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	ActionID    string `json:"actionId"`
	Action      string `json:"action,omitempty"`
}

// TestRun is one run of a test for a deployed version.
type TestRun struct {
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Number     int        `json:"number"`
	Hash       string     `json:"hash"`
	ActionID   string     `json:"actionId"`
	Action     string     `json:"action"`
	JobID      string     `json:"jobId"`
	State      string     `json:"state"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

func (m *Module) registerCI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ci-tests", m.tests)
	mux.HandleFunc("PUT /api/ci-tests", m.addTest)
	mux.HandleFunc("DELETE /api/ci-tests", m.removeTest)
	mux.HandleFunc("GET /api/ci-results", m.results)
}

func (m *Module) tests(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT t.workspace_id::text,t.kind,t.name,t.action_id::text,a.name FROM ci_tests t JOIN actions a ON a.id=t.action_id
 WHERE $1='' OR t.workspace_id::text=$1 ORDER BY t.kind,t.name,a.name`, r.URL.Query().Get("workspace"))
	if err != nil {
		platform.Error(w, 500, "Could not load tests")
		return
	}
	defer rows.Close()
	out := []Test{}
	for rows.Next() {
		var t Test
		if rows.Scan(&t.WorkspaceID, &t.Kind, &t.Name, &t.ActionID, &t.Action) == nil {
			out = append(out, t)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) addTest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Test
	if !platform.Decode(w, r, &in) {
		return
	}
	if _, ok := kindOf(in.Kind); !ok || in.Name == "" {
		platform.Error(w, 400, "Name the item the Action tests")
		return
	}
	var ok bool
	if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM actions WHERE id::text=$1 AND workspace_id::text=$2)`, in.ActionID, in.WorkspaceID).Scan(&ok) != nil || !ok {
		platform.Error(w, 400, "Tests are Actions of the item's workspace")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO ci_tests VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, in.WorkspaceID, in.Kind, in.Name, in.ActionID); err != nil {
		platform.Error(w, 500, "Could not save the test")
		return
	}
	platform.Audit(m.DB, r, "ci.test.add", in.Kind+"/"+in.Name, in.ActionID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeTest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Test
	if !platform.Decode(w, r, &in) {
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM ci_tests WHERE workspace_id::text=$1 AND kind=$2 AND name=$3 AND action_id::text=$4`, in.WorkspaceID, in.Kind, in.Name, in.ActionID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// testRuns reads the latest run of each test of the items, for their
// current content when hashes are given.
func (m *Module) testRuns(ctx context.Context, ws, kind, name string) ([]TestRun, error) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (c.kind,c.name,c.action_id) c.kind,c.name,c.number,c.hash,c.action_id::text,COALESCE(a.name,''),c.job_id::text,
 COALESCE(j.state,'missing'),c.created_at,j.finished_at FROM ci_runs c LEFT JOIN actions a ON a.id=c.action_id LEFT JOIN jobs j ON j.id=c.job_id
 WHERE c.workspace_id::text=$1 AND ($2='' OR c.kind=$2) AND ($3='' OR c.name=$3) ORDER BY c.kind,c.name,c.action_id,c.created_at DESC`, ws, kind, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TestRun{}
	for rows.Next() {
		var t TestRun
		if rows.Scan(&t.Kind, &t.Name, &t.Number, &t.Hash, &t.ActionID, &t.Action, &t.JobID, &t.State, &t.CreatedAt, &t.FinishedAt) == nil {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

func (m *Module) results(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	out, err := m.testRuns(r.Context(), q.Get("workspace"), q.Get("kind"), q.Get("name"))
	if err != nil {
		platform.Error(w, 500, "Could not load test results")
		return
	}
	platform.JSON(w, 200, out)
}

// CIState is whether an item's tests passed for its content: passed,
// failed, running, none (no tests) or untested (not run for this content).
func (m *Module) CIState(ctx context.Context, ws string, it Item) (string, []TestRun) {
	var tests []string
	rows, err := m.DB.Query(ctx, `SELECT action_id::text FROM ci_tests WHERE workspace_id::text=$1 AND kind=$2 AND name=$3`, ws, it.Kind, it.Name)
	if err != nil {
		return "failed", nil
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			tests = append(tests, id)
		}
	}
	rows.Close()
	if len(tests) == 0 {
		return "none", nil
	}
	runs, _ := m.testRuns(ctx, ws, it.Kind, it.Name)
	state := "passed"
	for _, id := range tests {
		found := false
		for _, run := range runs {
			if run.ActionID != id {
				continue
			}
			found = true
			switch {
			case run.Hash != it.Hash():
				state = worse(state, "untested")
			case run.State == "succeeded":
			case run.State == "pending" || run.State == "running":
				state = worse(state, "running")
			default:
				state = worse(state, "failed")
			}
		}
		if !found {
			state = worse(state, "untested")
		}
	}
	return state, runs
}

func worse(a, b string) string {
	rank := map[string]int{"passed": 0, "running": 1, "untested": 2, "failed": 3}
	if rank[b] > rank[a] {
		return b
	}
	return a
}

// startTests runs the tests of a newly deployed version; a deployed test
// Action first updates what it tests from its comments.
func (m *Module) startTests(ctx context.Context, u platform.User, v *recorded) {
	if v.item.Kind == "action" {
		if script, _ := v.item.Spec["script"].(string); script != "" {
			var id string
			if m.DB.QueryRow(ctx, `SELECT id::text FROM actions WHERE workspace_id::text=$1 AND name=$2`, v.workspace, v.item.Name).Scan(&id) == nil {
				_, _ = m.DB.Exec(ctx, `DELETE FROM ci_tests WHERE action_id::text=$1`, id)
				for _, g := range testLine.FindAllStringSubmatch(script, 50) {
					_, _ = m.DB.Exec(ctx, `INSERT INTO ci_tests VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, v.workspace, g[1], g[2], id)
				}
			}
		}
	}
	if m.PrepareAction == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT action_id::text FROM ci_tests WHERE workspace_id::text=$1 AND kind=$2 AND name=$3`, v.workspace, v.item.Kind, v.item.Name)
	if err != nil {
		return
	}
	var tests []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			tests = append(tests, id)
		}
	}
	rows.Close()
	for _, id := range tests {
		args := map[string]any{"kind": v.item.Kind, "name": v.item.Name, "version": v.number, "workspace": v.workspace}
		start, _, err := m.PrepareAction(ctx, id, args, true)
		if err == nil {
			tx, e := m.DB.Begin(ctx)
			if err = e; err == nil {
				var job string
				if job, _, err = start(ctx, tx, u, true); err == nil {
					_, err = tx.Exec(ctx, `INSERT INTO ci_runs(id,workspace_id,kind,name,hash,number,action_id,job_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
						platform.ID(), v.workspace, v.item.Kind, v.item.Name, v.item.Hash(), v.number, id, job)
				}
				if err == nil {
					err = tx.Commit(ctx)
				}
				tx.Rollback(ctx)
			}
		}
		if err != nil {
			slog.ErrorContext(ctx, "Could not start the test", "action_id", id, "kind", v.item.Kind, "name", v.item.Name, "error", err)
		}
	}
}
