package iac

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// Drift: an environment's scheduled plan (for Ansible, a scheduled check
// that reached its hosts) compares the branch's configuration with the
// real resources. When it finds changes, the environment has drifted: a
// drift report lists the resources (or tasks and hosts) that differ and an
// iac_drift_detected alert is raised, once per distinct drift. A person
// then reconciles it (a plan they start, then an apply through its
// Approvals) or accepts it for a while with a note. A scheduled run never
// applies, and the alert names only the project, environment and count.

// DriftReport is one drift an environment's scheduled run found.
type DriftReport struct {
	ID            string `json:"id"`
	ProjectID     string `json:"projectId"`
	Project       string `json:"project"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	RunID         string `json:"runId"`
	// State is open, accepted or resolved.
	State string `json:"state"`
	// Changes counts what differs; Resources names up to 50 of them
	// (address and action, or task on host).
	Changes        int        `json:"changes"`
	Resources      []string   `json:"resources"`
	Note           string     `json:"note"`
	AcceptedBy     string     `json:"acceptedBy"`
	AcceptedUntil  *time.Time `json:"acceptedUntil,omitempty"`
	ReconcileRunID string     `json:"reconcileRunId,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	ResolvedAt     *time.Time `json:"resolvedAt,omitempty"`
}

const driftSchema = `
CREATE TABLE IF NOT EXISTS iac_drift_reports(id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 project_id uuid NOT NULL REFERENCES iac_projects(id) ON DELETE CASCADE,environment_id uuid NOT NULL REFERENCES iac_environments(id) ON DELETE CASCADE,
 run_id uuid,state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','accepted','resolved')),changes integer NOT NULL DEFAULT 0,
 resources text[] NOT NULL DEFAULT '{}',signature text NOT NULL DEFAULT '',note text NOT NULL DEFAULT '',accepted_by text NOT NULL DEFAULT '',
 accepted_until timestamptz,reconcile_run_id text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz);
CREATE INDEX IF NOT EXISTS iac_drift_reports_environment ON iac_drift_reports(environment_id,created_at DESC);
`

// AlertDrift is the alert type of drift.
const AlertDrift = "iac_drift_detected" // alerts.IacDrift

// driftOf is what a run found to differ: names, a stable signature, and
// how many.
func driftOf(d Diff) (resources []string, signature string, changes int) {
	var all []string
	for _, c := range d.Changes {
		if c.Action == "no-op" || c.Action == "read" {
			continue
		}
		all = append(all, c.Action+" "+c.Address)
	}
	for _, t := range d.Tasks {
		if t.Status != "changed" {
			continue
		}
		for _, h := range t.Hosts {
			all = append(all, "change "+t.Task+" on "+h)
		}
	}
	sort.Strings(all)
	sum := sha256.New()
	for _, s := range all {
		fmt.Fprintln(sum, s)
	}
	changes = len(all)
	if changes == 0 {
		changes = d.Summary.Add + d.Summary.Change + d.Summary.Destroy
	}
	return all[:min(50, len(all))], hex.EncodeToString(sum.Sum(nil)), changes
}

// driftRun reports whether a run is a drift check: a trusted scheduled plan
// (for Ansible, one that reached the hosts).
func driftRun(l loaded) bool {
	return l.Run.Trigger == "schedule" && l.Run.Kind == "plan" && !l.Run.Untrusted && (l.Tool != "ansible" || (l.Run.HostAccess != "none" && l.Run.HostAccess != ""))
}

