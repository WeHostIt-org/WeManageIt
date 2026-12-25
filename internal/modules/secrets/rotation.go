package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
)

// rotationSchema is phase SM2. A run keeps the old and the new value, sealed
// for that run, only until it ends.
const rotationSchema = `
CREATE TABLE secret_rotation_policies(
 secret_id uuid PRIMARY KEY REFERENCES secret_inventory(id) ON DELETE CASCADE,
 enabled boolean NOT NULL DEFAULT false, every_days integer NOT NULL DEFAULT 90, rotator text NOT NULL, config jsonb NOT NULL DEFAULT '{}',
 approval boolean NOT NULL DEFAULT true, grace_minutes integer NOT NULL DEFAULT 0, batch integer NOT NULL DEFAULT 1, pause_seconds integer NOT NULL DEFAULT 10,
 on_offboarding boolean NOT NULL DEFAULT false, owner_user text NOT NULL DEFAULT '',
 next_at timestamptz, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL, updated_by_name text NOT NULL);
CREATE TABLE secret_rotation_runs(
 id uuid PRIMARY KEY, secret_id uuid NOT NULL REFERENCES secret_inventory(id) ON DELETE CASCADE,
 trigger text NOT NULL CHECK(trigger IN ('manual','scheduled','incident','offboarding')),
 state text NOT NULL CHECK(state IN ('awaiting_approval','running','grace','succeeded','failed','rolled_back','stuck','closed','cancelled')),
 reason text NOT NULL DEFAULT '', requested_by text NOT NULL DEFAULT '', approver text NOT NULL DEFAULT '', job_id text NOT NULL DEFAULT '',
 rotator text NOT NULL, config jsonb NOT NULL DEFAULT '{}', grace_minutes integer NOT NULL DEFAULT 0, batch integer NOT NULL DEFAULT 1, pause_seconds integer NOT NULL DEFAULT 0,
 changed boolean NOT NULL DEFAULT false, new_value text NOT NULL DEFAULT '', old_value text NOT NULL DEFAULT '',
 message text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz, grace_until timestamptz, finished_at timestamptz);
CREATE UNIQUE INDEX secret_rotation_active ON secret_rotation_runs(secret_id) WHERE state IN ('awaiting_approval','running','grace','stuck');
CREATE INDEX secret_rotation_runs_recent ON secret_rotation_runs(created_at DESC);
CREATE TABLE secret_rotation_steps(
 run_id uuid NOT NULL REFERENCES secret_rotation_runs(id) ON DELETE CASCADE, seq integer NOT NULL, name text NOT NULL, target text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('running','done','failed','skipped')), message text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz, PRIMARY KEY(run_id,seq));
INSERT INTO module_migrations VALUES('secrets',2);`

// JobKind is a rotation's execution. RotationLimit bounds one.
const (
	JobKind       = "secret.rotate"
	RotationLimit = 4 * time.Hour
	sealPurpose   = "secrets.rotation"
	rollbackLimit = 30 * time.Minute
	approvalWait  = 7 * 24 * time.Hour
)

// Policy is how one secret is rotated.
type Policy struct {
	// Enabled rotates it every EveryDays days; without it the policy only
	// says how a rotation someone starts is done.
	Enabled   bool   `json:"enabled"`
	EveryDays int    `json:"everyDays"`
	Rotator   string `json:"rotator"`
	// Field is the one field of a Credential this rotates.
	Field  string            `json:"field"`
	Config map[string]string `json:"config"`
	// Approval makes rotations nobody started wait for an administrator.
	Approval bool `json:"approval"`
	// GraceMinutes is how long the old value is kept, and with a rotator
	// that overlaps still works, after the consumers use the new one.
	GraceMinutes int `json:"graceMinutes"`
	// Batch consumers are deployed again at a time, PauseSeconds apart.
	Batch        int `json:"batch"`
	PauseSeconds int `json:"pauseSeconds"`
	// OnOffboarding rotates it when its owner's account stops being active.
	OnOffboarding bool       `json:"onOffboarding"`
	NextAt        *time.Time `json:"nextAt"`
	Version       int        `json:"version"`
	UpdatedBy     string     `json:"updatedBy"`
}

func (p Policy) validate() error {
	switch {
	case p.EveryDays < 1 || p.EveryDays > 3650:
		return errors.New("Rotate every 1 to 3,650 days")
	case p.GraceMinutes < 0 || p.GraceMinutes > 7*24*60:
		return errors.New("The grace period is at most 10,080 minutes (7 days)")
	case p.Batch < 1 || p.Batch > 50 || p.PauseSeconds < 0 || p.PauseSeconds > 600:
		return errors.New("Deploy 1 to 50 consumers at a time, at most 600 seconds apart")
	}
	return nil
}

// Step is one line of a run's history. It never holds a value.
type Step struct {
	Name       string     `json:"name"`
	Target     string     `json:"target"`
	State      string     `json:"state"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// Run is one rotation.
type Run struct {
	ID          string     `json:"id"`
	SecretID    string     `json:"secretId"`
	SecretName  string     `json:"secretName"`
	Trigger     string     `json:"trigger"`
	State       string     `json:"state"`
	Reason      string     `json:"reason"`
	RequestedBy string     `json:"requestedBy"`
	Approver    string     `json:"approver"`
	JobID       string     `json:"jobId"`
	Rotator     string     `json:"rotator"`
	Source      string     `json:"source"`
	Field       string     `json:"field"`
	Message     string     `json:"message"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt"`
	GraceUntil  *time.Time `json:"graceUntil"`
	FinishedAt  *time.Time `json:"finishedAt"`
	// KeepsValues: Core still holds the two sealed values, so a stuck one
	// can be finished or undone.
	KeepsValues bool   `json:"keepsValues"`
	Steps       []Step `json:"steps,omitempty"`

	config                  map[string]string
	grace, batch, pause     int
	changed                 bool
	ref, newValue, oldValue string
}

