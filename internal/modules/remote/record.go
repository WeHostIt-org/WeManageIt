package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Recording limits that are not settings.
const (
	// flushEvery is how often pending events are stored.
	flushEvery = 2 * time.Second
	// flushBytes stores pending events early once this much is waiting.
	flushBytes = 256 << 10
	// maxPending is how much may wait in memory: past it the recording
	// cannot keep up and fails.
	maxPending = 8 << 20
	// heartbeat marks a quiet recording as alive, so the sweeper can tell
	// it from one a stopped Core left behind.
	heartbeat = 5 * time.Minute
)

// Begin starts tracking a terminal (terminals.Recorder): every Remote
// Access session gets a session row, and a terminal is recorded when the
// recording settings or its connection say so. A terminal that must be
// recorded and cannot be is refused here.
func (m *Module) Begin(r *http.Request, st terminals.RecordingStart) (terminals.Recording, error) {
	ctx := r.Context()
	launch := st.Remote != nil
	set, err := m.recordingSettings(ctx)
	if err != nil {
		return nil, &terminals.RemoteError{Status: 500, Message: "Could not load the recording settings"}
	}
	required := set.Mode == "required" && (launch || set.AllTerminals)
	if !required {
		if required, err = m.connectionRequires(ctx, st); err != nil {
			return nil, &terminals.RemoteError{Status: 500, Message: "Could not load the recording settings"}
		}
	}
	record := required || set.Mode == "on" && (launch || set.AllTerminals)
	if !record && !launch {
		return nil, nil
	}
	skipped := ""
	if record && m.seal == nil {
		skipped = "This Core cannot seal recordings"
	}
	if record && skipped == "" {
		var used int64
		if err = m.DB.QueryRow(ctx, `SELECT COALESCE(SUM(bytes),0) FROM remote_recordings WHERE tenant_id=$1`, int64(tenant.Of(ctx))).Scan(&used); err != nil {
			return nil, &terminals.RemoteError{Status: 500, Message: "Could not check recording storage"}
		}
		if used >= int64(set.StorageGB)<<30 {
			skipped = "Recording storage is full"
		}
	}
	if skipped != "" {
		if required {
			return nil, &terminals.RemoteError{Status: 503, Message: skipped + ", and this session must be recorded. Ask an administrator."}
		}
		record = false
	}
	u := platform.CurrentUser(r)
	rec := &recording{m: m, tenant: tenant.Of(ctx), required: required, input: set.RecordInput, stop: st.Stop,
		maxBytes: int64(set.MaxSizeMB) << 20, maxDur: time.Duration(set.MaxHours) * time.Hour, start: m.now(),
		user: u.Username, userID: u.ID, terminal: st.Info.ID, wake: make(chan struct{}, 1), done: make(chan struct{}), finished: make(chan struct{})}
	conn, name, target, protocol := "", st.Info.Name, st.Info.Environment, "ssh"
	if launch {
		conn, name, protocol = st.Remote.ID, st.Remote.Name, st.Remote.Protocol
		if st.Remote.Host != "" {
			target = st.Remote.Host
		}
	} else if st.Info.Target == "container" {
		target, protocol = st.Info.Environment+" / "+st.Info.Container, "container"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, &terminals.RemoteError{Status: 500, Message: "Could not start the session"}
	}
	defer tx.Rollback(ctx)
	if err = tx.QueryRow(ctx, `INSERT INTO remote_sessions(terminal_id,connection_id,name,environment_id,target,protocol,user_id,username,started_at,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id::text`, st.Info.ID, conn, name, st.Info.EnvironmentID, target, protocol, u.ID, u.Username, rec.start, int64(rec.tenant)).Scan(&rec.session); err != nil {
		return nil, &terminals.RemoteError{Status: 500, Message: "Could not start the session"}
	}
	if record {
		if err = tx.QueryRow(ctx, `INSERT INTO remote_recordings(session_id,required,input_recorded,cols,rows,created_at,updated_at,tenant_id)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$6,$7) RETURNING id::text`, rec.session, required, set.RecordInput, st.Cols, st.Rows, rec.start, int64(rec.tenant)).Scan(&rec.id); err == nil {
			_, err = tx.Exec(ctx, `UPDATE remote_sessions SET recording_id=$1::uuid WHERE id=$2::uuid`, rec.id, rec.session)
		}
		if err != nil {
			return nil, &terminals.RemoteError{Status: 500, Message: "Could not start the recording"}
		}
	}
	details := map[string]any{"terminal": st.Info.ID, "connection": conn, "environmentId": st.Info.EnvironmentID, "target": target,
		"recorded": record, "required": required, "input": record && set.RecordInput}
	if rec.id != "" {
		details["recording"] = rec.id
	}
	if skipped != "" {
		details["notRecorded"] = skipped
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.session.start", "remote-session:"+rec.session, "success", nil, details); err != nil || tx.Commit(ctx) != nil {
		return nil, &terminals.RemoteError{Status: 500, Message: "Could not start the session"}
	}
	if rec.id != "" {
		rec.Resize(st.Cols, st.Rows)
		go rec.loop()
	} else {
		close(rec.finished)
	}
	return rec, nil
}

