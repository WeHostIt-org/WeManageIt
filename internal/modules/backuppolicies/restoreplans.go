package backuppolicies

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// schemaRestorePlans (version 13) keeps reviewed restore plans.
const schemaRestorePlans = `CREATE TABLE backup_restore_plans(id uuid PRIMARY KEY,snapshot_id uuid NOT NULL REFERENCES backup_snapshots(id) ON DELETE CASCADE,
 repository_id uuid NOT NULL REFERENCES backup_repositories(id) ON DELETE CASCADE,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 spec jsonb NOT NULL,plan jsonb NOT NULL,digest text NOT NULL,status text NOT NULL DEFAULT 'planned',job_id uuid,created_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL);
INSERT INTO module_migrations VALUES('backuppolicies',13);`

// schemaRestoreSources (version 14) keeps each planned path's result,
// such as paths skipped because running containers use them.
const schemaRestoreSources = `ALTER TABLE backup_restore_plans ADD COLUMN sources jsonb NOT NULL DEFAULT '[]';
INSERT INTO module_migrations VALUES('backuppolicies',14);`

// planLifetime is how long a reviewed plan can be run.
const planLifetime = time.Hour

// RestorePlanInput plans a restore of a catalog snapshot: Paths (snapshot
// paths; empty is the whole snapshot) to their original location
// (Destination original, overwriting as Overwrite says: never,
// if-changed, if-newer or always) or into Target, an empty or new
// directory (Destination directory), through EnvironmentID's agent (by
// default the original server). Another server than the one that made the
// snapshot needs ConfirmServer, its name: it receives the repository's
// credentials.
type RestorePlanInput struct {
	SnapshotID    string   `json:"snapshotId"`
	Paths         []string `json:"paths"`
	Destination   string   `json:"destination"`
	Target        string   `json:"target"`
	Overwrite     string   `json:"overwrite"`
	EnvironmentID string   `json:"environmentId"`
	ConfirmServer string   `json:"confirmServer"`
}

// RestorePlan is a restore to review before running it: what it restores
// where, through which server, and what that does at the destination.
// Running it needs Digest, and Confirm typed back: the server's name for a
// restore onto a server that did not make the snapshot, else the
// snapshot's short ID for an original-location restore. The run plans
// again and stops if anything changed.
type RestorePlan struct {
	ID            string                          `json:"id"`
	SnapshotID    string                          `json:"snapshotId"`
	Snapshot      string                          `json:"snapshot"`
	Repository    string                          `json:"repository"`
	Server        string                          `json:"server"`
	EnvironmentID string                          `json:"environmentId"`
	Origin        bool                            `json:"origin"`
	Destination   string                          `json:"destination"`
	Target        string                          `json:"target"`
	Paths         []string                        `json:"paths"`
	Overwrite     string                          `json:"overwrite"`
	Plan          agentprotocol.BackupRestorePlan `json:"plan"`
	// Sources is each path's planned result: planned, or skipped (in use
	// by running containers) with why.
	Sources   []agentprotocol.BackupRestoreSource `json:"sources"`
	Digest    string                              `json:"digest"`
	Confirm   string                              `json:"confirm"`
	Status    string                              `json:"status"`
	JobID     string                              `json:"jobId"`
	CreatedBy string                              `json:"createdBy"`
	ExpiresAt time.Time                           `json:"expiresAt"`
}

// RunPlanInput runs a reviewed plan.
type RunPlanInput struct {
	Digest  string `json:"digest"`
	Confirm string `json:"confirm"`
}

// planSpec is what a plan restores, kept to run it exactly so.
type planSpec struct {
	Snapshot    string   `json:"snapshot"`
	Paths       []string `json:"paths"`
	Destination string   `json:"destination"`
	Target      string   `json:"target"`
	Overwrite   string   `json:"overwrite"`
}

func (s planSpec) agent(dryRun bool) *agentprotocol.BackupRestore {
	r := &agentprotocol.BackupRestore{Snapshot: s.Snapshot, Paths: s.Paths, Overwrite: s.Overwrite, DryRun: dryRun}
	if s.Destination == "original" {
		r.InPlace = true
	} else {
		r.Target = s.Target
	}
	return r
}

