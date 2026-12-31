// Package jobs owns persistent background executions. It never retries side effects automatically.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

var ErrBusy = errors.New("An execution is already pending or running for this resource")
var ErrFinished = errors.New("This execution has already finished")

type Job struct {
	ID       string `json:"id"`
	Sequence int64  `json:"sequence"`
	Kind     string `json:"kind"`
	// Workspace is the id of the workspace the kind belongs to, such as
	// infrastructure; only lists of executions say it.
	Workspace       string     `json:"workspace,omitempty"`
	Resource        string     `json:"resource"`
	Label           string     `json:"label"`
	Actor           string     `json:"actor"`
	State           string     `json:"state"`
	CancelRequested bool       `json:"cancelRequested"`
	Interrupted     bool       `json:"interrupted"`
	CreatedAt       time.Time  `json:"createdAt"`
	StartedAt       *time.Time `json:"startedAt"`
	FinishedAt      *time.Time `json:"finishedAt"`
	Output          string     `json:"output,omitempty"`
	ParentID        string     `json:"parentId,omitempty"`
	StageIndex      *int       `json:"stageIndex,omitempty"`
	// Tag routes the execution to workers with the tag; "" is Core's.
	Tag      string     `json:"tag"`
	Priority int        `json:"priority"`
	RunAfter *time.Time `json:"runAfter,omitempty"`
	// Remote reports that a worker, not Core, ran it.
	Remote bool `json:"remote"`
	// PeakMemory is the most memory its process used, in bytes, when
	// measured.
	PeakMemory *int64     `json:"peakMemory"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	ResolvedBy string     `json:"resolvedBy,omitempty"`
	Resolution string     `json:"resolution,omitempty"`
	Progress   *Progress  `json:"progress,omitempty"`
	Scrubbed   bool       `json:"scrubbed"`
	// Waiting says why a pending execution has not started.
	Waiting *Waiting `json:"waiting,omitempty"`
}
type Settings struct {
	Concurrency    int  `json:"concurrency"`
	TimeoutMinutes int  `json:"timeoutMinutes"`
	Paused         bool `json:"paused"`
	// CoreTags are the worker tags Core's own worker runs; "" is untagged.
	// Empty means untagged only.
	CoreTags []string `json:"coreTags,omitempty"`
	// RetentionDays deletes informational executions (succeeded without
	// interruption) older than this; 0 keeps them.
	RetentionDays int `json:"retentionDays,omitempty"`
	// ProblemRetentionDays deletes executions with warnings or errors
	// (failed, cancelled or interrupted) older than this; 0 keeps them.
	// Unset, RetentionDays applies, as before the two were separate.
	ProblemRetentionDays *int `json:"problemRetentionDays,omitempty"`
	// FlowSlots is how many Flow runs' coordinators run at once, apart from
	// the workers; 0 is DefaultFlowSlots.
	FlowSlots int `json:"flowSlots,omitempty"`
}

// DefaultFlowSlots and MaxFlowSlots bound Settings.FlowSlots. Coordinators
// mostly wait for their child executions, so many are cheap.
const (
	DefaultFlowSlots = 32
	MaxFlowSlots     = 256
)

// ownLimit is how many executions of an own-slot kind run at once.
func (s Settings) ownLimit(kind string) int {
	if kind == "flow.run" {
		if s.FlowSlots > 0 {
			return min(s.FlowSlots, MaxFlowSlots)
		}
		return DefaultFlowSlots
	}
	return 4
}

// problemDays is the retention of executions with warnings or errors.
func (s Settings) problemDays() int {
	if s.ProblemRetentionDays != nil {
		return *s.ProblemRetentionDays
	}
	return s.RetentionDays
}

// tags are the worker tags Core runs.
func (s Settings) tags() []string {
	if len(s.CoreTags) == 0 {
		return []string{""}
	}
	return s.CoreTags
}

const columns = `id,sequence,kind,resource,label,actor,state,cancel_requested,interrupted,created_at,started_at,finished_at,COALESCE(parent_id::text,''),stage_index,
 tag,priority,run_after,remote,peak_memory,resolved_at,resolved_by,resolution,progress,scrubbed`

func scan(row pgx.Row) (Job, error) {
	var j Job
	var progress []byte
	err := row.Scan(&j.ID, &j.Sequence, &j.Kind, &j.Resource, &j.Label, &j.Actor, &j.State, &j.CancelRequested, &j.Interrupted, &j.CreatedAt, &j.StartedAt, &j.FinishedAt, &j.ParentID, &j.StageIndex,
		&j.Tag, &j.Priority, &j.RunAfter, &j.Remote, &j.PeakMemory, &j.ResolvedAt, &j.ResolvedBy, &j.Resolution, &progress, &j.Scrubbed)
	if len(progress) > 0 {
		j.Progress = &Progress{}
		_ = json.Unmarshal(progress, j.Progress)
	}
	return j, err
}

// New applies the module's versioned, transactional migration before accepting jobs.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.jobs.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations (module text NOT NULL,version int NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('jobs',1)`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=2)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, leaseSchema); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('jobs',2)`); err != nil {
			return nil, err
		}
	}
	// Version 2 was independently used for Procedure children and GitOps leases.
	// Reconcile both shapes for existing installations as well as fresh databases.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=3)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, `ALTER TABLE jobs ADD COLUMN IF NOT EXISTS parent_id uuid REFERENCES jobs(id);
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS stage_index integer;
CREATE INDEX IF NOT EXISTS jobs_parent ON jobs(parent_id);
CREATE TABLE IF NOT EXISTS job_leases(resource text PRIMARY KEY,job_id uuid NOT NULL REFERENCES jobs(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS job_leases_job ON job_leases(job_id);
INSERT INTO module_migrations VALUES('jobs',3);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=4)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaControls); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=5)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaDelegation); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=6)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaMasks); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='jobs' AND version=7)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schemaStops); err != nil {
			return nil, err
		}
	}
	// Executions carry their tenant in tenant_id (docs/TENANCY.md). Not a
	// numbered migration: it is checked on every start, so a database whose
	// tenancy was rolled back gets the column again.
	if err = tenancy.Own(ctx, tx, "jobs"); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, handlers: map[string]Handler{}, routes: map[string]func(string, []byte) Options{}, inspectors: map[string]inspector{}, PollInterval: time.Second}, nil
}

