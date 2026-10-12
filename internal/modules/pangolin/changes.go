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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

const changesSchema = `CREATE TABLE IF NOT EXISTS pangolin_changes(id uuid PRIMARY KEY,connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,name text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('switch','access')),resource_id integer NOT NULL,spec jsonb NOT NULL,approval text NOT NULL DEFAULT 'pending' CHECK(approval IN ('pending','approved','rejected')),
 approved_by text NOT NULL DEFAULT '',approved_at timestamptz,created_by text NOT NULL,version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS pangolin_change_runs(id uuid PRIMARY KEY,change_id uuid NOT NULL REFERENCES pangolin_changes(id) ON DELETE CASCADE,state text NOT NULL,prior jsonb NOT NULL DEFAULT '{}',
 report jsonb NOT NULL DEFAULT '[]',actor text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz,rolled_back_at timestamptz);`

// TargetSpec is a target to add: where the site sends traffic.
type TargetSpec struct {
	SiteID int    `json:"siteId"`
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	Method string `json:"method"`
	// HealthPath is the HTTP path Pangolin checks on the new target;
	// readiness needs a health check.
	HealthPath string `json:"healthPath"`
}

// ChangeSpec is what a change does. A switch adds or enables targets,
// waits until each reports healthy, then disables the old ones. An access
// change sets sign-in, roles or blocking.
type ChangeSpec struct {
	Add          *TargetSpec `json:"add,omitempty"`
	Enable       []int       `json:"enable,omitempty"`
	Disable      []int       `json:"disable,omitempty"`
	ReadySeconds int         `json:"readySeconds,omitempty"`
	SSO          *bool       `json:"sso,omitempty"`
	RoleIDs      *[]int      `json:"roleIds,omitempty"`
	BlockAccess  *bool       `json:"blockAccess,omitempty"`
	// Windows limit when the change may run; RequireWindow refuses runs
	// outside them.
	Windows       []maintenance.Window `json:"windows,omitempty"`
	RequireWindow bool                 `json:"requireWindow,omitempty"`
	// Stateful marks a stateful workload: a healthy probe does not show
	// its data is safe to fail over to, so the run says so and the change
	// needs that acknowledged.
	Stateful            bool `json:"stateful,omitempty"`
	AcknowledgeStateful bool `json:"acknowledgeStateful,omitempty"`
}

// Change is a reviewed Pangolin change that Procedures can run.
type Change struct {
	ID           string      `json:"id"`
	ConnectionID string      `json:"connectionId"`
	Name         string      `json:"name"`
	Kind         string      `json:"kind"`
	ResourceID   int         `json:"resourceId"`
	Spec         ChangeSpec  `json:"spec"`
	Approval     string      `json:"approval"`
	ApprovedBy   string      `json:"approvedBy"`
	ApprovedAt   *time.Time  `json:"approvedAt"`
	CreatedBy    string      `json:"createdBy"`
	Version      int         `json:"version"`
	Runs         []ChangeRun `json:"runs"`
}

// ChangeRun is one run: what was there before (for rollback) and what
// happened.
type ChangeRun struct {
	ID           string     `json:"id"`
	State        string     `json:"state"`
	Prior        Prior      `json:"prior"`
	Report       []string   `json:"report"`
	Actor        string     `json:"actor"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt"`
	RolledBackAt *time.Time `json:"rolledBackAt"`
}

// Prior is a resource's state before a run: its access settings, which
// targets were enabled, and targets the run added.
type Prior struct {
	SSO         bool         `json:"sso"`
	BlockAccess bool         `json:"blockAccess"`
	RoleIDs     []int        `json:"roleIds"`
	Enabled     map[int]bool `json:"enabled"`
	Added       []int        `json:"added"`
}