const runColumns = `r.id::text,r.secret_id::text,s.name,s.source,s.ref,r.field,r.trigger,r.state,r.reason,r.requested_by,r.approver,r.job_id,r.rotator,r.config,r.grace_minutes,r.batch,r.pause_seconds,
 r.changed,r.new_value,r.old_value,r.message,r.created_at,r.started_at,r.grace_until,r.finished_at`

func scanRun(row pgx.Row, more ...any) (Run, error) {
	var r Run
	err := row.Scan(append([]any{&r.ID, &r.SecretID, &r.SecretName, &r.Source, &r.ref, &r.Field, &r.Trigger, &r.State, &r.Reason, &r.RequestedBy, &r.Approver, &r.JobID, &r.Rotator, &r.config, &r.grace, &r.batch, &r.pause,
		&r.changed, &r.newValue, &r.oldValue, &r.Message, &r.CreatedAt, &r.StartedAt, &r.GraceUntil, &r.FinishedAt}, more...)...)
	r.KeepsValues = r.newValue != "" || r.oldValue != ""
	return r, err
}

func (m *Module) run(ctx context.Context, id string) (Run, error) {
	return scanRun(m.DB.QueryRow(ctx, `SELECT `+runColumns+` FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id WHERE r.id::text=$1`, id))
}

func (m *Module) runs(ctx context.Context, secret string, limit int) ([]Run, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+` FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id WHERE $1='' OR r.secret_id::text=$1 ORDER BY r.created_at DESC,r.id LIMIT $2`, secret, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) steps(ctx context.Context, run string) ([]Step, error) {
	rows, err := m.DB.Query(ctx, `SELECT name,target,state,message,started_at,finished_at FROM secret_rotation_steps WHERE run_id::text=$1 ORDER BY seq`, run)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Step, error) {
		var s Step
		err := row.Scan(&s.Name, &s.Target, &s.State, &s.Message, &s.StartedAt, &s.FinishedAt)
		return s, err
	})
}

