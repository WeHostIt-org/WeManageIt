// Package schedules persists cron occurrences and submits ordinary Procedure
// and Flow jobs.
package schedules

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/robfig/cron/v3"
	"strings"
	"time"
	_ "time/tzdata"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
)

type Schedule struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// A Schedule runs a Procedure or a Flow; the other is empty.
	ProcedureID  string    `json:"procedureId"`
	FlowID       string    `json:"flowId"`
	Expression   string    `json:"expression"`
	Timezone     string    `json:"timezone"`
	MissedPolicy string    `json:"missedPolicy"`
	Enabled      bool      `json:"enabled"`
	Version      int       `json:"version"`
	NextRun      time.Time `json:"nextRun"`
	Owner        string    `json:"owner"`
	// WorkspaceID is always its Procedure's or Flow's workspace.
	WorkspaceID string  `json:"workspaceId"`
	FolderID    *string `json:"folderId"`
}
type Occurrence struct {
	ID         int64     `json:"id"`
	Due        time.Time `json:"due"`
	RecordedAt time.Time `json:"recordedAt"`
	Outcome    string    `json:"outcome"`
	Detail     string    `json:"detail"`
	JobID      string    `json:"jobId"`
	JobState   string    `json:"jobState"`
}
type Prepare func(context.Context, string) (jobs.Prepared, int, error)
type Module struct {
	DB      *pgxpool.Pool
	Jobs    *jobs.Module
	Prepare Prepare
	// PrepareFlow prepares a Flow run; nil until the flows module starts.
	PrepareFlow Prepare
	// Trash snapshots an item into its workspace's trash before it is
	// deleted; nil deletes outright.
	Trash func(ctx context.Context, tx pgx.Tx, kind, id, actor string) error
}

const columns = `s.id,s.name,COALESCE(s.procedure_id::text,''),COALESCE(s.flow_id::text,''),s.expression,s.timezone,s.missed_policy,s.enabled,s.version,s.next_run,u.username,s.workspace_id,s.folder_id`

func scan(row pgx.Row) (Schedule, error) {
	var s Schedule
	err := row.Scan(&s.ID, &s.Name, &s.ProcedureID, &s.FlowID, &s.Expression, &s.Timezone, &s.MissedPolicy, &s.Enabled, &s.Version, &s.NextRun, &s.Owner, &s.WorkspaceID, &s.FolderID)
	return s, err
}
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
	c, err := parse(expression, timezone)
	if err != nil {
		return nil, err
	}
	out := []time.Time{}
	for i := 0; i < 5; i++ {
		now = c.Next(now)
		if now.IsZero() {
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
