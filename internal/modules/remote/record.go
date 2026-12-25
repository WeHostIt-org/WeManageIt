package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Recording limits that are not settings.
const (
	// stepEvery is how often pending output is masked and let through to
	// watchers and the store.
	stepEvery = 250 * time.Millisecond
	// flushEvery is how often what was let through is stored.
	flushEvery = 2 * time.Second
	// flushBytes stores early once this much is waiting.
	flushBytes = 256 << 10
	// maxPending is how much may wait in memory: past it the recording
	// cannot keep up and fails.
	maxPending = 8 << 20
	// heartbeat marks a quiet recording as alive, so the sweeper can tell
	// it from one a stopped Core left behind.
	heartbeat = 5 * time.Minute
	// watchBacklog is how much recent masked output a new watcher gets.
	watchBacklog = 128 << 10
)

// Begin starts tracking a terminal (terminals.Recorder): every Remote
// Access session gets a session row, and a terminal is recorded when the
// recording settings or its connection say so. A terminal that must be
// recorded and cannot be is refused here. Every terminal is followed, so
// that a rule that changes while it runs applies to it (applyRules).
func (m *Module) Begin(r *http.Request, st terminals.RecordingStart) (terminals.Recording, error) {
	ctx := r.Context()
	launch := st.Remote != nil
	u := platform.CurrentUser(r)
	rec := &recording{m: m, tenant: tenant.Of(ctx), stop: st.Stop, announce: st.Announce, launch: launch,
		start: m.now().UTC().Truncate(time.Microsecond), startMono: time.Now(), lastInput: time.Now(), envID: st.Info.EnvironmentID,
		user: u.Username, userID: u.ID, terminal: st.Info.ID, wake: make(chan struct{}, 1), done: make(chan struct{}), finished: make(chan struct{})}
	// A terminal opened any other way than from a connection is listed
	// under its Server's own connection, so Watch access on Servers covers
	// it (item: sessions not opened from a connection).
	rec.conn, rec.name, rec.target, rec.protocol = inventoryPrefix+st.Info.EnvironmentID, st.Info.Name, st.Info.Environment, "ssh"
	if launch {
		rec.conn, rec.name, rec.protocol, rec.host = st.Remote.ID, st.Remote.Name, st.Remote.Protocol, st.Remote.Host
		if st.Remote.Host != "" && !isAssist(rec.conn) {
			rec.target = st.Remote.Host
		}
	} else if st.Info.Target == "container" {
		rec.target, rec.protocol = st.Info.Environment+" / "+st.Info.Container, "container"
	}
	// pol is what the access policies set: the launched connection's, or
	// for any other terminal the Server's own connection's.
	pol := st.Remote
	if !launch {
		pol = st.Policy
	}
	rule, err := m.rule(ctx, rec)
	if err != nil {
		return nil, &terminals.RemoteError{Status: 500, Message: "Could not load the recording settings"}
	}
	if pol != nil && pol.RecordingRequired && !rule.required {
		rule.required, rule.record = true, true
	}
	if isAssist(rec.conn) && rule.record && !st.Remote.RecordingRequired {
		return nil, &terminals.RemoteError{Status: 409, Message: errAssistRecording}
	}
	if rule.record {
		if skipped := m.canRecord(ctx, rule); skipped != "" {
			if rule.required {
				return nil, &terminals.RemoteError{Status: 503, Message: skipped + ", and this session must be recorded. Ask an administrator."}
			}
			rule.record, rule.skipped = false, skipped
		}
	}
	// Followed before the access request is checked again: a revocation
	// that commits after this check finds the session and ends it, one
	// that committed before is seen here.
	m.follow(rec)
	if pol != nil && pol.Grant != "" && !m.grantActive(ctx, pol.Grant) {
		m.unfollow(rec)
		return nil, &terminals.RemoteError{Status: 403, Message: "The access request for this connection ended"}
	}
	if launch || rule.record {
		if err = rec.track(ctx, r, rule, st.Cols, st.Rows, "remote.session.start"); err != nil {
			m.unfollow(rec)
			return nil, &terminals.RemoteError{Status: 500, Message: "Could not start the session"}
		}
	}
	go rec.loop()
	if !launch {
		// A terminal opened on a Server from the Terminals page uses the
		// person's Connect access to the Server's own connection, for
		// access reviews.
		go func() {
			uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			m.used(uctx, platform.User{ID: rec.userID}, inventoryPrefix+rec.envID)
		}()
	}
	if pol != nil {
		rec.setLimits(pol.MaxDuration, pol.IdleTimeout, pol.Until)
	}
	return rec, nil
}

