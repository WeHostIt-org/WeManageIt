package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Recovery of containers and whole machines: what is protected and its
// recovery points, reviewed container and bare-metal restore plans, and
// container and machine restore tests. See
// docs/design/backup-sources-and-restore.md.

// schemaRecovery (version 23) keeps reviewed container and machine restore
// plans and their results.
const schemaRecovery = `CREATE TABLE backup_recovery_plans(id uuid PRIMARY KEY,kind text NOT NULL,snapshot_id uuid NOT NULL REFERENCES backup_snapshots(id) ON DELETE CASCADE,
 repository_id uuid NOT NULL REFERENCES backup_repositories(id) ON DELETE CASCADE,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 spec jsonb NOT NULL,plan jsonb NOT NULL,digest text NOT NULL,confirm text NOT NULL DEFAULT '',status text NOT NULL DEFAULT 'planned',job_id uuid,result jsonb,
 created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL);
INSERT INTO module_migrations VALUES('backuppolicies',23);`

// captureSnapshot is a catalog snapshot of a container or machine capture.
type captureSnapshot struct {
	id, snapshot, repositoryID, repository, host, policy string
	time                                                 time.Time
	container, machine, capture, part, manifest, device  string
	// image is the container's image snapshot of the same capture, in the
	// same repository, when there is one.
	image string
}

// capture reads a catalog snapshot and its capture tags.
func (m *Module) capture(ctx context.Context, id string) (captureSnapshot, error) {
	var cs captureSnapshot
	var repositoryID *string
	var tags []string
	if m.DB.QueryRow(ctx, `SELECT id::text,snapshot,repository_id::text,repository_name,host,policy_name,time,tags FROM backup_snapshots WHERE id::text=$1`, id).
		Scan(&cs.id, &cs.snapshot, &repositoryID, &cs.repository, &cs.host, &cs.policy, &cs.time, &tags) != nil {
		return cs, errors.New("Snapshot not found")
	}
	if repositoryID == nil {
		return cs, errors.New("This snapshot's repository was removed from WeManageIt; add it again with its password to restore from it")
	}
	cs.repositoryID = *repositoryID
	cs.container, cs.machine = tagValue(tags, agentprotocol.TagContainer), tagValue(tags, agentprotocol.TagMachine)
	cs.capture, cs.part = tagValue(tags, agentprotocol.TagCapture), tagValue(tags, agentprotocol.TagPart)
	cs.manifest, cs.device = tagValue(tags, agentprotocol.TagManifest), tagValue(tags, agentprotocol.TagDevice)
	if cs.capture == "" {
		return cs, errors.New("This snapshot is not a container or machine capture")
	}
	if cs.container != "" && cs.part == "data" {
		_ = m.DB.QueryRow(ctx, `SELECT snapshot FROM backup_snapshots WHERE repository_id::text=$1 AND tags @> $2::jsonb ORDER BY time DESC LIMIT 1`,
			cs.repositoryID, fmt.Sprintf(`[%q,%q]`, agentprotocol.TagCapture+cs.capture, agentprotocol.TagPart+"image")).Scan(&cs.image)
	}
	return cs, nil
}