// connectionRequires reports whether a terminal's connection requires
// recording. A terminal on a server opened any other way is held to the
// same rule when a connection to that server itself requires it, so the
// rule cannot be escaped through the Terminals page.
func (m *Module) connectionRequires(ctx context.Context, st terminals.RecordingStart) (bool, error) {
	var required bool
	var err error
	if st.Remote != nil && !isInventory(st.Remote.ID) {
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM remote_connections WHERE id::text=$1 AND recording='required' AND tenant_id=$2)`,
			st.Remote.ID, int64(tenant.Of(ctx))).Scan(&required)
		if err != nil || required || st.Remote.Host != "" {
			return required, err
		}
	}
	err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM remote_connections WHERE environment_id=$1 AND host='' AND recording='required' AND tenant_id=$2)`,
		st.Info.EnvironmentID, int64(tenant.Of(ctx))).Scan(&required)
	return required, err
}

// recording is one terminal's session and, when recorded, its recording.
type recording struct {
	m        *Module
	tenant   tenant.ID
	session  string
	id       string
	terminal string
	user     string
	userID   string
	required bool
	input    bool
	maxBytes int64
	maxDur   time.Duration
	start    time.Time
	stop     func(reason string)

	mu           sync.Mutex
	pending      []event
	pendingBytes int
	accepted     int64
	failed       string
	ended        bool
	mask         masker
	wake         chan struct{}
	done         chan struct{}
	finished     chan struct{}

	// Written by the flusher only.
	seq     int
	prev    []byte
	stored  int64
	raw     int64
	events  int64
	lastMs  int64
	touched time.Time
}

func (r *recording) Recorded() bool { return r.id != "" }

// Secrets adds values to hide from the recording: the Credential a
// connection logged in with.
func (r *recording) Secrets(values ...string) {
	r.mu.Lock()
	r.mask.add(values...)
	r.mu.Unlock()
}

func (r *recording) Output(p []byte) { r.add(kindOutput, p) }

// Input records typed input only when the settings ask for it: typed
// passwords are not stored by default.
func (r *recording) Input(p []byte) {
	if r.input {
		r.add(kindInput, p)
	}
}

func (r *recording) Resize(cols, rows int) {
	if cols > 0 && rows > 0 {
		r.add(kindResize, []byte(fmt.Sprintf("%dx%d", cols, rows)))
	}
}

func (r *recording) add(kind byte, p []byte) {
	if r.id == "" || len(p) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || r.failed != "" {
		return
	}
	elapsed := r.m.now().Sub(r.start)
	switch {
	case elapsed > r.maxDur:
		r.failLocked("it reached its length limit")
		return
	case r.accepted+int64(len(p)) > r.maxBytes:
		r.failLocked("it reached its size limit")
		return
	case r.pendingBytes+len(p) > maxPending:
		r.failLocked("storage could not keep up")
		return
	}
	r.accepted += int64(len(p))
	r.pending = append(r.pending, event{ms: elapsed.Milliseconds(), kind: kind, data: append([]byte(nil), p...)})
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

// loop stores pending events until the recording ends.
func (r *recording) loop() {
	defer close(r.finished)
	tick := time.NewTicker(flushEvery)
	defer tick.Stop()
	for {
		select {
		case <-r.wake:
			r.flush(false)
		case <-tick.C:
			r.flush(false)
		case <-r.done:
			r.flush(true)
			return
		}
	}
}

// take removes the events to store now. Unless final it keeps back the
// last bytes of the output and input streams, so the masker sees a secret
// cut between two flushes whole; every pending byte is masked in place
// with what follows it in view.
func (r *recording) take(final bool) []event {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pending) == 0 {
		return nil
	}
	for _, kind := range []byte{kindOutput, kindInput} {
		var text []byte
		for _, e := range r.pending {
			if e.kind == kind {
				text = append(text, e.data...)
			}
		}
		if len(text) == 0 {
			continue
		}
		r.mask.mask(text)
		off := 0
		for _, e := range r.pending {
			if e.kind == kind {
				copy(e.data, text[off:off+len(e.data)])
				off += len(e.data)
			}
		}
	}
	cut, split := len(r.pending), 0
	if !final {
		keep := r.mask.keep()
		for _, kind := range []byte{kindOutput, kindInput} {
			// Where the stream's last keep bytes begin: event i, offset at.
			i, at, n := -1, 0, 0
			for j := len(r.pending) - 1; j >= 0; j-- {
				e := r.pending[j]
				if e.kind != kind {
					continue
				}
				i, at = j, 0
				if n+len(e.data) >= keep {
					at = len(e.data) - (keep - n)
					break
				}
				n += len(e.data)
			}
			if i >= 0 && (i < cut || i == cut && at < split) {
				cut, split = i, at
			}
		}
	}
	out := append([]event(nil), r.pending[:cut]...)
	rest := r.pending[cut:]
	if cut < len(r.pending) && split > 0 {
		head := rest[0]
		out = append(out, event{ms: head.ms, kind: head.kind, data: head.data[:split]})
		rest = append([]event{{ms: head.ms, kind: head.kind, data: head.data[split:]}}, rest[1:]...)
	}
	r.pending = append([]event(nil), rest...)
	r.pendingBytes = 0
	for _, e := range r.pending {
		r.pendingBytes += len(e.data)
	}
	return out
}