// grantActive reports whether an access request still gives access.
func (m *Module) grantActive(ctx context.Context, id string) bool {
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT state='approved' AND revoked_at IS NULL AND expires_at>now() FROM remote_access_requests WHERE id::text=$1 AND tenant_id=$2`,
		id, int64(tenant.Of(ctx))).Scan(&ok)
	return err == nil && ok
}

// limitEvery is how often a session's time limits are checked: a session
// ends at most this long after its limit or its access request's end.
const limitEvery = 5 * time.Second

// setLimits sets a session's time limits (0 or zero for none) and starts
// checking them if it was not already. The longest length counts from the
// start on the monotonic clock, so a change of the wall clock does not
// move it; until is the wall-clock end of an access request.
func (r *recording) setLimits(maxDur, idle time.Duration, until time.Time) {
	r.mu.Lock()
	r.policyMax, r.idle, r.until = maxDur, idle, until
	start := !r.limitsOn && (maxDur > 0 || idle > 0 || !until.IsZero())
	if start {
		r.limitsOn = true
	}
	r.mu.Unlock()
	if start {
		go r.limits()
	}
}

// limitReason says why a session must end now, or "". now carries the
// monotonic clock (time.Now).
func (r *recording) limitReason(now time.Time) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.policyMax > 0 && now.Sub(r.startMono) >= r.policyMax:
		return "The session reached its longest length"
	case !r.until.IsZero() && !now.Before(r.until) && isAssist(r.conn):
		return "The time for this assistance session was up"
	case !r.until.IsZero() && !now.Before(r.until):
		return "The access request that allowed this session ended"
	case r.idle > 0 && now.Sub(r.lastInput) >= r.idle:
		return fmt.Sprintf("The session ended after %s without input", r.idle)
	}
	return ""
}

// limits ends the session when a time limit is reached.
func (r *recording) limits() {
	t := time.NewTicker(limitEvery)
	defer t.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-t.C:
			if reason := r.limitReason(time.Now()); reason != "" {
				if r.announce != nil {
					r.announce("\r\n\x1b[2m["+reason+".]\x1b[0m\r\n", r.Recorded())
				}
				if r.stop != nil {
					r.stop(reason)
				}
				return
			}
		}
	}
}

// rule is what applies to a terminal now.
type rule struct {
	record, required, input bool
	maxBytes                int64
	maxDur                  time.Duration
	storageGB               int
	skipped                 string
}

// rule works out whether a terminal is recorded and must be.
func (m *Module) rule(ctx context.Context, rec *recording) (rule, error) {
	set, err := m.recordingSettings(ctx)
	if err != nil {
		return rule{}, err
	}
	out := rule{input: set.RecordInput, maxBytes: int64(set.MaxSizeMB) << 20, maxDur: time.Duration(set.MaxHours) * time.Hour, storageGB: set.StorageGB}
	out.required = set.Mode == "required" && (rec.launch || set.AllTerminals)
	if !out.required {
		if out.required, err = m.connectionRequires(ctx, rec); err != nil {
			return rule{}, err
		}
	}
	if !out.required {
		if out.required, err = m.policyRequires(ctx, rec); err != nil {
			return rule{}, err
		}
	}
	out.record = out.required || set.Mode == "on" && (rec.launch || set.AllTerminals)
	return out, nil
}

// canRecord says why a recording cannot start, or "".
func (m *Module) canRecord(ctx context.Context, ru rule) string {
	if m.vault == nil {
		return "This Core cannot seal recordings"
	}
	var used int64
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE(SUM(bytes),0) FROM remote_recordings WHERE tenant_id=$1`, int64(tenant.Of(ctx))).Scan(&used); err != nil {
		return "Recording storage could not be checked"
	}
	if used >= int64(ru.storageGB)<<30 {
		return "Recording storage is full"
	}
	return ""
}

