package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// ServerBackup is one Server's backups, rolled up from the policies that
// back it up (a policy names one Server): the Servers page shows it on each
// card and on the Server's own page. Status is, from worst to best:
//
//   - unprotected: no enabled policy backs the Server up
//   - never: enabled policies, none of which has run yet
//   - failed: the newest run of an enabled policy failed or was interrupted
//   - partial: the newest run saved some sources or repositories, not all
//   - running: the newest run is under way
//   - overdue: no successful run within StaleHours
//   - protected: the newest run succeeded, within StaleHours
//
// Only enabled policies count for the status, the last and next backups and
// the policy count; Policies lists the disabled ones too.
type ServerBackup struct {
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	Status        string `json:"status"`
	// LastRun is the newest run of the Server's enabled policies.
	LastRun *ServerRun `json:"lastRun"`
	// LastSuccess is when the newest successful run finished.
	LastSuccess *time.Time `json:"lastSuccess"`
	// NextRun is the soonest scheduled run; nil when no enabled policy has
	// a schedule.
	NextRun *time.Time `json:"nextRun"`
	// Policies are every policy that backs the Server up, by name.
	Policies []ServerPolicy `json:"policies"`
	// RecoveryPoints counts the snapshots of its policies in the catalog;
	// NewestPoint is the newest one's time.
	RecoveryPoints int        `json:"recoveryPoints"`
	NewestPoint    *time.Time `json:"newestPoint"`
	StaleHours     int        `json:"staleHours"`
}

