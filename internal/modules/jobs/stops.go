package jobs

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Kill switches for executions (docs/KILL-SWITCHES.md). Executions are
// either automations (Flows, Scripts, Procedures, Pipelines) or agent jobs
// (deploys, updates, backups and other work on Servers). While a class is
// stopped nothing of it is queued, what waits is cancelled, and what runs
// is asked to stop, except work that is dangerous to cut off halfway.
const (
	StopAutomations = "automations"
	StopAgentJobs   = "jobs"
)

// StopClasses are the classes of executions a kill switch stops.
var StopClasses = []string{StopAutomations, StopAgentJobs}

// automationKinds run what people automated.
var automationKinds = []string{"flow.run", "procedure.run", "pipeline.run", "action.run", "action.host", "action.lock", "plugin.job"}

// neverStopped only read or write Core's own database: they change nothing
// on a Server, and Core's own backup must keep running.
var neverStopped = []string{"database.backup", "vulnerability.refresh", "vulnerability.intel", "vulnerability.rescan", "vulnerability.ai", "compliance.evaluate"}

// finishKinds are left to finish when they already run: a restore cut off
// halfway can leave a database or volume broken, and a package update a
// Server with packages half installed. A person can still stop one.
var finishKinds = []string{"backup.restore", "backup.recovery", "kubernetes.restore", "proxmox.restore", "host.packages", "proxmox.update", "proxmox.node-upgrade"}

// StopClass is the class of a kind; "" is never stopped. A kind nobody
// classed is an agent job, so a new one is stopped rather than missed.
func StopClass(kind string) string {
	switch {
	case slices.Contains(neverStopped, kind):
		return ""
	case slices.Contains(automationKinds, kind):
		return StopAutomations
	}
	return StopAgentJobs
}

// schemaStops (version 7) keeps which classes are stopped. A row per class
// always exists: queuing locks it, so an execution is either refused or
// seen by the stop.
const schemaStops = `CREATE TABLE job_stops(class text PRIMARY KEY,stopped boolean NOT NULL DEFAULT false);
INSERT INTO job_stops(class) VALUES('automations'),('jobs');
INSERT INTO module_migrations VALUES('jobs',7);`

// StoppedError refuses to queue an execution while its class is stopped.
// It counts as a frozen change that is skipped, so automatic work (a
// Schedule, a commit) records why nothing ran and does not catch up later.
type StoppedError struct {
	Class  string
	manual bool
}

func (e *StoppedError) Error() string {
	if e.Class == StopAutomations {
		return "Automations are stopped by a kill switch, so nothing was started"
	}
	return "Agent jobs are stopped by a kill switch, so nothing was started"
}

// Frozen, Deferral and FrozenUntil are platform.FrozenChange's.
func (e *StoppedError) Frozen() bool { return true }

func (e *StoppedError) Deferral() string {
	if e.manual {
		return ""
	}
	return "skip"
}

func (e *StoppedError) FrozenUntil() *time.Time { return nil }

// refuseStopped refuses kind while its class is stopped. The row stays
// share-locked until the caller's transaction ends, so a kill switch waits
// for what is being queued and then cancels it.
func refuseStopped(ctx context.Context, tx pgx.Tx, kind string) error {
	class := StopClass(kind)
	if class == "" {
		return nil
	}
	var stopped bool
	if err := tx.QueryRow(ctx, `SELECT stopped FROM job_stops WHERE class=$1 FOR SHARE`, class).Scan(&stopped); err != nil {
		return err
	}
	if !stopped {
		return nil
	}
	err := &StoppedError{Class: class, manual: platform.ChangeOrigin(ctx) == platform.OriginManual}
	platform.RefuseChange(ctx, platform.ChangeRefusal{Status: 423, Body: map[string]string{"error": err.Error()}})
	return err
}

// Stopped answers which classes are stopped.
func (m *Module) Stopped(ctx context.Context) (map[string]bool, error) {
	rows, err := m.DB.Query(ctx, `SELECT class,stopped FROM job_stops`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var class string
		var stopped bool
		if err := rows.Scan(&class, &stopped); err != nil {
			return nil, err
		}
		out[class] = stopped
	}
	return out, rows.Err()
}