// connectionRequires reports whether a terminal's connection requires
// recording. A terminal on a server opened any other way is held to the
// same rule when a connection to that server itself requires it, so the
// rule cannot be escaped through the Terminals page.
func (m *Module) connectionRequires(ctx context.Context, rec *recording) (bool, error) {
	var required bool
	if rec.launch && !isInventory(rec.conn) && !isAssist(rec.conn) {
		err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM remote_connections WHERE id::text=$1 AND recording='required' AND tenant_id=$2)`,
			rec.conn, int64(tenant.Of(ctx))).Scan(&required)
		if err != nil || required || rec.host != "" {
			return required, err
		}
	}
	return m.serverRequires(ctx, rec.envID)
}

// policyRequires says whether an access policy that applies to the person
// and the connection a session was launched from requires recording. It is
// worked out again whenever the rules are applied, so a policy changed
// while the session runs applies to it.
func (m *Module) policyRequires(ctx context.Context, rec *recording) (bool, error) {
	ctl, ok, err := m.sessionControls(ctx, rec)
	return ok && ctl.RecordingRequired, err
}

// sessionControls are the access policies' controls for a live session:
// its connection's, or for a terminal not opened from one the Server's
// own connection's. ok is false when the connection is gone.
func (m *Module) sessionControls(ctx context.Context, rec *recording) (Controls, bool, error) {
	list, err := m.policies(ctx, true)
	if err != nil || len(list) == 0 {
		return Controls{}, false, err
	}
	conn := rec.conn
	if !rec.launch || isAssist(conn) {
		conn = inventoryPrefix + rec.envID
	}
	c, err := m.one(ctx, conn)
	if errors.Is(err, pgx.ErrNoRows) {
		return Controls{}, false, nil
	}
	if err != nil {
		return Controls{}, false, err
	}
	folders, err := m.folders(ctx)
	if err != nil {
		return Controls{}, false, err
	}
	principals, err := m.principalsOf(ctx, rec.userID)
	if err != nil {
		return Controls{}, false, err
	}
	return combine(list, principals, c, folders, m.now()), true, nil
}

// refreshLimits applies the access policies' current time limits to a
// live session, after a policy changed.
func (m *Module) refreshLimits(ctx context.Context, r *recording) {
	ctl, ok, err := m.sessionControls(ctx, r)
	if err != nil || !ok {
		return
	}
	r.mu.Lock()
	until := r.until
	r.mu.Unlock()
	r.setLimits(time.Duration(ctl.MaxMinutes)*time.Minute, time.Duration(ctl.IdleMinutes)*time.Minute, until)
}

// serverRequires says whether a connection to the Server itself requires
// recording.
func (m *Module) serverRequires(ctx context.Context, envID string) (bool, error) {
	var required bool
	err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM remote_connections WHERE environment_id=$1 AND host='' AND recording='required' AND tenant_id=$2)`,
		envID, int64(tenant.Of(ctx))).Scan(&required)
	return required, err
}

// RequiredOn says whether everything on a Server must be recorded: a
// required recording that applies to every terminal, or a connection to
// the Server itself that always records. Other ways in (one-off container
// commands, Kubernetes pod commands, plugin consoles) are refused then,
// as they cannot be recorded.
func (m *Module) RequiredOn(ctx context.Context, envID string) (bool, error) {
	set, err := m.recordingSettings(ctx)
	if err != nil {
		return true, err
	}
	if set.Mode == "required" && set.AllTerminals {
		return true, nil
	}
	if envID == "" {
		return false, nil
	}
	return m.serverRequires(ctx, envID)
}

// RequiredRefusal is the answer a way in gives when RequiredOn says yes.
const RequiredRefusal = "Every session on this Server must be recorded, and this one cannot be. Open a terminal instead."

// recording is one terminal: its session when Remote Access tracks it,
// and its recording when recorded.
type recording struct {
	m        *Module
	tenant   tenant.ID
	terminal string
	user     string
	userID   string
	launch   bool
	conn     string
	name     string
	target   string
	protocol string
	host     string
	envID    string
	start    time.Time
	stop     func(reason string)
	announce func(text string, recorded bool)

	mu sync.Mutex
	// policyMax, idle and until are the access policies' time limits
	// (setLimits), counted from startMono and lastInput, both on the
	// monotonic clock; limitsOn says they are being checked.
	policyMax, idle      time.Duration
	until                time.Time
	startMono, lastInput time.Time
	limitsOn             bool
	session              string
	id                   string
	bind                 string
	required             bool
	input                bool
	maxBytes             int64
	maxDur               time.Duration
	pending              []event
	pendingBytes         int
	accepted             int64
	failed               string
	ended                bool
	mask                 masker
	// emitted counts each stream's bytes let through; holdAt and holdSince
	// are where the stream's held bytes began and since when.
	emitted   [2]int64
	holdAt    [2]int64
	holdSince [2]time.Time
	watchers  map[*watcher]struct{}
	backlog   []byte
	wake      chan struct{}
	done      chan struct{}
	finished  chan struct{}

	// Written by the flusher only.
	ready      []event
	readyBytes int
	lastStore  time.Time
	seq        int
	prev       []byte
	touched    time.Time
	broken     bool
}