// ServerRun is a policy's run, named by its policy. JobID opens its output.
type ServerRun struct {
	PolicyID   string     `json:"policyId"`
	Policy     string     `json:"policy"`
	Status     string     `json:"status"`
	Error      string     `json:"error"`
	JobID      string     `json:"jobId"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// ServerPolicy is a policy as a Server's page lists it: what it backs up,
// when, what it keeps and where, and its newest run.
type ServerPolicy struct {
	ID           string                         `json:"id"`
	Name         string                         `json:"name"`
	Enabled      bool                           `json:"enabled"`
	Sources      []ServerSource                 `json:"sources"`
	Schedule     string                         `json:"schedule"`
	Timezone     string                         `json:"timezone"`
	NextRun      *time.Time                     `json:"nextRun"`
	Retention    *agentprotocol.BackupRetention `json:"retention"`
	Destinations []Destination                  `json:"destinations"`
	LastRun      *ServerRun                     `json:"lastRun"`
	LastSuccess  *time.Time                     `json:"lastSuccess"`
}

// ServerSource is what a source backs up, without its commands: paths, a
// volume, every volume, a command's output, a container or the machine.
type ServerSource struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Paths     []string `json:"paths,omitempty"`
	Volume    string   `json:"volume,omitempty"`
	Container string   `json:"container,omitempty"`
	Mode      string   `json:"mode,omitempty"`
}

// ServerBackupDetail is a Server's backups with its newest recovery points.
type ServerBackupDetail struct {
	ServerBackup
	Points []ServerPoint `json:"points"`
}

// ServerPoint is one recovery point of a Server, newest first.
type ServerPoint struct {
	ID           string    `json:"id"`
	Snapshot     string    `json:"snapshot"`
	Time         time.Time `json:"time"`
	PolicyID     string    `json:"policyId"`
	Policy       string    `json:"policy"`
	RepositoryID string    `json:"repositoryId"`
	Repository   string    `json:"repository"`
	Host         string    `json:"host"`
	Paths        []string  `json:"paths"`
	Bytes        int64     `json:"bytes"`
}

// ServerRunResult is what Back Up Now queued: one execution per enabled
// policy, and the policies already running, which are left as they are.
type ServerRunResult struct {
	Jobs    []jobs.Job `json:"jobs"`
	Running []string   `json:"running"`
}

// serverStaleHours is how long after its last success a Server's backup is
// overdue, as Coverage judges copies by default.
const serverStaleHours = 48

// pointsShown is how many recovery points a Server's page lists.
const pointsShown = 20

// serverStatus rolls a Server's enabled policies up into one status (see
// ServerBackup).
func serverStatus(enabled int, last *ServerRun, lastSuccess *time.Time, now time.Time, stale time.Duration) string {
	switch {
	case enabled == 0:
		return "unprotected"
	case last == nil:
		return "never"
	case last.Status == "failed" || last.Status == "interrupted" || last.Status == "cancelled":
		return "failed"
	case last.Status == "partial":
		return "partial"
	case last.Status == "running":
		return "running"
	case lastSuccess == nil || now.Sub(*lastSuccess) > stale:
		return "overdue"
	}
	return "protected"
}

// rollUp fills a Server's last and next backups and status from its
// policies.
func rollUp(s *ServerBackup, now time.Time) {
	enabled := 0
	for _, p := range s.Policies {
		if !p.Enabled {
			continue
		}
		enabled++
		if p.LastRun != nil && (s.LastRun == nil || p.LastRun.StartedAt.After(s.LastRun.StartedAt)) {
			s.LastRun = p.LastRun
		}
		s.LastSuccess = newer(s.LastSuccess, p.LastSuccess)
		if p.NextRun != nil && (s.NextRun == nil || p.NextRun.Before(*s.NextRun)) {
			s.NextRun = p.NextRun
		}
	}
	s.StaleHours = serverStaleHours
	s.Status = serverStatus(enabled, s.LastRun, s.LastSuccess, now, serverStaleHours*time.Hour)
}

// serverBackups builds the backups of agent Servers, or of one when id is
// set, in name order.
func (m *Module) serverBackups(ctx context.Context, id string) ([]ServerBackup, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE endpoint LIKE 'agent://%' AND kind='docker' AND ($1='' OR id::text=$1) ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	out := []ServerBackup{}
	index := map[string]int{}
	for rows.Next() {
		s := ServerBackup{Policies: []ServerPolicy{}}
		if err = rows.Scan(&s.EnvironmentID, &s.Server); err != nil {
			rows.Close()
			return nil, err
		}
		index[s.EnvironmentID] = len(out)
		out = append(out, s)
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	// Policies with their newest run and newest success.
	rows, err = m.DB.Query(ctx, `SELECT p.id::text,p.name,p.environment_id::text,p.enabled,p.definition,p.schedule,p.timezone,
 (SELECT s.next_run FROM schedules s WHERE s.id=p.schedule_id AND s.enabled),
 lr.id::text,COALESCE(lr.job_id::text,''),lr.status,lr.error,lr.started_at,lr.finished_at,
 (SELECT max(r.finished_at) FROM backup_runs r WHERE r.policy_id=p.id AND r.status='succeeded')
 FROM backup_policies p
 LEFT JOIN LATERAL (SELECT id,job_id,status,error,started_at,finished_at FROM backup_runs WHERE policy_id=p.id ORDER BY started_at DESC LIMIT 1) lr ON true
 WHERE ($1='' OR p.environment_id::text=$1) ORDER BY p.name`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p ServerPolicy
		var env string
		var raw []byte
		var runID, runStatus, runError *string
		var runJob string
		var runStarted, runFinished *time.Time
		if err = rows.Scan(&p.ID, &p.Name, &env, &p.Enabled, &raw, &p.Schedule, &p.Timezone, &p.NextRun,
			&runID, &runJob, &runStatus, &runError, &runStarted, &runFinished, &p.LastSuccess); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := index[env]; !ok {
			continue
		}
		var d definition
		if err = json.Unmarshal(raw, &d); err != nil {
			rows.Close()
			return nil, err
		}
		p.Retention = d.Retention
		p.Sources = []ServerSource{}
		for _, src := range d.Sources {
			p.Sources = append(p.Sources, ServerSource{Name: src.Name, Kind: src.Kind, Paths: src.Paths, Volume: src.Volume, Container: src.Container, Mode: src.Mode})
		}
		p.Destinations = []Destination{}
		if runID != nil && runStarted != nil {
			p.LastRun = &ServerRun{PolicyID: p.ID, Policy: p.Name, Status: deref(runStatus), Error: deref(runError), JobID: runJob, StartedAt: *runStarted, FinishedAt: runFinished}
		}
		out[index[env]].Policies = append(out[index[env]].Policies, p)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// Destinations, in priority order.
	dests := map[string][]Destination{}
	rows, err = m.DB.Query(ctx, `SELECT l.policy_id::text,r.id::text,r.name FROM backup_policy_repositories l JOIN backup_repositories r ON r.id=l.repository_id ORDER BY l.policy_id,l.priority`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var policy string
		var d Destination
		if err = rows.Scan(&policy, &d.RepositoryID, &d.Name); err != nil {
			rows.Close()
			return nil, err
		}
		dests[policy] = append(dests[policy], d)
	}
	rows.Close()
	for i := range out {
		for j := range out[i].Policies {
			if d := dests[out[i].Policies[j].ID]; d != nil {
				out[i].Policies[j].Destinations = d
			}
		}
	}
	// Recovery points in the catalog, by Server.
	rows, err = m.DB.Query(ctx, `SELECT p.environment_id::text,count(*),max(s.time) FROM backup_snapshots s JOIN backup_policies p ON p.id=s.policy_id
 WHERE ($1='' OR p.environment_id::text=$1) GROUP BY 1`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var env string
		var count int
		var newest *time.Time
		if err = rows.Scan(&env, &count, &newest); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := index[env]; ok {
			out[i].RecoveryPoints, out[i].NewestPoint = count, newest
		}
	}
	rows.Close()
	now := m.now()
	for i := range out {
		rollUp(&out[i], now)
	}
	return out, rows.Err()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// listServerBackups lists every agent Server's backups the caller may see.
func (m *Module) listServerBackups(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.serverBackups(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Could not load the Servers' backups")
		return
	}
	reach := platform.Reaching(r, "read")
	out := []ServerBackup{}
	for _, s := range list {
		if reach("server", s.EnvironmentID) {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

// getServerBackup is one Server's backups with its newest recovery points.
func (m *Module) getServerBackup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !platform.Reaching(r, "read")("server", id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	list, err := m.serverBackups(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the Server's backups")
		return
	}
	if len(list) == 0 {
		platform.Error(w, 404, "Server not found, or it has no agent that can back up")
		return
	}
	out := ServerBackupDetail{ServerBackup: list[0], Points: []ServerPoint{}}
	rows, err := m.DB.Query(r.Context(), `SELECT s.id::text,s.snapshot,s.time,COALESCE(s.policy_id::text,''),s.policy_name,COALESCE(s.repository_id::text,''),s.repository_name,s.host,s.paths,s.bytes
 FROM backup_snapshots s JOIN backup_policies p ON p.id=s.policy_id WHERE p.environment_id::text=$1 ORDER BY s.time DESC,s.id DESC LIMIT $2`, id, pointsShown)
	if err != nil {
		platform.Error(w, 500, "Could not load the Server's recovery points")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var p ServerPoint
		var paths []byte
		if err = rows.Scan(&p.ID, &p.Snapshot, &p.Time, &p.PolicyID, &p.Policy, &p.RepositoryID, &p.Repository, &p.Host, &paths, &p.Bytes); err != nil {
			platform.Error(w, 500, "Could not load the Server's recovery points")
			return
		}
		_ = json.Unmarshal(paths, &p.Paths)
		if p.Paths == nil {
			p.Paths = []string{}
		}
		out.Points = append(out.Points, p)
	}
	platform.JSON(w, 200, out)
}

// runServerBackup is Back Up Now for a Server: it queues a backup.run of
// each enabled policy that backs the Server up, as each policy's own Back
// Up Now does. A policy already running is left to finish.
func (m *Module) runServerBackup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !platform.Reaching(r, "execute")("server", id) {
		platform.Error(w, 404, "Server not found")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM backup_policies WHERE environment_id::text=$1 AND enabled ORDER BY name`, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the Server's backup policies")
		return
	}
	ids := []string{}
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			ids = append(ids, p)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		platform.Error(w, 400, "No enabled backup policy backs up this Server. Add it to a policy on the Backups page")
		return
	}
	out := ServerRunResult{Jobs: []jobs.Job{}, Running: []string{}}
	u := platform.CurrentUser(r)
	for _, policy := range ids {
		p, err := m.Prepare(ctx, policy, "manual")
		if err != nil {
			continue
		}
		j, err := m.Jobs.Enqueue(ctx, u, p.Kind, p.Resource, p.Label, p.Payload)
		switch {
		case errors.Is(err, jobs.ErrBusy):
			out.Running = append(out.Running, p.Label)
		case err != nil:
			platform.Error(w, 500, "Could not queue the backups")
			return
		default:
			out.Jobs = append(out.Jobs, j)
		}
	}
	platform.Audit(m.DB, r, "backup.server.run", id, "success")
	platform.JSON(w, 202, out)
}
