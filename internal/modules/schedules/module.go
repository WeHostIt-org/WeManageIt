// Package schedules persists cron and one-time occurrences and submits
// ordinary Procedure, Flow and Action jobs, with optional check scripts,
// polling, and error and recovery handlers.
package schedules

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/robfig/cron/v3"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/tenancy"
)

type Schedule struct {
	// archived is set by the poller when the Schedule's tenant is
	// archived: the occurrence is skipped.
	archived bool
	ID       string `json:"id"`
	Name     string `json:"name"`
	// A Schedule runs a Procedure, a Flow or an Action; the others are
	// empty.
	ProcedureID string `json:"procedureId"`
	FlowID      string `json:"flowId"`
	ActionID    string `json:"actionId"`
	// Kind is cron (Expression in Timezone) or once (at RunAt).
	Kind         string     `json:"kind"`
	Expression   string     `json:"expression"`
	Timezone     string     `json:"timezone"`
	RunAt        *time.Time `json:"runAt"`
	MissedPolicy string     `json:"missedPolicy"`
	Enabled      bool       `json:"enabled"`
	Version      int        `json:"version"`
	NextRun      time.Time  `json:"nextRun"`
	Owner        string     `json:"owner"`
	// Args are the Flow's or Action's arguments for this Schedule.
	Args map[string]any `json:"args"`
	// Primary marks the main Schedule of its Flow or Action.
	Primary bool `json:"primary"`
	// CheckActionID runs before each occurrence: false skips it, a list
	// starts one run per item (polling), anything else runs once.
	CheckActionID string `json:"checkActionId"`
	// PollState is what the check returned as its state last time.
	PollState json.RawMessage `json:"pollState"`
	// ErrorHandlerID runs after a failed occurrence, RecoveryHandlerID
	// after the first success that follows failures.
	ErrorHandlerID    string `json:"errorHandlerId"`
	RecoveryHandlerID string `json:"recoveryHandlerId"`
	// Failures counts failed occurrences in a row.
	Failures int `json:"failures"`
	// WorkspaceID is always its target's workspace.
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
	// NodeID is the Schedule node of the Flow that owns this Schedule;
	// such Schedules change only with their Flow (see SyncManaged).
	NodeID string `json:"nodeId"`
	// EndsAt is when the Schedule stops: no occurrence runs after it.
	EndsAt *time.Time `json:"endsAt"`
}
type Occurrence struct {
	ID         int64     `json:"id"`
	Due        time.Time `json:"due"`
	RecordedAt time.Time `json:"recordedAt"`
	Outcome    string    `json:"outcome"`
	Detail     string    `json:"detail"`
	JobID      string    `json:"jobId"`
	JobState   string    `json:"jobState"`
	// Jobs are every run the occurrence started (one per polled item).
	Jobs []string `json:"jobs"`
	// RunState is how its runs ended, once they did: succeeded or failed.
	RunState     string `json:"runState"`
	CheckJobID   string `json:"checkJobId"`
	HandlerJobID string `json:"handlerJobId"`
}
type Prepare func(context.Context, string) (jobs.Prepared, int, error)

// Starter starts a prepared run inside the occurrence's transaction. It
// returns the run's first execution and a reference to follow it by;
// unique gives the run its own resource, for runs that may overlap.
type Starter func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (job, ref string, err error)

// PrepareRun prepares a run of a Flow or Action with arguments, and
// returns its version; loose drops arguments the target does not take.
type PrepareRun func(ctx context.Context, id string, args map[string]any, loose bool) (Starter, int, error)

type Module struct {
	// ticked is when schedules were last polled successfully (Unix
	// nanoseconds), for readiness probes.
	ticked  atomic.Int64
	DB      *pgxpool.Pool
	Jobs    *jobs.Module
	Prepare Prepare
	// PrepareFlow and PrepareAction prepare Flow and Action runs; nil
	// until those modules start.
	PrepareFlow   PrepareRun
	PrepareAction PrepareRun
	// PrepareProcedure prepares a Procedure run that checks its owner; nil
	// uses Prepare.
	PrepareProcedure PrepareRun
	// PrepareNode prepares a run of a Flow that starts at its Schedule
	// node, for an occurrence due then in the node's time zone.
	PrepareNode func(ctx context.Context, flowID, nodeID, timezone string, due time.Time) (Starter, int, error)
	// TenantOwner raises the owner of a Flow of the tenant ctx works for, as
	// raise does for the platform's own.
	TenantOwner func(ctx context.Context, q pgx.Tx, owner platform.User, flowID string) (context.Context, platform.User, error)
	// Follow reports how a run ended: "" while it runs, otherwise
	// succeeded or failed with a message.
	Follow func(ctx context.Context, ref string) (state, message string)
	// Result reads an Action run's result, for checks.
	Result func(ctx context.Context, job string) (json.RawMessage, error)
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
}