// flush stores the events taken as one chunk, linked into the chain.
func (r *recording) flush(final bool) {
	evs := r.take(final)
	now := r.m.now()
	if len(evs) == 0 {
		if now.Sub(r.touched) > heartbeat {
			r.touched = now
			ctx, cancel := context.WithTimeout(r.ctx(), 10*time.Second)
			_, _ = r.m.DB.Exec(ctx, `UPDATE remote_recordings SET updated_at=$2 WHERE id=$1::uuid AND tenant_id=$3`, r.id, now, int64(r.tenant))
			cancel()
		}
		return
	}
	if err := r.store(evs, now); err != nil {
		slog.Error("Remote Access: could not store a recording chunk", "recording", r.id, "error", err)
		r.mu.Lock()
		r.failLocked("its storage failed")
		r.mu.Unlock()
	}
}

func (r *recording) ctx() context.Context {
	return tenant.With(context.Background(), r.tenant)
}

func (r *recording) store(evs []event, now time.Time) error {
	plain := encodeEvents(evs)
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
	if err = tx.QueryRow(ctx, `SELECT chunks,chain_head,state FROM remote_recordings WHERE id=$1::uuid AND tenant_id=$2 FOR UPDATE`, r.id, int64(r.tenant)).Scan(&seq, &prev, &state); err != nil {
		return err
	}
	if state != "recording" {
		return errors.New("the recording is no longer open")
	}
	sealed, err := r.m.seal.seal(r.id, seq, plain)
	if err != nil {
		return err
	}
	mac := r.m.seal.link(r.id, seq, prev, sealed)
	if _, err = tx.Exec(ctx, `INSERT INTO remote_recording_chunks(recording_id,seq,data,mac,events,raw_bytes,first_ms,tenant_id) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8)`,
		r.id, seq, sealed, mac, len(evs), raw, evs[0].ms, int64(r.tenant)); err != nil {
		return err
	}
	last := evs[len(evs)-1].ms
	if _, err = tx.Exec(ctx, `UPDATE remote_recordings SET chunks=chunks+1,chain_head=$2,bytes=bytes+$3,raw_bytes=raw_bytes+$4,events=events+$5,
 duration_ms=GREATEST(duration_ms,$6),updated_at=$7 WHERE id=$1::uuid`, r.id, mac, int64(len(sealed)), raw, int64(len(evs)), last, now); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	r.seq, r.prev, r.touched = seq+1, mac, now
	return nil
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
	failed := r.failed
	r.mu.Unlock()
	close(r.done)
	select {
	case <-r.finished:
	case <-time.After(45 * time.Second):
		failed = "its storage did not finish in time"
	}
	if failed == "" {
		r.mu.Lock()
		failed = r.failed
		r.mu.Unlock()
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
		slog.Error("Remote Access: could not end a session", "session", r.session, "error", err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE remote_sessions SET ended_at=$2,end_reason=$3,exit_code=$4 WHERE id=$1::uuid AND ended_at IS NULL`, r.session, now, reason, code); err != nil {
		slog.Error("Remote Access: could not end a session", "session", r.session, "error", err)
		return
	}
	if r.id != "" {
		state := "complete"
		if failed != "" {
			state = "stopped"
		}
		var head []byte
		var chunks int
		if err = tx.QueryRow(ctx, `UPDATE remote_recordings SET state=$2,stop_reason=$3,ended_at=$4,updated_at=$4 WHERE id=$1::uuid AND state='recording' RETURNING chain_head,chunks`,
			r.id, state, failed, now).Scan(&head, &chunks); err == nil {
			details["recording"], details["chainHead"], details["chunks"] = r.id, fmt.Sprintf("%x", head), chunks
			if failed != "" {
				details["recordingStopped"] = failed
			}
		}
	}
	e := platform.AuditEntry{Actor: r.user, ActorID: r.userID, Action: "remote.session.end", Resource: "remote-session:" + r.session, Outcome: "success", Details: details}
	if err = platform.WriteAudit(ctx, tx, e); err != nil || tx.Commit(ctx) != nil {
		slog.Error("Remote Access: could not end a session", "session", r.session, "error", err)
	}
}
