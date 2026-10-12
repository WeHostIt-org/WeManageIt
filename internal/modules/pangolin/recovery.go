package pangolin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const recoverySchema = `CREATE TABLE IF NOT EXISTS pangolin_recoveries(id uuid PRIMARY KEY,connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,name text NOT NULL,
 resource_id integer NOT NULL,spec jsonb NOT NULL,approval text NOT NULL DEFAULT 'pending',approved_by text NOT NULL DEFAULT '',created_by text NOT NULL,version integer NOT NULL DEFAULT 1,
 state text NOT NULL DEFAULT 'ready',report jsonb NOT NULL DEFAULT '[]',record jsonb,started_at timestamptz,finished_at timestamptz,rolled_back_at timestamptz,created_at timestamptz NOT NULL DEFAULT now());`

// RestorePlan is what a recovery needs to know of a reviewed backup
// restore plan.
type RestorePlan struct {
	ID            string
	EnvironmentID string
	Snapshot      string
	Status        string
}

// RecoverySpec recovers an application onto another server and moves a
// Pangolin resource to it: run the reviewed restore plan there, wait until
// the workload is healthy, then (unless this is a drill) add a target to
// the restored workload and take the old ones out once it is healthy.
type RecoverySpec struct {
	RestorePlanID  string      `json:"restorePlanId"`
	RestoreDigest  string      `json:"restoreDigest"`
	RestoreConfirm string      `json:"restoreConfirm,omitempty"`
	Container      string      `json:"container,omitempty"`
	Service        string      `json:"service,omitempty"`
	Target         *TargetSpec `json:"target,omitempty"`
	Drill          bool        `json:"drill"`
	ReadySeconds   int         `json:"readySeconds"`
}

// Recovery is a planned application recovery and its last run.
type Recovery struct {
	ID           string          `json:"id"`
	ConnectionID string          `json:"connectionId"`
	Name         string          `json:"name"`
	ResourceID   int             `json:"resourceId"`
	Spec         RecoverySpec    `json:"spec"`
	Approval     string          `json:"approval"`
	ApprovedBy   string          `json:"approvedBy"`
	CreatedBy    string          `json:"createdBy"`
	Version      int             `json:"version"`
	State        string          `json:"state"`
	Report       []string        `json:"report"`
	Record       *RecoveryRecord `json:"record"`
	StartedAt    *time.Time      `json:"startedAt"`
	FinishedAt   *time.Time      `json:"finishedAt"`
	RolledBackAt *time.Time      `json:"rolledBackAt"`
}

// RecoveryRecord is what a run did: the backup it restored, the targets
// before and after, and the access policy, kept for rollback.
type RecoveryRecord struct {
	RestorePlanID string   `json:"restorePlanId"`
	Snapshot      string   `json:"snapshot"`
	EnvironmentID string   `json:"environmentId"`
	OldTargets    []string `json:"oldTargets"`
	NewTarget     string   `json:"newTarget"`
	Prior         Prior    `json:"prior"`
	Seconds       float64  `json:"seconds"`
}

func (m *Module) recovery(ctx context.Context, id string) (Recovery, error) {
	var x Recovery
	var spec, report, record []byte
	err := m.DB.QueryRow(ctx, `SELECT id::text,connection_id::text,name,resource_id,spec,approval,approved_by,created_by,version,state,report,record,started_at,finished_at,rolled_back_at FROM pangolin_recoveries WHERE id::text=$1`, id).
		Scan(&x.ID, &x.ConnectionID, &x.Name, &x.ResourceID, &spec, &x.Approval, &x.ApprovedBy, &x.CreatedBy, &x.Version, &x.State, &report, &record, &x.StartedAt, &x.FinishedAt, &x.RolledBackAt)
	if err != nil {
		return x, errors.New("Recovery not found")
	}
	_ = json.Unmarshal(spec, &x.Spec)
	_ = json.Unmarshal(report, &x.Report)
	if record != nil {
		x.Record = &RecoveryRecord{}
		_ = json.Unmarshal(record, x.Record)
	}
	return x, nil
}

