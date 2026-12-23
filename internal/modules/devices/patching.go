package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// A patch run updates the devices of some groups, one group after another.
// A group starts when the one before it is done and at least one of its
// devices took the updates; too many failures stop the run. Each device is
// updated by the Hosts module's reviewed package plan, with its backup gate,
// change calendar, restart and verification.

// ApprovalKind is the kind of approvals patch runs open.
const ApprovalKind = "device-patch"

// PatchOptions are what somebody asked for.
type PatchOptions struct {
	// GroupIDs in the order they are updated.
	GroupIDs     []string `json:"groupIds"`
	SecurityOnly bool     `json:"securityOnly"`
	// Restart is never, if-required or always.
	Restart     string `json:"restart"`
	ProcedureID string `json:"procedureId"`
	// AtOnce is how many devices update together; StopAfter how many
	// failures stop the run.
	AtOnce    int `json:"atOnce"`
	StopAfter int `json:"stopAfter"`
	// Days is how long devices that are away may take to come back.
	Days int `json:"days"`
	// Override is why it does not wait for the groups' windows.
	Override string `json:"override"`
}

func (o *PatchOptions) check() error {
	ids := []string{}
	for _, g := range o.GroupIDs {
		if !uuidPattern.MatchString(g) {
			return bad("Choose groups from the list")
		}
		if !slices.Contains(ids, g) {
			ids = append(ids, g)
		}
	}
	o.GroupIDs, o.Override = ids, clean(o.Override, 300)
	if o.Restart == "" {
		o.Restart = "if-required"
	}
	if o.AtOnce == 0 {
		o.AtOnce = 5
	}
	if o.StopAfter == 0 {
		o.StopAfter = 1
	}
	if o.Days == 0 {
		o.Days = 7
	}
	switch {
	case len(ids) == 0 || len(ids) > 50:
		return bad("Choose 1 to 50 groups, in the order they are updated")
	case !slices.Contains([]string{"never", "if-required", "always"}, o.Restart):
		return bad("Restart never, when required or always")
	case o.ProcedureID != "" && !uuidPattern.MatchString(o.ProcedureID):
		return bad("Choose a Procedure from the list")
	case o.AtOnce < 1 || o.AtOnce > 50:
		return bad("Update 1 to 50 devices at once")
	case o.StopAfter < 1 || o.StopAfter > 1000:
		return bad("Stop after 1 to 1,000 failures")
	case o.Days < 1 || o.Days > 30:
		return bad("Wait 1 to 30 days for devices that are away")
	}
	return nil
}

// PatchTarget is one device in a run.
type PatchTarget struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
	GroupID  string `json:"groupId"`
	Group    string `json:"group"`
	Stage    int    `json:"stage"`
	// Status is pending, starting, running, succeeded, failed, skipped or
	// cancelled.
	Status   string `json:"status"`
	Message  string `json:"message"`
	Packages int    `json:"packages"`
	// Updates and Security are what its last check found.
	Updates  *int `json:"updates"`
	Security *int `json:"security"`
	Online   bool `json:"online"`
	// Run is the Hosts module's package run.
	Run       string    `json:"run"`
	ChangedAt time.Time `json:"changedAt"`
}

// PatchStage is a group of a run or preview.
type PatchStage struct {
	GroupID string     `json:"groupId"`
	Name    string     `json:"name"`
	Open    bool       `json:"open"`
	Next    *time.Time `json:"next"`
}

// PatchPreview is what a run would do. Creating one needs its digest, so
// what starts is what was reviewed.
type PatchPreview struct {
	Stages  []PatchStage  `json:"stages"`
	Targets []PatchTarget `json:"targets"`
	Digest  string        `json:"digest"`
	// Approval says a run waits for somebody else to approve it.
	Approval bool `json:"approval"`
}