const columns = `s.id,s.name,COALESCE(s.procedure_id::text,''),COALESCE(s.flow_id::text,''),COALESCE(s.action_id::text,''),s.kind,s.expression,s.timezone,s.run_at,
 s.missed_policy,s.enabled,s.version,s.next_run,u.username,s.args,s.is_primary,COALESCE(s.check_action_id::text,''),s.poll_state,
 COALESCE(s.error_handler_id::text,''),COALESCE(s.recovery_handler_id::text,''),s.failures,s.workspace_id,s.folder_id,s.node_id,s.ends_at`

func scan(row pgx.Row) (Schedule, error) {
	var s Schedule
	var args, state []byte
	err := row.Scan(&s.ID, &s.Name, &s.ProcedureID, &s.FlowID, &s.ActionID, &s.Kind, &s.Expression, &s.Timezone, &s.RunAt, &s.MissedPolicy, &s.Enabled,
		&s.Version, &s.NextRun, &s.Owner, &args, &s.Primary, &s.CheckActionID, &state, &s.ErrorHandlerID, &s.RecoveryHandlerID, &s.Failures, &s.WorkspaceID, &s.FolderID, &s.NodeID, &s.EndsAt)
	_ = json.Unmarshal(args, &s.Args)
	if s.Args == nil {
		s.Args = map[string]any{}
	}
	if len(state) > 0 {
		s.PollState = state
	}
	return s, err
}

// target names what a Schedule runs: its kind, table and ID.
func (s Schedule) target() (kind, table, id string) {
	switch {
	case s.FlowID != "":
		return "flow", "flows", s.FlowID
	case s.ActionID != "":
		return "action", "actions", s.ActionID
	}
	return "procedure", "procedures", s.ProcedureID
}

// schemaRunnables (version 4) lets Schedules run Actions with arguments,
// once at a time, behind a check, with handlers. The workspaces module
// adds the Action foreign keys.
const schemaRunnables = `ALTER TABLE schedules ADD COLUMN action_id uuid, ADD COLUMN args jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN kind text NOT NULL DEFAULT 'cron' CHECK(kind IN ('cron','once')), ADD COLUMN run_at timestamptz,
 ADD COLUMN is_primary boolean NOT NULL DEFAULT false, ADD COLUMN check_action_id uuid, ADD COLUMN poll_state jsonb,
 ADD COLUMN error_handler_id uuid, ADD COLUMN recovery_handler_id uuid, ADD COLUMN failures integer NOT NULL DEFAULT 0,
 DROP CONSTRAINT schedules_target, ADD CONSTRAINT schedules_target CHECK (num_nonnulls(procedure_id,flow_id,action_id)=1);
CREATE UNIQUE INDEX schedules_primary ON schedules(COALESCE(action_id,flow_id,procedure_id)) WHERE is_primary;
CREATE INDEX schedules_action ON schedules(action_id) WHERE action_id IS NOT NULL;
ALTER TABLE schedule_occurrences ADD COLUMN jobs uuid[] NOT NULL DEFAULT '{}', ADD COLUMN refs text[] NOT NULL DEFAULT '{}',
 ADD COLUMN check_job uuid, ADD COLUMN followed boolean NOT NULL DEFAULT true, ADD COLUMN run_state text NOT NULL DEFAULT '',
 ADD COLUMN handler_job uuid;
CREATE INDEX schedule_occurrences_open ON schedule_occurrences(id) WHERE outcome='checking' OR NOT followed;
CREATE INDEX schedule_occurrences_due ON schedule_occurrences(due);
INSERT INTO module_migrations VALUES('schedules',4);`

// schemaNodes (version 5) lets a Flow's Schedule nodes own Schedules
// (node_id), and Schedules end (ends_at).
const schemaNodes = `ALTER TABLE schedules ADD COLUMN node_id text NOT NULL DEFAULT '', ADD COLUMN ends_at timestamptz;
CREATE UNIQUE INDEX schedules_node ON schedules(flow_id,node_id) WHERE node_id<>'';
INSERT INTO module_migrations VALUES('schedules',5);`