// schemaDelegation (version 5) records why an execution queued by
// someone who is not an administrator may run: the permission or right
// that raised their request.
const schemaDelegation = `ALTER TABLE jobs ADD COLUMN delegation text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('jobs',5);`

const schema = `
CREATE TABLE jobs (
 id uuid PRIMARY KEY, sequence bigserial UNIQUE NOT NULL, kind text NOT NULL,resource text NOT NULL,label text NOT NULL,
 actor_id uuid NOT NULL,actor text NOT NULL,payload text NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','running','succeeded','failed','cancelled')),
 cancel_requested boolean NOT NULL DEFAULT false,interrupted boolean NOT NULL DEFAULT false,
 output text NOT NULL DEFAULT '',worker_id uuid,created_at timestamptz NOT NULL DEFAULT now(),started_at timestamptz,finished_at timestamptz
);
CREATE UNIQUE INDEX jobs_active_resource ON jobs(resource) WHERE state IN ('pending','running');
CREATE INDEX jobs_history ON jobs(state,sequence DESC);
INSERT INTO settings(key,value) VALUES('jobs','{"concurrency":2,"timeoutMinutes":30,"paused":false}') ON CONFLICT DO NOTHING;
`

// Version 2: a running job may lease additional resource keys, e.g. each project a resource sync deploys.
const leaseSchema = `CREATE TABLE job_leases(resource text PRIMARY KEY,job_id uuid NOT NULL REFERENCES jobs(id) ON DELETE CASCADE);
CREATE INDEX job_leases_job ON job_leases(job_id);`

