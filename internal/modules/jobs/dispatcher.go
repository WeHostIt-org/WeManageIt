package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

// Health is the dispatcher's state, for readiness probes and the
// Executions page: whether this Core leads, why not, and what holds its
// execution slots.
type Health struct {
	// State is starting, running, standby (another session holds the
	// dispatcher's lock), failing (it stopped on an error and retries) or
	// stopped (Core is shutting down).
	State  string `json:"state"`
	Leader bool   `json:"leader"`
	// Error is why it is not leading or not dispatching, when it is not.
	Error string `json:"error,omitempty"`
	// Holder describes the database session that holds the lock, in
	// standby.
	Holder string    `json:"holder,omitempty"`
	Since  time.Time `json:"since"`
	// Heartbeat is when it last looked for work.
	Heartbeat *time.Time `json:"heartbeat,omitempty"`
	// Restarts counts how often it stopped on an error and started again.
	Restarts int `json:"restarts"`
	// Running is how many executions this Core runs now.
	Running int `json:"running"`
	// Stuck are handlers that did not return after being stopped.
	Stuck []Stuck `json:"stuck,omitempty"`
	// Repaired counts running executions found with nothing running them,
	// and finished, since Core started.
	Repaired int `json:"repaired"`
}

// Stuck is a handler that did not return within StopGrace of being
// stopped. Its execution is recorded as failed. It keeps its slot for
// StuckHold, then stops counting against the limit, but runs on in Core
// until it returns or Core restarts.
type Stuck struct {
	ID    string    `json:"id"`
	Label string    `json:"label"`
	Since time.Time `json:"since"`
	// Holding is set while it still takes an execution slot.
	Holding bool `json:"holding"`
}

// dispatcher is the state the supervisor, the dispatch loop, executions
// and the watchdog share.
type dispatcher struct {
	mu     sync.Mutex
	health Health
	// live are the executions this process runs now, by ID.
	live map[string]bool
	// stuck are handlers that did not return, by execution ID.
	stuck map[string]*Stuck
	// unsaved are final states an execution could not save; the
	// watchdog saves them.
	unsaved map[string]final
	// logged is the last error logged, so a failure that repeats is
	// logged once.
	logged string
}

type final struct {
	state, output string
	interrupted   bool
}

func (m *Module) state() *dispatcher {
	m.once.Do(func() {
		m.d = &dispatcher{live: map[string]bool{}, stuck: map[string]*Stuck{}, unsaved: map[string]final{}, health: Health{State: "starting", Since: time.Now()}}
	})
	return m.d
}

// Health reports the dispatcher's state now.
func (m *Module) Health() Health {
	d := m.state()
	d.mu.Lock()
	defer d.mu.Unlock()
	h := d.health
	if beat := m.Heartbeat(); !beat.IsZero() {
		h.Heartbeat = &beat
	}
	h.Running = len(d.live)
	h.Stuck = make([]Stuck, 0, len(d.stuck))
	for _, s := range d.stuck {
		h.Stuck = append(h.Stuck, *s)
	}
	sort.Slice(h.Stuck, func(i, j int) bool { return h.Stuck[i].Since.Before(h.Stuck[j].Since) })
	return h
}

// Problem says why the dispatcher cannot run executions now, and what to
// do; "" when it can. stale is how long it may go without looking for
// work.
func (m *Module) Problem(stale time.Duration) (problem, action string) {
	if problem, action = m.leading(stale); problem != "" {
		return problem, action
	}
	for _, s := range m.Health().Stuck {
		if !s.Holding {
			return fmt.Sprintf("the handler of “%s” has not returned since it was stopped %s ago; it no longer takes a slot but still runs inside Core", s.Label, time.Since(s.Since).Round(time.Second)),
				"Restart Core to end it, and inspect what it was changing"
		}
	}
	return "", ""
}

// leading says why this Core is not dispatching executions now; "" when
// it is.
func (m *Module) leading(stale time.Duration) (problem, action string) {
	h := m.Health()
	switch {
	case h.State == "standby":
		return "this Core is not the jobs dispatcher: " + h.Error, "If no other Core uses this database, end that session (pg_terminate_backend) or restart PostgreSQL; this Core takes over within seconds"
	case !h.Leader && h.Error != "":
		return "the jobs dispatcher is not running: " + h.Error, "It retries on its own; check DATABASE_URL, PostgreSQL and Core's log"
	case !h.Leader || h.Heartbeat == nil:
		return "the jobs dispatcher has not started yet", "It starts with Core; if Core just started, wait. Otherwise check Core's log"
	case h.Error != "":
		return "the jobs dispatcher cannot look for work: " + h.Error, "It retries every poll; check Core's log and the database"
	case time.Since(*h.Heartbeat) > stale:
		return "the jobs dispatcher last looked for work " + time.Since(*h.Heartbeat).Round(time.Second).String() + " ago", "Check Core's log and the database: the dispatcher may be blocked"
	}
	return "", ""
}