// planDigest covers the spec and the agent's plan of the destination.
func planDigest(s planSpec, plan agentprotocol.BackupRestorePlan) string {
	b, _ := json.Marshal(s)
	h := sha256.Sum256(append(b, []byte("\n"+plan.Digest)...))
	return hex.EncodeToString(h[:])
}

// agentRestore runs a restore (or its dry run) through a server's agent.
func (m *Module) agentRestore(ctx context.Context, environmentID string, dest agentprotocol.BackupDestination, r *agentprotocol.BackupRestore, out io.Writer) (agentprotocol.BackupRestoreResult, error) {
	if m.Agent == nil {
		return agentprotocol.BackupRestoreResult{}, errors.New("Server agents are unavailable")
	}
	catcher := &resultCatcher{w: out}
	agentErr := m.agent(ctx, environmentID, "restore", agentprotocol.Backup{Name: "restore", Destinations: []agentprotocol.BackupDestination{dest}, Restore: r}, catcher)
	catcher.Flush()
	var res agentprotocol.BackupRestoreResult
	if catcher.raw == nil || json.Unmarshal(catcher.raw, &res) != nil {
		if agentErr != nil {
			return res, agentErr
		}
		return res, errors.New("The server's agent cannot restore; upgrade it")
	}
	return res, nil
}

// planRestore plans a restore with a dry run on the server and keeps the
// plan for review.
func (m *Module) planRestore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestorePlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, code, err := m.PlanRestore(r.Context(), in, platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	platform.Audit(m.DB, r, "backup.restore.plan", p.ID, "success")
	platform.JSON(w, 200, p)
}

// PlanRestore plans a restore for review, as the Backups page does: what
// it restores where and what that does at the destination. On error,
// code is the HTTP status that fits it.
func (m *Module) PlanRestore(ctx context.Context, in RestorePlanInput, by string) (RestorePlan, int, error) {
	var snapshot, host, repository string
	var repositoryID *string
	var paths []string
	if m.DB.QueryRow(ctx, `SELECT snapshot,host,repository_id::text,repository_name,paths FROM backup_snapshots WHERE id::text=$1`, in.SnapshotID).
		Scan(&snapshot, &host, &repositoryID, &repository, &paths) != nil {
		return RestorePlan{}, 404, errors.New("Snapshot not found")
	}
	if repositoryID == nil {
		return RestorePlan{}, 409, errors.New(repositoryRemoved("restore from it"))
	}
	spec := planSpec{Snapshot: snapshot, Paths: in.Paths, Destination: in.Destination, Target: strings.TrimSpace(in.Target), Overwrite: in.Overwrite}
	if len(spec.Paths) > 64 {
		return RestorePlan{}, 400, errors.New("Restore up to 64 paths")
	}
	for _, p := range spec.Paths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || !clean(p) || len(p) > 4096 {
			return RestorePlan{}, 400, errors.New("Choose paths in the snapshot as absolute paths, such as /srv/app")
		}
	}
	switch spec.Destination {
	case "original":
		// The whole snapshot goes back to where each of its paths was.
		if len(spec.Paths) == 0 {
			for _, p := range paths {
				spec.Paths = append(spec.Paths, snapshotPath(p))
			}
		}
		if spec.Overwrite == "" {
			spec.Overwrite = "if-changed"
		}
		if !slices.Contains([]string{"never", "if-changed", "if-newer", "always"}, spec.Overwrite) {
			return RestorePlan{}, 400, errors.New("Choose when to overwrite existing files: never, if-changed, if-newer or always")
		}
		spec.Target = ""
	case "directory":
		if len(spec.Target) > 4096 || !clean(spec.Target) || !absolute(spec.Target) {
			return RestorePlan{}, 400, errors.New("Restore into an absolute directory on the server, such as /srv/restore")
		}
		spec.Overwrite = ""
	default:
		return RestorePlan{}, 400, errors.New("Restore to the original location (original) or into a directory (directory)")
	}
	env, server, err := m.browseServer(ctx, in.EnvironmentID, host)
	if err != nil {
		code := 409
		if in.EnvironmentID != "" {
			code = 400
		}
		return RestorePlan{}, code, err
	}
	if err := confirmServer(server, host, in.ConfirmServer); err != nil {
		return RestorePlan{}, 400, err
	}
	dest, _, err := m.destination(ctx, *repositoryID)
	if err != nil {
		return RestorePlan{}, 500, err
	}
	res, err := m.agentRestore(ctx, env, dest, spec.agent(true), io.Discard)
	if err != nil {
		return RestorePlan{}, 502, err
	}
	if res.Status != "planned" || res.Plan == nil {
		return RestorePlan{}, 400, errors.New("Could not plan the restore: " + res.Error)
	}
	p := RestorePlan{ID: platform.ID(), SnapshotID: in.SnapshotID, Snapshot: snapshot, Repository: repository, Server: server, EnvironmentID: env, Origin: server == host,
		Destination: spec.Destination, Target: spec.Target, Paths: spec.Paths, Overwrite: spec.Overwrite, Plan: *res.Plan, Digest: planDigest(spec, *res.Plan),
		Sources: res.Sources, Status: "planned", CreatedBy: by, ExpiresAt: time.Now().Add(planLifetime).UTC()}
	if p.Sources == nil {
		p.Sources = []agentprotocol.BackupRestoreSource{}
	}
	p.Confirm = planConfirm(spec, p.Server, p.Origin)
	if p.Paths == nil {
		p.Paths = []string{}
	}
	specJSON, _ := json.Marshal(spec)
	planJSON, _ := json.Marshal(p.Plan)
	sourcesJSON, _ := json.Marshal(p.Sources)
	if _, err := m.DB.Exec(ctx, `INSERT INTO backup_restore_plans(id,snapshot_id,repository_id,environment_id,spec,plan,digest,created_by,expires_at,sources) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		p.ID, in.SnapshotID, *repositoryID, env, specJSON, planJSON, p.Digest, by, p.ExpiresAt, sourcesJSON); err != nil {
		return RestorePlan{}, 500, errors.New("Could not keep the plan")
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM backup_restore_plans WHERE expires_at<now()-interval '7 days'`)
	return p, 200, nil
}

