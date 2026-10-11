package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// schemaRestoreTests (version 15) keeps restore test outcomes; they keep
// the names of what they tested when it is deleted.
const schemaRestoreTests = `CREATE TABLE backup_restore_tests(id uuid PRIMARY KEY,snapshot_id uuid REFERENCES backup_snapshots(id) ON DELETE SET NULL,snapshot text NOT NULL,
 repository_id uuid REFERENCES backup_repositories(id) ON DELETE SET NULL,repository_name text NOT NULL,policy_id uuid REFERENCES backup_policies(id) ON DELETE SET NULL,
 policy_name text NOT NULL DEFAULT '',server text NOT NULL,job_id uuid,trigger text NOT NULL,status text NOT NULL,files integer NOT NULL DEFAULT 0,bytes bigint NOT NULL DEFAULT 0,
 verified integer NOT NULL DEFAULT 0,verified_bytes bigint NOT NULL DEFAULT 0,problems jsonb NOT NULL DEFAULT '[]',problem_count integer NOT NULL DEFAULT 0,
 error text NOT NULL DEFAULT '',cleaned_up boolean NOT NULL DEFAULT false,seconds double precision NOT NULL DEFAULT 0,
 started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz);
CREATE INDEX backup_restore_tests_snapshot ON backup_restore_tests(snapshot_id,started_at DESC);
INSERT INTO module_migrations VALUES('backuppolicies',15);`

// RestoreTestInput tests restoring a catalog snapshot (or Paths of it)
// through EnvironmentID's agent, by default as browsing chooses.
type RestoreTestInput struct {
	EnvironmentID string   `json:"environmentId"`
	Paths         []string `json:"paths"`
}

// RestoreTestRun is the backup.restoretest payload.
type RestoreTestRun struct {
	SnapshotID    string   `json:"snapshotId"`
	EnvironmentID string   `json:"environmentId"`
	Paths         []string `json:"paths,omitempty"`
	Trigger       string   `json:"trigger"`
}

// RestoreTest is a recorded restore test: passed only when the data came
// back intact and was read back; the problems say otherwise.
type RestoreTest struct {
	ID            string     `json:"id"`
	SnapshotID    string     `json:"snapshotId"`
	Snapshot      string     `json:"snapshot"`
	Repository    string     `json:"repository"`
	PolicyID      string     `json:"policyId"`
	Policy        string     `json:"policy"`
	Server        string     `json:"server"`
	JobID         string     `json:"jobId"`
	Trigger       string     `json:"trigger"`
	Status        string     `json:"status"`
	Files         int        `json:"files"`
	Verified      int        `json:"verified"`
	VerifiedBytes int64      `json:"verifiedBytes"`
	Problems      []string   `json:"problems"`
	ProblemCount  int        `json:"problemCount"`
	Error         string     `json:"error"`
	CleanedUp     bool       `json:"cleanedUp"`
	Seconds       float64    `json:"seconds"`
	StartedAt     time.Time  `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt"`
}

// PrepareRestoreTest prepares a restore test of a catalog snapshot.
func (m *Module) PrepareRestoreTest(ctx context.Context, in RestoreTestRun) (jobs.Prepared, error) {
	var snapshot, repository, host string
	var repositoryID *string
	if m.DB.QueryRow(ctx, `SELECT snapshot,repository_name,host,repository_id::text FROM backup_snapshots WHERE id::text=$1`, in.SnapshotID).Scan(&snapshot, &repository, &host, &repositoryID) != nil {
		return jobs.Prepared{}, errors.New("Snapshot not found")
	}
	if repositoryID == nil {
		return jobs.Prepared{}, errors.New("This snapshot's repository was removed from WeManageIt; add it again with its password to test it")
	}
	if len(in.Paths) > 64 {
		return jobs.Prepared{}, errors.New("Test up to 64 paths")
	}
	for _, p := range in.Paths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || !clean(p) {
			return jobs.Prepared{}, errors.New("Choose paths in the snapshot as absolute paths, such as /srv/app")
		}
	}
	env, server, err := m.browseServer(ctx, in.EnvironmentID, host)
	if err != nil {
		return jobs.Prepared{}, err
	}
	in.EnvironmentID = env
	return jobs.Prepare("backup.restoretest", "backup-restore-test:"+in.SnapshotID,
		fmt.Sprintf("Test restoring %s from %s on %s", snapshot[:min(8, len(snapshot))], repository, server), in)
}

// PrepareProcedureRestoreTest tests the latest snapshot of a policy, in its
// first enabled repository with one, from the policy's server.
func (m *Module) PrepareProcedureRestoreTest(ctx context.Context, policy string) (jobs.Prepared, error) {
	var snapshot, env string
	err := m.DB.QueryRow(ctx, `SELECT s.id::text,p.environment_id::text FROM backup_snapshots s JOIN backup_policies p ON p.id=s.policy_id
 JOIN backup_policy_repositories l ON l.policy_id=p.id AND l.repository_id=s.repository_id JOIN backup_repositories r ON r.id=s.repository_id
 WHERE p.id::text=$1 AND r.enabled ORDER BY l.priority,s.time DESC LIMIT 1`, policy).Scan(&snapshot, &env)
	if err != nil {
		return jobs.Prepared{}, errors.New("The backup policy has no snapshot to test yet")
	}
	return m.PrepareRestoreTest(ctx, RestoreTestRun{SnapshotID: snapshot, EnvironmentID: env, Trigger: "procedure"})
}

