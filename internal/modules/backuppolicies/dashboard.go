package backuppolicies

import (
	"context"
	"net/http"
	"time"

	"wemanageit/internal/errsummary"
	"wemanageit/internal/platform"
)

// Dashboard is the state of server backups: totals, a daily trend of run
// outcomes and bytes added over the last 30 days, recent runs, and the
// policies that need attention.
type Dashboard struct {
	Policies        int `json:"policies"`
	EnabledPolicies int `json:"enabledPolicies"`
	Servers         int `json:"servers"`
	Repositories    int `json:"repositories"`
	Snapshots       int `json:"snapshots"`
	// StoredBytes sums the last measurement of the Measured repositories.
	StoredBytes int64       `json:"storedBytes"`
	Measured    int         `json:"measured"`
	Trend       []TrendDay  `json:"trend"`
	Recent      []RecentRun `json:"recent"`
	Attention   []Attention `json:"attention"`
}

// TrendDay counts the runs started on a day (UTC) by outcome, and the bytes
// they added to repositories. Failed includes interrupted runs.
type TrendDay struct {
	Day        string `json:"day"`
	Succeeded  int    `json:"succeeded"`
	Partial    int    `json:"partial"`
	Failed     int    `json:"failed"`
	BytesAdded int64  `json:"bytesAdded"`
}

// RecentRun is a policy run, with its execution.
type RecentRun struct {
	ID         string `json:"id"`
	PolicyID   string `json:"policyId"`
	PolicyName string `json:"policyName"`
	Server     string `json:"server"`
	Trigger    string `json:"trigger"`
	Status     string `json:"status"`
	Error      string `json:"error"`
	// Explained is a common error in plain words.
	Explained  *errsummary.Explanation `json:"explained,omitempty"`
	StartedAt  time.Time               `json:"startedAt"`
	FinishedAt *time.Time              `json:"finishedAt"`
	JobID      string                  `json:"jobId"`
	BytesAdded int64                   `json:"bytesAdded"`
}

// Attention is an enabled policy whose last run did not succeed, that has
// not backed up for two days, or that never ran.
type Attention struct {
	PolicyID   string     `json:"policyId"`
	PolicyName string     `json:"policyName"`
	Server     string     `json:"server"`
	Reason     string     `json:"reason"`
	LastRun    *time.Time `json:"lastRun"`
	// Status and Error are the last run's, and Explained is a common error
	// in plain words.
	Status    string                  `json:"status,omitempty"`
	Error     string                  `json:"error,omitempty"`
	Explained *errsummary.Explanation `json:"explained,omitempty"`
	// Recoverable is the newest snapshot that can still be restored: its
	// repository did not fail its last integrity check.
	Recoverable *RecoverableSnapshot `json:"recoverable,omitempty"`
}

// RecoverableSnapshot is a policy's newest snapshot to restore from.
type RecoverableSnapshot struct {
	Time       time.Time `json:"time"`
	Repository string    `json:"repository"`
}

// BackupStatus summarizes backups for the workspace status: enabled
// policies, and how many need attention.
type BackupStatus struct {
	Policies  int `json:"policies"`
	Attention int `json:"attention"`
	Failing   int `json:"failing"`
}

// bytesAdded sums what a run's result added to its repositories.
const bytesAdded = `COALESCE((SELECT sum((s->>'bytesAdded')::bigint) FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.result->'destinations')='array' THEN r.result->'destinations' ELSE '[]' END) d,
 jsonb_array_elements(CASE WHEN jsonb_typeof(d->'snapshots')='array' THEN d->'snapshots' ELSE '[]' END) s),0)`

