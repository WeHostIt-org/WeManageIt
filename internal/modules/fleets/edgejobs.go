package fleets

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/robfig/cron/v3"

	"wemanageit/internal/platform"
)

const edgeSchema = `CREATE TABLE fleet_edge_jobs(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,description text NOT NULL DEFAULT '',
 script text NOT NULL,image text NOT NULL DEFAULT 'alpine:3.22',host_access boolean NOT NULL DEFAULT false,
 group_ids uuid[] NOT NULL DEFAULT '{}',environment_ids uuid[] NOT NULL DEFAULT '{}',
 schedule text NOT NULL DEFAULT '',timezone text NOT NULL DEFAULT 'UTC',enabled boolean NOT NULL DEFAULT true,next_run timestamptz,
 timeout_seconds integer NOT NULL DEFAULT 600,owner_id uuid REFERENCES users(id) ON DELETE SET NULL,version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
CREATE TABLE fleet_edge_runs(id uuid PRIMARY KEY,job_id uuid NOT NULL REFERENCES fleet_edge_jobs(id) ON DELETE CASCADE,
 trigger text NOT NULL CHECK(trigger IN ('manual','schedule')),actor text NOT NULL,started_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX fleet_edge_runs_job ON fleet_edge_runs(job_id,started_at DESC);
CREATE TABLE fleet_edge_run_targets(run_id uuid NOT NULL REFERENCES fleet_edge_runs(id) ON DELETE CASCADE,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,exec_id uuid,problem text NOT NULL DEFAULT '',PRIMARY KEY(run_id,environment_id));`

// EdgeJob is a script run across servers: in a short-lived container, or
// with host access, in the host's root filesystem and namespaces.
type EdgeJob struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	Script         string     `json:"script"`
	Image          string     `json:"image"`
	HostAccess     bool       `json:"hostAccess"`
	GroupIDs       []string   `json:"groupIds"`
	EnvironmentIDs []string   `json:"environmentIds"`
	Schedule       string     `json:"schedule"`
	Timezone       string     `json:"timezone"`
	Enabled        bool       `json:"enabled"`
	NextRun        *time.Time `json:"nextRun"`
	TimeoutSeconds int        `json:"timeoutSeconds"`
	Version        int        `json:"version"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	UpdatedBy      string     `json:"updatedBy"`
	LastRun        *EdgeRun   `json:"lastRun"`
}

// EdgeRun is one run of a job across its servers.
type EdgeRun struct {
	ID        string          `json:"id"`
	Trigger   string          `json:"trigger"`
	Actor     string          `json:"actor"`
	StartedAt time.Time       `json:"startedAt"`
	Targets   []EdgeRunTarget `json:"targets"`
	Summary   map[string]int  `json:"summary"`
}

// EdgeRunTarget is the run on one server: an execution in Jobs &
// Executions, or why it did not start.
type EdgeRunTarget struct {
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	ExecutionID   string `json:"executionId,omitempty"`
	State         string `json:"state"`
	Problem       string `json:"problem,omitempty"`
}

type edgeExecution struct {
	RunID          string
	JobID          string
	Name           string
	EnvironmentID  string
	Script         string
	Image          string
	HostAccess     bool
	TimeoutSeconds int
}

var imageRef = regexp.MustCompile(`^[a-z0-9]+([._/-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(@sha256:[a-f0-9]{64})?$`)

func (m *Module) registerEdgeJobs(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/fleets/edge-jobs", m.listEdgeJobs)
	mux.HandleFunc("POST /api/fleets/edge-jobs", m.saveEdgeJob)
	mux.HandleFunc("PUT /api/fleets/edge-jobs/{id}", m.saveEdgeJob)
	mux.HandleFunc("DELETE /api/fleets/edge-jobs/{id}", m.removeEdgeJob)
	mux.HandleFunc("POST /api/fleets/edge-jobs/{id}/run", m.runEdgeJob)
	mux.HandleFunc("GET /api/fleets/edge-jobs/{id}/runs", m.edgeRuns)
	mux.HandleFunc("POST /api/fleets/edge-runs/{id}/cancel", m.cancelEdgeRun)
}

func (in *EdgeJob) normalize() error {
	in.Name, in.Description, in.Image = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.Image)
	in.Schedule, in.Timezone = strings.TrimSpace(in.Schedule), strings.TrimSpace(in.Timezone)
	in.GroupIDs, in.EnvironmentIDs = unique(in.GroupIDs), unique(in.EnvironmentIDs)
	if in.Image == "" {
		in.Image = "alpine:3.22"
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = 600
	}
	switch {
	case !deploymentName.MatchString(in.Name):
		return errors.New("Use a name of 1–80 letters, digits, spaces, dots, dashes or underscores")
	case strings.TrimSpace(in.Script) == "" || len(in.Script) > 64<<10 || strings.ContainsRune(in.Script, 0):
		return errors.New("Enter a script of up to 64 KiB")
	case !imageRef.MatchString(in.Image):
		return errors.New("Enter an image reference such as alpine:3.22")
	case len(in.GroupIDs)+len(in.EnvironmentIDs) == 0:
		return errors.New("Target at least one Edge group or server")
	case in.TimeoutSeconds < 10 || in.TimeoutSeconds > 86400:
		return errors.New("Use a timeout of 10 seconds to 24 hours")
	case len(in.Description) > 500:
		return errors.New("Keep the description under 500 characters")
	}
	if in.Schedule != "" {
		if _, err := nextRun(in.Schedule, in.Timezone, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

// nextRun is the schedule's next time after from.
func nextRun(schedule, timezone string, from time.Time) (time.Time, error) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, errors.New("Unknown time zone " + timezone)
	}
	s, err := cron.ParseStandard(schedule)
	if err != nil {
		return time.Time{}, errors.New("Use a five-field cron schedule such as 0 3 * * *, or @daily")
	}
	next := s.Next(from.In(loc))
	if next.IsZero() {
		return next, errors.New("The schedule never runs")
	}
	return next, nil
}

func (m *Module) loadEdgeJobs(ctx context.Context, where string, args ...any) ([]EdgeJob, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,script,image,host_access,group_ids::text[],environment_ids::text[],schedule,timezone,enabled,next_run,timeout_seconds,version,updated_at,updated_by
 FROM fleet_edge_jobs `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	out := []EdgeJob{}
	for rows.Next() {
		var j EdgeJob
		if err = rows.Scan(&j.ID, &j.Name, &j.Description, &j.Script, &j.Image, &j.HostAccess, &j.GroupIDs, &j.EnvironmentIDs, &j.Schedule, &j.Timezone, &j.Enabled, &j.NextRun, &j.TimeoutSeconds, &j.Version, &j.UpdatedAt, &j.UpdatedBy); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, j)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		runs, err := m.loadRuns(ctx, out[i].ID, 1)
		if err != nil {
			return nil, err
		}
		if len(runs) > 0 {
			out[i].LastRun = &runs[0]
		}
	}
	return out, nil
}