// Enqueue and Lease serialize on the same per-resource advisory lock, so a resource is
// held either through one active job's own key or through one running job's lease.
func lockResource(ctx context.Context, tx pgx.Tx, resource string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.jobs.resource:' || $1))`, resource)
	return err
}
func audit(ctx context.Context, tx pgx.Tx, actor, action, id, outcome string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,$2,$3,$4)`, actor, action, id, outcome)
	return err
}
func (m *Module) Enqueue(ctx context.Context, u platform.User, kind, resource, label string, payload any) (Job, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	j, err := m.EnqueueTx(ctx, tx, u, kind, resource, label, payload)
	if err != nil {
		return j, err
	}
	if err = tx.Commit(ctx); err != nil {
		return j, err
	}
	wake(ctx)
	return j, nil
}

// wake tells the dispatcher, through the Valkey add-on when it is in use,
// that an execution was queued, so it starts now rather than at its next
// poll. Executions queued in a caller's transaction (EnqueueTx) wait for
// the poll, as do all of them without Valkey.
func wake(ctx context.Context) {
	shared.Publish(context.WithoutCancel(ctx), shared.TopicJobs, "")
}

// EnqueueTx permits callers to atomically record delivery deduplication with a job.
func (m *Module) EnqueueTx(ctx context.Context, tx pgx.Tx, u platform.User, kind, resource, label string, payload any) (Job, error) {
	// A request raised to administrator by a permission or right carries
	// its delegation; the worker checks it again before running.
	delegation, delegated := platform.DelegationFrom(ctx)
	if u.Role != "admin" || platform.RaisedWithoutGrant(ctx) {
		return Job{}, errors.New("Only administrators can enqueue executions")
	}
	grant := ""
	if delegated {
		grant = delegation.Grant
	}
	if _, ok := m.handler(kind); !ok {
		return Job{}, errors.New("Unsupported execution type")
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return Job{}, err
	}
	// A kill switch comes before the change calendar: it holds whatever the
	// calendar was asked already.
	if err = refuseStopped(ctx, tx, kind); err != nil {
		return Job{}, err
	}
	var record func(jobID string) error
	if m.Gate != nil && !platform.ChangeChecked(ctx) {
		if record, err = m.Gate(ctx, tx, Change{Kind: kind, Resource: resource, Label: label, Payload: b, Actor: u}); err != nil {
			return Job{}, err
		}
	}
	if err = lockResource(ctx, tx, resource); err != nil {
		return Job{}, err
	}
	var leased bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM job_leases WHERE resource=$1)`, resource).Scan(&leased); err != nil {
		return Job{}, err
	}
	if leased {
		return Job{}, ErrBusy
	}
	o := m.options(kind, resource, b)
	runAfter, err := debounce(ctx, tx, o, u.Username)
	if err != nil {
		return Job{}, err
	}
	var key any
	if o.DebounceKey != "" && o.DebounceSeconds > 0 {
		key = o.DebounceKey
	}
	// The execution keeps the tenant it was queued for; the worker runs it
	// as that tenant, never as whatever its own context carries.
	j, err := scan(tx.QueryRow(ctx, `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,tag,priority,debounce_key,run_after,delegation,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING `+columns,
		platform.ID(), kind, resource, label, u.ID, u.Username, m.Vault.Seal(string(b)), o.Tag, o.Priority, key, runAfter, grant, int64(tenant.Of(ctx))))
	if err != nil {
		var pgerr *pgconn.PgError
		if errors.As(err, &pgerr) && pgerr.Code == "23505" {
			return Job{}, ErrBusy
		}
		return Job{}, err
	}
	if err = audit(ctx, tx, u.Username, "job.queued", j.ID, "pending"); err != nil {
		return Job{}, err
	}
	if record != nil {
		if err = record(j.ID); err != nil {
			return Job{}, err
		}
	}
	return j, nil
}
func (m *Module) Get(ctx context.Context, id string) (Job, error) {
	j, err := scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM jobs WHERE id=$1`, id))
	if err != nil {
		return j, err
	}
	var encrypted string
	if err = m.DB.QueryRow(ctx, `SELECT output FROM jobs WHERE id=$1`, id).Scan(&encrypted); err != nil {
		return j, err
	}
	if encrypted != "" {
		j.Output, err = m.Vault.Open(encrypted)
	}
	return j, err
}
func (m *Module) Cancel(ctx context.Context, u platform.User, id string) (Job, error) {
	if u.Role != "admin" {
		return Job{}, errors.New("Only administrators can cancel executions")
	}
	return m.cancelJob(ctx, u, id, false)
}

// ErrNotStarter is a cancel by someone other than the person an execution
// was queued for.
var ErrNotStarter = errors.New("Only the person the execution was queued for can stop it this way")

// CancelStarted stops an execution under the delegation that queued it:
// the person it was queued for (raised by a permission or right, as when
// it started) may stop it, without being an administrator.
func (m *Module) CancelStarted(ctx context.Context, u platform.User, id string) (Job, error) {
	return m.cancelJob(ctx, u, id, true)
}

func (m *Module) cancelJob(ctx context.Context, u platform.User, id string, starter bool) (Job, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	j, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM jobs WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return j, err
	}
	if starter && u.Role != "admin" {
		var actor string
		if err := tx.QueryRow(ctx, `SELECT actor_id::text FROM jobs WHERE id=$1`, id).Scan(&actor); err != nil || actor != u.ID || u.ID == "" {
			return j, ErrNotStarter
		}
	}
	if j.State != "pending" && j.State != "running" {
		return j, ErrFinished
	}
	if err = cancelGuard(ctx, j); err != nil {
		return j, err
	}
	if j.CancelRequested {
		return j, tx.Commit(ctx)
	}
	if j.State == "pending" {
		_, err = tx.Exec(ctx, `UPDATE jobs SET state='cancelled',cancel_requested=true,finished_at=now() WHERE id=$1`, id)
		j.State = "cancelled"
	} else {
		_, err = tx.Exec(ctx, `UPDATE jobs SET cancel_requested=true WHERE id=$1`, id)
	}
	if err != nil {
		return j, err
	}
	if err = cancelChildren(ctx, tx, id); err != nil {
		return j, err
	}
	j.CancelRequested = true
	if err = audit(ctx, tx, u.Username, "job.cancel_requested", id, j.State); err != nil {
		return j, err
	}
	if j.State == "cancelled" {
		if err = audit(ctx, tx, j.Actor, "job.finished", id, "cancelled"); err != nil {
			return j, err
		}
	}
	return j, tx.Commit(ctx)
}
func (m *Module) Configuration(ctx context.Context) (Settings, error) {
	var b []byte
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='jobs'`).Scan(&b)
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	if err == nil && (s.Concurrency < 1 || s.Concurrency > 32 || s.TimeoutMinutes < 1 || s.TimeoutMinutes > 1440) {
		err = fmt.Errorf("invalid execution settings")
	}
	return s, err
}