// PatchRun is a run with its progress.
type PatchRun struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Status      string         `json:"status"`
	Options     PatchOptions   `json:"options"`
	ApprovalID  string         `json:"approvalId"`
	RequestedBy string         `json:"requestedBy"`
	CreatedAt   time.Time      `json:"createdAt"`
	EndsAt      time.Time      `json:"endsAt"`
	FinishedAt  *time.Time     `json:"finishedAt"`
	Message     string         `json:"message"`
	Counts      map[string]int `json:"counts"`
}

// PatchRunDetail is a run with its devices.
type PatchRunDetail struct {
	PatchRun
	Stages  []PatchStage  `json:"stages"`
	Targets []PatchTarget `json:"targets"`
}

// preview lists the devices of the groups in order, each once, with why
// some are left out.
func (m *Module) preview(ctx context.Context, o PatchOptions) (PatchPreview, error) {
	out := PatchPreview{Stages: []PatchStage{}, Targets: []PatchTarget{}}
	groups, err := m.groups(ctx, nil)
	if err != nil {
		return out, err
	}
	byID := map[string]GroupView{}
	for _, g := range groups {
		byID[g.ID] = g
	}
	placed := map[string]bool{}
	for i, id := range o.GroupIDs {
		g, ok := byID[id]
		if !ok {
			return out, bad("One of the groups no longer exists")
		}
		out.Stages = append(out.Stages, PatchStage{GroupID: g.ID, Name: g.Name, Open: g.Open || o.Override != "", Next: g.Next})
		rows, err := m.DB.Query(ctx, `SELECT a.id::text,e.name,a.approved,a.revoked,COALESCE(d.ownership,'company'),COALESCE(h.enabled,false),COALESCE('os-updates'=ANY(a.options),false),
 CASE WHEN c.result IS NOT NULL AND COALESCE(c.result->>'error','')='' THEN jsonb_array_length(COALESCE(NULLIF(c.result->'updates','null'::jsonb),'[]'::jsonb)) END,CASE WHEN COALESCE(c.result->>'error','')='' THEN (c.result->>'security')::integer END
 FROM agents a JOIN environments e ON e.id=a.id LEFT JOIN devices d ON d.environment_id=a.id LEFT JOIN host_management h ON h.environment_id=a.id LEFT JOIN host_update_checks c ON c.environment_id=a.id
 WHERE a.id::text=ANY($1) ORDER BY lower(e.name),a.id`, g.members)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			t := PatchTarget{GroupID: g.ID, Group: g.Name, Stage: i, Status: "pending"}
			var approved, revoked, managed, updates bool
			var ownership string
			if err := rows.Scan(&t.DeviceID, &t.Name, &approved, &revoked, &ownership, &managed, &updates, &t.Updates, &t.Security); err != nil {
				rows.Close()
				return out, err
			}
			if placed[t.DeviceID] {
				continue
			}
			placed[t.DeviceID] = true
			switch {
			case revoked:
				t.Message = "Its agent is revoked"
			case !approved:
				t.Message = "It waits for approval"
			case ownership == "personal":
				t.Message = notPatched
			case !updates:
				t.Message = "Its agent does not allow updates (-os-updates)"
			case !managed:
				t.Message = "Host management is off for it"
			}
			if t.Message != "" {
				t.Status = "skipped"
			}
			out.Targets = append(out.Targets, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	for i := range out.Targets {
		out.Targets[i].Online = m.Online != nil && m.Online(ctx, out.Targets[i].DeviceID)
	}
	type line struct{ ID, Group, Status string }
	lines := []line{}
	for _, t := range out.Targets {
		lines = append(lines, line{t.DeviceID, t.GroupID, t.Status})
	}
	b, _ := json.Marshal([]any{o, lines})
	sum := sha256.Sum256(b)
	out.Digest = hex.EncodeToString(sum[:])
	s, err := m.settings(ctx)
	out.Approval = s.ApprovePatches
	return out, err
}

func (m *Module) previewPatchRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PatchOptions
	if !platform.Decode(w, r, &in) {
		return
	}
	err := in.check()
	var out PatchPreview
	if err == nil {
		out, err = m.preview(r.Context(), in)
	}
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

// PatchRunInput starts a reviewed run.
type PatchRunInput struct {
	Name    string       `json:"name"`
	Options PatchOptions `json:"options"`
	Digest  string       `json:"digest"`
}

func (m *Module) createPatchRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PatchRunInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	in.Name = clean(in.Name, 80)
	err := in.Options.check()
	if err == nil && in.Name == "" {
		err = bad("Name the patch run")
	}
	if err == nil && m.Patch == nil {
		err = clash("Package updates are unavailable")
	}
	var p PatchPreview
	if err == nil {
		p, err = m.preview(ctx, in.Options)
	}
	if err == nil && p.Digest != in.Digest {
		err = clash("The devices changed since you reviewed them. Review them again")
	}
	ready := 0
	for _, t := range p.Targets {
		if t.Status == "pending" {
			ready++
		}
	}
	if err == nil && ready == 0 {
		err = bad("None of the devices can be updated")
	}
	if err == nil && in.Options.ProcedureID != "" {
		var ok bool
		if err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE id=$1::uuid)`, in.Options.ProcedureID).Scan(&ok); err == nil && !ok {
			err = bad("The Procedure no longer exists")
		}
	}
	if err == nil && p.Approval && m.OpenApproval == nil {
		err = clash("Patch runs need an approval, and Approvals are not part of this edition. Turn the approval off in Settings")
	}
	if err != nil {
		answer(w, err)
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id, now, status := platform.ID(), m.now(), "active"
	if p.Approval {
		status = "approval"
	}
	raw, _ := json.Marshal(in.Options)
	err = m.tx(ctx, func(tx pgx.Tx) error {
		// Two runs must not update one device at the same time.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.devices.patch'))`); err != nil {
			return err
		}
		var busy string
		ids := []string{}
		for _, t := range p.Targets {
			if t.Status == "pending" {
				ids = append(ids, t.DeviceID)
			}
		}
		err := tx.QueryRow(ctx, `SELECT t.name FROM device_patch_targets t JOIN device_patch_runs r ON r.id=t.run_id WHERE r.status IN ('approval','active') AND t.status IN ('pending','starting','running') AND t.environment_id::text=ANY($1) ORDER BY t.name LIMIT 1`, ids).Scan(&busy)
		if err == nil {
			return clash("%s is already in a patch run that has not finished", busy)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO device_patch_runs(id,name,status,options,requested_by,requested_by_id,created_at,ends_at) VALUES($1::uuid,$2,$3,$4::jsonb,$5,$6::uuid,$7,$8)`,
			id, in.Name, status, string(raw), u.Username, u.ID, now, now.AddDate(0, 0, in.Options.Days)); err != nil {
			return err
		}
		for i, t := range p.Targets {
			if _, err := tx.Exec(ctx, `INSERT INTO device_patch_targets(run_id,environment_id,name,group_id,stage,position,status,message,changed_at) VALUES($1::uuid,$2::uuid,$3,$4::uuid,$5,$6,$7,$8,$9)`,
				id, t.DeviceID, t.Name, t.GroupID, t.Stage, i, t.Status, t.Message, now); err != nil {
				return err
			}
		}
		return platform.WriteAudit(ctx, tx, platform.Entry(r, "device.patch.request", id, "success", map[string]any{"name": in.Name, "devices": ready, "options": in.Options}))
	})
	if err != nil {
		answer(w, err)
		return
	}
	if p.Approval {
		lines := []string{}
		for i, s := range p.Stages {
			n := 0
			for _, t := range p.Targets {
				if t.Stage == i && t.Status == "pending" {
					n++
				}
			}
			lines = append(lines, fmt.Sprintf("%d. %s: %d devices", i+1, s.Name, n))
		}
		if in.Options.Override != "" {
			lines = append(lines, "Outside the maintenance windows: "+in.Options.Override)
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: id, Key: "run", SourceID: id, SourceName: "Devices",
			Title: fmt.Sprintf("Update %d devices: %s", ready, in.Name), Description: strings.Join(lines, "\n"), RequireAuth: true, DisallowSelf: true, Roles: []string{"admin"}, Timeout: 7 * 24 * time.Hour, StartedBy: u})
		if err != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE device_patch_runs SET status='rejected',finished_at=$2,message=$3 WHERE id=$1::uuid`, id, m.now(), clean(err.Error(), 300))
			answer(w, clash("%s", err))
			return
		}
		if _, err := m.DB.Exec(ctx, `UPDATE device_patch_runs SET approval_id=$2 WHERE id=$1::uuid`, id, a.ID); err != nil {
			answer(w, err)
			return
		}
	}
	r.SetPathValue("id", id)
	m.servePatchRun(w, r)
}