// snapshotPath is a snapshot's path as restic names it in its tree: a
// Windows path C:\x is /C/x.
func snapshotPath(p string) string {
	if len(p) >= 2 && p[1] == ':' {
		return "/" + p[:1] + strings.ReplaceAll(p[2:], `\`, "/")
	}
	return p
}

// loadPlan reads a stored plan.
func (m *Module) loadPlan(ctx context.Context, id string) (RestorePlan, planSpec, string, error) {
	var p RestorePlan
	var spec planSpec
	var specJSON, planJSON, sourcesJSON []byte
	var repositoryID, host string
	var job *string
	err := m.DB.QueryRow(ctx, `SELECT p.id::text,p.snapshot_id::text,p.repository_id::text,r.name,p.environment_id::text,e.name,s.host,p.spec,p.plan,p.digest,p.status,p.job_id::text,p.created_by,p.expires_at,p.sources
 FROM backup_restore_plans p JOIN backup_repositories r ON r.id=p.repository_id JOIN environments e ON e.id=p.environment_id JOIN backup_snapshots s ON s.id=p.snapshot_id
 WHERE p.id::text=$1`, id).Scan(&p.ID, &p.SnapshotID, &repositoryID, &p.Repository, &p.EnvironmentID, &p.Server, &host, &specJSON, &planJSON, &p.Digest, &p.Status, &job, &p.CreatedBy, &p.ExpiresAt, &sourcesJSON)
	if err != nil {
		return p, spec, "", err
	}
	_ = json.Unmarshal(specJSON, &spec)
	_ = json.Unmarshal(planJSON, &p.Plan)
	_ = json.Unmarshal(sourcesJSON, &p.Sources)
	if p.Sources == nil {
		p.Sources = []agentprotocol.BackupRestoreSource{}
	}
	p.Snapshot, p.Destination, p.Target, p.Paths, p.Overwrite = spec.Snapshot, spec.Destination, spec.Target, spec.Paths, spec.Overwrite
	if p.Paths == nil {
		p.Paths = []string{}
	}
	if job != nil {
		p.JobID = *job
	}
	p.Origin = p.Server == host
	p.Confirm = planConfirm(spec, p.Server, p.Origin)
	return p, spec, repositoryID, nil
}

// planConfirm is what running a plan needs typed back: the server's name
// when it did not make the snapshot (a cross-server restore hands it the
// repository's credentials and writes the snapshot's data there), else the
// snapshot's short ID to restore over the original location, else nothing.
func planConfirm(spec planSpec, server string, origin bool) string {
	switch {
	case !origin:
		return server
	case spec.Destination == "original":
		return spec.Snapshot[:min(8, len(spec.Snapshot))]
	}
	return ""
}

// confirmMessage says what Confirm a plan needs and why.
func (p RestorePlan) confirmMessage() string {
	if !p.Origin {
		return "Type " + p.Confirm + " to confirm restoring onto " + p.Server + ", which did not make this snapshot"
	}
	return "Type " + p.Confirm + " to confirm restoring over the original location"
}

func (m *Module) getPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, _, err := m.loadPlan(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Restore plan not found")
		return
	}
	platform.JSON(w, 200, p)
}

// runPlan queues a reviewed plan, once.
func (m *Module) runPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunPlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	j, code, err := m.QueuePlan(r.Context(), platform.CurrentUser(r), r.PathValue("id"), in.Digest, in.Confirm)
	if code != 0 {
		platform.Error(w, code, err.Error())
		return
	}
	if err == nil {
		platform.Audit(m.DB, r, "backup.restore.run", r.PathValue("id"), "queued")
	}
	jobs.Accepted(w, j, err)
}

// QueuePlan queues a reviewed restore plan as u, once, with the same
// checks as running it from the Backups page. A refusal has its HTTP
// status in code; a queueing error has code 0.
func (m *Module) QueuePlan(ctx context.Context, u platform.User, id, digest, confirm string) (jobs.Job, int, error) {
	p, _, repositoryID, err := m.loadPlan(ctx, id)
	if err != nil {
		return jobs.Job{}, 404, errors.New("Restore plan not found")
	}
	switch {
	case p.Status != "planned":
		return jobs.Job{}, 409, errors.New("This plan already ran; plan the restore again")
	case time.Now().After(p.ExpiresAt):
		return jobs.Job{}, 409, errors.New("This plan expired; plan the restore again")
	case digest != p.Digest:
		return jobs.Job{}, 409, errors.New("This is not the plan that was reviewed; review it again")
	case p.Confirm != "" && confirm != p.Confirm:
		return jobs.Job{}, 400, errors.New(p.confirmMessage())
	}
	where := p.Target
	if p.Destination == "original" {
		where = "original location"
	}
	label := fmt.Sprintf("Restore %s from %s to %s:%s", p.Snapshot[:min(8, len(p.Snapshot))], p.Repository, p.Server, where)
	prepared, err := jobs.Prepare("backup.restore", "backup-restore:"+repositoryID+":"+p.ID, label, Restore{RepositoryID: repositoryID, PlanID: p.ID, Digest: p.Digest,
		RestoreInput: RestoreInput{EnvironmentID: p.EnvironmentID, Snapshot: p.Snapshot}})
	if err != nil {
		return jobs.Job{}, 500, errors.New("Could not queue the restore")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return jobs.Job{}, 500, errors.New("Could not queue the restore")
	}
	defer tx.Rollback(ctx)
	// A plan runs once.
	tag, err := tx.Exec(ctx, `UPDATE backup_restore_plans SET status='queued' WHERE id::text=$1 AND status='planned'`, p.ID)
	if err != nil || tag.RowsAffected() != 1 {
		return jobs.Job{}, 409, errors.New("This plan already ran; plan the restore again")
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE backup_restore_plans SET job_id=$2 WHERE id::text=$1`, p.ID, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	return j, 0, err
}

// reportSources lists each path of an in-place restore with its result.
func reportSources(sources []agentprotocol.BackupRestoreSource, out io.Writer) {
	if len(sources) < 2 && (len(sources) == 0 || sources[0].Status == "restored") {
		return
	}
	fmt.Fprintln(out, "Paths:")
	for _, s := range sources {
		line := fmt.Sprintf("  %s: %s", s.Path, s.Status)
		if s.Status == "restored" || s.Status == "incomplete" {
			line += fmt.Sprintf(", %d files, %s", s.Files, size(s.Bytes))
		}
		if s.Reason != "" {
			line += " — " + s.Reason
		}
		fmt.Fprintln(out, line)
	}
}

// executePlan runs a reviewed plan: it plans again, stops if anything
// changed since the review, and restores exactly that.
func (m *Module) executePlan(ctx context.Context, in Restore, dest agentprotocol.BackupDestination, server string, out io.Writer) error {
	_, spec, _, err := m.loadPlan(ctx, in.PlanID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("The restore plan was deleted")
	}
	if err != nil {
		return err
	}
	finish := func(status string) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_restore_plans SET status=$2 WHERE id::text=$1`, in.PlanID, status)
	}
	fmt.Fprintf(out, "Checking that %s is still as reviewed.\n", map[bool]string{true: "the original location", false: spec.Target}[spec.Destination == "original"])
	check, err := m.agentRestore(ctx, in.EnvironmentID, dest, spec.agent(true), io.Discard)
	if err != nil {
		finish("failed")
		return err
	}
	if check.Status != "planned" || check.Plan == nil {
		finish("failed")
		return errors.New("Could not plan the restore again: " + check.Error)
	}
	if planDigest(spec, *check.Plan) != in.Digest {
		finish("changed")
		return errors.New("The destination or the snapshot changed since the plan was reviewed, so nothing was restored. Plan the restore and review it again")
	}
	fmt.Fprintf(out, "Unchanged. Restoring from %s on %s.\n", dest.Name, server)
	res, err := m.agentRestore(ctx, in.EnvironmentID, dest, spec.agent(false), out)
	if err != nil {
		finish("failed")
		return err
	}
	finish(res.Status)
	reportSources(res.Sources, out)
	switch res.Status {
	case "restored":
		fmt.Fprintf(out, "Restored %d files (%s) on %s.\n", res.Files, size(res.Bytes), server)
		return nil
	case "incomplete", "partial":
		return fmt.Errorf("Restored %d files (%s), but %s", res.Files, size(res.Bytes), res.Error)
	}
	return errors.New("Not restored: " + res.Error)
}

// RunPlanNow runs a reviewed restore plan within the caller's execution,
// as Pangolin recoveries do: the same checks as running it by hand, and
// the plan runs once.
func (m *Module) RunPlanNow(ctx context.Context, id, digest, confirm string, out io.Writer) (RestorePlan, error) {
	p, _, repositoryID, err := m.loadPlan(ctx, id)
	if err != nil {
		return p, errors.New("Restore plan not found")
	}
	switch {
	case p.Status != "planned":
		return p, errors.New("This restore plan already ran; plan the restore again")
	case time.Now().After(p.ExpiresAt):
		return p, errors.New("This restore plan expired; plan the restore again")
	case digest != p.Digest:
		return p, errors.New("This is not the restore plan that was reviewed; review it again")
	case p.Confirm != "" && confirm != p.Confirm:
		return p, errors.New(p.confirmMessage())
	}
	tag, err := m.DB.Exec(ctx, `UPDATE backup_restore_plans SET status='queued' WHERE id::text=$1 AND status='planned'`, p.ID)
	if err != nil || tag.RowsAffected() != 1 {
		return p, errors.New("This restore plan already ran; plan the restore again")
	}
	raw, _ := json.Marshal(Restore{RepositoryID: repositoryID, PlanID: p.ID, Digest: p.Digest, RestoreInput: RestoreInput{EnvironmentID: p.EnvironmentID, Snapshot: p.Snapshot}})
	err = m.restore(ctx, raw, out)
	done, _, _, lerr := m.loadPlan(ctx, id)
	if lerr == nil {
		p = done
	}
	return p, err
}

// Plan reads a restore plan.
func (m *Module) Plan(ctx context.Context, id string) (RestorePlan, error) {
	p, _, _, err := m.loadPlan(ctx, id)
	if err != nil {
		return p, errors.New("Restore plan not found")
	}
	return p, nil
}

// LoadPlan reads a restore plan, with what running it needs typed back.
func (m *Module) LoadPlan(ctx context.Context, id string) (RestorePlan, error) {
	p, _, _, err := m.loadPlan(ctx, id)
	return p, err
}