// recordDrift keeps what a drift check found: a new report and alert for a
// new drift, the same report for the same drift, and resolved reports and
// alert when nothing differs any more. Accepted drift raises no alert
// until its acceptance ends.
func (m *Module) recordDrift(ctx context.Context, l loaded, d Diff) error {
	ctx = context.WithoutCancel(ctx)
	e, p := l.Environment, l.Project
	resources, sig, changes := driftOf(d)
	key := "iac-drift:" + e.ID
	var id, state, oldSig string
	var until *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT id::text,state,signature,accepted_until FROM iac_drift_reports WHERE environment_id=$1 AND state IN ('open','accepted')
 ORDER BY created_at DESC LIMIT 1`, e.ID).Scan(&id, &state, &oldSig, &until)
	if changes == 0 {
		if id != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_drift_reports SET state='resolved',resolved_at=now(),updated_at=now(),run_id=$2 WHERE environment_id=$1 AND state IN ('open','accepted')`, e.ID, l.Run.ID)
			m.driftAlert(ctx, key, p, e, 0, false)
		}
		return nil
	}
	now := m.scheduleNow()
	if id != "" && oldSig == sig {
		if state == "accepted" && until != nil && until.Before(now) {
			_, _ = m.DB.Exec(ctx, `UPDATE iac_drift_reports SET state='open',run_id=$2,updated_at=now() WHERE id=$1`, id, l.Run.ID)
			m.driftAlert(ctx, key, p, e, changes, true)
			return nil
		}
		_, err := m.DB.Exec(ctx, `UPDATE iac_drift_reports SET run_id=$2,updated_at=now() WHERE id=$1`, id, l.Run.ID)
		return err
	}
	if id != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE iac_drift_reports SET state='resolved',resolved_at=now(),updated_at=now() WHERE id=$1`, id)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO iac_drift_reports(project_id,environment_id,run_id,changes,resources,signature,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		p.ID, e.ID, l.Run.ID, changes, resources, sig, tenantArg(ctx)); err != nil {
		return err
	}
	m.driftAlert(ctx, key, p, e, changes, true)
	return nil
}

// driftAlert raises or resolves an environment's drift alert. It names the
// project, environment and count only.
func (m *Module) driftAlert(ctx context.Context, key string, p Project, e Environment, changes int, raise bool) {
	if m.Alert == nil {
		return
	}
	title := "Drift in " + p.Name + " · " + e.Name
	msg := strconv.Itoa(changes) + " resources differ from the configuration of the project's branch. Reconcile or accept it on IaC Drift."
	if !raise {
		msg = "The environment matches its configuration again."
	}
	_ = m.Alert(ctx, key, e.ID, p.Name+" · "+e.Name, "warning", title, msg, raise)
}

const driftColumns = `d.id::text,d.project_id::text,p.name,d.environment_id::text,e.name,COALESCE(d.run_id::text,''),d.state,d.changes,d.resources,d.note,
 d.accepted_by,d.accepted_until,d.reconcile_run_id,d.created_at,d.updated_at,d.resolved_at`

func (m *Module) driftReports(ctx context.Context, where string, args ...any) ([]DriftReport, error) {
	filter, fargs := m.visibleFilter(ctx, len(args)+2)
	q := `SELECT ` + driftColumns + ` FROM iac_drift_reports d JOIN iac_projects p ON p.id=d.project_id JOIN iac_environments e ON e.id=d.environment_id WHERE d.tenant_id=$1 AND ` + where + filter + ` ORDER BY d.created_at DESC LIMIT 200`
	rows, err := m.DB.Query(ctx, q, append(append([]any{tenantArg(ctx)}, args...), fargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DriftReport{}
	for rows.Next() {
		var x DriftReport
		if err := rows.Scan(&x.ID, &x.ProjectID, &x.Project, &x.EnvironmentID, &x.Environment, &x.RunID, &x.State, &x.Changes, &x.Resources, &x.Note,
			&x.AcceptedBy, &x.AcceptedUntil, &x.ReconcileRunID, &x.CreatedAt, &x.UpdatedAt, &x.ResolvedAt); err != nil {
			return nil, err
		}
		if x.Resources == nil {
			x.Resources = []string{}
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// listDrift lists drift reports of the projects the caller may see
// (GET /api/iac/drift?state=open|accepted|resolved|all).
func (m *Module) listDrift(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	state := r.URL.Query().Get("state")
	where := `d.state IN ('open','accepted')`
	switch state {
	case "", "current":
	case "all":
		where = `true`
	case "open", "accepted", "resolved":
		where = `d.state='` + state + `'`
	default:
		platform.Error(w, 400, "state is current, open, accepted, resolved or all")
		return
	}
	out, err := m.driftReports(r.Context(), where)
	if err != nil {
		platform.Error(w, 500, "Could not load drift")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) visibleDrift(ctx context.Context, id string) (DriftReport, error) {
	if !uuidPattern.MatchString(id) {
		return DriftReport{}, errNotFound
	}
	list, err := m.driftReports(ctx, `d.id::text=$2`, id)
	if err != nil || len(list) == 0 {
		return DriftReport{}, errNotFound
	}
	return list[0], nil
}

// acceptDrift accepts a drift for 1 to 90 days with a note
// (POST /api/iac/drift/{id}/accept): no alert for it until then, unless
// what differs changes. Needs the apply right. Audited.
func (m *Module) acceptDrift(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	x, err := m.visibleDrift(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Drift report not found")
		return
	}
	var in struct {
		Note string `json:"note"`
		Days int    `json:"days"`
		// UpdatedAt is the report as the person read it: accepting a report
		// that changed since is refused.
		UpdatedAt *time.Time `json:"updatedAt"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	var ok bool
	if in.Note, ok = cleanText(in.Note, 500, false); !ok || len(in.Note) < 3 {
		platform.Error(w, 400, "Say why the drift is accepted (3 to 500 characters)")
		return
	}
	if in.Days < 1 || in.Days > maxWaiverDays {
		platform.Error(w, 400, fmt.Sprintf("Accept drift for 1 to %d days", maxWaiverDays))
		return
	}
	person, err := m.person(ctx, caller(ctx).ID)
	if err != nil || !m.holds(ctx, person, "iac.apply") {
		platform.Error(w, 403, "Accepting drift needs the Apply Infrastructure Changes right")
		return
	}
	if x.State == "resolved" {
		platform.Error(w, 409, "This drift is resolved")
		return
	}
	if in.UpdatedAt != nil && !in.UpdatedAt.Equal(x.UpdatedAt) {
		platform.Error(w, 409, errDriftChanged)
		return
	}
	until := m.scheduleNow().Add(time.Duration(in.Days) * 24 * time.Hour)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Drift unavailable")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE iac_drift_reports SET state='accepted',note=$2,accepted_by=$3,accepted_until=$4,updated_at=now()
 WHERE id::text=$1 AND state=$5 AND updated_at=$6`, x.ID, in.Note, person.Username, until, x.State, x.UpdatedAt)
	if err != nil {
		platform.Error(w, 500, "Could not accept the drift")
		return
	}
	if tag.RowsAffected() == 0 {
		// It changed since it was read: nothing is accepted or closed.
		platform.Error(w, 409, errDriftChanged)
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iac.drift.accept", "iac-drift:"+x.ID, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not accept the drift")
		return
	}
	if m.Alert != nil {
		_ = m.Alert(ctx, "iac-drift:"+x.EnvironmentID, x.EnvironmentID, x.Project+" · "+x.Environment, "warning", "", "The drift was accepted by "+person.Username+".", false)
	}
	x, _ = m.visibleDrift(ctx, x.ID)
	platform.JSON(w, 200, x)
}

// errDriftChanged refuses accepting a report that changed since it was read.
const errDriftChanged = "The drift report changed since you read it; reload it and look again"

// reconcileDrift starts a plan of the environment as the caller
// (POST /api/iac/drift/{id}/reconcile); applying it goes through its
// Approvals as any apply.
func (m *Module) reconcileDrift(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	x, err := m.visibleDrift(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Drift report not found")
		return
	}
	e, p, err := m.environment(ctx, x.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Drift report not found")
		return
	}
	u := caller(ctx)
	if _, err = m.mayPlan(ctx, u.ID, p); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if err = m.mayRunOn(ctx, u, e.RunnerKind, e.RunnerID); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	run, j, err := m.queue(ctx, platform.CurrentUser(r), p, e, trigger{Kind: "manual"})
	if errors.Is(err, errTooMany) {
		platform.Error(w, 429, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not start the plan: "+err.Error())
		_ = j
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE iac_drift_reports SET reconcile_run_id=$2,updated_at=now() WHERE id::text=$1`, x.ID, run.ID)
	platform.Audit(m.DB, r, "iac.drift.reconcile", "iac-drift:"+x.ID, "success")
	platform.JSON(w, 202, run)
}