func (m *Module) tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ApprovalResolved starts an approved run, or ends a refused one.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State == "approved" {
		// The wait for devices that are away starts now.
		if _, err := m.DB.Exec(ctx, `UPDATE device_patch_runs SET status='active',ends_at=$2::timestamptz+make_interval(days=>COALESCE((options->>'days')::integer,7)) WHERE id::text=$1 AND status='approval'`, a.RunID, m.now()); err != nil {
			slog.ErrorContext(ctx, "Devices: an approved patch run could not start", "run", a.RunID, "error", err)
		}
		return
	}
	if tag, err := m.DB.Exec(ctx, `UPDATE device_patch_runs SET status='rejected',finished_at=$2,message=$3 WHERE id::text=$1 AND status='approval'`, a.RunID, m.now(), clean(a.Failure(), 300)); err == nil && tag.RowsAffected() == 1 {
		_, _ = m.DB.Exec(ctx, `UPDATE device_patch_targets SET status='cancelled',changed_at=$2 WHERE run_id::text=$1 AND status='pending'`, a.RunID, m.now())
	}
}

const patchColumns = `r.id::text,r.name,r.status,r.options,r.approval_id,r.requested_by,r.created_at,r.ends_at,r.finished_at,r.message`

func scanPatchRun(row pgx.Row) (PatchRun, error) {
	p := PatchRun{Counts: map[string]int{}}
	err := row.Scan(&p.ID, &p.Name, &p.Status, &p.Options, &p.ApprovalID, &p.RequestedBy, &p.CreatedAt, &p.EndsAt, &p.FinishedAt, &p.Message)
	return p, err
}