// watcher is one read-only watcher's feed.
type watcher struct {
	user string
	ch   chan []byte
}

func streamIndex(kind byte) int {
	if kind == kindInput {
		return 1
	}
	return 0
}

// track writes the session row and, when the rule records it, the
// recording row, with the audit entry that names both.
func (r *recording) track(ctx context.Context, req *http.Request, ru rule, cols, rows int, action string) error {
	m := r.m
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	r.mu.Lock()
	session := r.session
	r.mu.Unlock()
	if session == "" {
		if err = tx.QueryRow(ctx, `INSERT INTO remote_sessions(terminal_id,connection_id,name,environment_id,target,protocol,user_id,username,started_at,replica,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id::text`, r.terminal, r.conn, r.name, r.envID, r.target, r.protocol, r.userID, r.user, r.start, m.coreID(), int64(r.tenant)).Scan(&session); err != nil {
			return err
		}
	}
	id := ""
	if ru.record {
		if err = tx.QueryRow(ctx, `INSERT INTO remote_recordings(session_id,required,input_recorded,cols,rows,created_at,updated_at,tenant_id,key_id)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$6,$7,$8) RETURNING id::text`, session, ru.required, ru.input, cols, rows, m.now(), int64(r.tenant), m.vault.ID()).Scan(&id); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE remote_sessions SET recording_id=$1::uuid WHERE id=$2::uuid`, id, session); err != nil {
			return err
		}
	}
	details := map[string]any{"terminal": r.terminal, "connection": r.conn, "environmentId": r.envID, "target": r.target, "user": r.userID,
		"startedAt": r.start.UnixMicro(), "recorded": ru.record, "required": ru.required, "input": ru.record && ru.input}
	if id != "" {
		details["recording"] = id
	}
	if ru.skipped != "" {
		details["notRecorded"] = ru.skipped
	}
	if req != nil {
		// Details at the top level: verification reads them back.
		err = platform.WriteAudit(ctx, tx, platform.Entry(req, action, "remote-session:"+session, "success", details))
	} else {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: action, Resource: "remote-session:" + session, Outcome: "success", Details: details})
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	r.session = session
	if id != "" {
		r.id, r.required, r.input, r.maxBytes, r.maxDur = id, ru.required, ru.input, ru.maxBytes, ru.maxDur
		r.bind = binding(session, r.userID, r.conn, r.target, r.start)
		r.failed = ""
	}
	r.mu.Unlock()
	if id != "" {
		r.Resize(cols, rows)
	}
	return nil
}

func (r *recording) Recorded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.id != ""
}

// Secrets adds values to hide from the recording and from watchers: the
// Credential a connection logged in with.
func (r *recording) Secrets(values ...string) {
	r.mu.Lock()
	r.mask.add(values...)
	r.mu.Unlock()
}

func (r *recording) Output(p []byte) { r.add(kindOutput, p) }

// Input records typed input only when the settings ask for it: typed
// passwords are not stored by default.
func (r *recording) Input(p []byte) {
	r.mu.Lock()
	r.lastInput = time.Now()
	input := r.input && r.id != ""
	r.mu.Unlock()
	if input {
		r.add(kindInput, p)
	}
}

// Marker notes who types next in a shared session.
func (r *recording) Marker(text string) {
	if len(text) > 200 {
		text = text[:200]
	}
	r.add(kindMarker, []byte(text))
}

// Command notes a line the command policy denied or alerted on, as an
// audit entry with the line masked like the recording.
func (r *recording) Command(userID, name, line, action, pattern string) {
	b := []byte(line)
	r.mu.Lock()
	r.mask.mask(b)
	conn, target, session, tn := r.conn, r.target, r.session, r.tenant
	r.mu.Unlock()
	masked := strings.ToValidUTF8(string(b), "?")
	if len(masked) > 500 {
		masked = strings.ToValidUTF8(masked[:500], "")
	}
	outcome := map[string]string{"deny": "denied", "alert": "alert"}[action]
	ctx, cancel := context.WithTimeout(tenant.With(context.Background(), tn), 10*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, r.m.DB, platform.AuditEntry{Actor: name, ActorID: userID, Action: "remote.session.command", Resource: "remote-connection:" + conn,
		Outcome: outcome, Details: map[string]any{"session": session, "target": target, "line": masked, "rule": pattern}})
}

func (r *recording) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		r.add(kindResize, []byte(fmt.Sprintf("%dx%d", cols, rows)))
	}
}

func (r *recording) add(kind byte, p []byte) {
	if len(p) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// A terminal Remote Access does not track keeps nothing.
	if r.ended || r.session == "" && r.id == "" {
		return
	}
	elapsed := r.m.now().Sub(r.start)
	if r.id != "" && r.failed == "" {
		switch {
		case elapsed > r.maxDur:
			r.failLocked("it reached its length limit")
		case r.accepted+int64(len(p)) > r.maxBytes:
			r.failLocked("it reached its size limit")
		case r.pendingBytes+len(p) > maxPending:
			r.failLocked("storage could not keep up")
		}
	}
	if r.pendingBytes+len(p) > maxPending {
		return
	}
	stored := r.id != "" && r.failed == ""
	if stored {
		r.accepted += int64(len(p))
	}
	r.pending = append(r.pending, event{ms: elapsed.Milliseconds(), kind: kind, data: append([]byte(nil), p...), watchOnly: !stored})
	r.pendingBytes += len(p)
	if r.pendingBytes >= flushBytes {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
}

// failLocked stops the recording. A session that must be recorded ends:
// it never goes on unrecorded.
func (r *recording) failLocked(reason string) {
	if r.failed != "" {
		return
	}
	r.failed = reason
	slog.Warn("Remote Access: a recording stopped", "recording", r.id, "reason", reason, "required", r.required)
	if r.required && r.stop != nil {
		go r.stop("The session ended because its recording stopped: " + reason)
	}
}

// loop masks pending output, feeds watchers and stores until the session
// ends.
func (r *recording) loop() {
	defer close(r.finished)
	tick := time.NewTicker(stepEvery)
	defer tick.Stop()
	for {
		select {
		case <-r.wake:
			r.step(false)
		case <-tick.C:
			r.step(false)
		case <-r.done:
			r.step(true)
			r.closeWatchers()
			return
		}
	}
}

// take removes the events that may go on now, masked. Unless final, each
// stream (output with the resizes between it, and input) keeps back its
// own unsafe tail (masker.holdFrom), so a secret cut between two steps is
// still seen whole, while the other stream goes on. A tail held for longer
// than maxHoldAge with nothing after it is let through.
func (r *recording) take(final bool) []event {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) == 0 {
		return nil
	}
	now := r.m.now()
	var hold [2]int
	var masked [2][]byte
	for _, kind := range []byte{kindOutput, kindInput} {
		k := streamIndex(kind)
		var text []byte
		for _, e := range r.pending {
			if e.kind == kind {
				text = append(text, e.data...)
			}
		}
		hold[k] = len(text)
		if len(text) == 0 {
			r.holdSince[k] = time.Time{}
			continue
		}
		// Masked into a copy: the held bytes stay as they came, so a
		// secret that completes later is still matched whole.
		masked[k] = append([]byte(nil), text...)
		ms := r.mask.mask(masked[k])
		if final {
			continue
		}
		h := r.mask.holdFrom(text, ms)
		at := r.emitted[k] + int64(h)
		switch {
		case h == len(text):
			r.holdSince[k] = time.Time{}
		case r.holdSince[k].IsZero() || r.holdAt[k] != at:
			r.holdAt[k], r.holdSince[k] = at, now
		case now.Sub(r.holdSince[k]) > maxHoldAge:
			h = len(text)
			r.holdSince[k] = time.Time{}
		}
		hold[k] = h
	}
	var out, rest []event
	var off [2]int
	for _, e := range r.pending {
		if e.kind == kindResize || e.kind == kindMarker {
			// A resize or marker goes with the output before it.
			if off[0] <= hold[0] && len(rest) == 0 {
				out = append(out, e)
			} else {
				rest = append(rest, e)
			}
			continue
		}
		k := streamIndex(e.kind)
		start, end := off[k], off[k]+len(e.data)
		off[k] = end
		switch {
		case end <= hold[k]:
			out = append(out, event{ms: e.ms, kind: e.kind, data: masked[k][start:end], watchOnly: e.watchOnly})
		case start >= hold[k]:
			rest = append(rest, e)
		default:
			cut := hold[k] - start
			out = append(out, event{ms: e.ms, kind: e.kind, data: masked[k][start:hold[k]], watchOnly: e.watchOnly})
			rest = append(rest, event{ms: e.ms, kind: e.kind, data: e.data[cut:], watchOnly: e.watchOnly})
		}
	}
	r.emitted[0] += int64(hold[0])
	r.emitted[1] += int64(hold[1])
	r.pending = rest
	r.pendingBytes = 0
	for _, e := range r.pending {
		r.pendingBytes += len(e.data)
	}
	for _, e := range out {
		if e.kind == kindOutput {
			r.feedLocked(e.data)
		}
	}
	return out
}

// feedLocked passes masked output to the watchers. A watcher that falls
// behind is dropped rather than slowing anything.
func (r *recording) feedLocked(p []byte) {
	r.backlog = append(r.backlog, p...)
	if len(r.backlog) > 2*watchBacklog {
		r.backlog = append([]byte(nil), r.backlog[len(r.backlog)-watchBacklog:]...)
	}
	for w := range r.watchers {
		select {
		case w.ch <- append([]byte(nil), p...):
		default:
			delete(r.watchers, w)
			close(w.ch)
			r.m.watchDone(w.user)
		}
	}
}

func (r *recording) closeWatchers() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for w := range r.watchers {
		delete(r.watchers, w)
		close(w.ch)
		r.m.watchDone(w.user)
	}
}

// step lets pending events through and stores them when due.
func (r *recording) step(final bool) {
	evs := r.take(final)
	r.mu.Lock()
	id := r.id
	r.mu.Unlock()
	// What came before a recording stopped is still stored; after, only
	// watchers see it (watchOnly).
	if id == "" || r.broken {
		// Not recorded: what went through only fed the watchers.
		r.ready, r.readyBytes = nil, 0
		return
	}
	for _, e := range evs {
		if !e.watchOnly {
			r.ready = append(r.ready, e)
			r.readyBytes += len(e.data)
		}
	}
	now := r.m.now()
	if r.lastStore.IsZero() {
		r.lastStore = now
	}
	if len(r.ready) == 0 {
		if now.Sub(r.touched) > heartbeat {
			r.touched = now
			ctx, cancel := context.WithTimeout(r.ctx(), 10*time.Second)
			_, _ = r.m.DB.Exec(ctx, `UPDATE remote_recordings SET updated_at=$2 WHERE id=$1::uuid AND tenant_id=$3`, id, now, int64(r.tenant))
			cancel()
		}
		return
	}
	if !final && r.readyBytes < flushBytes && now.Sub(r.lastStore) < flushEvery {
		return
	}
	ready := r.ready
	r.ready, r.readyBytes, r.lastStore = nil, 0, now
	for _, part := range chunked(ready, chunkPlain) {
		if err := r.store(part, now); err != nil {
			slog.Error("Remote Access: could not store a recording chunk", "recording", id, "error", err)
			r.broken = true
			r.mu.Lock()
			r.failLocked("its storage failed")
			r.mu.Unlock()
			return
		}
	}
}

func (r *recording) ctx() context.Context {
	return tenant.With(context.Background(), r.tenant)
}

func (r *recording) store(evs []event, now time.Time) error {
	r.mu.Lock()
	id, bind := r.id, r.bind
	r.mu.Unlock()
	plain := encodeEvents(evs)
	if len(plain) > chunkPlain {
		return errors.New("a chunk is larger than the limit")
	}
	raw := int64(0)
	for _, e := range evs {
		raw += int64(len(e.data))
	}
	ctx, cancel := context.WithTimeout(r.ctx(), 30*time.Second)
	defer cancel()
	tx, err := r.m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The row lock keeps the chain in one order even if two writers ever
	// raced for the same recording.
	var seq int
	var prev []byte
	var state string
	if err = tx.QueryRow(ctx, `SELECT chunks,chain_head,state FROM remote_recordings WHERE id=$1::uuid AND tenant_id=$2 FOR UPDATE`, id, int64(r.tenant)).Scan(&seq, &prev, &state); err != nil {
		return err
	}
	if state != "recording" {
		return errors.New("the recording is no longer open")
	}
	keys := r.m.sealers()
	if len(keys) == 0 {
		return errors.New("no master key")
	}
	sealed, err := keys[0].seal(id, seq, bind, plain)
	if err != nil {
		return err
	}
	mac := keys[0].link(id, seq, bind, prev, sealed)
	if _, err = tx.Exec(ctx, `INSERT INTO remote_recording_chunks(recording_id,seq,data,mac,events,raw_bytes,first_ms,tenant_id) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8)`,
		id, seq, sealed, mac, len(evs), raw, evs[0].ms, int64(r.tenant)); err != nil {
		return err
	}
	last := evs[len(evs)-1].ms
	if _, err = tx.Exec(ctx, `UPDATE remote_recordings SET chunks=chunks+1,chain_head=$2,bytes=bytes+$3,raw_bytes=raw_bytes+$4,events=events+$5,
 duration_ms=GREATEST(duration_ms,$6),updated_at=$7 WHERE id=$1::uuid`, id, mac, int64(len(sealed)), raw, int64(len(evs)), last, now); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	r.seq, r.prev, r.touched = seq+1, mac, now
	return nil
}

// watch adds a read-only watcher: the recent masked output, then new
// masked output as the recording lets it through (a moment later than the
// terminal shows it, by up to stepEvery plus what the masker holds back).
func (r *recording) watch(user string) (terminals.WatchFeed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return terminals.WatchFeed{}, errors.New("The session has ended")
	}
	if len(r.watchers) >= maxWatchersPerSession {
		return terminals.WatchFeed{}, &terminals.RemoteError{Status: 429, Message: "This session has as many watchers as it may"}
	}
	if r.watchers == nil {
		r.watchers = map[*watcher]struct{}{}
	}
	w := &watcher{user: user, ch: make(chan []byte, 256)}
	r.watchers[w] = struct{}{}
	backlog := r.backlog
	if len(backlog) > watchBacklog {
		backlog = backlog[len(backlog)-watchBacklog:]
	}
	backlog = append([]byte(nil), backlog...)
	return terminals.WatchFeed{Backlog: backlog, Output: w.ch, Stop: func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if _, ok := r.watchers[w]; ok {
			delete(r.watchers, w)
			close(w.ch)
			r.m.watchDone(w.user)
		}
	}}, nil
}

// End finishes the session: the rest of the recording is stored, the
// chain's last MAC goes to the audit trail with the session's end.
func (r *recording) End(exitCode int, reason string) {
	r.mu.Lock()
	if r.ended {
		r.mu.Unlock()
		return
	}
	r.ended = true
	r.mu.Unlock()
	close(r.done)
	// The recording stays followed until the session's row is ended below:
	// the sweep ends rows of this Core's sessions nobody follows, and would
	// otherwise give an ending session "its terminal is gone" instead of
	// its own reason.
	defer r.m.unfollow(r)
	timedOut := false
	select {
	case <-r.finished:
	case <-time.After(45 * time.Second):
		timedOut = true
	}
	r.mu.Lock()
	session, id, failed := r.session, r.id, r.failed
	r.mu.Unlock()
	if timedOut && failed == "" {
		failed = "its storage did not finish in time"
	}
	if session == "" {
		return
	}
	now := r.m.now()
	ctx, cancel := context.WithTimeout(r.ctx(), 15*time.Second)
	defer cancel()
	if reason == "" {
		reason = "Ended"
	}
	var code any
	if exitCode >= 0 {
		code = exitCode
	}
	details := map[string]any{"terminal": r.terminal, "reason": reason, "durationMs": now.Sub(r.start).Milliseconds()}
	if code != nil {
		details["exitCode"] = code
	}
	tx, err := r.m.DB.Begin(ctx)
	if err != nil {
		slog.Error("Remote Access: could not end a session", "session", session, "error", err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE remote_sessions SET ended_at=$2,end_reason=$3,exit_code=$4 WHERE id=$1::uuid AND ended_at IS NULL`, session, now, reason, code); err != nil {
		slog.Error("Remote Access: could not end a session", "session", session, "error", err)
		return
	}
	if id != "" {
		state := "complete"
		if failed != "" {
			state = "stopped"
		}
		var head []byte
		var chunks int
		if err = tx.QueryRow(ctx, `UPDATE remote_recordings SET state=$2,stop_reason=$3,ended_at=$4,updated_at=$4 WHERE id=$1::uuid AND state='recording' RETURNING chain_head,chunks`,
			id, state, failed, now).Scan(&head, &chunks); err == nil {
			details["recording"], details["chainHead"], details["chunks"] = id, fmt.Sprintf("%x", head), chunks
			if failed != "" {
				details["recordingStopped"] = failed
			}
		}
	}
	e := platform.AuditEntry{Actor: r.user, ActorID: r.userID, Action: "remote.session.end", Resource: "remote-session:" + session, Outcome: "success", Details: details}
	if err = platform.WriteAudit(ctx, tx, e); err != nil || tx.Commit(ctx) != nil {
		slog.Error("Remote Access: could not end a session", "session", session, "error", err)
	}
}

