package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/shared"
	"wemanageit/internal/platform/tenant"
)

type Handler func(context.Context, json.RawMessage, io.Writer) error

// Change is an execution about to be queued, as the change calendar sees
// it: Payload is its JSON.
type Change struct {
	Kind, Resource, Label string
	Payload               []byte
	Actor                 platform.User
}
type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// handlersMu guards handlers and limits: tests register handlers while
	// the dispatcher runs.
	handlersMu sync.RWMutex
	handlers   map[string]Handler
	// limits are the execution timeouts of handlers that bound their own
	// work (HandleLong).
	limits       map[string]time.Duration
	routes       map[string]func(string, []byte) Options
	inspectors   map[string]inspector
	scrubbers    []func(ctx context.Context, id string)
	PollInterval time.Duration
	// Finished, when set, is called after an execution ends with its kind
	// and final state (succeeded, failed or cancelled).
	Finished func(kind, state string)
	// Ended, when set, is called after an execution Core or a worker ran
	// ends, with its ID, kind and final state, for WeManageIt Event
	// triggers.
	Ended func(id, kind, state string)
	// Trace, when set, starts a span for an execution Core runs; the
	// function it returns ends the span with the final state.
	Trace func(ctx context.Context, kind, id string) (context.Context, func(state string))
	// Observe, when set, is called after an execution ends with its kind,
	// final state, how long it ran (negative when it never started) and
	// whether a worker ran it, for metrics.
	Observe func(kind, state string, took time.Duration, remote bool)
	// Gate, when set, asks the change calendar whether an execution may be
	// queued now (freeze windows). It returns an error to refuse, and how
	// to record the change once the execution is queued, in the same
	// transaction.
	Gate func(ctx context.Context, tx pgx.Tx, c Change) (record func(jobID string) error, err error)
	// Delegated confirms, when an execution starts, that its actor still
	// holds the permission or right that let them queue it.
	Delegated func(ctx context.Context, actorID, grant string) bool
	// TenantFlowRuns, when set, are the most Flow runs a tenant may have
	// running at once, for the tenants that have such a limit.
	TenantFlowRuns func(ctx context.Context) map[int64]int64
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
	// StuckHold is how long such a handler keeps its slot; after it, the
	// handler stops counting so it cannot starve the queue, and readiness
	// reports it until it returns. Fifteen minutes when zero.
	StuckHold time.Duration
	once      sync.Once
	d         *dispatcher
	// masks are the values hidden in each running execution's output.
	masks masks
}

// ownSlots are kinds counted apart from the shared concurrency limit, up
// to four running each (Flow runs: Settings.FlowSlots): Procedure and
// Flow runs, which wait on their child executions, host runs of Scripts,
// which wait on Servers' agents, and plugin installs, which a person waits
// for and which must not queue behind background work.
const ownSlots = `'procedure.run','flow.run','plugin.install','action.host'`

// checkGrace is how long an execution keeps running while its periodic
// output and cancellation check fails (the database is slow or
// unreachable) before it is stopped.
const checkGrace = 30 * time.Second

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

func (m *Module) Handle(kind string, h Handler) {
	m.handlersMu.Lock()
	defer m.handlersMu.Unlock()
	m.handlers[kind] = h
}

// handler is the handler registered for kind.
func (m *Module) handler(kind string) (Handler, bool) {
	m.handlersMu.RLock()
	defer m.handlersMu.RUnlock()
	h, ok := m.handlers[kind]
	return h, ok
}

// limit is the execution timeout HandleLong set for kind; zero for others.
func (m *Module) limit(kind string) time.Duration {
	m.handlersMu.RLock()
	defer m.handlersMu.RUnlock()
	return m.limits[kind]
}

// HandleLong registers a handler that bounds its own work, such as a
// remediation run whose every step has a time limit: its executions get
// limit instead of the execution timeout when that is longer. Register
// handlers before the worker runs.
func (m *Module) HandleLong(kind string, h Handler, limit time.Duration) {
	m.handlersMu.Lock()
	defer m.handlersMu.Unlock()
	m.handlers[kind] = h
	if m.limits == nil {
		m.limits = map[string]time.Duration{}
	}
	m.limits[kind] = limit
}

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