// servePatchRuns lists the latest runs to administrators.
func (m *Module) servePatchRuns(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+patchColumns+` FROM device_patch_runs r ORDER BY r.created_at DESC LIMIT 100`)
	if err != nil {
		answer(w, err)
		return
	}
	out, at := []PatchRun{}, map[string]int{}
	for rows.Next() {
		p, err := scanPatchRun(rows)
		if err != nil {
			rows.Close()
			answer(w, err)
			return
		}
		at[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		answer(w, err)
		return
	}
	counts, err := m.DB.Query(ctx, `SELECT run_id::text,status,count(*) FROM device_patch_targets GROUP BY 1,2`)
	if err != nil {
		answer(w, err)
		return
	}
	defer counts.Close()
	for counts.Next() {
		var id, status string
		var n int
		if err := counts.Scan(&id, &status, &n); err != nil {
			answer(w, err)
			return
		}
		if i, ok := at[id]; ok {
			out[i].Counts[status] = n
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) targets(ctx context.Context, run string) ([]PatchTarget, error) {
	rows, err := m.DB.Query(ctx, `SELECT t.environment_id::text,t.name,t.group_id::text,COALESCE(g.name,''),t.stage,t.status,t.message,t.packages,
 CASE WHEN COALESCE(c.result->>'error','')='' THEN jsonb_array_length(COALESCE(NULLIF(c.result->'updates','null'::jsonb),'[]'::jsonb)) END,CASE WHEN COALESCE(c.result->>'error','')='' THEN (c.result->>'security')::integer END,
 false,t.package_run,t.changed_at FROM device_patch_targets t LEFT JOIN fleet_groups g ON g.id=t.group_id LEFT JOIN host_update_checks c ON c.environment_id=t.environment_id WHERE t.run_id=$1::uuid ORDER BY t.stage,t.position`, run)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PatchTarget])
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Online = m.Online != nil && m.Online(ctx, out[i].DeviceID)
	}
	return out, nil
}