func (m *Module) recoveries(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text FROM pangolin_recoveries WHERE connection_id::text=$1 ORDER BY created_at DESC`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load recoveries")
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
	out := []Recovery{}
	for _, id := range ids {
		if x, err := m.recovery(r.Context(), id); err == nil {
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

// workloadOf names a recovery's workload as mappings do.
func (s RecoverySpec) workload() (kind, name string) {
	if s.Service != "" {
		return "service", s.Service
	}
	return "container", s.Container
}

func (m *Module) saveRecovery(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Recovery
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	s := &in.Spec
	if s.ReadySeconds == 0 {
		s.ReadySeconds = 300
	}
	plan, err := m.restorePlan(r.Context(), s.RestorePlanID)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Name the recovery")
		return
	case in.ResourceID <= 0:
		platform.Error(w, 400, "Choose the Pangolin resource to move")
		return
	case (s.Container == "") == (s.Service == ""):
		platform.Error(w, 400, "Name the restored container or Compose service (project/service)")
		return
	case err != nil:
		platform.Error(w, 400, err.Error())
		return
	case plan.Status != "planned":
		platform.Error(w, 400, "The restore plan already ran; plan the restore again")
		return
	case s.RestoreDigest == "":
		platform.Error(w, 400, "Review the restore plan and give its digest")
		return
	case s.ReadySeconds < 10 || s.ReadySeconds > 3600:
		platform.Error(w, 400, "Wait 10 to 3600 seconds for readiness")
		return
	case !s.Drill && (s.Target == nil || s.Target.SiteID <= 0 || !addressPattern.MatchString(s.Target.IP) || s.Target.Port < 1 || s.Target.Port > 65535):
		platform.Error(w, 400, "A recovery that moves traffic needs the new target: a site, an address and a port")
		return
	case s.Drill && s.Target != nil:
		platform.Error(w, 400, "Drills never add targets, so they need none")
		return
	}
	if _, err = m.Get(r.Context(), in.ConnectionID); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !s.Drill {
		var linked bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM pangolin_site_links WHERE connection_id::text=$1 AND site_id=$2 AND environment_id::text=$3)`,
			in.ConnectionID, strconv.Itoa(s.Target.SiteID), plan.EnvironmentID).Scan(&linked)
		if !linked {
			platform.Error(w, 400, "The new target's site must be linked to the server the restore plan restores to")
			return
		}
	}
	spec, _ := json.Marshal(in.Spec)
	id := platform.ID()
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_recoveries(id,connection_id,name,resource_id,spec,created_by) VALUES($1,$2,$3,$4,$5,$6)`,
		id, in.ConnectionID, in.Name, in.ResourceID, spec, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the recovery")
		return
	}
	platform.Audit(m.DB, r, "pangolin.recovery.save", id, "success")
	x, _ := m.recovery(r.Context(), id)
	platform.JSON(w, 200, x)
}

func (m *Module) restorePlan(ctx context.Context, id string) (RestorePlan, error) {
	if m.Restore == nil || m.RestorePlan == nil {
		return RestorePlan{}, errors.New("Backup restores are unavailable")
	}
	return m.RestorePlan(ctx, id)
}

// decideRecovery approves or rejects a recovery; another administrator than
// its author decides.
func (m *Module) decideRecovery(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Approve bool `json:"approve"`
		Version int  `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	x, err := m.recovery(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	u := platform.CurrentUser(r).Username
	if u == x.CreatedBy {
		platform.Error(w, 403, "Another administrator must approve a recovery you planned")
		return
	}
	state := map[bool]string{true: "approved", false: "rejected"}[in.Approve]
	tag, err := m.DB.Exec(r.Context(), `UPDATE pangolin_recoveries SET approval=$3,approved_by=$4 WHERE id::text=$1 AND version=$2`, x.ID, in.Version, state, u)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This recovery changed; review it again")
		return
	}
	platform.Audit(m.DB, r, "pangolin.recovery."+state, x.ID, "success")
	x, _ = m.recovery(r.Context(), x.ID)
	platform.JSON(w, 200, x)
}

type recoveryJob struct {
	RecoveryID string `json:"recoveryId"`
	Rollback   bool   `json:"rollback,omitempty"`
}

// PrepareRecovery is a recovery's execution, for Procedures and manual runs.
func (m *Module) PrepareRecovery(ctx context.Context, id string) (jobs.Prepared, error) {
	x, err := m.recovery(ctx, id)
	if err != nil {
		return jobs.Prepared{}, err
	}
	return jobs.Prepare("pangolin.recovery", "pangolin:"+x.ConnectionID+":resource:"+strconv.Itoa(x.ResourceID), "Recover "+x.Name, recoveryJob{RecoveryID: x.ID})
}