func (m *Module) startRestoreTest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestoreTestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := m.PrepareRestoreTest(r.Context(), RestoreTestRun{SnapshotID: r.PathValue("id"), EnvironmentID: in.EnvironmentID, Paths: in.Paths, Trigger: "manual"})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	jobs.Accepted(w, j, err)
}

// restoreTest runs backup.restoretest executions and records them.
func (m *Module) restoreTest(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in RestoreTestRun
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid restore test")
	}
	var snapshot, repository, policyName string
	var repositoryID, policyID *string
	if m.DB.QueryRow(ctx, `SELECT snapshot,repository_name,repository_id::text,policy_id::text,policy_name FROM backup_snapshots WHERE id::text=$1`, in.SnapshotID).
		Scan(&snapshot, &repository, &repositoryID, &policyID, &policyName) != nil || repositoryID == nil {
		return errors.New("The snapshot, or its repository, was removed")
	}
	if err := m.holdRepositories(ctx, []string{*repositoryID}, time.Now(), out); err != nil {
		return err
	}
	dest, _, err := m.destination(ctx, *repositoryID)
	if err != nil {
		return err
	}
	server, err := m.agentServer(ctx, in.EnvironmentID)
	if err != nil {
		return err
	}
	if m.Agent == nil {
		return errors.New("Server agents are unavailable")
	}
	id := platform.ID()
	var job any
	if j := jobs.Current(ctx); j != "" {
		job = j
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO backup_restore_tests(id,snapshot_id,snapshot,repository_id,repository_name,policy_id,policy_name,server,job_id,trigger,status)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'running')`, id, in.SnapshotID, snapshot, *repositoryID, repository, policyID, policyName, server, job, in.Trigger); err != nil {
		return err
	}
	catcher := &resultCatcher{w: out}
	agentErr := m.Agent(ctx, in.EnvironmentID, "restore-test", agentprotocol.Backup{Name: "restore-test", Destinations: []agentprotocol.BackupDestination{dest},
		Restore: &agentprotocol.BackupRestore{Snapshot: snapshot, Paths: in.Paths}}, catcher)
	catcher.Flush()
	var res agentprotocol.BackupRestoreTestResult
	if catcher.raw == nil || json.Unmarshal(catcher.raw, &res) != nil {
		res = agentprotocol.BackupRestoreTestResult{Status: "failed", Error: "The server's agent cannot test restores; upgrade it"}
		if agentErr != nil {
			res.Error = agentErr.Error()
		}
	}
	if res.Problems == nil {
		res.Problems = []string{}
	}
	problems, _ := json.Marshal(res.Problems)
	if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_restore_tests SET status=$2,files=$3,bytes=$4,verified=$5,verified_bytes=$6,problems=$7,problem_count=$8,
 error=$9,cleaned_up=$10,seconds=$11,finished_at=now() WHERE id=$1`, id, res.Status, res.Files, res.Bytes, res.Verified, res.VerifiedBytes, problems, res.ProblemCount,
		res.Error, res.CleanedUp, res.Seconds); err != nil {
		return err
	}
	if res.Status != "passed" {
		return errors.New("The restore test failed: " + res.Error)
	}
	return nil
}

// listRestoreTests lists restore tests, newest first, of a snapshot or
// policy (limit 1–200, default 50).
func (m *Module) listRestoreTests(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			platform.Error(w, 400, "limit is 1–200")
			return
		}
		limit = n
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,COALESCE(snapshot_id::text,''),snapshot,repository_name,COALESCE(policy_id::text,''),policy_name,server,COALESCE(job_id::text,''),
 trigger,status,files,verified,verified_bytes,problems,problem_count,error,cleaned_up,seconds,started_at,finished_at FROM backup_restore_tests
 WHERE ($1='' OR snapshot_id::text=$1) AND ($2='' OR policy_id::text=$2) ORDER BY started_at DESC LIMIT $3`, q.Get("snapshot"), q.Get("policy"), limit)
	if err != nil {
		platform.Error(w, 500, "Could not load restore tests")
		return
	}
	defer rows.Close()
	out := []RestoreTest{}
	for rows.Next() {
		var t RestoreTest
		var problems []byte
		if err := rows.Scan(&t.ID, &t.SnapshotID, &t.Snapshot, &t.Repository, &t.PolicyID, &t.Policy, &t.Server, &t.JobID, &t.Trigger, &t.Status, &t.Files, &t.Verified,
			&t.VerifiedBytes, &problems, &t.ProblemCount, &t.Error, &t.CleanedUp, &t.Seconds, &t.StartedAt, &t.FinishedAt); err != nil {
			platform.Error(w, 500, "Could not load restore tests")
			return
		}
		t.Problems = []string{}
		_ = json.Unmarshal(problems, &t.Problems)
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}