func (m *Module) policy(ctx context.Context, q querier, secret string) (*Policy, error) {
	var p Policy
	err := q.QueryRow(ctx, `SELECT enabled,every_days,rotator,field,config,approval,grace_minutes,batch,pause_seconds,on_offboarding,next_at,version,updated_by_name FROM secret_rotation_policies WHERE secret_id::text=$1`, secret).
		Scan(&p.Enabled, &p.EveryDays, &p.Rotator, &p.Field, &p.Config, &p.Approval, &p.GraceMinutes, &p.Batch, &p.PauseSeconds, &p.OnOffboarding, &p.NextAt, &p.Version, &p.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &p, err
}

var (
	errActive  = errors.New("A rotation of this secret is not finished yet")
	errGone    = errors.New("Core does not keep this secret where it can rotate it")
	errChanged = errors.New("The secret changed while it was being rotated")
)

// startInput starts one rotation. waits opens an approval first.
type startInput struct {
	trigger, reason, value string
	user                   platform.User
	waits, self            bool
	record                 func(tx pgx.Tx) error
}

// rotating says whether a secret has a rotation that is not settled.
func (m *Module) rotating(ctx context.Context, q querier, id string) (yes bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM secret_rotation_runs WHERE secret_id::text=$1 AND state IN ('awaiting_approval','running','grace','stuck'))`, id).Scan(&yes)
	return yes, err
}

// start records a run and queues it, or opens its approval. The unique
// index lets one run per secret be active.
func (m *Module) start(ctx context.Context, x Secret, p Policy, in startInput) (Run, error) {
	r, ok := m.rotator(ctx, p.Rotator)
	if !ok {
		return Run{}, errors.New("This way to rotate is not available")
	}
	switch {
	case !x.CanRotate:
		return Run{}, errGone
	case r.Info().Supplied && in.value == "":
		return Run{}, errors.New("Give the new value")
	case !r.Info().Supplied && in.value != "":
		return Run{}, errors.New("This rotation makes the new value itself")
	}
	config := map[string]string{}
	for k, v := range p.Config {
		config[k] = v
	}
	if pin := r.Info().pin; pin != "" {
		config[pinKey] = pin
	}
	id, state, sealed := platform.ID(), "running", ""
	if in.waits {
		state = "awaiting_approval"
	}
	if in.value != "" {
		sealed = m.Vault.SealFor(sealPurpose, id, in.value)
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO secret_rotation_runs(id,secret_id,trigger,state,reason,requested_by,rotator,config,grace_minutes,batch,pause_seconds,new_value,field)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT DO NOTHING`, id, x.ID, in.trigger, state, in.reason, in.user.Username, p.Rotator, config, p.GraceMinutes, p.Batch, p.PauseSeconds, sealed, p.Field)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errActive
		}
		if in.record != nil {
			if err = in.record(tx); err != nil {
				return err
			}
		}
		if in.waits {
			return nil
		}
		return m.enqueue(ctx, tx, Run{ID: id, SecretID: x.ID, SecretName: x.Name, Source: x.Source, Field: p.Field, Trigger: in.trigger}, "rotate", in.user)
	})
	if err != nil {
		return Run{}, err
	}
	if in.waits {
		q := approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: id, Key: "rotation", SourceID: x.ID, SourceName: x.Name, Title: "Rotate the secret " + x.Name,
			Description: m.describe(ctx, x, p, r, in), RequireAuth: true, Roles: []string{"admin"}, Timeout: approvalWait, StepUp: true}
		if in.self {
			q.DisallowSelf, q.StartedBy = true, in.user
		}
		if _, err = m.ApprovalOpen(ctx, q); err != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE secret_rotation_runs SET state='cancelled',new_value='',finished_at=now(),message='The approval could not be opened' WHERE id::text=$1`, id)
			return Run{}, errors.New("Could not ask for approval")
		}
	}
	return m.run(ctx, id)
}

func (m *Module) describe(ctx context.Context, x Secret, p Policy, r Rotator, in startInput) string {
	out := map[string]string{"scheduled": "Its rotation is due.", "offboarding": "Its owner's account is no longer active.", "incident": "Rotation after an incident.", "manual": "Asked for by " + in.user.Username + "."}[in.trigger]
	// Where the value goes decides who can read it, so the approver sees it.
	if p.Field != "" {
		out += " Its field " + p.Field + "."
	}
	out += " " + r.Info().Label
	for i, f := range r.Info().Fields {
		if v := p.Config[f.Key]; v != "" {
			out += map[bool]string{true: ": ", false: ", "}[i == 0] + f.Label + " " + v
		}
	}
	out += "."
	if to := r.Info().SentTo; len(to) > 0 {
		out += " The value is sent to " + strings.Join(to, ", ") + "."
	}
	if usages, err := m.usagesOf(ctx, m.DB, x.ID); err == nil {
		n := 0
		for _, u := range usages {
			if u.Redeploy {
				n++
			}
		}
		out += fmt.Sprintf(" %d uses, of which %d are deployed again.", len(usages), n)
	}
	if in.reason != "" {
		out += "\n\nReason: " + in.reason
	}
	return out
}

type rotationJob struct {
	RunID  string `json:"runId"`
	Action string `json:"action"` // rotate, rollback or revoke
}

// Change is a rotation as the Change Calendar judges it.
type Change struct {
	Resource, Label string
	// Servers are those whose Stacks and containers are deployed again.
	Servers []string
	Actor   platform.User
	// Automatic: nobody asked for it just now.
	Automatic bool
}

// enqueue queues a run's execution. Freeze windows can refuse a rotation,
// but not settling one that already changed something.
func (m *Module) enqueue(ctx context.Context, tx pgx.Tx, r Run, action string, u platform.User) error {
	var record func(job string) error
	if m.Frozen != nil && action == "rotate" {
		usages, err := m.usagesOf(ctx, tx, r.SecretID)
		if err != nil {
			return err
		}
		servers := []string{}
		for _, x := range usages {
			if x.Redeploy && x.ServerID != "" && !slices.Contains(servers, x.ServerID) {
				servers = append(servers, x.ServerID)
			}
		}
		if record, err = m.Frozen(ctx, tx, Change{Resource: "secret/" + r.SecretID, Label: "Rotate " + r.SecretName, Servers: servers, Actor: u, Automatic: r.Trigger == "scheduled" || r.Trigger == "offboarding"}); err != nil {
			return err
		}
	}
	j, err := m.Jobs.EnqueueTx(platform.WithChangeChecked(ctx), tx, u, JobKind, "secret/"+r.SecretID, r.SecretName, rotationJob{r.ID, action})
	if err != nil {
		return err
	}
	if record != nil {
		if err = record(j.ID); err != nil {
			return err
		}
	}
	if plugin, _, ok := pluginkit.ParseNotifyKind(r.Rotator); ok {
		// An update of the plugin that has begun ends first; a later one
		// sees this run (PluginBusy).
		if _, err = tx.Exec(ctx, `SELECT 1 FROM plugins WHERE id=$1 FOR SHARE`, plugin); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE secret_rotation_runs SET job_id=$2,state='running' WHERE id::text=$1`, r.ID, j.ID)
	return err
}

// PluginBusy refuses to replace or remove a plugin while a rotation with it
// is under way: its steps belong to one version.
func (m *Module) PluginBusy(ctx context.Context, tx pgx.Tx, plugin string) error {
	var name string
	err := tx.QueryRow(tenant.AsPlatform(ctx), `SELECT i.name FROM secret_rotation_runs r JOIN secret_inventory i ON i.id=r.secret_id WHERE r.state IN ('running','grace','stuck') AND starts_with(r.rotator,$1) ORDER BY r.created_at LIMIT 1`, pluginkit.NotifyKind(plugin, "")).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errors.New("Could not check the rotations with this plugin")
	}
	return errors.New("The plugin is rotating the secret " + name + ". Wait until that rotation has ended, or settle it under Secrets, Rotations")
}