// stages are a run's groups with their windows now.
func (m *Module) stages(ctx context.Context, o PatchOptions) ([]PatchStage, error) {
	rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.name,COALESCE(s.windows,'[]'::jsonb) FROM fleet_groups g LEFT JOIN device_group_settings s ON s.group_id=g.id WHERE g.id::text=ANY($1)`, o.GroupIDs)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID, Name string
		Windows  []maintenance.Window
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return nil, err
	}
	out := []PatchStage{}
	for _, id := range o.GroupIDs {
		// A group removed since keeps its place, and stays shut.
		s := PatchStage{GroupID: id, Name: "Removed group"}
		for _, g := range list {
			if g.ID == id {
				s.Name = g.Name
				s.Open, s.Next = maintenance.Open(g.Windows, m.now())
				s.Open = s.Open || len(g.Windows) == 0 || o.Override != ""
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func (m *Module) servePatchRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	p, err := scanPatchRun(m.DB.QueryRow(ctx, `SELECT `+patchColumns+` FROM device_patch_runs r WHERE r.id=$1::uuid`, id))
	if err != nil {
		answer(w, err)
		return
	}
	out := PatchRunDetail{PatchRun: p}
	if out.Targets, err = m.targets(ctx, id); err == nil {
		out.Stages, err = m.stages(ctx, p.Options)
	}
	if err != nil {
		answer(w, err)
		return
	}
	for _, t := range out.Targets {
		out.Counts[t.Status]++
	}
	platform.JSON(w, 200, out)
}

func (m *Module) stopPatchRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		answer(w, errGone)
		return
	}
	u := platform.CurrentUser(r)
	if err := m.finish(ctx, id, "stopped", "Stopped by "+u.Username, "Cancelled"); err != nil {
		answer(w, err)
		return
	}
	platform.Audit(m.DB, r, "device.patch.stop", id, "success")
	m.servePatchRun(w, r)
}

// finish ends a run that has not ended and cancels its devices that have
// not started. Updates already running end on their own.
func (m *Module) finish(ctx context.Context, id, status, message, rest string) error {
	return m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE device_patch_runs SET status=$2,finished_at=$3,message=$4 WHERE id=$1::uuid AND status IN ('approval','active')`, id, status, m.now(), clean(message, 300))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return clash("The patch run has already ended")
		}
		_, err = tx.Exec(ctx, `UPDATE device_patch_targets SET status='cancelled',message=$2,changed_at=$3 WHERE run_id=$1::uuid AND status='pending'`, id, rest, m.now())
		return err
	})
}

// next decides what a run does now: which devices start, or how it ended.
// It is the whole safety of a run, so it takes everything it needs and
// changes nothing.
func next(o PatchOptions, targets []PatchTarget, late bool, open, answers func(PatchTarget) bool) (start []string, status, message string) {
	count := map[string]int{}
	for _, t := range targets {
		count[t.Status]++
	}
	working := count["starting"] + count["running"]
	if count["failed"] >= o.StopAfter {
		return nil, "stopped", fmt.Sprintf("Stopped after %d failed", count["failed"])
	}
	if count["pending"] == 0 || late {
		if working > 0 {
			return nil, "", ""
		}
		away := count["pending"]
		switch {
		case count["failed"] > 0:
			return nil, "failed", fmt.Sprintf("%d updated, %d failed", count["succeeded"], count["failed"])
		case count["succeeded"] == 0:
			return nil, "expired", "No device could be updated in time"
		case away > 0:
			return nil, "succeeded", fmt.Sprintf("%d updated, %d did not come back in time", count["succeeded"], away)
		}
		return nil, "succeeded", fmt.Sprintf("%d updated", count["succeeded"])
	}
	slots := o.AtOnce - working
	for stage := range o.GroupIDs {
		good, waits, any := 0, false, false
		for _, t := range targets {
			if t.Stage != stage || t.Status == "skipped" {
				continue
			}
			any = true
			switch t.Status {
			case "succeeded":
				good++
			case "starting", "running":
				waits = true
			case "pending":
				if !answers(t) {
					// Away: it is updated when it comes back, and holds up
					// nobody as long as its group proved the updates.
					continue
				}
				waits = true
				if open(t) && len(start) < slots {
					start = append(start, t.DeviceID)
				}
			}
		}
		if waits || any && good == 0 {
			break
		}
	}
	return start, "", ""
}

