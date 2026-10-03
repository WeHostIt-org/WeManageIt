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
)

var ErrBusy = errors.New("An execution is already pending or running for this resource")
var ErrFinished = errors.New("This execution has already finished")

type Job struct {
	ID              string     `json:"id"`
	Sequence        int64      `json:"sequence"`
	Kind            string     `json:"kind"`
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
}
type Settings struct {
	Concurrency    int  `json:"concurrency"`
	TimeoutMinutes int  `json:"timeoutMinutes"`
	Paused         bool `json:"paused"`
}

const columns = `id,sequence,kind,resource,label,actor,state,cancel_requested,interrupted,created_at,started_at,finished_at,COALESCE(parent_id::text,''),stage_index`

func scan(row pgx.Row) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.Sequence, &j.Kind, &j.Resource, &j.Label, &j.Actor, &j.State, &j.CancelRequested, &j.Interrupted, &j.CreatedAt, &j.StartedAt, &j.FinishedAt, &j.ParentID, &j.StageIndex)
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
	if _, err = tx.Exec(ctx, `ALTER TABLE jobs ADD COLUMN IF NOT EXISTS parent_id uuid REFERENCES jobs(id); ALTER TABLE jobs ADD COLUMN IF NOT EXISTS stage_index integer; CREATE INDEX IF NOT EXISTS jobs_parent ON jobs(parent_id); INSERT INTO module_migrations VALUES('jobs',2) ON CONFLICT DO NOTHING;`); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, handlers: map[string]Handler{}, PollInterval: time.Second}, nil
}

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
	return j, tx.Commit(ctx)
}

// EnqueueTx permits callers to atomically record delivery deduplication with a job.
func (m *Module) EnqueueTx(ctx context.Context, tx pgx.Tx, u platform.User, kind, resource, label string, payload any) (Job, error) {
	if u.Role != "admin" {
		return Job{}, errors.New("Only administrators can enqueue executions")
	}
	if _, ok := m.handlers[kind]; !ok {
		return Job{}, errors.New("Unsupported execution type")
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return Job{}, err
	}
	j, err := scan(tx.QueryRow(ctx, `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+columns, platform.ID(), kind, resource, label, u.ID, u.Username, m.Vault.Seal(string(b))))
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
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback(ctx)
	j, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM jobs WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		return j, err
	}
	if j.State != "pending" && j.State != "running" {
		return j, ErrFinished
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
	if err == nil && (s.Concurrency < 1 || s.Concurrency > 4 || s.TimeoutMinutes < 1 || s.TimeoutMinutes > 120) {
		err = fmt.Errorf("invalid execution settings")
	}
	return s, err
}