// diskImages finds a block capture's disk snapshots: device to snapshot.
func (m *Module) diskImages(ctx context.Context, cs captureSnapshot) (map[string]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT snapshot,tags FROM backup_snapshots WHERE repository_id::text=$1 AND tags @> $2::jsonb`,
		cs.repositoryID, fmt.Sprintf(`[%q,%q]`, agentprotocol.TagCapture+cs.capture, agentprotocol.TagPart+"disk"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	images := map[string]string{}
	for rows.Next() {
		var snapshot string
		var tags []string
		if rows.Scan(&snapshot, &tags) == nil {
			if dev := tagValue(tags, agentprotocol.TagDevice); dev != "" {
				images[dev] = snapshot
			}
		}
	}
	if len(images) == 0 {
		return nil, errors.New("This capture's disk images are not in the catalog; synchronize the repository's catalog")
	}
	return images, nil
}

// RecoveryItem is a protected container or machine and its newest
// recovery point.
type RecoveryItem struct {
	Kind       string     `json:"kind"`
	Name       string     `json:"name"`
	Host       string     `json:"host"`
	Policies   []string   `json:"policies"`
	Points     int        `json:"points"`
	Latest     time.Time  `json:"latest"`
	LatestID   string     `json:"latestId"`
	Bytes      int64      `json:"bytes"`
	Mode       string     `json:"mode,omitempty"`
	TestStatus string     `json:"testStatus"`
	TestedAt   *time.Time `json:"testedAt"`
}

// RecoveryPoint is one recovery point of a container or machine.
type RecoveryPoint struct {
	ID           string     `json:"id"`
	Snapshot     string     `json:"snapshot"`
	Time         time.Time  `json:"time"`
	Repository   string     `json:"repository"`
	RepositoryID string     `json:"repositoryId"`
	Policy       string     `json:"policy"`
	Host         string     `json:"host"`
	Bytes        int64      `json:"bytes"`
	Files        int64      `json:"files"`
	Part         string     `json:"part"`
	Capture      string     `json:"capture"`
	Image        bool       `json:"image"`
	Held         bool       `json:"held"`
	TestStatus   string     `json:"testStatus"`
	TestedAt     *time.Time `json:"testedAt"`
}

// points reads every container and machine recovery point, newest first;
// filter narrows it to one item.
func (m *Module) points(ctx context.Context, kind, name, host string) ([]RecoveryPoint, map[string][2]string, error) {
	q := `SELECT s.id::text,s.snapshot,s.time,s.repository_name,COALESCE(s.repository_id::text,''),s.policy_name,s.host,s.bytes,s.files,s.tags,
 EXISTS(SELECT 1 FROM backup_holds h WHERE h.snapshot_id=s.id),
 COALESCE((SELECT t.status FROM backup_restore_tests t WHERE t.snapshot_id=s.id ORDER BY t.started_at DESC LIMIT 1),''),
 (SELECT max(t.started_at) FROM backup_restore_tests t WHERE t.snapshot_id=s.id)
 FROM backup_snapshots s WHERE (s.tags @> '["wmi:part:data"]' OR s.tags @> '["wmi:part:files"]' OR s.tags @> '["wmi:part:layout"]')`
	args := []any{}
	switch kind {
	case "container":
		q += ` AND s.tags @> $1::jsonb AND s.host=$2`
		args = append(args, fmt.Sprintf(`[%q]`, agentprotocol.TagContainer+name), host)
	case "machine":
		q += ` AND s.tags @> $1::jsonb`
		args = append(args, fmt.Sprintf(`[%q]`, agentprotocol.TagMachine+name))
	}
	rows, err := m.DB.Query(ctx, q+` ORDER BY s.time DESC LIMIT 5000`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	list := []RecoveryPoint{}
	owners := map[string][2]string{}
	for rows.Next() {
		var p RecoveryPoint
		var tags []string
		if err := rows.Scan(&p.ID, &p.Snapshot, &p.Time, &p.Repository, &p.RepositoryID, &p.Policy, &p.Host, &p.Bytes, &p.Files, &tags, &p.Held, &p.TestStatus, &p.TestedAt); err != nil {
			return nil, nil, err
		}
		p.Part, p.Capture = tagValue(tags, agentprotocol.TagPart), tagValue(tags, agentprotocol.TagCapture)
		if c := tagValue(tags, agentprotocol.TagContainer); c != "" {
			owners[p.ID] = [2]string{"container", c}
		} else {
			owners[p.ID] = [2]string{"machine", tagValue(tags, agentprotocol.TagMachine)}
		}
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// Containers whose capture also saved the image.
	if len(list) > 0 {
		images := map[string]bool{}
		rows, err := m.DB.Query(ctx, `SELECT tags FROM backup_snapshots WHERE tags @> '["wmi:part:image"]'`)
		if err == nil {
			for rows.Next() {
				var tags []string
				if rows.Scan(&tags) == nil {
					images[tagValue(tags, agentprotocol.TagCapture)] = true
				}
			}
			rows.Close()
		}
		for i := range list {
			list[i].Image = images[list[i].Capture]
		}
	}
	return list, owners, nil
}

func (m *Module) recoveryItems(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, owners, err := m.points(r.Context(), "", "", "")
	if err != nil {
		platform.Error(w, 500, "Could not load recovery points")
		return
	}
	items := []*RecoveryItem{}
	index := map[string]*RecoveryItem{}
	for _, p := range list {
		o := owners[p.ID]
		key := o[0] + "\x00" + o[1] + "\x00" + p.Host
		if o[0] == "machine" {
			key = o[0] + "\x00" + o[1]
		}
		it, ok := index[key]
		if !ok {
			it = &RecoveryItem{Kind: o[0], Name: o[1], Host: p.Host, Policies: []string{}, Latest: p.Time, LatestID: p.ID, Bytes: p.Bytes, TestStatus: p.TestStatus, TestedAt: p.TestedAt}
			if o[0] == "machine" {
				it.Mode = map[string]string{"files": "filesystem", "layout": "block"}[p.Part]
			}
			index[key] = it
			items = append(items, it)
		}
		it.Points++
		if p.Policy != "" && !contains(it.Policies, p.Policy) {
			it.Policies = append(it.Policies, p.Policy)
		}
		if it.TestedAt == nil && p.TestedAt != nil {
			it.TestStatus, it.TestedAt = p.TestStatus, p.TestedAt
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return items[i].Kind == "machine"
		}
		return items[i].Name < items[j].Name
	})
	platform.JSON(w, 200, RecoveryItems{Items: items})
}

// recoveryPointsOf lists one container's (kind container, name, host) or
// machine's (kind machine, name) recovery points; with at (RFC 3339), it
// also names the point to restore for that time: the newest at or before.
func (m *Module) recoveryPointsOf(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	kind, name := q.Get("kind"), q.Get("name")
	if (kind != "container" && kind != "machine") || name == "" || !clean(name) {
		platform.Error(w, 400, "Name a container (kind container, name and host) or a machine (kind machine, name)")
		return
	}
	list, _, err := m.points(r.Context(), kind, name, q.Get("host"))
	if err != nil {
		platform.Error(w, 500, "Could not load recovery points")
		return
	}
	out := RecoveryPointList{Points: list}
	if at := q.Get("at"); at != "" {
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			platform.Error(w, 400, "Give the point in time in RFC 3339, such as 2026-10-01T03:00:00Z")
			return
		}
		for _, p := range list {
			if !p.Time.After(t) {
				out.Selected = &p.ID
				break
			}
		}
	}
	platform.JSON(w, 200, out)
}

// snapshotManifest reads a capture's manifest through a server's agent.
func (m *Module) snapshotManifest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	cs, err := m.capture(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if cs.manifest == "" {
		platform.Error(w, 404, "This snapshot holds no manifest; its capture's main snapshot does")
		return
	}
	env, server, err := m.browseServer(r.Context(), r.URL.Query().Get("environmentId"), cs.host)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	dest, _, err := m.destination(r.Context(), cs.repositoryID)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	if m.Agent == nil {
		platform.Error(w, 503, "Server agents are unavailable")
		return
	}
	var buf bytes.Buffer
	if err := m.agent(r.Context(), env, "download", agentprotocol.Backup{Name: "manifest", Destinations: []agentprotocol.BackupDestination{dest}, Download: &agentprotocol.BackupDownload{Snapshot: cs.snapshot, Path: cs.manifest}}, &buf); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var manifest map[string]any
	if json.Unmarshal(buf.Bytes(), &manifest) != nil {
		platform.Error(w, 502, "The manifest in this snapshot is not valid")
		return
	}
	// The inspect document is long and holds the container's environment;
	// the restore needs it, the review does not.
	delete(manifest, "inspect")
	platform.JSON(w, 200, map[string]any{"kind": map[bool]string{true: "container", false: "machine"}[cs.container != ""], "server": server, "manifest": manifest})
}

// recoverySpec is what a recovery plan restores.
type recoverySpec struct {
	Container *agentprotocol.BackupContainerRestore `json:"container,omitempty"`
	Machine   *agentprotocol.BackupMachineRestore   `json:"machine,omitempty"`
}

func (s recoverySpec) action() string {
	if s.Container != nil {
		return "container-restore"
	}
	return "machine-restore"
}

func (s recoverySpec) dryRun(on bool) agentprotocol.Backup {
	b := agentprotocol.Backup{Name: "recovery"}
	if s.Container != nil {
		c := *s.Container
		c.DryRun = on
		b.ContainerRestore = &c
	} else {
		mr := *s.Machine
		mr.DryRun = on
		b.MachineRestore = &mr
	}
	return b
}

// RecoveryPlan is a container or bare-metal restore to review before it
// runs: what it restores, from which point in time, through which server,
// and what the server's agent found it would do there. Running it needs
// Digest, and Confirm typed back when it is set; the run plans again and
// stops if anything changed.
type RecoveryPlan struct {
	ID            string                              `json:"id"`
	Kind          string                              `json:"kind"`
	SnapshotID    string                              `json:"snapshotId"`
	Snapshot      string                              `json:"snapshot"`
	Time          time.Time                           `json:"time"`
	Repository    string                              `json:"repository"`
	Host          string                              `json:"host"`
	Server        string                              `json:"server"`
	EnvironmentID string                              `json:"environmentId"`
	Container     *agentprotocol.ContainerRestorePlan `json:"container,omitempty"`
	Machine       *agentprotocol.MachineRestorePlan   `json:"machine,omitempty"`
	Digest        string                              `json:"digest"`
	Confirm       string                              `json:"confirm"`
	Status        string                              `json:"status"`
	JobID         string                              `json:"jobId"`
	Result        json.RawMessage                     `json:"result,omitempty"`
	CreatedBy     string                              `json:"createdBy"`
	ExpiresAt     time.Time                           `json:"expiresAt"`
}

// agentRecovery runs a container or machine restore (or its dry run, or
// test) through a server's agent and reads its result line into res.
func (m *Module) agentRecovery(ctx context.Context, environmentID, action string, dest agentprotocol.BackupDestination, spec agentprotocol.Backup, out io.Writer, res any) error {
	if m.Agent == nil {
		return errors.New("Server agents are unavailable")
	}
	spec.Destinations = []agentprotocol.BackupDestination{dest}
	catcher := &resultCatcher{w: out}
	agentErr := m.agent(ctx, environmentID, action, spec, catcher)
	catcher.Flush()
	if catcher.raw == nil || json.Unmarshal(catcher.raw, res) != nil {
		if agentErr != nil {
			return agentErr
		}
		return errors.New("The server's agent cannot restore containers and machines; upgrade it")
	}
	return nil
}

// planRecovery plans a restore on the server and keeps the plan for review.
func (m *Module) planRecovery(r *http.Request, kind string, cs captureSnapshot, env, server string, spec recoverySpec) (RecoveryPlan, error) {
	ctx := r.Context()
	dest, _, err := m.destination(ctx, cs.repositoryID)
	if err != nil {
		return RecoveryPlan{}, err
	}
	p := RecoveryPlan{ID: platform.ID(), Kind: kind, SnapshotID: cs.id, Snapshot: cs.snapshot, Time: cs.time, Repository: cs.repository, Host: cs.host, Server: server,
		EnvironmentID: env, Status: "planned", CreatedBy: platform.CurrentUser(r).Username, ExpiresAt: time.Now().Add(planLifetime).UTC()}
	var planJSON []byte
	if kind == "container" {
		var res agentprotocol.BackupContainerRestoreResult
		if err := m.agentRecovery(ctx, env, spec.action(), dest, spec.dryRun(true), io.Discard, &res); err != nil {
			return p, err
		}
		if res.Status != "planned" || res.Plan == nil {
			return p, errors.New("Could not plan the restore: " + res.Error)
		}
		p.Container, p.Digest = res.Plan, res.Plan.Digest
		if res.Plan.Mode == "replace" {
			p.Confirm = res.Plan.Name
		}
		planJSON, _ = json.Marshal(res.Plan)
	} else {
		var res agentprotocol.BackupMachineRestoreResult
		if err := m.agentRecovery(ctx, env, spec.action(), dest, spec.dryRun(true), io.Discard, &res); err != nil {
			return p, err
		}
		if res.Status != "planned" || res.Plan == nil {
			return p, errors.New("Could not plan the restore: " + res.Error)
		}
		p.Machine, p.Digest, p.Confirm = res.Plan, res.Plan.Digest, res.Plan.Hostname
		planJSON, _ = json.Marshal(res.Plan)
	}
	specJSON, _ := json.Marshal(spec)
	if _, err := m.DB.Exec(ctx, `INSERT INTO backup_recovery_plans(id,kind,snapshot_id,repository_id,environment_id,spec,plan,digest,confirm,created_by,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		p.ID, kind, cs.id, cs.repositoryID, env, specJSON, planJSON, p.Digest, p.Confirm, p.CreatedBy, p.ExpiresAt); err != nil {
		return p, errors.New("Could not keep the plan")
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM backup_recovery_plans WHERE expires_at<now()-interval '7 days'`)
	platform.Audit(m.DB, r, "backup.recovery.plan", p.ID, "success")
	return p, nil
}

// loadRecovery reads a stored recovery plan.
func (m *Module) loadRecovery(ctx context.Context, id string) (RecoveryPlan, recoverySpec, string, error) {
	var p RecoveryPlan
	var spec recoverySpec
	var specJSON, planJSON, result []byte
	var repositoryID string
	var job *string
	err := m.DB.QueryRow(ctx, `SELECT p.id::text,p.kind,p.snapshot_id::text,s.snapshot,s.time,r.name,s.host,p.repository_id::text,p.environment_id::text,e.name,p.spec,p.plan,
 p.digest,p.confirm,p.status,p.job_id::text,p.result,p.created_by,p.expires_at
 FROM backup_recovery_plans p JOIN backup_snapshots s ON s.id=p.snapshot_id JOIN backup_repositories r ON r.id=p.repository_id JOIN environments e ON e.id=p.environment_id
 WHERE p.id::text=$1`, id).Scan(&p.ID, &p.Kind, &p.SnapshotID, &p.Snapshot, &p.Time, &p.Repository, &p.Host, &repositoryID, &p.EnvironmentID, &p.Server, &specJSON, &planJSON,
		&p.Digest, &p.Confirm, &p.Status, &job, &result, &p.CreatedBy, &p.ExpiresAt)
	if err != nil {
		return p, spec, "", err
	}
	_ = json.Unmarshal(specJSON, &spec)
	if p.Kind == "container" {
		_ = json.Unmarshal(planJSON, &p.Container)
	} else {
		_ = json.Unmarshal(planJSON, &p.Machine)
	}
	if job != nil {
		p.JobID = *job
	}
	if len(result) > 0 {
		p.Result = result
	}
	return p, spec, repositoryID, nil
}

func (m *Module) getRecoveryPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, _, err := m.loadRecovery(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Restore plan not found")
		return
	}
	platform.JSON(w, 200, p)
}

// RecoveryRun is the backup.recovery payload: a reviewed plan to run.
type RecoveryRun struct {
	PlanID string `json:"planId"`
	Digest string `json:"digest"`
}

// runRecoveryPlan queues a reviewed plan, once.
func (m *Module) runRecoveryPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RunPlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, repositoryID, err := m.loadRecovery(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Restore plan not found")
		return
	}
	conflicts := 0
	if p.Container != nil {
		conflicts = len(p.Container.Conflicts)
	} else if p.Machine != nil {
		conflicts = len(p.Machine.Conflicts)
	}
	switch {
	case p.Status != "planned":
		platform.Error(w, 409, "This plan already ran; plan the restore again")
		return
	case time.Now().After(p.ExpiresAt):
		platform.Error(w, 409, "This plan expired; plan the restore again")
		return
	case in.Digest != p.Digest:
		platform.Error(w, 409, "This is not the plan that was reviewed; review it again")
		return
	case conflicts > 0:
		platform.Error(w, 409, "The plan has conflicts; resolve them and plan the restore again")
		return
	case p.Confirm != "" && in.Confirm != p.Confirm:
		what := "the container it replaces"
		if p.Kind == "machine" {
			what = "the machine's host name; its disks are erased"
		}
		platform.Error(w, 400, "Type "+p.Confirm+" to confirm: "+what)
		return
	}
	label := fmt.Sprintf("Restore container %s from %s on %s", p.Container.Name, p.Snapshot[:min(8, len(p.Snapshot))], p.Server)
	if p.Kind == "machine" {
		label = fmt.Sprintf("Restore machine %s from %s onto %s", p.Machine.Hostname, p.Snapshot[:min(8, len(p.Snapshot))], p.Server)
	}
	prepared, err := jobs.Prepare("backup.recovery", "backup-recovery:"+repositoryID+":"+p.ID, label, RecoveryRun{PlanID: p.ID, Digest: p.Digest})
	if err != nil {
		platform.Error(w, 500, "Could not queue the restore")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not queue the restore")
		return
	}
	defer tx.Rollback(r.Context())
	tag, err := tx.Exec(r.Context(), `UPDATE backup_recovery_plans SET status='queued' WHERE id::text=$1 AND status='planned'`, p.ID)
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 409, "This plan already ran; plan the restore again")
		return
	}
	j, err := m.Jobs.EnqueueTx(r.Context(), tx, platform.CurrentUser(r), prepared.Kind, prepared.Resource, prepared.Label, prepared.Payload)
	if err == nil {
		_, err = tx.Exec(r.Context(), `UPDATE backup_recovery_plans SET job_id=$2 WHERE id::text=$1`, p.ID, j.ID)
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err == nil {
		platform.Audit(m.DB, r, "backup.recovery.run", p.ID, "queued")
	}
	jobs.Accepted(w, j, err)
}

// recover runs backup.recovery executions: it plans again, stops if the
// server or the snapshot changed since the review, then restores.
func (m *Module) recover(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in RecoveryRun
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid restore")
	}
	p, spec, repositoryID, err := m.loadRecovery(ctx, in.PlanID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("The restore plan was deleted")
	}
	if err != nil {
		return err
	}
	finish := func(status string, result any) {
		b, _ := json.Marshal(result)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_recovery_plans SET status=$2,result=$3 WHERE id::text=$1`, in.PlanID, status, b)
	}
	if err := m.holdRepositories(ctx, []string{repositoryID}, time.Now(), out); err != nil {
		finish("failed", map[string]string{"error": err.Error()})
		return err
	}
	dest, _, err := m.destination(ctx, repositoryID)
	if err != nil {
		finish("failed", map[string]string{"error": err.Error()})
		return err
	}
	fmt.Fprintf(out, "Checking that %s is still as reviewed.\n", p.Server)
	if p.Kind == "container" {
		var check agentprotocol.BackupContainerRestoreResult
		if err := m.agentRecovery(ctx, p.EnvironmentID, spec.action(), dest, spec.dryRun(true), io.Discard, &check); err != nil {
			finish("failed", map[string]string{"error": err.Error()})
			return err
		}
		if check.Plan == nil || check.Plan.Digest != in.Digest {
			finish("changed", check)
			return errors.New("The server or the snapshot changed since the plan was reviewed, so nothing was restored. Plan the restore and review it again")
		}
		fmt.Fprintf(out, "Unchanged. Restoring from %s on %s.\n", dest.Name, p.Server)
		var res agentprotocol.BackupContainerRestoreResult
		if err := m.agentRecovery(ctx, p.EnvironmentID, spec.action(), dest, spec.dryRun(false), out, &res); err != nil {
			finish("failed", map[string]string{"error": err.Error()})
			return err
		}
		finish(res.Status, res)
		if res.Status != "restored" {
			if len(res.Created) > 0 {
				fmt.Fprintf(out, "Created before it stopped (remove them, or keep them to inspect): %s.\n", strings.Join(res.Created, ", "))
			}
			return errors.New("Not restored: " + res.Error)
		}
		return nil
	}
	var check agentprotocol.BackupMachineRestoreResult
	if err := m.agentRecovery(ctx, p.EnvironmentID, spec.action(), dest, spec.dryRun(true), io.Discard, &check); err != nil {
		finish("failed", map[string]string{"error": err.Error()})
		return err
	}
	if check.Plan == nil || check.Plan.Digest != in.Digest {
		finish("changed", check)
		return errors.New("The disks or the snapshot changed since the plan was reviewed, so nothing was erased. Plan the restore and review it again")
	}
	fmt.Fprintf(out, "Unchanged. Rebuilding %s on %s from %s.\n", p.Machine.Hostname, p.Server, dest.Name)
	var res agentprotocol.BackupMachineRestoreResult
	if err := m.agentRecovery(ctx, p.EnvironmentID, spec.action(), dest, spec.dryRun(false), out, &res); err != nil {
		finish("failed", map[string]string{"error": err.Error()})
		return err
	}
	finish(res.Status, res)
	if res.Status != "restored" {
		return errors.New("Not restored: " + res.Error)
	}
	return nil
}

