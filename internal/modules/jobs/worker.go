package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"
	"wemanageit/internal/platform"
)

type Handler func(context.Context, json.RawMessage, io.Writer) error
type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	handlers     map[string]Handler
	routes       map[string]func(string, []byte) Options
	inspectors   map[string]inspector
	scrubbers    []func(ctx context.Context, id string)
	PollInterval time.Duration
	// Finished, when set, is called after an execution ends with its kind
	// and final state (succeeded, failed or cancelled).
	Finished func(kind, state string)
	// Observe, when set, is called after an execution ends with its kind,
	// final state, how long it ran (negative when it never started) and
	// whether a worker ran it, for metrics.
	Observe func(kind, state string, took time.Duration, remote bool)
	// Delegated confirms, when an execution starts, that its actor still
	// holds the permission or right that let them queue it.
	Delegated func(ctx context.Context, actorID, grant string) bool
	// StopGrace is how long a handler has to return after its execution
	// times out or is cancelled; one that does not is recorded as failed so
	// it stops holding an execution slot. Two minutes when zero.
	StopGrace time.Duration
	// beat is when the dispatcher last looked for work (Unix nanoseconds),
	// for readiness probes.
	beat atomic.Int64
	// stuck counts handlers recorded as failed after StopGrace that have
	// not returned yet. They still count against the concurrency limit, so
	// stuck work never piles up beyond it (each may hold a connection).
	stuck atomic.Int64
}

// ownSlots are kinds counted apart from the shared concurrency limit, up
// to four running each: Procedure and Flow runs, which wait on their
// child executions, and plugin installs, which a person waits for and
// which must not queue behind background work.
const ownSlots = `'procedure.run','flow.run','plugin.install'`

func (m *Module) stopGrace() time.Duration {
	if m.StopGrace > 0 {
		return m.StopGrace
	}
	return 2 * time.Minute
}