// RunningByClass counts the executions running now in each class.
func (m *Module) RunningByClass(ctx context.Context) (map[string]int, error) {
	rows, err := m.DB.Query(ctx, `SELECT kind,count(*) FROM jobs WHERE state='running' GROUP BY kind`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return nil, err
		}
		out[StopClass(kind)] += n
	}
	return out, rows.Err()
}

// StoppedJob is an execution a kill switch met: asked to stop, or left to
// finish with the reason why.
type StoppedJob struct {
	ID       string
	Finishes bool
	// Fixed is a finishing execution nobody can stop now.
	Fixed bool
	Why   string
}

// BlockTx stops a class from being queued, once tx commits. It waits for
// the transactions that are queuing one now, which StopRunning then sees.
//
// Blocking commits before anything is cancelled: a coordinator queuing its
// next step holds its own execution's row and then asks for the class, so
// doing both in one transaction could deadlock.
func (m *Module) BlockTx(ctx context.Context, tx pgx.Tx, class string) error {
	tag, err := tx.Exec(ctx, `UPDATE job_stops SET stopped=true WHERE class=$1`, class)
	if err == nil && tag.RowsAffected() == 0 {
		err = errors.New("unknown class of executions")
	}
	return err
}

// StopRunning cancels what waits in a blocked class and asks what runs to
// stop, one execution at a time so that one failing keeps none of the
// others running. It answers every execution it met, and the first error.
func (m *Module) StopRunning(ctx context.Context, u platform.User, class string) ([]StoppedJob, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind FROM jobs WHERE state IN ('pending','running') ORDER BY sequence`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		if StopClass(kind) == class {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []StoppedJob{}
	var first error
	for _, id := range ids {
		s, met, err := m.stopOne(ctx, u, id)
		if err != nil {
			if first == nil {
				first = err
			}
			out = append(out, StoppedJob{ID: id})
		} else if met {
			out = append(out, s)
		}
	}
	return out, first
}

// stopOne stops one execution for a kill switch; met is false when it
// ended by itself first.
func (m *Module) stopOne(ctx context.Context, u platform.User, id string) (s StoppedJob, met bool, err error) {
	s.ID = id
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return s, false, err
	}
	defer tx.Rollback(ctx)
	j, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM jobs WHERE id=$1 AND state IN ('pending','running') FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if j.CancelRequested {
		return s, true, nil
	}
	state := j.State
	if state == "running" {
		if cancelGuard(ctx, j) != nil {
			s.Finishes, s.Fixed, s.Why = true, true, "It has started changing infrastructure and cannot be stopped now."
			return s, true, nil
		}
		if slices.Contains(finishKinds, j.Kind) {
			s.Finishes, s.Why = true, finishWhy(j.Kind)
			return s, true, nil
		}
		_, err = tx.Exec(ctx, `UPDATE jobs SET cancel_requested=true WHERE id=$1`, id)
	} else {
		state = "cancelled"
		_, err = tx.Exec(ctx, `UPDATE jobs SET cancel_requested=true,state='cancelled',finished_at=now() WHERE id=$1`, id)
	}
	if err != nil {
		return s, false, err
	}
	if err = audit(ctx, tx, u.Username, "job.cancel_requested", id, state); err != nil {
		return s, false, err
	}
	if state == "cancelled" {
		if err = audit(ctx, tx, j.Actor, "job.finished", id, state); err != nil {
			return s, false, err
		}
	}
	return s, true, tx.Commit(ctx)
}

func finishWhy(kind string) string {
	switch kind {
	case "host.packages", "proxmox.update", "proxmox.node-upgrade":
		return "Stopping partway can leave packages half installed."
	}
	return "Stopping a restore halfway can leave the data broken."
}

// ResumeTx lets a class be queued again. What was stopped stays stopped.
func (m *Module) ResumeTx(ctx context.Context, tx pgx.Tx, class string) error {
	_, err := tx.Exec(ctx, `UPDATE job_stops SET stopped=false WHERE class=$1`, class)
	return err
}