// lead runs one term as the dispatcher: it takes the lock, recovers what
// an earlier dispatcher left running, and looks for work every poll until
// ctx ends or its lock connection fails. Errors reading settings or
// claiming are reported in Health and retried at the next poll.
func (m *Module) lead(ctx context.Context) error {
	// The lock lives on a connection of its own, so it never takes one of
	// the pool's from the executions it dispatches.
	conn, err := platform.LockConn(ctx, m.DB, ":wmi.jobs.worker", false)
	if err != nil {
		return fmt.Errorf("could not open its database connection: %w", err)
	}
	if conn == nil {
		return &standbyError{holder: m.lockHolder(ctx)}
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(c)
	}()
	if err = m.recover(ctx); err != nil {
		return fmt.Errorf("could not recover interrupted executions: %w", err)
	}
	m.setHealth(func(h *Health) { h.State, h.Leader, h.Error, h.Holder = "running", true, "", "" })
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	defer stop()
	workerID := platform.ID()
	ticker := time.NewTicker(m.PollInterval)
	defer ticker.Stop()
	defer m.beat.Store(0)
	// A queued execution published through the Valkey add-on wakes the
	// dispatcher before its next poll.
	woken := make(chan struct{}, 1)
	defer shared.Handle(shared.TopicJobs, func(string) {
		select {
		case woken <- struct{}{}:
		default:
		}
	})()
	var checked time.Time
	for {
		if ctx.Err() != nil {
			return nil
		}
		// If the lock-owning connection fails, cancel local work and stop dispatching.
		pingCtx, pingCancel := context.WithTimeout(runCtx, 3*time.Second)
		err = conn.Ping(pingCtx)
		pingCancel()
		// A shutdown can interrupt any query below; that is a clean stop, not a failure.
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("lost its database connection: %w", err)
		}
		if err = m.poll(runCtx, workerID, &workers, &checked); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			m.setHealth(func(h *Health) { h.Error = err.Error() })
		} else {
			m.beat.Store(time.Now().UnixNano())
			m.setHealth(func(h *Health) { h.Error = "" })
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case <-woken:
		}
	}
}

// poll starts the executions that may start now and, every few polls,
// finishes running executions that nothing runs.
func (m *Module) poll(ctx context.Context, workerID string, workers *sync.WaitGroup, checked *time.Time) error {
	if time.Since(*checked) >= m.watchEvery() {
		if err := m.reconcile(ctx); err != nil {
			return fmt.Errorf("could not check the running executions: %w", err)
		}
		*checked = time.Now()
	}
	config, err := m.Configuration(ctx)
	if err != nil {
		return fmt.Errorf("could not read the execution settings: %w", err)
	}
	if config.Paused {
		return nil
	}
	timeout := time.Duration(config.TimeoutMinutes) * time.Minute
	for i := 0; i < config.Concurrency+8; i++ {
		id, payload, kind, owner, err := m.claimOwned(ctx, workerID, config.Concurrency-int(m.stuck.Load()), config.tags(), config.ownLimit("flow.run"))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("could not start the next execution: %w", err)
		}
		// Tracked before the next reconcile, which runs on this goroutine.
		m.track(id, true)
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer m.track(id, false)
			// The execution runs as the tenant it was queued for, read from
			// its row: the dispatcher's own context carries none.
			m.execute(tenant.With(ctx, owner), workerID, id, kind, payload, max(timeout, m.limit(kind)))
		}()
	}
	return nil
}

