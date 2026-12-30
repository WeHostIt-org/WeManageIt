package dbt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sandbox"
)

// Run is one dbt command on a project.
type Run struct {
	ID          string `json:"id"`
	Command     string `json:"command"`
	Select      string `json:"select"`
	FullRefresh bool   `json:"fullRefresh"`
	// Reason is manual, schedule, import or pull.
	Reason string `json:"reason"`
	Actor  string `json:"actor"`
	Commit string `json:"commit"`
	// Edited counts the files that were changed here and not pulled.
	Edited     int        `json:"edited"`
	JobID      string     `json:"jobId"`
	State      string     `json:"state"`
	Error      string     `json:"error"`
	Passed     int        `json:"passed"`
	Failed     int        `json:"failed"`
	Skipped    int        `json:"skipped"`
	Results    []Result   `json:"results"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	// Log is what dbt printed; only a single run's page has it.
	Log string `json:"log"`
}

// RunInput starts a run.
type RunInput struct {
	Command     string `json:"command"`
	Select      string `json:"select,omitempty"`
	FullRefresh bool   `json:"fullRefresh,omitempty"`
}

const runColumns = `id::text,command,selection,full_refresh,reason,actor,commit,edited,COALESCE(job_id::text,''),state,error,results,created_at,started_at,finished_at`

func scanRun(row pgx.Row) (Run, error) {
	var r Run
	var results []byte
	err := row.Scan(&r.ID, &r.Command, &r.Select, &r.FullRefresh, &r.Reason, &r.Actor, &r.Commit, &r.Edited, &r.JobID, &r.State, &r.Error, &results, &r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	_ = json.Unmarshal(results, &r.Results)
	if r.Results == nil {
		r.Results = []Result{}
	}
	r.Passed, r.Failed, r.Skipped = count(r.Results)
	return r, err
}

// runs are a project's newest runs that built or tested something.
func (m *Module) runs(ctx context.Context, project string, limit int) []Run {
	out := []Run{}
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+` FROM dbt_runs WHERE project_id::text=$1 AND command<>'parse' ORDER BY sequence DESC LIMIT $2`, project, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if r, err := scanRun(rows); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// digest identifies a set of files.
func digest(files map[string]string) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	h := sha256.New()
	for _, n := range names {
		fmt.Fprintf(h, "%d:%s%d:%s", len(n), n, len(files[n]), files[n])
	}
	return hex.EncodeToString(h.Sum(nil))
}

var errBusy = errors.New("This project is running already; wait for it to finish")

// queue records and queues a run as u. People who are not instance
// administrators run through their workspace role, as a delegation the
// worker checks again when the run starts.
func (m *Module) queue(ctx context.Context, p Project, u platform.User, reason, command, selection string, full bool) (Run, error) {
	files, edits, err := m.contents(ctx, p.ID)
	if err != nil {
		return Run{}, errors.New("Could not read the project's files")
	}
	all := merged(files, edits)
	// The placement was checked against the access of whoever saved it, so
	// an operator needs none of their own on the server.
	snap, err := m.snapshot(ctx, p.WorkspaceID, p.Settings, all)
	if err != nil {
		return Run{}, err
	}
	who := u
	if u.Role != "admin" {
		// Script isolation is required for people who are not instance
		// administrators: a container on a Docker server, a process
		// sandbox on a worker. dbt needs the network for its database.
		if !m.Actions.HasDefaultSandbox(ctx) {
			box := sandbox.Profile{Mode: "container", Network: "full"}
			if p.Tag != "" {
				box.Mode = "process"
			}
			snap.Settings.Sandbox = &box
		}
		role := workspaces.Role(ctx, m.DB, p.WorkspaceID, u)
		if rank(role) < rank("operator") {
			return Run{}, errors.New("You may not run this project")
		}
		ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: "workspace:" + p.WorkspaceID + ":operator", Role: u.Role})
		who.Role = "admin"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback(ctx)
	id := platform.ID()
	label := "dbt " + command + ": " + p.Name
	j, err := m.Actions.EnqueueScript(ctx, tx, who, u, snap, map[string]any{"connection": actions.ResourcePrefix + p.Connection, "schema": p.Schema, "threads": p.Threads,
		"command": command, "select": selection, "full_refresh": full}, "dbt:"+p.ID, label, p.TimeoutMinutes*60)
	if err != nil {
		var busy int
		if m.DB.QueryRow(ctx, `SELECT 1 FROM jobs WHERE resource=$1 AND state IN ('pending','running')`, "dbt:"+p.ID).Scan(&busy) == nil {
			return Run{}, errBusy
		}
		return Run{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO dbt_runs(id,project_id,command,selection,full_refresh,reason,actor,commit,edited,files,job_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, p.ID, command, selection, full, reason, u.Username, p.Commit, len(edits), digest(all), j.ID); err != nil {
		return Run{}, err
	}
	// The newest hundred runs are kept.
	if _, err = tx.Exec(ctx, `DELETE FROM dbt_runs WHERE project_id=$1 AND state NOT IN ('pending','running') AND sequence<=(SELECT sequence FROM dbt_runs WHERE project_id=$1 ORDER BY sequence DESC OFFSET 100 LIMIT 1)`, p.ID); err != nil {
		return Run{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Run{}, err
	}
	return scanRun(m.DB.QueryRow(ctx, `SELECT `+runColumns+` FROM dbt_runs WHERE id::text=$1`, id))
}

func (m *Module) start(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "operator")
	if !ok {
		return
	}
	var in RunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Command == "" {
		in.Command = "build"
	}
	selection, err := checkSelect(in.Select)
	if err == nil && !slices.Contains(Commands, in.Command) {
		err = errors.New("Choose build, run, test, seed, snapshot or parse")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	run, err := m.queue(ctx, p, workspaces.Caller(ctx), "manual", in.Command, selection, in.FullRefresh)
	switch {
	case errors.Is(err, errBusy):
		platform.Error(w, 409, err.Error())
		return
	case err != nil:
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "dbt.run", p.ID, "queued")
	platform.JSON(w, 200, run)
}

func (m *Module) readRun(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "viewer")
	if !ok {
		return
	}
	m.Settle(r.Context())
	run, err := scanRun(m.DB.QueryRow(r.Context(), `SELECT `+runColumns+` FROM dbt_runs WHERE project_id::text=$1 AND id::text=$2`, p.ID, r.PathValue("run")))
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	if j, err := m.Actions.Jobs.Get(r.Context(), run.JobID); err == nil {
		run.Log = j.Output
	}
	platform.JSON(w, 200, run)
}

func (m *Module) cancel(w http.ResponseWriter, r *http.Request) {
	p, ok := m.load(w, r, "operator")
	if !ok {
		return
	}
	ctx, job := r.Context(), ""
	if m.DB.QueryRow(ctx, `SELECT job_id::text FROM dbt_runs WHERE project_id::text=$1 AND id::text=$2 AND state IN ('pending','running')`, p.ID, r.PathValue("run")).Scan(&job) != nil {
		platform.Error(w, 409, "This run has ended")
		return
	}
	u := workspaces.Caller(ctx)
	u.Role = "admin" // their role in the workspace was checked above
	if _, err := m.Actions.Jobs.Cancel(ctx, u, job); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "dbt.cancel", p.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Settle records how finished runs went, and the graph they read.
func (m *Module) Settle(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT r.id::text,r.project_id::text,r.command,r.files,COALESCE(j.state,'failed'),j.started_at,j.finished_at,a.result FROM dbt_runs r
 LEFT JOIN jobs j ON j.id=r.job_id LEFT JOIN action_results a ON a.job_id=r.job_id
 WHERE r.state IN ('pending','running') AND COALESCE(j.state,'failed')<>r.state ORDER BY r.sequence LIMIT 50`)
	if err != nil {
		return
	}
	type done struct {
		id, project, command, files, state string
		started, finished                  *time.Time
		result                             []byte
	}
	var list []done
	for rows.Next() {
		var d done
		if rows.Scan(&d.id, &d.project, &d.command, &d.files, &d.state, &d.started, &d.finished, &d.result) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		var out output
		_ = json.Unmarshal(d.result, &out)
		if out.Results == nil {
			out.Results = []Result{}
		}
		why := ""
		switch _, failed, _ := count(out.Results); {
		case d.state == "failed" && failed > 0:
			why = fmt.Sprintf("%d failed", failed)
		case d.state == "failed":
			why = "dbt could not run; its log says why"
		case d.state == "cancelled":
			why = "Cancelled"
		}
		results, _ := json.Marshal(out.Results)
		tag, err := m.DB.Exec(ctx, `UPDATE dbt_runs SET state=$2,started_at=$3,finished_at=$4,error=$5,results=$6 WHERE id::text=$1 AND state IN ('pending','running')`, d.id, d.state, d.started, d.finished, why, results)
		if err != nil || tag.RowsAffected() == 0 || d.state == "running" {
			continue
		}
		switch {
		case out.Graph != nil:
			graph, _ := json.Marshal(out.Graph)
			_, _ = m.DB.Exec(ctx, `UPDATE dbt_projects SET graph=$2,graph_at=COALESCE($3,now()),graph_files=$4,graph_error='' WHERE id::text=$1`, d.project, graph, d.finished, d.files)
		case d.state == "failed":
			_, _ = m.DB.Exec(ctx, `UPDATE dbt_projects SET graph_error=$2 WHERE id::text=$1`, d.project, "dbt could not read the project; the run's log says why")
		}
	}
}