func (m *Module) attention(ctx context.Context) ([]Attention, error) {
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.name,e.name,l.status,l.error,l.started_at,
 (SELECT max(started_at) FROM backup_runs s WHERE s.policy_id=p.id AND s.status='succeeded'),c.time,c.name
 FROM backup_policies p JOIN environments e ON e.id=p.environment_id
 LEFT JOIN LATERAL (SELECT status,error,started_at FROM backup_runs r WHERE r.policy_id=p.id AND r.status<>'running' ORDER BY started_at DESC LIMIT 1) l ON true
 LEFT JOIN LATERAL (SELECT s.time,b.name FROM backup_snapshots s JOIN backup_repositories b ON b.id=s.repository_id WHERE s.policy_id=p.id AND b.verify_status IN ('','ok') ORDER BY s.time DESC LIMIT 1) c ON true
 WHERE p.enabled ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attention{}
	for rows.Next() {
		var a Attention
		var status, message, repository *string
		var lastSuccess, snapshot *time.Time
		if err := rows.Scan(&a.PolicyID, &a.PolicyName, &a.Server, &status, &message, &a.LastRun, &lastSuccess, &snapshot, &repository); err != nil {
			return nil, err
		}
		switch {
		case status == nil:
			a.Reason = "Never ran"
		case *status != "succeeded":
			a.Reason = "Last run " + *status
			a.Status, a.Error, a.Explained = *status, *message, errsummary.Explain(*message)
			if *message != "" {
				a.Reason += ": " + *message
			}
		case lastSuccess == nil || time.Since(*lastSuccess) > 48*time.Hour:
			a.Reason = "No successful backup for 2 days"
		default:
			continue
		}
		if snapshot != nil && repository != nil {
			a.Recoverable = &RecoverableSnapshot{*snapshot, *repository}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Status is the backups part of the workspace status.
func (m *Module) Status(ctx context.Context) (BackupStatus, error) {
	var s BackupStatus
	if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM backup_policies WHERE enabled`).Scan(&s.Policies); err != nil {
		return s, err
	}
	attention, err := m.attention(ctx)
	if err != nil {
		return s, err
	}
	s.Attention = len(attention)
	for _, a := range attention {
		if a.Reason != "Never ran" && a.Reason != "No successful backup for 2 days" {
			s.Failing++
		}
	}
	return s, nil
}

func (m *Module) dashboard(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not load the backup dashboard") }
	d := Dashboard{Trend: []TrendDay{}, Recent: []RecentRun{}}
	if m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM backup_policies),(SELECT count(*) FROM backup_policies WHERE enabled),
 (SELECT count(DISTINCT environment_id) FROM backup_policies),(SELECT count(*) FROM backup_repositories),(SELECT count(*) FROM backup_snapshots),
 (SELECT COALESCE(sum(size_bytes),0) FROM backup_repositories WHERE measured_at IS NOT NULL),(SELECT count(*) FROM backup_repositories WHERE measured_at IS NOT NULL)`).
		Scan(&d.Policies, &d.EnabledPolicies, &d.Servers, &d.Repositories, &d.Snapshots, &d.StoredBytes, &d.Measured) != nil {
		fail()
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT to_char(g.day,'YYYY-MM-DD'),
 count(r.id) FILTER (WHERE r.status='succeeded'),count(r.id) FILTER (WHERE r.status='partial'),count(r.id) FILTER (WHERE r.status IN ('failed','interrupted')),
 COALESCE(sum(`+bytesAdded+`),0)
 FROM generate_series((now() AT TIME ZONE 'UTC')::date-29,(now() AT TIME ZONE 'UTC')::date,interval '1 day') g(day)
 LEFT JOIN backup_runs r ON (r.started_at AT TIME ZONE 'UTC')::date=g.day::date GROUP BY g.day ORDER BY g.day`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var t TrendDay
		if rows.Scan(&t.Day, &t.Succeeded, &t.Partial, &t.Failed, &t.BytesAdded) != nil {
			rows.Close()
			fail()
			return
		}
		d.Trend = append(d.Trend, t)
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT r.id::text,p.id::text,p.name,e.name,r.trigger,r.status,r.error,r.started_at,r.finished_at,COALESCE(r.job_id::text,''),`+bytesAdded+`
 FROM backup_runs r JOIN backup_policies p ON p.id=r.policy_id JOIN environments e ON e.id=p.environment_id ORDER BY r.started_at DESC LIMIT 10`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var run RecentRun
		if rows.Scan(&run.ID, &run.PolicyID, &run.PolicyName, &run.Server, &run.Trigger, &run.Status, &run.Error, &run.StartedAt, &run.FinishedAt, &run.JobID, &run.BytesAdded) != nil {
			rows.Close()
			fail()
			return
		}
		run.Explained = errsummary.Explain(run.Error)
		d.Recent = append(d.Recent, run)
	}
	rows.Close()
	if d.Attention, err = m.attention(ctx); err != nil {
		fail()
		return
	}
	platform.JSON(w, 200, d)
}