// rotationAnswered continues a run whose approval was answered.
func (m *Module) rotationAnswered(ctx context.Context, a approvals.Approval) {
	r, err := m.run(ctx, a.RunID)
	if err != nil || r.State != "awaiting_approval" {
		return
	}
	stop := func(state, message string) {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_rotation_runs SET state=$2,message=$3,approver=$4,new_value='',finished_at=now() WHERE id::text=$1 AND state='awaiting_approval'`, r.ID, state, message, a.Responder)
	}
	if a.State != "approved" || a.ResponderID == "" {
		stop("cancelled", map[string]string{"rejected": "Rejected", "expired": "Nobody answered in time"}[a.State])
		return
	}
	u, err := m.activeAdmin(ctx, a.ResponderID)
	if err == nil {
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE secret_rotation_runs SET state='running',approver=$2 WHERE id::text=$1 AND state='awaiting_approval'`, r.ID, a.Responder)
			if err != nil || tag.RowsAffected() != 1 {
				return errors.Join(err, pgx.ErrNoRows)
			}
			return m.enqueue(ctx, tx, r, "rotate", u)
		})
	}
	if err != nil {
		stop("failed", "Approved, but it could not start: "+err.Error())
		m.alert(ctx, r, "warning", "could not start", "Nothing was changed. "+err.Error())
	}
}