// Later is a device that cannot be updated now but may be soon: a change
// freeze, or another update of it.
type Later struct{ Reason string }

func (l *Later) Error() string { return l.Reason }

// advance moves every active run on.
func (m *Module) advance(ctx context.Context) error {
	if m.Patch == nil {
		return nil
	}
	now := m.now()
	// Asked for an approval that never came, or cut off while starting.
	_, _ = m.DB.Exec(ctx, `UPDATE device_patch_targets SET status='failed',message='It was interrupted while starting',changed_at=$1 WHERE status='starting' AND changed_at<$1::timestamptz-interval '30 minutes'`, now)
	_, _ = m.DB.Exec(ctx, `UPDATE device_patch_runs SET status='rejected',finished_at=$1,message='Nobody approved it in time' WHERE status='approval' AND created_at<$1::timestamptz-interval '7 days 1 hour'`, now)
	if err := m.follow(ctx); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT `+patchColumns+` FROM device_patch_runs r WHERE r.status='active' ORDER BY r.created_at`)
	if err != nil {
		return err
	}
	runs := []PatchRun{}
	for rows.Next() {
		p, err := scanPatchRun(rows)
		if err != nil {
			rows.Close()
			return err
		}
		runs = append(runs, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range runs {
		if err := m.advanceRun(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) advanceRun(ctx context.Context, p PatchRun) error {
	targets, err := m.targets(ctx, p.ID)
	if err != nil {
		return err
	}
	stages, err := m.stages(ctx, p.Options)
	if err != nil {
		return err
	}
	late := !m.now().Before(p.EndsAt)
	answers := map[string]bool{}
	for _, t := range targets {
		if t.Status != "pending" || late || !t.Online {
			continue
		}
		if m.Asleep != nil && m.Asleep(ctx, t.DeviceID) {
			if m.Wake != nil {
				_ = m.Wake(ctx, t.DeviceID)
			}
			// It counts as here, so later groups wait for it, but it only
			// starts once awake.
		}
		answers[t.DeviceID] = true
	}
	start, status, message := next(p.Options, targets, late, func(t PatchTarget) bool {
		// One that was put off is tried again after a while.
		return stages[t.Stage].Open && m.reachable(ctx, t.DeviceID) && (t.Message == "" || m.now().Sub(t.ChangedAt) >= retry)
	}, func(t PatchTarget) bool { return answers[t.DeviceID] })
	if status != "" {
		err := m.finish(ctx, p.ID, status, message, map[bool]string{true: "It did not connect in time", false: "Cancelled"}[late])
		if err == nil {
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: p.RequestedBy, Action: "device.patch.finish", Resource: p.ID, Outcome: map[bool]string{true: "success", false: "failed"}[status == "succeeded"], Details: map[string]any{"status": status, "message": message}})
		}
		return err
	}
	if len(start) == 0 {
		return nil
	}
	var u platform.User
	err = m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM device_patch_runs r JOIN users u ON u.id=r.requested_by_id AND u.status='active' AND u.role='admin' WHERE r.id=$1::uuid`, p.ID).Scan(&u.ID, &u.Username, &u.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return m.finish(ctx, p.ID, "stopped", "Whoever asked for it is no longer an active administrator", "Cancelled")
	}
	if err != nil {
		return err
	}
	for _, id := range start {
		select {
		case m.busy <- struct{}{}:
		default:
			return nil
		}
		// Claimed first, so it starts once, and not after a stop.
		tag, err := m.DB.Exec(ctx, `UPDATE device_patch_targets t SET status='starting',message='',changed_at=$3 FROM device_patch_runs r WHERE r.id=t.run_id AND r.status='active' AND t.run_id=$1::uuid AND t.environment_id=$2::uuid AND t.status='pending'`, p.ID, id, m.now())
		if err != nil || tag.RowsAffected() == 0 {
			<-m.busy
			if err != nil {
				return err
			}
			continue
		}
		go func() {
			defer func() { <-m.busy }()
			m.startTarget(ctx, u, p, id)
		}()
	}
	return nil
}