// setHealth records a change of state, and logs a new error once.
func (m *Module) setHealth(fn func(h *Health)) {
	d := m.state()
	d.mu.Lock()
	before := d.health.State
	fn(&d.health)
	if d.health.State != before {
		d.health.Since = time.Now()
	}
	msg := ""
	if d.health.Error != "" {
		msg = d.health.State + ": " + d.health.Error
	}
	state, errText := d.health.State, d.health.Error
	logIt := msg != "" && msg != d.logged
	d.logged = msg
	d.mu.Unlock()
	if logIt {
		level := slog.LevelInfo
		if state == "failing" {
			level = slog.LevelError
		}
		slog.Log(context.Background(), level, "Jobs dispatcher state changed", "state", state, "error", errText)
	}
}

// standbyError is returned when another database session holds the
// dispatcher's lock.
type standbyError struct{ holder string }

func (e *standbyError) Error() string {
	if e.holder == "" {
		return "another database session holds the dispatcher's lock"
	}
	return "the dispatcher's lock is held by " + e.holder
}

// Run owns the dispatcher's lifetime. One Core per database schema leads:
// it holds an advisory lock on a connection of its own. A Core that cannot
// take the lock waits and tries again; one that loses its connection, or
// fails, starts over after a pause. Run returns when ctx ends.
func (m *Module) Run(ctx context.Context) error {
	pause := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := m.lead(ctx)
		if ctx.Err() != nil {
			break
		}
		if time.Since(started) > time.Minute {
			pause = time.Second
		}
		var standby *standbyError
		wait := pause
		if errors.As(err, &standby) {
			m.setHealth(func(h *Health) { h.State, h.Leader, h.Error, h.Holder = "standby", false, err.Error(), standby.holder })
			wait = min(m.retry(), 5*time.Second)
		} else {
			if err == nil {
				err = errors.New("it stopped without an error")
			}
			m.setHealth(func(h *Health) {
				h.State, h.Leader, h.Error, h.Holder = "failing", false, err.Error(), ""
				h.Restarts++
			})
			// The pause counts from the start of the attempt: one that waited
			// a slow database out has given it that time already.
			wait = max(pause-time.Since(started), min(pause, time.Second))
			pause = min(pause*2, 30*time.Second)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	m.setHealth(func(h *Health) { h.State, h.Leader, h.Error, h.Holder = "stopped", false, "", "" })
	return nil
}

// retry is how long a dispatcher in standby waits before trying the lock
// again.
func (m *Module) retry() time.Duration {
	if m.PollInterval > 0 {
		return max(m.PollInterval, 50*time.Millisecond)
	}
	return time.Second
}

// lockHolder describes the session that holds the dispatcher's lock.
func (m *Module) lockHolder(ctx context.Context) string {
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var pid int
	var app, addr string
	var since time.Time
	err := m.DB.QueryRow(c, `SELECT a.pid,COALESCE(a.application_name,''),COALESCE(host(a.client_addr),'a local socket'),a.backend_start
 FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid
 WHERE l.locktype='advisory' AND l.granted AND l.objsubid=1 AND l.database=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND ((l.classid::bigint<<32)|l.objid::bigint)=hashtext(current_schema() || ':wmi.jobs.worker')::bigint LIMIT 1`).Scan(&pid, &app, &addr, &since)
	if err != nil {
		return ""
	}
	if app == "" {
		app = "an unnamed client"
	}
	return fmt.Sprintf("PostgreSQL session %d (%s from %s, connected since %s)", pid, app, addr, since.UTC().Format("2006-01-02 15:04:05 UTC"))
}

// track records that this process runs execution id.
func (m *Module) track(id string, running bool) {
	d := m.state()
	d.mu.Lock()
	if running {
		d.live[id] = true
	} else {
		delete(d.live, id)
	}
	d.mu.Unlock()
}

// abandon records a handler that did not return after being stopped. It
// holds a slot for StuckHold; returned is called once it returns.
func (m *Module) abandon(id string, done <-chan error) {
	d := m.state()
	var label string
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = m.DB.QueryRow(c, `SELECT label FROM jobs WHERE id=$1`, id).Scan(&label)
	cancel()
	s := &Stuck{ID: id, Label: label, Since: time.Now(), Holding: true}
	d.mu.Lock()
	d.stuck[id] = s
	d.mu.Unlock()
	m.stuck.Add(1)
	// release stops it counting against the limit, once.
	release := func() {
		d.mu.Lock()
		holding := s.Holding
		s.Holding = false
		d.mu.Unlock()
		if holding {
			m.stuck.Add(-1)
		}
	}
	go func() {
		hold := time.NewTimer(m.stuckHold())
		defer hold.Stop()
		select {
		case <-done:
		case <-hold.C:
			release()
			slog.Warn("Execution has not returned after it was stopped; it no longer takes an execution slot, but runs on in Core until it returns or Core restarts", "job_id", id, "label", label, "after", m.stopGrace()+m.stuckHold())
			<-done
		}
		release()
		d.mu.Lock()
		delete(d.stuck, id)
		d.mu.Unlock()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.DB.Exec(c, `DELETE FROM job_leases WHERE job_id=$1`, id)
	}()
}

func (m *Module) stuckHold() time.Duration {
	if m.StuckHold > 0 {
		return m.StuckHold
	}
	return 15 * time.Minute
}

// unsave keeps a final state that could not be saved, for the watchdog.
func (m *Module) unsave(id string, f final) {
	d := m.state()
	d.mu.Lock()
	d.unsaved[id] = f
	d.mu.Unlock()
}

// reconcile is the watchdog: Core's running executions must each have a
// handler in this process, the only dispatcher. One that has none (its
// final state was not saved, or it was started by an earlier dispatcher)
// would hold its slot forever; it is finished, with the state it ended
// in when that is known.
func (m *Module) reconcile(ctx context.Context) error {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM jobs WHERE state='running' AND NOT remote`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	d := m.state()
	for _, id := range ids {
		d.mu.Lock()
		live := d.live[id]
		f, known := d.unsaved[id]
		d.mu.Unlock()
		if live {
			continue
		}
		if !known {
			f = final{state: "failed", interrupted: true, output: "\nCore found this execution marked running with nothing running it: its final state was lost, or an earlier dispatcher started it. Its outcome is unknown. Inspect the resource before submitting a new execution; it will not be retried automatically.\n\nExecution failed.\n"}
		}
		saved, err := m.finishLost(ctx, id, f, known)
		if err != nil {
			return err
		}
		d.mu.Lock()
		delete(d.unsaved, id)
		if saved {
			d.health.Repaired++
		}
		d.mu.Unlock()
		if saved {
			slog.WarnContext(ctx, "Jobs watchdog: execution was running with nothing running it; recorded its final state", "job_id", id, "state", f.state)
		}
	}
	return nil
}

// finishLost records the final state of a running execution nothing runs.
// With replace, f.output is its whole output; otherwise it is appended.
func (m *Module) finishLost(ctx context.Context, id string, f final, replace bool) (bool, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var actor, sealed string
	err = tx.QueryRow(ctx, `SELECT actor,output FROM jobs WHERE id=$1 AND state='running' AND NOT remote FOR UPDATE`, id).Scan(&actor, &sealed)
	if err != nil {
		return false, nil
	}
	text := f.output
	if !replace {
		var output Output
		if sealed != "" {
			if previous, err := m.Vault.Open(sealed); err == nil {
				fmt.Fprint(&output, previous)
			}
		}
		fmt.Fprint(&output, f.output)
		text = output.String()
	}
	if _, err = tx.Exec(ctx, `UPDATE jobs SET state=$2,interrupted=$3,finished_at=now(),output=$4 WHERE id=$1`, id, f.state, f.interrupted, m.Vault.Seal(text)); err != nil {
		return false, err
	}
	if err = cancelChildren(ctx, tx, id); err != nil {
		return false, err
	}
	d := m.state()
	d.mu.Lock()
	_, stuck := d.stuck[id]
	d.mu.Unlock()
	if !stuck {
		if _, err = tx.Exec(ctx, `DELETE FROM job_leases WHERE job_id=$1`, id); err != nil {
			return false, err
		}
	}
	if err = audit(ctx, tx, actor, "job.finished", id, f.state); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	m.forget(ctx, id)
	return true, nil
}

// stuckHolding lists, for reasons, the stopped handlers that still take a
// shared slot.
func (m *Module) stuckHolding() []string {
	h := m.Health()
	var out []string
	for _, s := range h.Stuck {
		if s.Holding {
			out = append(out, "“"+s.Label+"” (stopped, its handler has not returned)")
		}
	}
	return out
}

func quoteAll(labels []string) string {
	switch len(labels) {
	case 0:
		return ""
	case 1:
		return labels[0]
	}
	return strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1]
}