// RecoveryTest is the backup.recoverytest payload: a container or machine
// restore test of a catalog snapshot through EnvironmentID's agent.
type RecoveryTest struct {
	SnapshotID    string `json:"snapshotId"`
	EnvironmentID string `json:"environmentId"`
	Kind          string `json:"kind"`
	Window        int    `json:"window,omitempty"`
	Trigger       string `json:"trigger"`
}

// PrepareRecoveryTest prepares a container or machine restore test.
func (m *Module) PrepareRecoveryTest(ctx context.Context, in RecoveryTest) (jobs.Prepared, error) {
	cs, err := m.capture(ctx, in.SnapshotID)
	if err != nil {
		return jobs.Prepared{}, err
	}
	switch {
	case in.Kind == "container" && (cs.container == "" || cs.part != "data"):
		return jobs.Prepared{}, errors.New("This snapshot is not a container capture")
	case in.Kind == "machine" && (cs.machine == "" || cs.part != "files"):
		return jobs.Prepared{}, errors.New("Machine tests check filesystem images; test a block image by restoring it onto a virtual machine")
	}
	env, server, err := m.browseServer(ctx, in.EnvironmentID, cs.host)
	if err != nil {
		return jobs.Prepared{}, err
	}
	in.EnvironmentID = env
	what := "container " + cs.container
	if in.Kind == "machine" {
		what = "machine " + cs.machine
	}
	return jobs.Prepare("backup.recoverytest", "backup-restore-test:"+in.SnapshotID, fmt.Sprintf("Test restoring %s from %s on %s", what, cs.snapshot[:min(8, len(cs.snapshot))], server), in)
}