// Heartbeat is when the dispatcher last looked for work; zero when it is
// not running.
func (m *Module) Heartbeat() time.Time {
	if n := m.beat.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func (m *Module) Handle(kind string, h Handler) { m.handlers[kind] = h }

// Permitted reports whether an execution may start: its actor is an
// active administrator, or an active person whose recorded delegation
// still holds; it was not cancelled; and its parent, if any, is running.
func (m *Module) Permitted(ctx context.Context, id string) (bool, error) {
	var admin, ok bool
	var actor, grant string
	err := m.DB.QueryRow(ctx, `SELECT u.role='admin',u.id::text,j.delegation,NOT j.cancel_requested AND (j.parent_id IS NULL OR EXISTS(SELECT 1 FROM jobs p WHERE p.id=j.parent_id AND p.state='running' AND NOT p.cancel_requested))
 FROM jobs j JOIN users u ON u.id=j.actor_id WHERE j.id=$1 AND u.status='active'`, id).Scan(&admin, &actor, &grant, &ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || !ok {
		return false, err
	}
	if admin {
		return true, nil
	}
	return grant != "" && m.Delegated != nil && m.Delegated(ctx, actor, grant), nil
}

// Run owns the worker lifetime. Only one dispatcher per database/schema may run.
// An advisory session lock protects startup recovery from a second dispatcher.
func (m *Module) Run(ctx context.Context) error {
	// The lock lives on a connection of its own, so it never takes one of
	// the pool's from the executions it dispatches.
	conn, err := platform.LockConn(ctx, m.DB, ":wmi.jobs.worker", false)
	if err != nil {
		return err
	}
	if conn == nil {
		return errors.New("Another jobs worker is already running")
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(c)
	}()
	if err = m.recover(ctx); err != nil {
		return err
	}
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	defer stop()
	workerID := platform.ID()
	ticker := time.NewTicker(m.PollInterval)
	defer ticker.Stop()
	defer m.beat.Store(0)
	for {
		if ctx.Err() != nil {
			return nil
		}
		m.beat.Store(time.Now().UnixNano())
		// If the lock-owning connection fails, cancel local work and stop dispatching.
		pingCtx, pingCancel := context.WithTimeout(runCtx, 3*time.Second)
		err = conn.Ping(pingCtx)
		pingCancel()
		// A shutdown can interrupt any query below; that is a clean stop, not a failure.
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("jobs worker lost database connection: %w", err)
		}
		config, err := m.Configuration(runCtx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !config.Paused {
			for i := 0; i < config.Concurrency+4; i++ {
				id, payload, kind, err := m.claim(runCtx, workerID, config.Concurrency-int(m.stuck.Load()), config.tags())
				if errors.Is(err, pgx.ErrNoRows) {
					break
				}
				if err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return err
				}
				workers.Add(1)
				go func() {
					defer workers.Done()
					m.execute(runCtx, workerID, id, kind, payload, time.Duration(config.TimeoutMinutes)*time.Minute)
				}()
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
func (m *Module) recover(ctx context.Context) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Workers run remote executions on their own; Core recovers its own.
	rows, err := tx.Query(ctx, `SELECT id,actor,output FROM jobs WHERE state='running' AND NOT remote FOR UPDATE`)
	if err != nil {
		return err
	}
	type entry struct{ id, actor, output string }
	entries := []entry{}
	for rows.Next() {
		var e entry
		if err = rows.Scan(&e.id, &e.actor, &e.output); err != nil {
			rows.Close()
			return err
		}
		entries = append(entries, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// Only this dispatcher executes jobs, so every lease left by an earlier process is stale.
	if _, err = tx.Exec(ctx, `DELETE FROM job_leases WHERE job_id NOT IN (SELECT id FROM jobs WHERE remote AND state='running')`); err != nil {
		return err
	}
	for _, e := range entries {
		if err = cancelChildren(ctx, tx, e.id); err != nil {
			return err
		}
		var output Output
		if e.output != "" {
			previous, openErr := m.Vault.Open(e.output)
			if openErr == nil {
				fmt.Fprint(&output, previous)
			} else {
				fmt.Fprintln(&output, "Earlier output could not be decrypted.")
			}
		}
		fmt.Fprintln(&output, "\nInterrupted by server restart or worker loss. The engine may have changed. Inspect the resource before submitting a new execution; this job will not be retried automatically.")
		if _, err = tx.Exec(ctx, `UPDATE jobs SET state='failed',interrupted=true,finished_at=now(),output=$1 WHERE id=$2`, m.Vault.Seal(output.String()), e.id); err != nil {
			return err
		}
		if err = audit(ctx, tx, e.actor, "job.recovered", e.id, "failed"); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func (m *Module) claim(ctx context.Context, owner string, limit int, tags []string) (id, payload, kind string, err error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", "", "", err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `WITH next AS (
 SELECT id FROM jobs j WHERE state='pending' AND (j.tag=ANY($3) OR kind IN (`+ownSlots+`) OR kind<>'action.run') AND (run_after IS NULL OR run_after<=now())
 AND (parent_id IS NULL OR EXISTS(SELECT 1 FROM jobs p WHERE p.id=j.parent_id AND p.state='running' AND NOT p.cancel_requested))
 AND ((kind IN (`+ownSlots+`) AND (SELECT count(*) FROM jobs r WHERE r.state='running' AND r.kind=j.kind) < 4)
 OR (kind NOT IN (`+ownSlots+`) AND (SELECT count(*) FROM jobs WHERE state='running' AND NOT remote AND kind NOT IN (`+ownSlots+`)) < $2))
 ORDER BY priority DESC,sequence FOR UPDATE SKIP LOCKED LIMIT 1)
 UPDATE jobs j SET state='running',worker_id=$1,started_at=now() FROM next WHERE j.id=next.id RETURNING j.id,j.payload,j.kind,j.actor`, owner, limit, tags).Scan(&id, &payload, &kind, &actor)
	if err != nil {
		return
	}
	if err = audit(ctx, tx, actor, "job.started", id, "running"); err != nil {
		return
	}
	err = tx.Commit(ctx)
	return
}
func (m *Module) execute(parent context.Context, owner, id, kind, encrypted string, timeout time.Duration) {
	began := time.Now()
	ctx, cancel := context.WithTimeout(WithCurrent(parent, id), timeout)
	defer cancel()
	var output Output
	fmt.Fprintln(&output, "Execution started. You may leave this page.")
	done := make(chan error, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- errors.New("Execution handler failed unexpectedly")
			}
		}()
		permitted, err := m.Permitted(ctx, id)
		if err != nil || !permitted {
			done <- errors.New("Execution authorization could not be confirmed; no operation was started")
			return
		}
		payload, err := m.Vault.Open(encrypted)
		if err != nil {
			done <- errors.New("Execution payload could not be decrypted")
			return
		}
		handler, ok := m.handlers[kind]
		if !ok {
			done <- errors.New("Execution type is no longer available")
			return
		}
		done <- handler(context.WithValue(ctx, executionKey{}, id), json.RawMessage(payload), &output)
	}()
	ticker := time.NewTicker(m.PollInterval)
	defer ticker.Stop()
	var result error
	// abandoned is set when the handler did not return in time; its
	// resource leases are released only once it does.
	abandoned := false
wait:
	for {
		select {
		case result = <-done:
			break wait
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 3*time.Second)
			var requested bool
			text := output.String()
			err := m.DB.QueryRow(checkCtx, `UPDATE jobs SET output=$1,progress=COALESCE($4::jsonb,progress) WHERE id=$2 AND state='running' AND worker_id=$3 RETURNING cancel_requested`,
				m.Vault.Seal(text), id, owner, progressJSON(text)).Scan(&requested)
			checkCancel()
			if err != nil || requested {
				cancel()
			}
		case <-ctx.Done():
			// Handlers must honor context cancellation. One that does not
			// would hold its execution slot forever and starve the queue, so
			// after a grace period it is recorded as failed; its resource
			// leases stay until it exits.
			grace := time.NewTimer(m.stopGrace())
			select {
			case result = <-done:
				grace.Stop()
			case <-grace.C:
				abandoned = true
				m.stuck.Add(1)
				result = fmt.Errorf("The execution did not stop within %s of being stopped or timing out, so it was marked failed. Its work may still be running in Core; its resources stay locked, and it keeps its execution slot, until it ends.", m.stopGrace())
				go func() {
					<-done
					m.stuck.Add(-1)
					c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_, _ = m.DB.Exec(c, `DELETE FROM job_leases WHERE job_id=$1`, id)
				}()
			}
			break wait
		}
	}
	if result != nil {
		fmt.Fprintln(&output, "\n"+result.Error())
	}
	state := "succeeded"
	interrupted := false
	if result != nil {
		state = "failed"
	}
	if ctx.Err() != nil {
		state = "failed"
		fmt.Fprintln(&output, "Execution stopped or timed out. Inspect the engine before retrying; some changes may already have been applied.")
	}
	if parent.Err() != nil {
		interrupted = true
	}
	finishCtx, finishCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer finishCancel()
	tx, err := m.DB.Begin(finishCtx)
	if err != nil {
		log.Printf("Execution %s final state could not be saved", id)
		return
	}
	defer tx.Rollback(finishCtx)
	var requested bool
	var actor string
	err = tx.QueryRow(finishCtx, `SELECT cancel_requested,actor FROM jobs WHERE id=$1 AND state='running' AND worker_id=$2 FOR UPDATE`, id, owner).Scan(&requested, &actor)
	if err != nil {
		return
	}
	if requested {
		state = "cancelled"
		fmt.Fprintln(&output, "Cancellation requested. External engine changes are not rolled back; verify the resource before retrying.")
	}
	fmt.Fprintln(&output, "\nExecution "+state+".")
	text := output.String()
	if _, err = tx.Exec(finishCtx, `UPDATE jobs SET state=$1,output=$2,interrupted=$3,finished_at=now(),progress=COALESCE($5::jsonb,progress) WHERE id=$4`, state, m.Vault.Seal(text), interrupted, id, progressJSON(text)); err != nil {
		return
	}
	if !abandoned {
		if _, err = tx.Exec(finishCtx, `DELETE FROM job_leases WHERE job_id=$1`, id); err != nil {
			return
		}
	}
	if err = audit(finishCtx, tx, actor, "job.finished", id, state); err != nil {
		return
	}
	if err = tx.Commit(finishCtx); err != nil {
		log.Printf("Execution %s final state could not be committed", id)
		return
	}
	m.ended(kind, state, time.Since(began), false)
}

// ended tells Finished and Observe that an execution ended.
func (m *Module) ended(kind, state string, took time.Duration, remote bool) {
	if m.Finished != nil {
		go m.Finished(kind, state)
	}
	if m.Observe != nil {
		m.Observe(kind, state, took, remote)
	}
}