func (m *Module) change(ctx context.Context, id string) (Change, error) {
	var ch Change
	var spec []byte
	err := m.DB.QueryRow(ctx, `SELECT id::text,connection_id::text,name,kind,resource_id,spec,approval,approved_by,approved_at,created_by,version FROM pangolin_changes WHERE id::text=$1`, id).
		Scan(&ch.ID, &ch.ConnectionID, &ch.Name, &ch.Kind, &ch.ResourceID, &spec, &ch.Approval, &ch.ApprovedBy, &ch.ApprovedAt, &ch.CreatedBy, &ch.Version)
	if err != nil {
		return ch, errors.New("Pangolin change not found")
	}
	_ = json.Unmarshal(spec, &ch.Spec)
	ch.Runs = []ChangeRun{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,state,prior,report,actor,started_at,finished_at,rolled_back_at FROM pangolin_change_runs WHERE change_id::text=$1 ORDER BY started_at DESC LIMIT 20`, id)
	if err != nil {
		return ch, err
	}
	defer rows.Close()
	for rows.Next() {
		var run ChangeRun
		var prior, report []byte
		if err := rows.Scan(&run.ID, &run.State, &prior, &report, &run.Actor, &run.StartedAt, &run.FinishedAt, &run.RolledBackAt); err != nil {
			return ch, err
		}
		_ = json.Unmarshal(prior, &run.Prior)
		_ = json.Unmarshal(report, &run.Report)
		ch.Runs = append(ch.Runs, run)
	}
	return ch, rows.Err()
}

// Changes lists changes, for Procedure targets and the UI.
func (m *Module) Changes(ctx context.Context) ([]Change, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM pangolin_changes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []Change{}
	for _, id := range ids {
		if ch, err := m.change(ctx, id); err == nil {
			out = append(out, ch)
		}
	}
	return out, nil
}

func validChange(in *Change) error {
	in.Name = strings.TrimSpace(in.Name)
	s := &in.Spec
	if s.ReadySeconds == 0 {
		s.ReadySeconds = 120
	}
	switch {
	case in.Name == "" || len(in.Name) > 80:
		return errors.New("Name the change")
	case in.ResourceID <= 0:
		return errors.New("Choose the resource")
	case s.ReadySeconds < 5 || s.ReadySeconds > 3600:
		return errors.New("Wait 5 to 3600 seconds for readiness")
	case s.Stateful && !s.AcknowledgeStateful:
		return errors.New("A healthy probe does not show a stateful workload's data is safe to fail over to; acknowledge that its data is replicated or restored first")
	}
	if err := maintenance.Validate(s.Windows); err != nil {
		return err
	}
	if s.RequireWindow && len(s.Windows) == 0 {
		return errors.New("Add a maintenance window to require one")
	}
	switch in.Kind {
	case "switch":
		if s.Add == nil && len(s.Enable) == 0 {
			return errors.New("A switch adds a target or enables existing ones")
		}
		if s.Add != nil && (s.Add.SiteID <= 0 || !addressPattern.MatchString(s.Add.IP) || s.Add.Port < 1 || s.Add.Port > 65535 ||
			(s.Add.Method != "" && s.Add.Method != "http" && s.Add.Method != "https") || s.Add.HealthPath != "" && !strings.HasPrefix(s.Add.HealthPath, "/")) {
			return errors.New("The new target needs a site, an address, a port and http or https")
		}
		if s.SSO != nil || s.RoleIDs != nil || s.BlockAccess != nil {
			return errors.New("A switch changes targets only; make access a separate change")
		}
		for _, id := range s.Enable {
			if slices.Contains(s.Disable, id) {
				return errors.New("A target cannot be both enabled and disabled")
			}
		}
	case "access":
		if s.SSO == nil && s.RoleIDs == nil && s.BlockAccess == nil {
			return errors.New("An access change sets sign-in, roles or blocking")
		}
		if s.Add != nil || len(s.Enable) > 0 || len(s.Disable) > 0 {
			return errors.New("An access change does not change targets")
		}
	default:
		return errors.New("A change is a target switch or an access change")
	}
	return nil
}

func (m *Module) saveChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Change
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validChange(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err := m.Get(r.Context(), in.ConnectionID); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	spec, _ := json.Marshal(in.Spec)
	id := r.PathValue("id")
	u := platform.CurrentUser(r).Username
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_changes(id,connection_id,name,kind,resource_id,spec,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, in.ConnectionID, in.Name, in.Kind, in.ResourceID, spec, u)
	} else {
		// Editing needs a new approval, and makes the editor its author.
		var tag pgconn.CommandTag
		tag, err = m.DB.Exec(r.Context(), `UPDATE pangolin_changes SET connection_id=$3,name=$4,kind=$5,resource_id=$6,spec=$7,approval='pending',approved_by='',approved_at=NULL,created_by=$8,version=version+1
 WHERE id::text=$1 AND version=$2`, id, in.Version, in.ConnectionID, in.Name, in.Kind, in.ResourceID, spec, u)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This change was edited or deleted; reload it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the change")
		return
	}
	platform.Audit(m.DB, r, "pangolin.change.save", id, "success")
	ch, _ := m.change(r.Context(), id)
	platform.JSON(w, 200, ch)
}

// decideChange approves or rejects a change. The approver must be another
// administrator than its author.
func (m *Module) decideChange(w http.ResponseWriter, r *http.Request) {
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
	ch, err := m.change(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	u := platform.CurrentUser(r).Username
	if u == ch.CreatedBy {
		platform.Error(w, 403, "Another administrator must approve a change you wrote")
		return
	}
	state := map[bool]string{true: "approved", false: "rejected"}[in.Approve]
	tag, err := m.DB.Exec(r.Context(), `UPDATE pangolin_changes SET approval=$3,approved_by=$4,approved_at=now() WHERE id::text=$1 AND version=$2`, ch.ID, in.Version, state, u)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This change was edited; review it again")
		return
	}
	platform.Audit(m.DB, r, "pangolin.change."+state, ch.ID, "success")
	ch, _ = m.change(r.Context(), ch.ID)
	platform.JSON(w, 200, ch)
}

func (m *Module) changesList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.Changes(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load changes")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) deleteChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM pangolin_changes WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Pangolin change not found")
		return
	}
	platform.Audit(m.DB, r, "pangolin.change.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

type changeJob struct {
	ChangeID string `json:"changeId"`
	Version  int    `json:"version"`
	Rollback string `json:"rollback,omitempty"`
}

// PrepareChange is a change's execution, for Procedures and manual runs.
func (m *Module) PrepareChange(ctx context.Context, id string) (jobs.Prepared, error) {
	ch, err := m.change(ctx, id)
	if err != nil {
		return jobs.Prepared{}, err
	}
	return jobs.Prepare("pangolin.change", "pangolin:"+ch.ConnectionID+":resource:"+strconv.Itoa(ch.ResourceID), "Pangolin change "+ch.Name, changeJob{ChangeID: ch.ID, Version: ch.Version})
}

func (m *Module) runChangeNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, err := m.PrepareChange(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.change.run", r.PathValue("id"), "queued")
	platform.JSON(w, 202, j)
}

func (m *Module) rollbackChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ch, err := m.change(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if len(ch.Runs) == 0 || ch.Runs[0].State != "succeeded" || ch.Runs[0].RolledBackAt != nil {
		platform.Error(w, 409, "Only the latest successful run can be rolled back")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "pangolin.change", "pangolin:"+ch.ConnectionID+":resource:"+strconv.Itoa(ch.ResourceID),
		"Roll back Pangolin change "+ch.Name, changeJob{ChangeID: ch.ID, Version: ch.Version, Rollback: ch.Runs[0].ID})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.change.rollback", ch.ID, "queued")
	platform.JSON(w, 202, j)
}

// live reads a resource's access settings, roles and targets.
func (m *Module) live(ctx context.Context, c *Client, p Profile, resourceID int) (Resource, []int, error) {
	var res Resource
	if err := c.Get(ctx, fmt.Sprintf("/%s/%d", p.Resources(), resourceID), &res); err != nil {
		return res, nil, err
	}
	var targets []Target
	if err := c.list(ctx, fmt.Sprintf("/%s/%d/targets", p.Resources(), resourceID), "targets", "offset", &targets); err != nil {
		return res, nil, err
	}
	res.Targets = targets
	roles, err := m.resourceRoles(ctx, c, p, resourceID)
	return res, roles, err
}

func (m *Module) runChange(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var job changeJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	ch, err := m.change(ctx, job.ChangeID)
	if err != nil {
		return err
	}
	if ch.Version != job.Version {
		return errors.New("The change was edited after this run was queued; review and approve it again")
	}
	c, conn, err := m.Connect(ctx, ch.ConnectionID)
	if err != nil {
		return err
	}
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	if job.Rollback != "" {
		return m.rollback(ctx, c, p, ch, job.Rollback, out)
	}
	switch {
	case ch.Approval != "approved":
		return fmt.Errorf("The change is %s; another administrator must approve it before it runs", ch.Approval)
	case ch.Spec.RequireWindow:
		open, next := maintenance.Open(ch.Spec.Windows, m.now())
		if !open {
			when := "no upcoming window"
			if next != nil {
				when = "next window " + next.Format(time.RFC3339)
			}
			return fmt.Errorf("Outside the change's maintenance windows (%s); nothing was changed", when)
		}
	}
	if id, until, contained := m.containedBy(ctx, ch.ConnectionID, ch.ResourceID); contained {
		return errors.New("The resource is left alone: " + containedMessage(id, until))
	}
	fmt.Fprintf(out, "Approved by %s.\n", ch.ApprovedBy)
	res, roles, err := m.live(ctx, c, p, ch.ResourceID)
	if err != nil {
		return Explain("Reading the resource", err)
	}
	prior := Prior{SSO: res.SSO, BlockAccess: res.BlockAccess, RoleIDs: roles, Enabled: map[int]bool{}, Added: []int{}}
	for _, t := range res.Targets {
		prior.Enabled[t.TargetID] = t.Enabled
	}
	runID := platform.ID()
	report := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		report = append(report, line)
		fmt.Fprintln(out, line)
	}
	save := func(state string) {
		pr, _ := json.Marshal(prior)
		rp, _ := json.Marshal(report)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO pangolin_change_runs(id,change_id,state,prior,report,actor) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET state=EXCLUDED.state,prior=EXCLUDED.prior,report=EXCLUDED.report,finished_at=CASE WHEN EXCLUDED.state='running' THEN NULL ELSE now() END`, runID, ch.ID, state, pr, rp, ch.ApprovedBy)
	}
	save("running")
	note("Recorded the resource's state before the change for rollback.")
	var runErr error
	if ch.Kind == "access" {
		runErr = m.applyAccess(ctx, c, p, ch, note)
	} else {
		runErr = m.applySwitch(ctx, c, p, ch, res, &prior, note)
	}
	if runErr != nil {
		note("Failed: %v", runErr)
		save("failed")
		return runErr
	}
	if ch.Spec.Stateful {
		note("This workload is stateful: a healthy probe does not show its data is consistent. Verify replication or restored data before relying on the switch.")
	}
	save("succeeded")
	return m.sync(ctx, c, conn)
}