// follow and unfollow keep the terminals this Core runs, so rules that
// change apply to them and watchers find them.
func (m *Module) follow(r *recording) {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if m.live == nil {
		m.live = map[string]*recording{}
	}
	m.live[r.terminal] = r
}

func (m *Module) unfollow(r *recording) {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if m.live[r.terminal] == r {
		delete(m.live, r.terminal)
	}
}

func (m *Module) followed(terminal string) *recording {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	return m.live[terminal]
}

// Watch limits: watchers have their own pool, apart from terminals'
// attachments.
const (
	maxWatchers           = 32
	maxWatchersPerPerson  = 3
	maxWatchersPerSession = 4
)

// watchStart takes a place in the watch pool for a person, or says why not.
func (m *Module) watchStart(user string) error {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if m.watchers == nil {
		m.watchers = map[string]int{}
	}
	total := 0
	for _, n := range m.watchers {
		total += n
	}
	switch {
	case total >= maxWatchers:
		return &terminals.RemoteError{Status: 429, Message: "Core is serving as many watchers as it may; try again later"}
	case m.watchers[user] >= maxWatchersPerPerson:
		return &terminals.RemoteError{Status: 429, Message: fmt.Sprintf("You may watch up to %d sessions at once", maxWatchersPerPerson)}
	}
	m.watchers[user]++
	return nil
}

