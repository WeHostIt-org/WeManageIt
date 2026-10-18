package backuppolicies

import (
	"net/http"
	"time"

	"wemanageit/internal/platform"
)

// RecoveryPoints lists, per policy, the freshest recovery point in each of
// its destinations, so one copy falling behind is visible even when another
// is current. Verification is the destination repository's own integrity
// check; it says nothing about whether an application restores cleanly.
type RecoveryPoints struct {
	Policies    []PolicyPoints `json:"policies"`
	GeneratedAt time.Time      `json:"generatedAt"`
}

type PolicyPoints struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Server     string      `json:"server"`
	Enabled    bool        `json:"enabled"`
	Schedule   string      `json:"schedule"`
	NextRun    *time.Time  `json:"nextRun,omitempty"`
	LastStatus string      `json:"lastStatus,omitempty"`
	LastRunAt  *time.Time  `json:"lastRunAt,omitempty"`
	LastError  string      `json:"lastError,omitempty"`
	Copies     []CopyPoint `json:"copies"`
	Tested     *time.Time  `json:"tested,omitempty"`
	TestStatus string      `json:"testStatus,omitempty"`
	// Runs are the policy's last runs, oldest first, for its run history.
	Runs []RunMark `json:"runs"`
}

// RunMark is one run in a policy's history.
type RunMark struct {
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"startedAt"`
	BytesAdded int64     `json:"bytesAdded"`
}

// historyRuns is how many runs a policy's history shows.
const historyRuns = 14

// CopyPoint is one destination of a policy.
type CopyPoint struct {
	RepositoryID string     `json:"repositoryId"`
	Repository   string     `json:"repository"`
	Kind         string     `json:"kind"`
	Immutability string     `json:"immutability,omitempty"`
	Latest       *time.Time `json:"latest,omitempty"`
	Snapshots    int        `json:"snapshots"`
	VerifyStatus string     `json:"verifyStatus,omitempty"`
	VerifiedAt   *time.Time `json:"verifiedAt,omitempty"`
}

func (m *Module) recoveryPoints(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	out := RecoveryPoints{Policies: []PolicyPoints{}, GeneratedAt: time.Now().UTC()}
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.name,e.name,p.enabled,p.schedule,
 (SELECT s.next_run FROM schedules s WHERE s.id=p.schedule_id AND s.enabled),
 lr.status,COALESCE(lr.finished_at,lr.started_at),COALESCE(lr.error,''),
 (SELECT max(t.started_at) FROM backup_restore_tests t WHERE t.policy_id=p.id),
 COALESCE((SELECT t.status FROM backup_restore_tests t WHERE t.policy_id=p.id ORDER BY t.started_at DESC LIMIT 1),'')
 FROM backup_policies p JOIN environments e ON e.id=p.environment_id
 LEFT JOIN LATERAL (SELECT status,started_at,finished_at,error FROM backup_runs WHERE policy_id=p.id ORDER BY started_at DESC LIMIT 1) lr ON true
 ORDER BY p.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load recovery points")
		return
	}
	index := map[string]int{}
	for rows.Next() {
		var p PolicyPoints
		var status *string
		if err = rows.Scan(&p.ID, &p.Name, &p.Server, &p.Enabled, &p.Schedule, &p.NextRun, &status, &p.LastRunAt, &p.LastError, &p.Tested, &p.TestStatus); err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load recovery points")
			return
		}
		if status != nil {
			p.LastStatus = *status
		}
		p.Copies = []CopyPoint{}
		p.Runs = []RunMark{}
		index[p.ID] = len(out.Policies)
		out.Policies = append(out.Policies, p)
	}
	rows.Close()
	runs, err := m.DB.Query(ctx, `SELECT r.policy_id::text,r.status,r.started_at,`+bytesAdded+` FROM (
 SELECT *,row_number() OVER (PARTITION BY policy_id ORDER BY started_at DESC) n FROM backup_runs) r
 WHERE r.n<=$1 ORDER BY r.policy_id,r.started_at`, historyRuns)
	if err != nil {
		platform.Error(w, 500, "Could not load recovery points")
		return
	}
	for runs.Next() {
		var policy string
		var mark RunMark
		if err = runs.Scan(&policy, &mark.Status, &mark.StartedAt, &mark.BytesAdded); err != nil {
			runs.Close()
			platform.Error(w, 500, "Could not load recovery points")
			return
		}
		if i, ok := index[policy]; ok {
			out.Policies[i].Runs = append(out.Policies[i].Runs, mark)
		}
	}
	runs.Close()
	rows, err = m.DB.Query(ctx, `SELECT pr.policy_id::text,r.id::text,r.name,r.kind,r.immutability,r.verify_status,r.verified_at,
 (SELECT max(s.time) FROM backup_snapshots s WHERE s.policy_id=pr.policy_id AND s.repository_id=r.id),
 (SELECT count(*) FROM backup_snapshots s WHERE s.policy_id=pr.policy_id AND s.repository_id=r.id)
 FROM backup_policy_repositories pr JOIN backup_repositories r ON r.id=pr.repository_id ORDER BY pr.policy_id,pr.priority`)
	if err != nil {
		platform.Error(w, 500, "Could not load recovery points")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var policy string
		var c CopyPoint
		if err = rows.Scan(&policy, &c.RepositoryID, &c.Repository, &c.Kind, &c.Immutability, &c.VerifyStatus, &c.VerifiedAt, &c.Latest, &c.Snapshots); err != nil {
			platform.Error(w, 500, "Could not load recovery points")
			return
		}
		if i, ok := index[policy]; ok {
			out.Policies[i].Copies = append(out.Policies[i].Copies, c)
		}
	}
	platform.JSON(w, 200, out)
}