func (m *Module) applyAccess(ctx context.Context, c *Client, p Profile, ch Change, note func(string, ...any)) error {
	body := map[string]any{}
	if ch.Spec.SSO != nil {
		body["sso"] = *ch.Spec.SSO
	}
	if ch.Spec.BlockAccess != nil {
		body["blockAccess"] = *ch.Spec.BlockAccess
	}
	if len(body) > 0 {
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d", p.Resources(), ch.ResourceID), body, nil); err != nil {
			return Explain("Changing access", err)
		}
	}
	if ch.Spec.RoleIDs != nil {
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d/roles", p.Resources(), ch.ResourceID), map[string]any{"roleIds": *ch.Spec.RoleIDs}, nil); err != nil {
			return Explain("Changing roles", err)
		}
	}
	res, roles, err := m.live(ctx, c, p, ch.ResourceID)
	if err != nil {
		return err
	}
	switch {
	case ch.Spec.SSO != nil && res.SSO != *ch.Spec.SSO, ch.Spec.BlockAccess != nil && res.BlockAccess != *ch.Spec.BlockAccess:
		return errors.New("Pangolin did not keep the access settings")
	case ch.Spec.RoleIDs != nil && !slices.Equal(roles, sortedCopy(*ch.Spec.RoleIDs)):
		return errors.New("Pangolin did not keep the roles")
	}
	note("Access is now: sign-in %v, blocked %v, roles %v (verified).", res.SSO, res.BlockAccess, roles)
	return nil
}