func (m *Module) loadRuns(ctx context.Context, jobID string, limit int) ([]EdgeRun, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,trigger,actor,started_at FROM fleet_edge_runs WHERE job_id::text=$1 ORDER BY started_at DESC LIMIT $2`, jobID, limit)
	if err != nil {
		return nil, err
	}
	out := []EdgeRun{}
	for rows.Next() {
		var r EdgeRun
		if err = rows.Scan(&r.ID, &r.Trigger, &r.Actor, &r.StartedAt); err != nil {
			rows.Close()
			return nil, err
		}
		r.Targets, r.Summary = []EdgeRunTarget{}, map[string]int{}
		out = append(out, r)
	}
	rows.Close()
	for i := range out {
		trows, err := m.DB.Query(ctx, `SELECT t.environment_id::text,e.name,coalesce(t.exec_id::text,''),coalesce(j.state,CASE WHEN t.problem<>'' THEN 'skipped' ELSE 'unknown' END),t.problem
 FROM fleet_edge_run_targets t JOIN environments e ON e.id=t.environment_id LEFT JOIN jobs j ON j.id=t.exec_id WHERE t.run_id::text=$1 ORDER BY e.name`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for trows.Next() {
			var t EdgeRunTarget
			if err = trows.Scan(&t.EnvironmentID, &t.Environment, &t.ExecutionID, &t.State, &t.Problem); err != nil {
				trows.Close()
				return nil, err
			}
			out[i].Targets = append(out[i].Targets, t)
			out[i].Summary[t.State]++
		}
		trows.Close()
	}
	return out, nil
}

func (m *Module) listEdgeJobs(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	envs, all, err := m.Accessible(r.Context(), u, "viewer")
	if err != nil {
		platform.Error(w, 500, "Could not load Edge jobs")
		return
	}
	list, err := m.loadEdgeJobs(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load Edge jobs")
		return
	}
	if all {
		platform.JSON(w, 200, list)
		return
	}
	out := []EdgeJob{}
	for _, j := range list {
		members, err := m.Members(r.Context(), j.GroupIDs, j.EnvironmentIDs)
		if err != nil {
			platform.Error(w, 500, "Could not load Edge jobs")
			return
		}
		for _, mb := range members {
			if envs[mb.ID] {
				out = append(out, j)
				break
			}
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveEdgeJob(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in EdgeJob
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var n int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM fleet_groups WHERE id::text=ANY($1)`, in.GroupIDs).Scan(&n); err != nil || n != len(in.GroupIDs) {
		platform.Error(w, 400, "One of the chosen groups no longer exists")
		return
	}
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM environments WHERE id::text=ANY($1) AND kind='docker'`, in.EnvironmentIDs).Scan(&n); err != nil || n != len(in.EnvironmentIDs) {
		platform.Error(w, 400, "Choose Docker servers; one of them is missing or a Kubernetes cluster")
		return
	}
	var next *time.Time
	if in.Schedule != "" && in.Enabled {
		t, _ := nextRun(in.Schedule, in.Timezone, m.clock())
		next = &t
	}
	id, u, uid := r.PathValue("id"), platform.CurrentUser(r).Username, platform.CurrentUser(r).ID
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO fleet_edge_jobs(id,name,description,script,image,host_access,group_ids,environment_ids,schedule,timezone,enabled,next_run,timeout_seconds,updated_by,owner_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, id, in.Name, in.Description, in.Script, in.Image, in.HostAccess, in.GroupIDs, in.EnvironmentIDs, in.Schedule, in.Timezone, in.Enabled, next, in.TimeoutSeconds, u, uid)
	} else {
		tag, e := m.DB.Exec(r.Context(), `UPDATE fleet_edge_jobs SET name=$2,description=$3,script=$4,image=$5,host_access=$6,group_ids=$7,environment_ids=$8,schedule=$9,timezone=$10,enabled=$11,next_run=$12,timeout_seconds=$13,updated_by=$14,owner_id=$16,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$15`, id, in.Name, in.Description, in.Script, in.Image, in.HostAccess, in.GroupIDs, in.EnvironmentIDs, in.Schedule, in.Timezone, in.Enabled, next, in.TimeoutSeconds, u, in.Version, uid)
		err = e
		if e == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The Edge job changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the Edge job. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "fleet.edgejob.save", id, "success")
	list, err := m.loadEdgeJobs(r.Context(), "WHERE id::text=$1", id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "Could not load the Edge job")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) removeEdgeJob(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM fleet_edge_jobs WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Edge job not found")
		return
	}
	platform.Audit(m.DB, r, "fleet.edgejob.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// startRun queues the job on each of its servers. A server that cannot
// take it (a cluster, or the job still running there) is recorded with the
// reason.
func (m *Module) startRun(ctx context.Context, u platform.User, j EdgeJob, trigger string) (EdgeRun, error) {
	members, err := m.Members(ctx, j.GroupIDs, j.EnvironmentIDs)
	if err != nil {
		return EdgeRun{}, err
	}
	if len(members) == 0 {
		return EdgeRun{}, errors.New("The job's groups have no servers")
	}
	owner, err := m.owner(ctx, "fleet_edge_jobs", j.ID)
	if err != nil {
		return EdgeRun{}, err
	}
	runID := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO fleet_edge_runs(id,job_id,trigger,actor) VALUES($1,$2,$3,$4)`, runID, j.ID, trigger, u.Username); err != nil {
		return EdgeRun{}, err
	}
	for _, env := range members {
		problem, execID := "", any(nil)
		if env.Kind != "docker" {
			problem = "Kubernetes clusters do not run Edge jobs"
		} else {
			job, err := m.Jobs.Enqueue(ctx, owner, "edge.job", "edgejob:"+j.ID+":"+env.ID, label(j.Name+" · "+env.Name, u, owner), edgeExecution{
				RunID: runID, JobID: j.ID, Name: j.Name, EnvironmentID: env.ID, Script: j.Script, Image: j.Image, HostAccess: j.HostAccess, TimeoutSeconds: j.TimeoutSeconds})
			if err != nil {
				problem = "Still running from an earlier run"
			} else {
				execID = job.ID
			}
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO fleet_edge_run_targets(run_id,environment_id,exec_id,problem) VALUES($1,$2,$3,$4)`, runID, env.ID, execID, problem); err != nil {
			return EdgeRun{}, err
		}
	}
	runs, err := m.loadRuns(ctx, j.ID, 1)
	if err != nil || len(runs) == 0 {
		return EdgeRun{}, errors.New("Could not load the run")
	}
	return runs[0], nil
}

func (m *Module) edgeJobFor(w http.ResponseWriter, r *http.Request, id string) (EdgeJob, bool) {
	list, err := m.loadEdgeJobs(r.Context(), "WHERE id::text=$1", id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 404, "Edge job not found")
		return EdgeJob{}, false
	}
	members, err := m.Members(r.Context(), list[0].GroupIDs, list[0].EnvironmentIDs)
	if err != nil {
		platform.Error(w, 500, "Could not resolve the job's servers")
		return EdgeJob{}, false
	}
	ok, err := m.canOperate(r.Context(), platform.CurrentUser(r), members)
	if err != nil || !ok {
		platform.Error(w, 403, "You need operator access to every server this job targets")
		return EdgeJob{}, false
	}
	return list[0], true
}

func (m *Module) runEdgeJob(w http.ResponseWriter, r *http.Request) {
	j, ok := m.edgeJobFor(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	run, err := m.startRun(r.Context(), platform.CurrentUser(r), j, "manual")
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "fleet.edgejob.run", j.ID, "success")
	platform.JSON(w, 202, run)
}

func (m *Module) edgeRuns(w http.ResponseWriter, r *http.Request) {
	// Runs show what the job did on its servers: the same access as the job.
	if _, ok := m.edgeJobFor(w, r, r.PathValue("id")); !ok {
		return
	}
	u := platform.CurrentUser(r)
	envs, all, err := m.Accessible(r.Context(), u, "viewer")
	if err != nil {
		platform.Error(w, 500, "Could not load runs")
		return
	}
	runs, err := m.loadRuns(r.Context(), r.PathValue("id"), 50)
	if err != nil {
		platform.Error(w, 500, "Could not load runs")
		return
	}
	if !all {
		for i := range runs {
			kept := []EdgeRunTarget{}
			for _, t := range runs[i].Targets {
				if envs[t.EnvironmentID] {
					kept = append(kept, t)
				}
			}
			runs[i].Targets = kept
		}
	}
	platform.JSON(w, 200, runs)
}

// cancelEdgeRun cancels the run's executions that have not finished.
func (m *Module) cancelEdgeRun(w http.ResponseWriter, r *http.Request) {
	var jobID string
	if err := m.DB.QueryRow(r.Context(), `SELECT job_id::text FROM fleet_edge_runs WHERE id::text=$1`, r.PathValue("id")).Scan(&jobID); err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	if _, ok := m.edgeJobFor(w, r, jobID); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT t.exec_id::text FROM fleet_edge_run_targets t JOIN jobs j ON j.id=t.exec_id WHERE t.run_id::text=$1 AND j.state IN ('pending','running')`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		_, _ = m.Jobs.Cancel(r.Context(), platform.CurrentUser(r), id)
	}
	platform.Audit(m.DB, r, "fleet.edgerun.cancel", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]int{"cancelled": len(ids)})
}