func (m *Module) activeAdmin(ctx context.Context, id string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND role='admin'`, id).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("whoever is responsible is no longer an active administrator")
	}
	return u, nil
}

func (m *Module) alert(ctx context.Context, r Run, level, what, message string) {
	if m.Raise != nil {
		_ = m.Raise(ctx, rotationAlert(r, level, what, message))
	}
}

func rotationAlert(r Run, level, what, message string) alerts.Event {
	return alerts.Event{Key: alerts.SecretRotation + ":" + r.SecretID, Type: alerts.SecretRotation, Level: level, ResourceKind: "secret", ResourceID: r.SecretID, ResourceName: r.SecretName,
		Title: "Rotation of " + r.SecretName + " " + what, Message: message}
}

// ---- the execution -------------------------------------------------------

// rotation is one run being worked on.
type rotation struct {
	*Module
	r      Run
	how    Rotator
	target Target
	out    io.Writer
	seq    int
	// done are the consumers that were deployed with the new value.
	done []Usage
	// saved: where Core keeps it got the new value in this execution.
	// whole: a rollback in an execution of its own, where any consumer may
	// have the new value.
	saved, whole bool
}

// step records and runs one step.
func (x *rotation) step(ctx context.Context, name, target string, f func() error) error {
	x.seq++
	label := name
	if target != "" {
		label += ": " + target
	}
	fmt.Fprintln(x.out, label)
	keep := context.WithoutCancel(ctx)
	if _, err := x.DB.Exec(keep, `INSERT INTO secret_rotation_steps(run_id,seq,name,target,state) VALUES($1::uuid,$2,$3,$4,'running')`, x.r.ID, x.seq, name, target); err != nil {
		return errors.New("the step could not be recorded")
	}
	err := ctx.Err()
	if err == nil {
		err = f()
	}
	state, message := "done", ""
	if errors.Is(err, errSkipped) {
		state, message, err = "skipped", "Not running", nil
	}
	if err != nil {
		state, message = "failed", x.safe(err)
		fmt.Fprintln(x.out, "  failed: "+message)
	}
	_, _ = x.DB.Exec(keep, `UPDATE secret_rotation_steps SET state=$3,message=$4,finished_at=now() WHERE run_id::text=$1 AND seq=$2`, x.r.ID, x.seq, state, message)
	return err
}

// safe is an error's text without either value, however it got there.
func (x *rotation) safe(err error) string {
	text := platform.HideSecrets(err.Error(), x.target.New, x.target.Old, passwordOf(x.target.New), passwordOf(x.target.Old))
	if len(text) > 500 {
		text = text[:500]
	}
	return text
}

var errSkipped = errors.New("skipped")

// finish ends a run and erases both values.
func (x *rotation) finish(ctx context.Context, state, message string) {
	ctx = context.WithoutCancel(ctx)
	_, _ = x.DB.Exec(ctx, `UPDATE secret_rotation_runs SET state=$2,message=$3,new_value='',old_value='',finished_at=now(),grace_until=NULL WHERE id::text=$1`, x.r.ID, state, message)
	outcome := "success"
	if state != "succeeded" {
		outcome = "failure"
	}
	x.audit(ctx, outcome, state, message)
	switch state {
	case "succeeded":
		if x.Resolve != nil {
			_ = x.Resolve(ctx, alerts.SecretRotation+":"+x.r.SecretID, "The secret was rotated")
		}
	case "rolled_back":
		x.alert(ctx, x.r, "warning", "was rolled back", "The old value is in use again. "+message)
	case "failed":
		x.alert(ctx, x.r, "warning", "failed", "Nothing was changed. "+message)
	}
}

func (x *rotation) audit(ctx context.Context, outcome, state, message string) {
	actor := x.r.RequestedBy
	if actor == "" {
		actor = "system"
	}
	_ = platform.WriteAudit(ctx, x.DB, platform.AuditEntry{Actor: actor, Action: "secret.rotate", Resource: x.r.Source + "/" + x.r.SecretName, Outcome: outcome, Category: "change",
		Details: map[string]any{"run": x.r.ID, "trigger": x.r.Trigger, "rotator": x.r.Rotator, "field": x.r.Field, "state": state, "message": message, "approver": x.r.Approver}})
}

// stuck keeps both values, so that a person can finish or undo it.
func (x *rotation) stuck(ctx context.Context, message string) error {
	ctx = context.WithoutCancel(ctx)
	_, _ = x.DB.Exec(ctx, `UPDATE secret_rotation_runs SET state='stuck',message=$2,stuck_at=$3,reminded_at=$3 WHERE id::text=$1`, x.r.ID, message, x.now())
	x.audit(ctx, "failure", "stuck", message)
	x.alert(ctx, x.r, "critical", "is stuck", message+" Open the secret and follow the runbook in Secrets.")
	return errors.New(message)
}

// HandleJob runs a rotation or its rollback (register it as JobKind).
func (m *Module) HandleJob(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	ctx = tenant.AsPlatform(ctx)
	var in rotationJob
	if err := json.Unmarshal(raw, &in); err != nil {
		return errors.New("invalid rotation")
	}
	r, err := m.run(ctx, in.RunID)
	if err != nil || r.State != "running" {
		return errors.New("This rotation is not waiting to run")
	}
	x := &rotation{Module: m, r: r, out: out}
	if err = m.DB.QueryRow(ctx, `SELECT COALESCE(max(seq),0) FROM secret_rotation_steps WHERE run_id::text=$1`, r.ID).Scan(&x.seq); err != nil {
		return errors.New("the rotation could not be read")
	}
	var ok bool
	if x.how, ok = m.rotator(ctx, r.Rotator); !ok {
		x.finish(ctx, "failed", "This way to rotate is not available any more")
		return errors.New("This way to rotate is not available any more")
	}
	job := jobs.Current(ctx)
	x.target = Target{Config: r.config, Connect: func(ctx context.Context, credential, dialect string) (string, error) {
		if m.Connect == nil {
			return "", errors.New("Credentials are unavailable")
		}
		return m.Connect(ctx, job, credential, dialect)
	}, SignIn: m.signIn(job)}
	open := func(sealed string) (v string) {
		if sealed != "" && err == nil {
			v, err = m.Vault.OpenBound(sealPurpose, r.ID, sealed)
		}
		return v
	}
	x.target.New, x.target.Old = open(r.newValue), open(r.oldValue)
	if err != nil {
		if r.changed {
			return x.stuck(ctx, "The values of this rotation could not be decrypted.")
		}
		x.finish(ctx, "failed", "The new value could not be decrypted")
		return errors.New("the new value could not be decrypted")
	}
	switch in.Action {
	case "rollback":
		x.hide(ctx, job)
		x.whole = true
		return x.rollback(ctx, "Rolled back on request.")
	case "revoke":
		x.hide(ctx, job)
		return x.revoke(ctx)
	}
	return x.rotate(ctx, job)
}

// signIn opens HTTP API Credentials for an execution.
func (m *Module) signIn(job string) func(ctx context.Context, credential string) (string, string, error) {
	return func(ctx context.Context, credential string) (string, string, error) {
		if m.SignIn == nil {
			return "", "", errors.New("Credentials are unavailable")
		}
		return m.SignIn(ctx, job, credential)
	}
}

func (x *rotation) hide(ctx context.Context, job string) {
	forms := []string{}
	for _, v := range []string{x.target.New, x.target.Old, passwordOf(x.target.New), passwordOf(x.target.Old)} {
		forms = append(forms, platform.SecretForms(v)...)
	}
	x.Jobs.Mask(ctx, job, forms...)
}

// rotate is the safe sequence: check, create, apply, verify, update,
// deploy consumers a few at a time, verify again, then the grace period.
// Before "changed" is set nothing outside this run was touched.
func (x *rotation) rotate(ctx context.Context, job string) error {
	var impact Impact
	err := x.step(ctx, "Check what uses it", "", func() (err error) {
		if impact, err = x.Impact(ctx, x.r.SecretID); err == nil && !impact.Fresh {
			err = errors.New("the scan did not finish, so what uses it is not known for certain")
		}
		// Found out now rather than halfway: a Stack that changed since
		// somebody agreed to it does not get the new value.
		// It is asked in the name of who wanted the rotation, not of who
		// approved it, so that the first cannot answer.
		asking := ctx
		// A schedule was wanted by whoever saved the policy.
		if err == nil && x.MayDeploy != nil {
			var by platform.User
			s, failed := x.settings(ctx, x.DB)
			if x.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE username=COALESCE(NULLIF($1,''),(SELECT updated_by_name FROM secret_rotation_policies WHERE secret_id::text=$2))`, x.r.RequestedBy, x.r.SecretID).Scan(&by.ID, &by.Username, &by.Role) == nil {
				asking = platform.WithUser(ctx, by)
			} else if failed != nil || strictness(s) != 0 {
				err = errors.New("whoever asked for this rotation has no account any more, so nobody can be asked for them. Save the rotation policy again, or start it yourself")
			}
		}
		for i := 0; err == nil && x.MayDeploy != nil && i < len(impact.Usages); i++ {
			if u := impact.Usages[i]; u.Redeploy {
				if err = x.MayDeploy(asking, u); err != nil {
					err = fmt.Errorf("%s cannot be deployed again: %w", u.Name, err)
				}
			}
		}
		return err
	})
	if err == nil {
		err = x.step(ctx, "Check the current value", "", func() (err error) {
			if x.target.Old, err = x.stored(ctx); err != nil {
				return err
			}
			x.hide(ctx, job)
			return x.how.Current(ctx, x.target)
		})
	}
	if err == nil {
		err = x.step(ctx, "Create the new value", "", func() (err error) {
			if x.target.New == "" {
				if at, ok := x.how.(creator); ok {
					if err = x.created(ctx, at); err != nil {
						return err
					}
				} else if x.target.New, err = x.how.Generate(x.r.config, x.target.Old); err != nil {
					return err
				}
			}
			if x.target.New == x.target.Old {
				return errors.New("the new value is the same as the old one")
			}
			x.hide(ctx, job)
			_, err = x.DB.Exec(ctx, `UPDATE secret_rotation_runs SET started_at=now(),changed=true,new_value=$2,old_value=$3 WHERE id::text=$1`, x.r.ID,
				x.Vault.SealFor(sealPurpose, x.r.ID, x.target.New), x.Vault.SealFor(sealPurpose, x.r.ID, x.target.Old))
			return err
		})
	}
	if err != nil && x.r.changed {
		reason := x.safe(err) + ". Its source may have made a new value that nothing uses: look there and end it"
		x.finish(ctx, "rolled_back", "It failed: "+reason+".")
		return errors.New(reason)
	}
	if err != nil {
		x.finish(ctx, "failed", x.safe(err))
		return errors.New(x.safe(err))
	}
	err = x.step(ctx, "Apply it at its source", x.how.Info().Label, func() error { return x.how.Apply(ctx, x.target) })
	if err == nil {
		err = x.step(ctx, "Verify the new value", "", func() error { return x.how.Verify(ctx, x.target) })
	}
	if err == nil {
		err = x.step(ctx, "Update "+x.r.home(), x.r.place(), func() error {
			err := x.save(ctx, x.target.New, x.target.Old)
			x.saved = err == nil
			return err
		})
	}
	if err == nil {
		err = x.deploy(ctx, impact.Usages)
	}
	if err == nil {
		err = x.step(ctx, "Verify again", "", func() error { return x.how.Verify(ctx, x.target) })
	}
	if err != nil {
		reason := x.safe(err)
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackLimit)
		defer cancel()
		if failed := x.rollback(undo, "It failed: "+reason+"."); failed != nil {
			return failed
		}
		return errors.New("rolled back: " + reason)
	}
	if x.r.grace > 0 {
		if _, err = x.DB.Exec(ctx, `UPDATE secret_rotation_runs SET state='grace',grace_until=$2,message='' WHERE id::text=$1`, x.r.ID, x.now().Add(time.Duration(x.r.grace)*time.Minute)); err == nil {
			fmt.Fprintf(x.out, "The old value is kept for %d minutes\n", x.r.grace)
			x.audit(ctx, "success", "grace", "")
			return nil
		}
	}
	return x.revoke(ctx)
}