func sortedCopy(in []int) []int {
	out := append([]int{}, in...)
	slices.Sort(out)
	return out
}

// applySwitch brings new targets in, waits until every one reports
// healthy, and only then takes old ones out. Unknown health is not
// readiness; if they never become healthy, the new targets are removed or
// disabled again and traffic stays where it was.
func (m *Module) applySwitch(ctx context.Context, c *Client, p Profile, ch Change, res Resource, prior *Prior, note func(string, ...any)) error {
	waiting := []int{}
	if a := ch.Spec.Add; a != nil {
		body := map[string]any{"siteId": a.SiteID, "ip": a.IP, "port": a.Port, "enabled": true, "hcEnabled": true}
		if a.Method != "" {
			body["method"] = a.Method
		}
		if a.HealthPath != "" {
			body["hcPath"] = a.HealthPath
		}
		var created struct {
			TargetID int `json:"targetId"`
		}
		if err := c.Do(ctx, "PUT", fmt.Sprintf("/%s/%d/target", p.Resources(), ch.ResourceID), body, &created); err != nil {
			return Explain("Adding the target", err)
		}
		prior.Added = append(prior.Added, created.TargetID)
		waiting = append(waiting, created.TargetID)
		note("Added target %d → %s:%d with a health check.", created.TargetID, a.IP, a.Port)
	}
	for _, id := range ch.Spec.Enable {
		if _, known := prior.Enabled[id]; !known {
			return fmt.Errorf("Target %d is not on this resource", id)
		}
		if err := m.setTarget(ctx, c, p, ch.ResourceID, id, true, true); err != nil {
			return Explain("Enabling the target", err)
		}
		waiting = append(waiting, id)
		note("Enabled target %d.", id)
	}
	limit := time.Duration(ch.Spec.ReadySeconds) * time.Second
	deadline := time.Now().Add(limit)
	health := map[int]string{}
	for {
		var targets []Target
		if err := c.list(ctx, fmt.Sprintf("/%s/%d/targets", p.Resources(), ch.ResourceID), "targets", "offset", &targets); err == nil {
			for _, t := range targets {
				h := "unknown"
				if t.HealthStatus != nil && *t.HealthStatus != "" {
					h = *t.HealthStatus
				}
				health[t.TargetID] = h
			}
		}
		ready := true
		for _, id := range waiting {
			ready = ready && health[id] == "healthy"
		}
		if ready {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			states := []string{}
			for _, id := range waiting {
				states = append(states, fmt.Sprintf("%d %s", id, health[id]))
			}
			note("Not ready after %s (%s); unknown is not healthy. Restoring the previous targets.", limit, strings.Join(states, ", "))
			if err := m.restoreTargets(context.WithoutCancel(ctx), c, p, ch.ResourceID, *prior, note); err != nil {
				return fmt.Errorf("The new targets were not ready, and restoring failed: %w", err)
			}
			return errors.New("The new targets never reported healthy; traffic was not switched")
		}
		select {
		case <-ctx.Done():
		case <-time.After(m.pollEvery()):
		}
	}
	note("Ready: %v report healthy.", waiting)
	for _, id := range ch.Spec.Disable {
		if err := m.setTarget(ctx, c, p, ch.ResourceID, id, false, false); err != nil {
			note("Could not disable target %d: %v. Restoring the previous targets.", id, err)
			if rerr := m.restoreTargets(context.WithoutCancel(ctx), c, p, ch.ResourceID, *prior, note); rerr != nil {
				return fmt.Errorf("Disabling target %d failed, and restoring failed: %w", id, rerr)
			}
			return Explain("Disabling the old target", err)
		}
		note("Disabled target %d.", id)
	}
	return nil
}