// runSchedules starts the scheduled jobs that are due, once each, even
// with several Core replicas.
func (m *Module) runSchedules(ctx context.Context) {
	for {
		var j EdgeJob
		started := false
		err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `SELECT id::text,schedule,timezone FROM fleet_edge_jobs WHERE enabled AND schedule<>'' AND next_run<=now() ORDER BY next_run LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&j.ID, &j.Schedule, &j.Timezone)
			if err != nil {
				return err
			}
			next, err := nextRun(j.Schedule, j.Timezone, m.clock())
			var due any
			if err == nil {
				due = next
			}
			if _, err = tx.Exec(ctx, `UPDATE fleet_edge_jobs SET next_run=$2 WHERE id::text=$1`, j.ID, due); err != nil {
				return err
			}
			started = true
			return nil
		})
		if err != nil || !started {
			return
		}
		list, err := m.loadEdgeJobs(ctx, "WHERE id::text=$1", j.ID)
		if err == nil && len(list) == 1 {
			_, _ = m.startRun(ctx, platform.User{Username: "schedule", Role: "admin"}, list[0], "schedule")
		}
	}
}

// executeEdgeJob runs the script on one server in a short-lived container
// and streams its output. With host access the container is privileged,
// shares the host's PID and network namespaces and runs the script with
// chroot in the host's root filesystem, mounted at /host.
func (m *Module) executeEdgeJob(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in edgeExecution
	if err := json.Unmarshal(raw, &in); err != nil || in.EnvironmentID == "" || in.Script == "" || !imageRef.MatchString(in.Image) {
		return errors.New("Invalid Edge job execution")
	}
	if m.Engine == nil {
		return errors.New("Docker is unavailable for Edge jobs")
	}
	timeout := time.Duration(in.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	e, err := m.Engine(ctx, in.EnvironmentID)
	if err != nil {
		return fmt.Errorf("Server unavailable: %w", err)
	}
	defer e.Close()
	if _, err = e.Call(ctx, "GET", "/images/"+url.PathEscape(in.Image)+"/json", nil); err != nil {
		if m.Pull == nil {
			return fmt.Errorf("Image %s is not on the server", in.Image)
		}
		fmt.Fprintf(out, "Pulling %s.\n", in.Image)
		if err = m.Pull(ctx, in.EnvironmentID, in.Image, out); err != nil {
			return err
		}
	}
	command := []string{"sh", "-c", in.Script}
	host := map[string]any{"Init": true}
	if in.HostAccess {
		command = []string{"chroot", "/host", "sh", "-c", in.Script}
		host = map[string]any{"Privileged": true, "PidMode": "host", "NetworkMode": "host", "Binds": []string{"/:/host"}}
	}
	config := map[string]any{"Image": in.Image, "Entrypoint": command[:1], "Cmd": command[1:], "Env": []string{"WMI_EDGE_JOB=" + in.Name, "WMI_EDGE_RUN=" + in.RunID},
		"Labels": map[string]string{"wemanageit.edge-job": in.JobID, "wemanageit.edge-run": in.RunID}, "HostConfig": host}
	b, err := e.Call(ctx, "POST", "/containers/create?name="+url.QueryEscape("wmi-edge-"+shortID(in.RunID)+"-"+shortID(in.JobID)), config)
	if err != nil {
		return fmt.Errorf("Could not create the container: %w", err)
	}
	var created struct{ ID string }
	if err = json.Unmarshal(b, &created); err != nil || created.ID == "" {
		return errors.New("Docker did not return the container")
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		_, _ = e.Call(cleanup, "DELETE", "/containers/"+created.ID+"?force=true&v=true", nil)
	}()
	if _, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/start", nil); err != nil {
		return fmt.Errorf("Could not start the container: %w", err)
	}
	if in.HostAccess {
		fmt.Fprintln(out, "Running on the host (privileged, host namespaces).")
	}
	stream := *e.HTTP
	stream.Timeout = 0
	req, err := http.NewRequestWithContext(ctx, "GET", e.Base+e.Prefix+"/containers/"+created.ID+"/logs?follow=true&stdout=true&stderr=true", nil)
	if err != nil {
		return err
	}
	res, err := stream.Do(req)
	if err != nil {
		return fmt.Errorf("Could not read the output: %w", err)
	}
	err = demux(res.Body, out)
	res.Body.Close()
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("Stopped after the %s timeout", timeout)
		}
		return errors.New("Edge job stopped")
	}
	if err != nil {
		return fmt.Errorf("Output interrupted: %w", err)
	}
	b, err = e.Call(ctx, "POST", "/containers/"+created.ID+"/wait", nil)
	if err != nil {
		return fmt.Errorf("Could not read the exit status: %w", err)
	}
	var waited struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	if err = json.Unmarshal(b, &waited); err != nil {
		return errors.New("Could not read the exit status")
	}
	if waited.Error != nil && waited.Error.Message != "" {
		return errors.New("Docker: " + waited.Error.Message)
	}
	if waited.StatusCode != 0 {
		return fmt.Errorf("The script exited with status %d", waited.StatusCode)
	}
	return nil
}

// demux copies Docker's multiplexed log stream to out as frames arrive.
func demux(r io.Reader, out io.Writer) error {
	header := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		if header[0] > 2 || header[1] != 0 {
			if _, err := out.Write(header); err != nil {
				return err
			}
			_, err := io.Copy(out, r)
			return err
		}
		if _, err := io.CopyN(out, r, int64(binary.BigEndian.Uint32(header[4:8]))); err != nil {
			return err
		}
	}
}

func shortID(id string) string {
	id = strings.ReplaceAll(id, "-", "")
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// RunSchedulesNow starts the scheduled Edge jobs that are due, without
// waiting for the background loop.
func (m *Module) RunSchedulesNow(ctx context.Context) { m.runSchedules(ctx) }