// recoveryTest runs backup.recoverytest executions and records them with
// the restore tests, so coverage and the backup gate count them.
func (m *Module) recoveryTest(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in RecoveryTest
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid restore test")
	}
	cs, err := m.capture(ctx, in.SnapshotID)
	if err != nil {
		return err
	}
	var policyID *string
	_ = m.DB.QueryRow(ctx, `SELECT policy_id::text FROM backup_snapshots WHERE id::text=$1`, in.SnapshotID).Scan(&policyID)
	if err := m.holdRepositories(ctx, []string{cs.repositoryID}, time.Now(), out); err != nil {
		return err
	}
	dest, _, err := m.destination(ctx, cs.repositoryID)
	if err != nil {
		return err
	}
	server, err := m.agentServer(ctx, in.EnvironmentID)
	if err != nil {
		return err
	}
	id := platform.ID()
	var job any
	if j := jobs.Current(ctx); j != "" {
		job = j
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO backup_restore_tests(id,snapshot_id,snapshot,repository_id,repository_name,policy_id,policy_name,server,job_id,trigger,status)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'running')`, id, in.SnapshotID, cs.snapshot, cs.repositoryID, cs.repository, policyID, cs.policy, server, job, in.Trigger); err != nil {
		return err
	}
	status, msg, cleaned, seconds, problems := "failed", "", false, 0.0, []string{}
	if in.Kind == "container" {
		spec := agentprotocol.Backup{Name: "container-test", ContainerRestore: &agentprotocol.BackupContainerRestore{Snapshot: cs.snapshot, Manifest: cs.manifest, ImageSnapshot: cs.image,
			Test: true, Suffix: strings.ReplaceAll(platform.ID(), "-", "")[:8], Window: in.Window}}
		var res agentprotocol.BackupContainerRestoreResult
		if err := m.agentRecovery(ctx, in.EnvironmentID, "container-restore", dest, spec, out, &res); err != nil {
			res = agentprotocol.BackupContainerRestoreResult{Status: "failed", Error: err.Error()}
		}
		status, msg, cleaned, seconds = res.Status, res.Error, res.CleanedUp, res.Seconds
	} else {
		spec := agentprotocol.Backup{Name: "machine-test", MachineRestore: &agentprotocol.BackupMachineRestore{Snapshot: cs.snapshot, Manifest: cs.manifest}}
		var res agentprotocol.BackupMachineRestoreResult
		if err := m.agentRecovery(ctx, in.EnvironmentID, "machine-test", dest, spec, out, &res); err != nil {
			res = agentprotocol.BackupMachineRestoreResult{Status: "failed", Error: err.Error()}
		}
		status, msg, cleaned, seconds = res.Status, res.Error, true, res.Seconds
		if res.Problems != nil {
			problems = res.Problems
		}
	}
	if status != "passed" {
		status = "failed"
		if len(problems) == 0 && msg != "" {
			problems = []string{msg}
		}
	}
	pj, _ := json.Marshal(problems)
	if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_restore_tests SET status=$2,problems=$3,problem_count=$4,error=$5,cleaned_up=$6,seconds=$7,finished_at=now() WHERE id=$1`,
		id, status, pj, len(problems), msg, cleaned, seconds); err != nil {
		return err
	}
	if status != "passed" {
		return errors.New("The restore test failed: " + msg)
	}
	return nil
}

// RecoveryItems lists what can be recovered as a whole.
type RecoveryItems struct {
	Items []*RecoveryItem `json:"items"`
}

// RecoveryPointList is an item's recovery points; Selected is the point
// for the time asked for.
type RecoveryPointList struct {
	Points   []RecoveryPoint `json:"points"`
	Selected *string         `json:"selected"`
}