// Start settles finished runs and starts scheduled builds, on the active
// Core.
func (m *Module) Start(ctx context.Context) error {
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.Settle(ctx)
				m.Due(ctx)
			}
		}
	}()
	return nil
}

// Due starts the builds whose time has come, as whoever saved the project
// last.
func (m *Module) Due(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+`,p.owner_id::text FROM dbt_projects p WHERE p.schedule<>'' AND p.next_run<=now() ORDER BY p.next_run LIMIT 20`)
	if err != nil {
		return
	}
	type due struct {
		Project
		owner string
	}
	var list []due
	for rows.Next() {
		var d due
		if p, err := scan(withOwner{rows, &d.owner}); err == nil {
			d.Project = p
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		// The next time is set first, so a build Core stops in does not
		// start twice.
		var at *time.Time
		if next, err := schedules.Next(d.Schedule, d.Timezone, time.Now()); err == nil {
			at = &next
		}
		if tag, err := m.DB.Exec(ctx, `UPDATE dbt_projects SET next_run=$2 WHERE id::text=$1 AND next_run<=now()`, d.ID, at); err != nil || tag.RowsAffected() == 0 {
			continue
		}
		why := ""
		if err := m.scheduled(ctx, d.Project, d.owner); err != nil {
			why = err.Error()
		}
		_, _ = m.DB.Exec(ctx, `UPDATE dbt_projects SET schedule_error=$2 WHERE id::text=$1`, d.ID, why)
	}
}

func (m *Module) scheduled(ctx context.Context, p Project, owner string) error {
	var u platform.User
	if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, owner).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return errors.New("Scheduled builds stopped: " + p.Owner + " is not active. Save the project to take it over")
	}
	if p.PullFirst && p.URL != "" {
		if err := m.refetch(ctx, p); err != nil {
			return errors.New("Could not pull the repository: " + err.Error())
		}
		fresh, err := m.project(ctx, p.WorkspaceID, p.ID)
		if err != nil {
			return err
		}
		p = fresh
	}
	_, err := m.queue(ctx, p, u, "schedule", "build", p.ScheduleSelect, false)
	return err
}

// withOwner reads one more column after a project's.
type withOwner struct {
	pgx.Row
	owner *string
}

func (w withOwner) Scan(dest ...any) error { return w.Row.Scan(append(dest, w.owner)...) }