func New(ctx context.Context, db *pgxpool.Pool, queue *jobs.Module, prepare Prepare) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.schedules.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='schedules' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		_, err = tx.Exec(ctx, `CREATE TABLE schedules(
 id uuid PRIMARY KEY,name text NOT NULL UNIQUE,procedure_id uuid NOT NULL REFERENCES procedures(id),
 expression text NOT NULL,timezone text NOT NULL,missed_policy text NOT NULL CHECK(missed_policy IN ('skip','once')),
 enabled boolean NOT NULL,version integer NOT NULL DEFAULT 1,next_run timestamptz NOT NULL,owner_id uuid NOT NULL REFERENCES users(id));
 CREATE INDEX schedules_due ON schedules(next_run) WHERE enabled;
 CREATE TABLE schedule_occurrences(id bigserial PRIMARY KEY,schedule_id uuid NOT NULL REFERENCES schedules(id) ON DELETE CASCADE,
 due timestamptz NOT NULL,recorded_at timestamptz NOT NULL DEFAULT now(),outcome text NOT NULL,detail text NOT NULL,
 job_id uuid REFERENCES jobs(id),UNIQUE(schedule_id,due));
 INSERT INTO module_migrations VALUES('schedules',1);`)
		if err != nil {
			return nil, err
		}
	}
	// Version 2: workspaces. The workspaces module adds their constraints.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='schedules' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE schedules ADD COLUMN workspace_id uuid NOT NULL DEFAULT '`+workspaces.DefaultID+`',
 ADD COLUMN folder_id uuid,ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
 UPDATE schedules s SET workspace_id=p.workspace_id FROM procedures p WHERE p.id=s.procedure_id;
 INSERT INTO module_migrations VALUES('schedules',2);`); err != nil {
			return nil, err
		}
	}
	// Version 3: Schedules run Flows too. The workspaces module adds the
	// foreign key once the flows table exists.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='schedules' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE schedules ALTER COLUMN procedure_id DROP NOT NULL, ADD COLUMN flow_id uuid,
 ADD CONSTRAINT schedules_target CHECK ((procedure_id IS NULL) <> (flow_id IS NULL));
 INSERT INTO module_migrations VALUES('schedules',3);`); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='schedules' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaRunnables); err != nil {
			return nil, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='schedules' AND version=5)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schemaNodes); err != nil {
			return nil, err
		}
	}
	// A Schedule fires as its own tenant (tenant_id, docs/TENANCY.md);
	// checked on every start, like jobs.
	if err = tenancy.Own(ctx, tx, "schedules"); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Jobs: queue, Prepare: prepare}, nil
}
func parse(expression, timezone string) (cron.Schedule, error) {
	if len(expression) > 128 || len(strings.Fields(expression)) != 5 {
		return nil, errors.New("Use five cron fields: minute hour day-of-month month day-of-week")
	}
	if timezone == "" || timezone == "Local" || len(timezone) > 100 || strings.ContainsAny(timezone, " \t\r\n=") {
		return nil, errors.New("Choose an IANA timezone such as America/Toronto or UTC")
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return nil, errors.New("Unknown timezone")
	}
	return cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse("CRON_TZ=" + timezone + " " + expression)
}
func upcoming(expression, timezone string, now time.Time) ([]time.Time, error) {
	return upcomingN(expression, timezone, now, 5)
}
func upcomingN(expression, timezone string, now time.Time, n int) ([]time.Time, error) {
	c, err := parse(expression, timezone)
	if err != nil {
		return nil, err
	}
	out := []time.Time{}
	for i := 0; i < n; i++ {
		now = c.Next(now)
		if now.IsZero() {
			if i > 0 {
				return out, nil
			}
			return nil, errors.New("This expression has no upcoming occurrence within five years")
		}
		out = append(out, now)
	}
	return out, nil
}

// Next checks a five-field cron expression in an IANA timezone and returns
// its next occurrence after now, for modules that manage their own Schedule.
func Next(expression, timezone string, now time.Time) (time.Time, error) {
	times, err := upcoming(expression, timezone, now)
	if err != nil {
		return time.Time{}, err
	}
	return times[0], nil
}

// Polled is when schedules were last polled successfully; zero before the
// first time.
func (m *Module) Polled() time.Time {
	if n := m.ticked.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}