// created lets the source make the new value. That this began is noted
// first, so that an interruption leaves a run a person looks at.
func (x *rotation) created(ctx context.Context, at creator) error {
	if _, err := x.DB.Exec(ctx, `UPDATE secret_rotation_runs SET started_at=now(),changed=true,old_value=$2 WHERE id::text=$1`, x.r.ID, x.Vault.SealFor(sealPurpose, x.r.ID, x.target.Old)); err != nil {
		return errors.New("the rotation could not be recorded")
	}
	x.r.changed = true
	value, err := at.Create(ctx, x.target)
	if err != nil {
		return err
	}
	x.target.New = value
	// Kept whatever happens next: without it nobody could end it.
	_, err = x.DB.Exec(context.WithoutCancel(ctx), `UPDATE secret_rotation_runs SET new_value=$2 WHERE id::text=$1`, x.r.ID, x.Vault.SealFor(sealPurpose, x.r.ID, value))
	return err
}

// revoke ends a rotation that worked. The new value is in use either way,
// so a failure here needs a person rather than a rollback.
func (x *rotation) revoke(ctx context.Context) error {
	if err := x.step(ctx, "Revoke the old value", "", func() error { return x.how.Revoke(ctx, x.target) }); err != nil {
		return x.stuck(ctx, "The new value works, but the old one could not be revoked: "+x.safe(err)+".")
	}
	x.finish(ctx, "succeeded", "")
	return nil
}