// notPatched is why a personal device is left out.
const notPatched = "Personal devices are not patched from here"

func (m *Module) startTarget(ctx context.Context, u platform.User, p PatchRun, device string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	var personal bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM devices WHERE environment_id=$1::uuid AND ownership='personal')`, device).Scan(&personal); err != nil || personal {
		// It became somebody's own after the review.
		status, message := "skipped", notPatched
		if err != nil {
			status, message = "pending", "Core could not read it"
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE device_patch_targets SET status=$3,message=$4,changed_at=$5 WHERE run_id=$1::uuid AND environment_id=$2::uuid AND status='starting'`, p.ID, device, status, message, m.now())
		return
	}
	s, err := m.Patch(platform.WithChangeOrigin(ctx, platform.OriginAutomation), u, device, PatchAsk{SecurityOnly: p.Options.SecurityOnly, Restart: p.Options.Restart, ProcedureID: p.Options.ProcedureID, Reason: "Patch run " + p.Name})
	status, message := "running", ""
	var later *Later
	switch {
	case errors.As(err, &later):
		status, message = "pending", later.Reason
	case err != nil:
		status, message = "failed", err.Error()
	case s.UpToDate:
		status, message = "succeeded", "Already up to date"
	}
	_, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE device_patch_targets SET status=$3,message=$4,package_run=$5,packages=$6,changed_at=$7 WHERE run_id=$1::uuid AND environment_id=$2::uuid AND status='starting'`, p.ID, device, status, clean(message, 300), s.Run, s.Packages, m.now())
	if err != nil {
		slog.ErrorContext(ctx, "Devices: a patch run could not record a device", "run", p.ID, "device", device, "error", err)
	}
}

// follow records how the updates that run came out, also of runs that were
// stopped since.
func (m *Module) follow(ctx context.Context) error {
	if m.PatchState == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT run_id::text,environment_id::text,package_run FROM device_patch_targets WHERE status='running'`)
	if err != nil {
		return err
	}
	type open struct{ Run, Device, Package string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[open])
	if err != nil {
		return err
	}
	for _, t := range list {
		state, message, err := m.PatchState(ctx, t.Package)
		if errors.Is(err, pgx.ErrNoRows) {
			state, message = "failed", "Its update is gone"
		} else if err != nil {
			return err
		}
		switch state {
		case "succeeded", "failed":
		case "cancelled":
			state, message = "failed", first(message, "Its update was cancelled")
		default:
			continue
		}
		if _, err := m.DB.Exec(ctx, `UPDATE device_patch_targets SET status=$3,message=$4,changed_at=$5 WHERE run_id=$1::uuid AND environment_id=$2::uuid AND status='running'`, t.Run, t.Device, state, clean(message, 300), m.now()); err != nil {
			return err
		}
		// What it has installed changed: read it again.
		_, _ = m.DB.Exec(ctx, `UPDATE devices SET wanted_at=$2,tried_at=NULL WHERE environment_id=$1::uuid`, t.Device, m.now())
	}
	return nil
}