// setTarget enables or disables a target. Pangolin's update takes the
// whole target, so it is read first and sent back with the change; a
// target that is gone answers 404.
func (m *Module) setTarget(ctx context.Context, c *Client, p Profile, resourceID, targetID int, enabled, healthCheck bool) error {
	var targets []Target
	if err := c.list(ctx, fmt.Sprintf("/%s/%d/targets", p.Resources(), resourceID), "targets", "offset", &targets); err != nil {
		return err
	}
	for _, t := range targets {
		if t.TargetID != targetID {
			continue
		}
		body := map[string]any{"siteId": t.SiteID, "ip": t.IP, "port": t.Port, "enabled": enabled}
		if t.Method != nil {
			body["method"] = *t.Method
		}
		if healthCheck {
			body["hcEnabled"] = true
		}
		return c.Do(ctx, "POST", fmt.Sprintf("/target/%d", targetID), body, nil)
	}
	return &APIError{Status: 404, Path: fmt.Sprintf("/target/%d", targetID), Message: "Target not found"}
}

func (m *Module) pollEvery() time.Duration {
	if m.Poll > 0 {
		return m.Poll
	}
	return 2 * time.Second
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// restoreTargets returns targets to their recorded state: added ones
// removed, the rest enabled or disabled as they were.
func (m *Module) restoreTargets(ctx context.Context, c *Client, p Profile, resourceID int, prior Prior, note func(string, ...any)) error {
	for _, id := range prior.Added {
		if err := c.Do(ctx, "DELETE", fmt.Sprintf("/target/%d", id), nil, nil); err != nil && !isStatus(err, 404) {
			return err
		}
		note("Removed added target %d.", id)
	}
	ids := make([]int, 0, len(prior.Enabled))
	for id := range prior.Enabled {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := m.setTarget(ctx, c, p, resourceID, id, prior.Enabled[id], false); err != nil && !isStatus(err, 404) {
			return err
		}
	}
	note("Targets restored to their previous state.")
	return nil
}

// rollback restores a run's recorded state.
func (m *Module) rollback(ctx context.Context, c *Client, p Profile, ch Change, runID string, out io.Writer) error {
	var raw []byte
	var rolled *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT prior,rolled_back_at FROM pangolin_change_runs WHERE id::text=$1 AND change_id::text=$2 AND state='succeeded'`, runID, ch.ID).Scan(&raw, &rolled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("That run did not succeed, so there is nothing to roll back")
		}
		return err
	}
	if rolled != nil {
		return errors.New("That run was already rolled back")
	}
	var prior Prior
	_ = json.Unmarshal(raw, &prior)
	note := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	if ch.Kind == "access" {
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d", p.Resources(), ch.ResourceID), map[string]any{"sso": prior.SSO, "blockAccess": prior.BlockAccess}, nil); err != nil {
			return Explain("Restoring access", err)
		}
		roles := prior.RoleIDs
		if roles == nil {
			roles = []int{}
		}
		if err := c.Do(ctx, "POST", fmt.Sprintf("/%s/%d/roles", p.Resources(), ch.ResourceID), map[string]any{"roleIds": roles}, nil); err != nil {
			return Explain("Restoring roles", err)
		}
		note("Access restored: sign-in %v, blocked %v, roles %v.", prior.SSO, prior.BlockAccess, roles)
	} else if err := m.restoreTargets(ctx, c, p, ch.ResourceID, prior, note); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `UPDATE pangolin_change_runs SET rolled_back_at=now() WHERE id::text=$1`, runID)
	return err
}