// deploy gives the consumers that hold a copy the value now in Shared
// Configuration, a batch at a time. The first that fails stops it.
func (x *rotation) deploy(ctx context.Context, usages []Usage) error {
	n, files := 0, false
	for _, u := range usages {
		if u.Kind == "config_file" && !files {
			// One round reaches every Server; one that is offline gets the
			// files when it is back.
			files = true
			x.done = append(x.done, u)
			if err := x.step(ctx, "Deliver config files", "", func() error { return x.SyncFiles(ctx) }); err != nil {
				return err
			}
		}
		if !u.Redeploy {
			continue
		}
		if n > 0 && n%x.r.batch == 0 && x.r.pause > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(x.r.pause) * time.Second):
			}
		}
		n++
		name := u.Name
		if u.Server != "" {
			name += " on " + u.Server
		}
		started := false
		err := x.step(ctx, "Deploy again", name, func() error {
			if x.Redeploy == nil {
				return errors.New("deploying again is unavailable")
			}
			ran, err := x.Redeploy(ctx, u, x.out)
			started = ran
			if err == nil && !ran {
				return errSkipped
			}
			return err
		})
		if started {
			x.done = append(x.done, u)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// rollback puts the old value back everywhere: at its source, where Core
// keeps it and in the consumers that already had the new one. Where
// both values work, the source comes last, so that no consumer is left with
// a value that stopped working.
func (x *rotation) rollback(ctx context.Context, why string) error {
	source := func() error {
		if err := x.step(ctx, "Restore the old value at its source", "", func() error { return x.how.Revert(ctx, x.target) }); err != nil {
			return x.stuck(ctx, why+" The old value could not be restored at its source: "+x.safe(err)+".")
		}
		return nil
	}
	overlap := x.how.Info().Overlap
	if !overlap {
		if err := source(); err != nil {
			return err
		}
	}
	if x.saved || x.whole {
		if err := x.step(ctx, "Restore "+x.r.home(), x.r.place(), func() error {
			current, err := x.stored(ctx)
			if err != nil {
				return err
			}
			switch current {
			case x.target.Old:
				return nil
			case x.target.New:
				return x.save(ctx, x.target.Old, x.target.New)
			}
			return errors.New("someone else changed the value in the meantime")
		}); err != nil {
			return x.stuck(ctx, why+" "+x.safe(err)+".")
		}
		again := x.done
		if x.whole {
			var err error
			if again, err = x.usagesOf(ctx, x.DB, x.r.SecretID); err != nil {
				return x.stuck(ctx, why+" The old value is back, but its consumers could not be read.")
			}
		}
		x.done = nil
		if err := x.deploy(ctx, again); err != nil {
			return x.stuck(ctx, why+" The old value is back, but a consumer could not be deployed with it: "+x.safe(err)+".")
		}
	}
	if overlap {
		if err := source(); err != nil {
			return err
		}
	}
	x.finish(ctx, "rolled_back", why)
	return nil
}

// ---- the clock -----------------------------------------------------------

// Tick starts what is due, ends grace periods and finds interrupted runs.
// The leading Core calls it every minute.
func (m *Module) Tick(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	return errors.Join(m.interrupted(ctx), m.endGrace(ctx), m.stale(ctx), m.offboarded(ctx), m.due(ctx), m.endAccess(ctx))
}

// interrupted settles runs whose execution ended without settling them,
// such as when Core stopped: untouched ones failed, others need a person.
func (m *Module) interrupted(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+` FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id
 WHERE r.state='running' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=r.job_id AND j.state IN ('pending','running'))`)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) { return scanRun(row) })
	for _, r := range list {
		// Read again: the execution may have settled it in the meantime.
		if now, err := m.run(ctx, r.ID); err != nil || now.State != "running" || now.JobID != r.JobID {
			continue
		}
		x := &rotation{Module: m, r: r}
		if r.changed {
			_ = x.stuck(ctx, "The rotation was interrupted after it started changing things.")
		} else {
			x.finish(ctx, "failed", "The execution was cancelled or interrupted before anything changed")
		}
	}
	return err
}