// watchEvery is how often the watchdog checks running executions.
func (m *Module) watchEvery() time.Duration {
	return min(max(10*m.PollInterval, 100*time.Millisecond), 10*time.Second)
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
func (m *Module) claim(ctx context.Context, owner string, limit int, tags []string, flowSlots int) (id, payload, kind string, err error) {
	id, payload, kind, _, err = m.claimOwned(ctx, owner, limit, tags, flowSlots)
	return
}

// tenantCaps are TenantFlowRuns as query parameters.
func (m *Module) tenantCaps(ctx context.Context) (ids, most []int64) {
	ids, most = []int64{}, []int64{}
	if m.TenantFlowRuns != nil {
		for id, n := range m.TenantFlowRuns(ctx) {
			ids, most = append(ids, id), append(most, n)
		}
	}
	return
}

// claimOwned claims the next execution and returns the tenant it belongs to.
//
// Slots are shared fairly between tenants: among executions that may start,
// the tenant with the fewest running executions in the same slots goes first,
// and only then priority and age decide, so a tenant that queues a thousand
// Flow runs, at whatever priority, never holds up another's. With one
// tenant this is priority and age, as before. A Flow another Flow called is
// not held to its tenant's limit: its caller waits for it.
func (m *Module) claimOwned(ctx context.Context, owner string, limit int, tags []string, flowSlots int) (id, payload, kind string, of tenant.ID, err error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", "", "", 0, err
	}
	defer tx.Rollback(ctx)
	var actor string
	capped, most := m.tenantCaps(ctx)
	err = tx.QueryRow(ctx, `WITH busy AS (SELECT tenant_id,CASE WHEN kind IN (`+ownSlots+`) THEN kind ELSE '' END AS pool,count(*) AS n FROM jobs WHERE state='running' AND (NOT remote OR kind IN (`+ownSlots+`)) GROUP BY 1,2), next AS (
 SELECT j.id FROM jobs j LEFT JOIN busy b ON b.tenant_id=j.tenant_id AND b.pool=CASE WHEN j.kind IN (`+ownSlots+`) THEN j.kind ELSE '' END WHERE j.state='pending' AND (j.tag=ANY($3) OR j.kind IN (`+ownSlots+`) OR j.kind<>'action.run') AND (run_after IS NULL OR run_after<=now())
 AND (parent_id IS NULL OR EXISTS(SELECT 1 FROM jobs p WHERE p.id=j.parent_id AND p.state='running' AND NOT p.cancel_requested))
 AND ((j.kind IN (`+ownSlots+`) AND (SELECT count(*) FROM jobs r WHERE r.state='running' AND r.kind=j.kind) < CASE WHEN j.kind='flow.run' THEN $4 ELSE 4 END)
 OR (j.kind NOT IN (`+ownSlots+`) AND (SELECT count(*) FROM jobs WHERE state='running' AND NOT remote AND kind NOT IN (`+ownSlots+`)) < $2))
 AND (j.kind<>'flow.run' OR j.parent_id IS NOT NULL OR COALESCE(b.n,0)<COALESCE((SELECT c.most FROM unnest($5::bigint[],$6::bigint[]) AS c(id,most) WHERE c.id=j.tenant_id),9223372036854775807))
 ORDER BY COALESCE(b.n,0),priority DESC,sequence FOR UPDATE OF j SKIP LOCKED LIMIT 1)
 UPDATE jobs j SET state='running',worker_id=$1,started_at=now() FROM next WHERE j.id=next.id RETURNING j.id,j.payload,j.kind,j.actor,j.tenant_id`, owner, limit, tags, flowSlots, capped, most).Scan(&id, &payload, &kind, &actor, &of)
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
	traced := "failed"
	if m.Trace != nil {
		var end func(string)
		ctx, end = m.Trace(ctx, kind, id)
		defer func() { end(traced) }()
	}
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
		// An archived tenant's queued executions fail without starting.
		if platform.TenantArchived(ctx, m.DB, tenant.Of(ctx)) {
			done <- errors.New("This execution's tenant is archived, so its work does not run; no operation was started")
			return
		}
		payload, err := m.Vault.Open(encrypted)
		if err != nil {
			done <- errors.New("Execution payload could not be decrypted")
			return
		}
		handler, ok := m.handler(kind)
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
	// failing is when the output and cancellation check started failing;
	// zero while it succeeds.
	var failing time.Time
wait:
	for {
		select {
		case result = <-done:
			break wait
		case <-ticker.C:
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 3*time.Second)
			var requested bool
			text := m.MaskText(checkCtx, id, output.String())
			err := m.DB.QueryRow(checkCtx, `UPDATE jobs SET output=$1,progress=COALESCE($4::jsonb,progress) WHERE id=$2 AND state='running' AND worker_id=$3 RETURNING cancel_requested`,
				m.Vault.Seal(text), id, owner, progressJSON(text)).Scan(&requested)
			checkCancel()
			switch {
			case requested || errors.Is(err, pgx.ErrNoRows):
				// Cancelled, or no longer this worker's to run.
				cancel()
			case err == nil:
				failing = time.Time{}
			case failing.IsZero():
				// A slow commit or a busy pool is retried at the next poll
				// rather than stopping the execution.
				failing = time.Now()
			case time.Since(failing) >= checkGrace:
				// Still failing: whether it was cancelled cannot be known.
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
				result = fmt.Errorf("The execution did not stop within %s of being stopped or timing out, so it was marked failed. Its work may still be running in Core; its resources stay locked until it ends, and it keeps its execution slot for up to %s.", m.stopGrace(), m.stuckHold())
				m.abandon(id, done)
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
	// Core lost track of agent work the handler waited on (its Server
	// dropped or its agent stopped reporting): the outcome is unknown, as
	// after a restart, and callers must not take it for a plain failure.
	// So is that of a handler that never returned.
	if parent.Err() != nil || abandoned || errors.Is(result, agentprotocol.ErrOutcomeUnknown) {
		interrupted = true
	}
	state, err := m.save(owner, id, state, interrupted, abandoned, &output)
	if state != "" {
		traced = state
	}
	if err != nil {
		// Left running, it would hold its slot until Core restarts; the
		// watchdog saves it instead.
		slog.ErrorContext(ctx, "Execution final state could not be saved; the jobs watchdog will record it", "job_id", id, "error", err)
		fmt.Fprintln(&output, "\nExecution "+state+".")
		m.unsave(id, final{state: state, output: m.MaskText(context.Background(), id, output.String()), interrupted: interrupted})
		return
	}
	if state != "" {
		m.ended(kind, state, time.Since(began), false)
		m.endedJob(id, kind, state)
	}
}

// endedJob tells Ended that an execution ended.
func (m *Module) endedJob(id, kind, state string) {
	if m.Ended != nil {
		go m.Ended(id, kind, state)
	}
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

// save records an execution's final state, and returns it ("" when the
// execution is no longer this worker's to finish).
func (m *Module) save(owner, id, state string, interrupted, abandoned bool, output *Output) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return state, err
	}
	defer tx.Rollback(ctx)
	var requested bool
	var actor string
	err = tx.QueryRow(ctx, `SELECT cancel_requested,actor FROM jobs WHERE id=$1 AND state='running' AND worker_id=$2 FOR UPDATE`, id, owner).Scan(&requested, &actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return state, err
	}
	if requested {
		state = "cancelled"
		fmt.Fprintln(output, "Cancellation requested. External engine changes are not rolled back; verify the resource before retrying.")
	}
	text := m.MaskText(ctx, id, output.String()+"\nExecution "+state+".\n")
	if _, err = tx.Exec(ctx, `UPDATE jobs SET state=$1,output=$2,interrupted=$3,finished_at=now(),progress=COALESCE($5::jsonb,progress) WHERE id=$4`, state, m.Vault.Seal(text), interrupted, id, progressJSON(text)); err != nil {
		return state, err
	}
	if !abandoned {
		if _, err = tx.Exec(ctx, `DELETE FROM job_leases WHERE job_id=$1`, id); err != nil {
			return state, err
		}
	}
	if err = audit(ctx, tx, actor, "job.finished", id, state); err != nil {
		return state, err
	}
	if err = tx.Commit(ctx); err != nil {
		return state, err
	}
	m.forget(ctx, id)
	return state, nil
}

// Kinds lists the execution kinds with a handler, sorted.
func (m *Module) Kinds() []string {
	m.handlersMu.RLock()
	defer m.handlersMu.RUnlock()
	out := make([]string, 0, len(m.handlers))
	for k := range m.handlers {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// ClaimForTest claims the next execution as the dispatcher would, without
// running it, and returns its tenant.
func (m *Module) ClaimForTest(ctx context.Context, flowSlots int) (tenant.ID, bool, error) {
	_, _, _, of, err := m.claimOwned(ctx, platform.ID(), 1, []string{""}, flowSlots)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return of, err == nil, err
}