func (m *Module) watchDone(user string) {
	m.liveMu.Lock()
	defer m.liveMu.Unlock()
	if m.watchers[user] > 0 {
		m.watchers[user]--
	}
	if m.watchers[user] == 0 {
		delete(m.watchers, user)
	}
}

// applyRules applies the recording rules to the terminals this Core runs,
// after the settings or a connection changed: a terminal that must now be
// recorded starts recording, or ends when it cannot, and the people in it
// are told either way.
func (m *Module) applyRules(ctx context.Context) {
	m.liveMu.Lock()
	recs := make([]*recording, 0, len(m.live))
	for _, r := range m.live {
		if r.tenant == tenant.Of(ctx) {
			recs = append(recs, r)
		}
	}
	m.liveMu.Unlock()
	for _, r := range recs {
		m.refreshLimits(ctx, r)
		ru, err := m.rule(ctx, r)
		if err != nil {
			continue
		}
		r.mu.Lock()
		recorded, required, failed, ended := r.id != "", r.required, r.failed, r.ended
		r.mu.Unlock()
		if ended {
			continue
		}
		switch {
		case recorded && ru.required && !required:
			r.mu.Lock()
			r.required = true
			r.mu.Unlock()
			_, _ = m.DB.Exec(ctx, `UPDATE remote_recordings SET required=true WHERE id::text=$1 AND tenant_id=$2`, r.id, int64(tenant.Of(ctx)))
			if failed != "" && r.stop != nil {
				r.stop("The session ended because recording is now required and its recording had stopped: " + failed)
			}
		case !recorded && ru.record && isAssist(r.conn):
			// The person at the device was told it is not recorded.
			if r.stop != nil {
				r.stop("The session ended because recording is now on, and the person at the device was told that it is not recorded")
			}
		case !recorded && ru.record:
			skipped := m.canRecord(ctx, ru)
			if skipped == "" {
				if err := r.track(ctx, nil, ru, 0, 0, "remote.session.recorded"); err != nil {
					skipped = "The recording could not start"
				}
			}
			switch {
			case skipped == "":
				if r.announce != nil {
					r.announce("\r\n"+terminals.Notice, true)
				}
			case ru.required:
				if r.announce != nil {
					r.announce("\r\n\x1b[2m[Recording is now required and could not start: "+skipped+". This session ends.]\x1b[0m\r\n", false)
				}
				if r.stop != nil {
					r.stop("The session ended because recording is now required and could not start: " + skipped)
				}
			}
		}
	}
}