func (m *Module) runRecoveryNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rollback := r.URL.Query().Get("rollback") == "true"
	x, err := m.recovery(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if rollback && (x.State != "switched" || x.RolledBackAt != nil) {
		platform.Error(w, 409, "Only a recovery that moved traffic can be rolled back, once")
		return
	}
	label := "Recover " + x.Name
	if rollback {
		label = "Roll back recovery " + x.Name
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "pangolin.recovery", "pangolin:"+x.ConnectionID+":resource:"+strconv.Itoa(x.ResourceID), label, recoveryJob{RecoveryID: x.ID, Rollback: rollback})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.recovery.run", x.ID, "queued")
	platform.JSON(w, 202, j)
}

// exposedWorkload names the resources whose targets reach a workload on a
// server.
func (m *Module) exposedWorkload(ctx context.Context, connectionID, environmentID, kind, name string) []string {
	inv, err := m.Inventory(ctx, connectionID)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, r := range inv.Resources {
		for _, mp := range r.Mappings {
			if mp.EnvironmentID == environmentID && (mp.State == "matched" || mp.State == "linked") && mp.Kind == kind && mp.Resource == name && !slices.Contains(out, r.Name) {
				out = append(out, r.Name)
			}
		}
	}
	return out
}

func (m *Module) runRecovery(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var job recoveryJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	x, err := m.recovery(ctx, job.RecoveryID)
	if err != nil {
		return err
	}
	c, conn, err := m.Connect(ctx, x.ConnectionID)
	if err != nil {
		return err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	report := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		report = append(report, line)
		fmt.Fprintln(out, line)
	}
	save := func(state string, record *RecoveryRecord) {
		rp, _ := json.Marshal(report)
		var rec any
		if record != nil {
			rec, _ = json.Marshal(record)
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_recoveries SET state=$2,report=$3,record=COALESCE($4,record),finished_at=CASE WHEN $2 IN ('running') THEN NULL ELSE now() END,
 started_at=CASE WHEN $2='running' THEN now() ELSE started_at END WHERE id::text=$1`, x.ID, state, rp, rec)
	}
	if job.Rollback {
		if x.Record == nil {
			return errors.New("Nothing was recorded to roll back")
		}
		if err := m.restoreTargets(ctx, c, p, x.ResourceID, x.Record.Prior, note); err != nil {
			return err
		}
		_, err = m.DB.Exec(ctx, `UPDATE pangolin_recoveries SET rolled_back_at=now(),state='rolled-back' WHERE id::text=$1`, x.ID)
		return err
	}
	if !x.Spec.Drill && x.Approval != "approved" {
		return fmt.Errorf("The recovery is %s; another administrator must approve it before it moves traffic", x.Approval)
	}
	if id, until, contained := m.containedBy(ctx, x.ConnectionID, x.ResourceID); contained {
		return errors.New("The resource is left alone: " + containedMessage(id, until))
	}
	plan, err := m.restorePlan(ctx, x.Spec.RestorePlanID)
	if err != nil {
		return err
	}
	kind, name := x.Spec.workload()
	// A drill must not be reachable through Pangolin, before or after.
	if x.Spec.Drill {
		if exposed := m.exposedWorkload(ctx, x.ConnectionID, plan.EnvironmentID, kind, name); len(exposed) > 0 {
			return fmt.Errorf("The drill's workload is reachable through %s; drills must stay isolated, so nothing was restored", strings.Join(exposed, ", "))
		}
	}
	start := time.Now()
	save("running", nil)
	record := &RecoveryRecord{RestorePlanID: plan.ID, EnvironmentID: plan.EnvironmentID, OldTargets: []string{}}
	fail := func(err error) error {
		note("Failed: %v", err)
		record.Seconds = time.Since(start).Seconds()
		save("failed", record)
		return err
	}
	note("Restoring backup %s to the recovery server.", plan.Snapshot)
	done, err := m.Restore(ctx, plan.ID, x.Spec.RestoreDigest, x.Spec.RestoreConfirm, out)
	if err != nil {
		return fail(fmt.Errorf("The restore did not complete; Pangolin was not changed: %w", err))
	}
	record.Snapshot = done.Snapshot
	note("Restored snapshot %s.", done.Snapshot)
	// Readiness: every container of the workload runs and its health check
	// reports healthy. Without a health check there is no readiness to show.
	deadline := time.Now().Add(time.Duration(x.Spec.ReadySeconds) * time.Second)
	for {
		ready, why := m.workloadHealthy(ctx, plan.EnvironmentID, kind, name)
		if ready {
			note("The %s %s reports healthy on the recovery server.", kind, name)
			break
		}
		if strings.Contains(why, "no health check") || time.Now().After(deadline) || ctx.Err() != nil {
			return fail(fmt.Errorf("The restored %s is not ready (%s); Pangolin was not changed", kind, why))
		}
		select {
		case <-ctx.Done():
		case <-time.After(m.pollEvery()):
		}
	}
	if x.Spec.Drill {
		if exposed := m.exposedWorkload(ctx, x.ConnectionID, plan.EnvironmentID, kind, name); len(exposed) > 0 {
			return fail(fmt.Errorf("The drill's workload became reachable through %s", strings.Join(exposed, ", ")))
		}
		record.Seconds = time.Since(start).Seconds()
		note("Drill passed in %.0f seconds: data restored and the application healthy, never exposed through Pangolin.", record.Seconds)
		save("drilled", record)
		return nil
	}
	res, roles, err := m.live(ctx, c, p, x.ResourceID)
	if err != nil {
		return fail(Explain("Reading the resource", err))
	}
	ch := Change{ID: x.ID, Kind: "switch", ResourceID: x.ResourceID, Spec: ChangeSpec{Add: x.Spec.Target, ReadySeconds: x.Spec.ReadySeconds}}
	for _, t := range res.Targets {
		if t.Enabled {
			ch.Spec.Disable = append(ch.Spec.Disable, t.TargetID)
			record.OldTargets = append(record.OldTargets, fmt.Sprintf("%d %s:%d via site %d", t.TargetID, t.IP, t.Port, t.SiteID))
		}
	}
	record.Prior = Prior{SSO: res.SSO, BlockAccess: res.BlockAccess, RoleIDs: roles, Enabled: map[int]bool{}, Added: []int{}}
	for _, t := range res.Targets {
		record.Prior.Enabled[t.TargetID] = t.Enabled
	}
	if err := m.applySwitch(ctx, c, p, ch, res, &record.Prior, note); err != nil {
		return fail(err)
	}
	if len(record.Prior.Added) > 0 {
		record.NewTarget = fmt.Sprintf("%d %s:%d via site %d", record.Prior.Added[0], x.Spec.Target.IP, x.Spec.Target.Port, x.Spec.Target.SiteID)
	}
	// The domain and access stay as they were: the same resource, its
	// sign-in, blocking and roles unchanged.
	after, afterRoles, err := m.live(ctx, c, p, x.ResourceID)
	if err != nil || after.SSO != res.SSO || after.BlockAccess != res.BlockAccess || !slices.Equal(afterRoles, roles) {
		_ = m.restoreTargets(context.WithoutCancel(ctx), c, p, x.ResourceID, record.Prior, note)
		return fail(errors.New("The resource's access changed during the switch; the previous targets were restored"))
	}
	record.Seconds = time.Since(start).Seconds()
	note("Traffic moved in %.0f seconds. Roll back to return to the previous targets.", record.Seconds)
	save("switched", record)
	return m.sync(ctx, c, conn)
}

// workloadHealthy reports whether every container of a workload runs and
// reports healthy, and why not.
func (m *Module) workloadHealthy(ctx context.Context, environmentID, kind, name string) (bool, string) {
	if m.Containers == nil {
		return false, "container inventory is unavailable"
	}
	list, err := m.Containers(ctx, environmentID)
	if err != nil {
		return false, "could not read the server's containers: " + err.Error()
	}
	members := []Container{}
	for _, c := range list {
		if (kind == "container" && c.Name == name) || (kind == "service" && c.Project+"/"+c.Service == name) {
			members = append(members, c)
		}
	}
	if len(members) == 0 {
		return false, "it is not on the server"
	}
	for _, c := range members {
		switch {
		case c.State != "running":
			return false, c.Name + " is " + c.State
		case c.Health == "":
			return false, c.Name + " has no health check, so readiness cannot be shown"
		case c.Health != "healthy":
			return false, c.Name + " is " + c.Health
		}
	}
	return true, ""
}