func (m *Module) endGrace(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+` FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id WHERE r.state='grace' AND r.grace_until<=$1`, m.now())
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) { return scanRun(row) })
	for _, r := range list {
		// A rollback someone asks for now must not meet this.
		if tag, err := m.DB.Exec(ctx, `UPDATE secret_rotation_runs SET state='running' WHERE id::text=$1 AND state='grace'`, r.ID); err != nil || tag.RowsAffected() != 1 {
			continue
		}
		x := &rotation{Module: m, r: r, out: io.Discard}
		how, ok := m.rotator(ctx, r.Rotator)
		var e1, e2 error
		x.target.New, e1 = m.Vault.OpenBound(sealPurpose, r.ID, r.newValue)
		x.target.Old, e2 = m.Vault.OpenBound(sealPurpose, r.ID, r.oldValue)
		if !ok || e1 != nil || e2 != nil {
			_ = x.stuck(ctx, "The new value works, but the old one could not be revoked.")
			continue
		}
		x.how, x.target.Config = how, r.config
		x.target.SignIn = m.signIn(r.JobID)
		x.target.Connect = func(ctx context.Context, credential, dialect string) (string, error) {
			return m.Connect(ctx, r.JobID, credential, dialect)
		}
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(seq),0) FROM secret_rotation_steps WHERE run_id::text=$1`, r.ID).Scan(&x.seq)
		limited, cancel := context.WithTimeout(ctx, 5*time.Minute)
		_ = x.revoke(limited)
		cancel()
	}
	return err
}

// stale reminds of stuck rotations once a day, and destroys the two values
// one keeps when nobody settled it within the days the settings allow: a
// superseded value must not stay readable for ever. The rotation stays
// stuck until a person closes it.
func (m *Module) stale(ctx context.Context) error {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return err
	}
	now, limit := m.now(), time.Duration(s.StuckDays)*24*time.Hour
	// An approval nobody answered expires without telling anyone. The run,
	// with the value somebody may have supplied, ends with it.
	if _, err = m.DB.Exec(ctx, `UPDATE secret_rotation_runs SET state='cancelled',new_value='',finished_at=now(),message='Nobody answered in time' WHERE state='awaiting_approval' AND created_at<=$1`, now.Add(-approvalWait)); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+`,r.stuck_at,COALESCE(r.reminded_at,r.stuck_at) FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id
 WHERE r.state='stuck' AND r.stuck_at IS NOT NULL AND (COALESCE(r.reminded_at,r.stuck_at)<=$1 OR (r.stuck_at<=$2 AND (r.new_value<>'' OR r.old_value<>'')))`, now.Add(-24*time.Hour), now.Add(-limit))
	if err != nil {
		return err
	}
	type stuckRun struct {
		Run
		since, reminded time.Time
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (stuckRun, error) {
		var x stuckRun
		var err error
		x.Run, err = scanRun(row, &x.since, &x.reminded)
		return x, err
	})
	for _, r := range list {
		destroy := r.KeepsValues && !r.since.After(now.Add(-limit))
		// The conditions let one Core act on it, and nothing meet a person
		// who settles it now.
		tag, err := m.DB.Exec(ctx, `UPDATE secret_rotation_runs SET reminded_at=$2,new_value=CASE WHEN $4 THEN '' ELSE new_value END,old_value=CASE WHEN $4 THEN '' ELSE old_value END
 WHERE id::text=$1 AND state='stuck' AND COALESCE(reminded_at,stuck_at)=$3`, r.ID, now, r.reminded, destroy)
		if err != nil || tag.RowsAffected() != 1 {
			continue
		}
		days := int(now.Sub(r.since).Hours() / 24)
		message := fmt.Sprintf("It has been stuck for %d days. ", days)
		switch {
		case destroy:
			x := &rotation{Module: m, r: r.Run}
			x.audit(ctx, "success", "values_destroyed", fmt.Sprintf("Not settled within %d days", s.StuckDays))
			message += "Core destroyed the old and the new value it kept for it. Check that the value Core has now works, then close the rotation."
		case r.KeepsValues:
			message += fmt.Sprintf("Core destroys the old and the new value it keeps for it after %d days. Open the secret and follow the runbook in Secrets.", s.StuckDays)
		default:
			message += "Check that the value Core has now works, then close the rotation."
		}
		if m.Remind != nil {
			_ = m.Remind(ctx, rotationAlert(r.Run, "critical", "is still stuck", message))
		}
	}
	return err
}

// offboarded brings the rotation of a secret forward once its owner's
// account is disabled or deleted. The owner is matched by username.
func (m *Module) offboarded(ctx context.Context) error {
	if _, err := m.DB.Exec(ctx, `UPDATE secret_rotation_policies p SET owner_user=u.id::text FROM secret_inventory s, users u
 WHERE s.id=p.secret_id AND p.on_offboarding AND u.username=s.owner AND u.status='active' AND p.owner_user<>u.id::text`); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT p.secret_id::text FROM secret_rotation_policies p JOIN secret_inventory s ON s.id=p.secret_id AND s.gone_at IS NULL WHERE p.on_offboarding AND p.owner_user<>''
 AND NOT EXISTS(SELECT 1 FROM users u WHERE u.id::text=p.owner_user AND u.status='active')`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		m.automatic(ctx, id, "offboarding")
	}
	return err
}

func (m *Module) due(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT p.secret_id::text FROM secret_rotation_policies p JOIN secret_inventory s ON s.id=p.secret_id AND s.gone_at IS NULL WHERE p.enabled AND p.next_at<=$1
 AND NOT EXISTS(SELECT 1 FROM secret_rotation_runs r WHERE r.secret_id=p.secret_id AND r.state IN ('awaiting_approval','running','grace','stuck'))`, m.now())
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		m.automatic(ctx, id, "scheduled")
	}
	return err
}

// automatic starts a rotation nobody asked for just now. It runs as the
// administrator who saved the policy, or waits for one to approve it.
func (m *Module) automatic(ctx context.Context, secret, trigger string) {
	x, err := m.one(ctx, secret)
	if err != nil {
		return
	}
	p, err := m.policy(ctx, m.DB, secret)
	if err != nil || p == nil {
		return
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return
	}
	next := m.now().Add(time.Duration(p.EveryDays) * 24 * time.Hour)
	// With the second approver on, whoever saved the policy cannot be the
	// one who lets it run: a rotation can hand the value to a place the
	// policy names.
	in := startInput{trigger: trigger, waits: p.Approval || s.needsSecond(x), self: s.needsSecond(x), record: func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE secret_rotation_policies SET next_at=$2,owner_user=CASE WHEN $3='offboarding' THEN '' ELSE owner_user END WHERE secret_id::text=$1`, secret, next, trigger)
		return err
	}}
	if !in.waits || in.self {
		var author platform.User
		if err = m.DB.QueryRow(ctx, `SELECT updated_by,updated_by_name FROM secret_rotation_policies WHERE secret_id::text=$1`, secret).Scan(&author.ID, &author.Username); err == nil {
			if in.user = author; !in.waits {
				in.user, err = m.activeAdmin(ctx, author.ID)
			}
		}
	}
	if err == nil {
		_, err = m.start(ctx, x, *p, in)
	}
	if err != nil && !errors.Is(err, errActive) {
		// Frozen, or nobody to run it as: try again in an hour.
		_, _ = m.DB.Exec(ctx, `UPDATE secret_rotation_policies SET next_at=$2 WHERE secret_id::text=$1`, secret, m.now().Add(time.Hour))
		m.alert(ctx, Run{SecretID: secret, SecretName: x.Name}, "warning", "could not start", err.Error()+". It is tried again in an hour.")
	}
}