type jobKey struct{}

// Current returns the ID of the execution running in ctx, or "" outside a job handler.
func Current(ctx context.Context) string { id, _ := ctx.Value(jobKey{}).(string); return id }

// WithCurrent marks ctx as running execution id, as the worker does.
func WithCurrent(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, jobKey{}, id)
}

// Lease lets the running job in ctx hold another resource key until Release or completion.
// It returns ErrBusy while another job is pending/running for, or leasing, that resource.
func (m *Module) Lease(ctx context.Context, resource string) error {
	id := Current(ctx)
	if id == "" {
		return errors.New("Resource leases require a running execution")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = lockResource(ctx, tx, resource); err != nil {
		return err
	}
	var busy bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE resource=$1 AND state IN ('pending','running') AND id<>$2) OR EXISTS(SELECT 1 FROM job_leases WHERE resource=$1 AND job_id<>$2)`, resource, id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrBusy
	}
	tag, err := tx.Exec(ctx, `INSERT INTO job_leases(resource,job_id) SELECT $1,id FROM jobs WHERE id=$2 AND state='running' ON CONFLICT DO NOTHING`, resource, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var held bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM job_leases WHERE resource=$1 AND job_id=$2)`, resource, id).Scan(&held); err != nil || !held {
			return errors.New("Execution is no longer running")
		}
	}
	return tx.Commit(ctx)
}

// Release returns a leased resource early. Finishing a job releases all of its leases.
func (m *Module) Release(ctx context.Context, resource string) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `DELETE FROM job_leases WHERE resource=$1 AND job_id=$2`, resource, Current(ctx))
}
