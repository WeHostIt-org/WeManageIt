package remote

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Session is a Remote Access session: a launched connection, or another
// terminal that was recorded.
type Session struct {
	ID            string     `json:"id"`
	TerminalID    string     `json:"terminalId"`
	ConnectionID  string     `json:"connectionId"`
	Name          string     `json:"name"`
	EnvironmentID string     `json:"environmentId"`
	Target        string     `json:"target"`
	Protocol      string     `json:"protocol"`
	UserID        string     `json:"userId"`
	Username      string     `json:"username"`
	StartedAt     time.Time  `json:"startedAt"`
	EndedAt       *time.Time `json:"endedAt"`
	EndReason     string     `json:"endReason"`
	ExitCode      *int       `json:"exitCode"`
	Live          bool       `json:"live"`
	Recorded      bool       `json:"recorded"`
	// RecordingID is shown to people who may watch the recording.
	RecordingID  string `json:"recordingId,omitempty"`
	CanWatch     bool   `json:"canWatch"`
	CanTerminate bool   `json:"canTerminate"`
}

// Recording is a recorded session's metadata; its content is read with
// cast or export.
type Recording struct {
	ID            string     `json:"id"`
	SessionID     string     `json:"sessionId"`
	ConnectionID  string     `json:"connectionId"`
	Name          string     `json:"name"`
	Target        string     `json:"target"`
	Protocol      string     `json:"protocol"`
	Username      string     `json:"username"`
	State         string     `json:"state"`
	StopReason    string     `json:"stopReason"`
	Required      bool       `json:"required"`
	InputRecorded bool       `json:"inputRecorded"`
	Bytes         int64      `json:"bytes"`
	RawBytes      int64      `json:"rawBytes"`
	Events        int64      `json:"events"`
	Chunks        int        `json:"chunks"`
	DurationMs    int64      `json:"durationMs"`
	Cols          int        `json:"cols"`
	Rows          int        `json:"rows"`
	LegalHold     bool       `json:"legalHold"`
	HoldReason    string     `json:"holdReason"`
	CreatedAt     time.Time  `json:"createdAt"`
	EndedAt       *time.Time `json:"endedAt"`
	// ExpiresAt is when retention removes it, unless it is on legal hold.
	ExpiresAt   *time.Time `json:"expiresAt"`
	SharedUntil *time.Time `json:"sharedUntil,omitempty"`
	Manage      bool       `json:"manage"`
	head        []byte
}

// Integrity is a recording's chain check.
type Integrity struct {
	OK       bool   `json:"ok"`
	Chunks   int    `json:"chunks"`
	BrokenAt *int   `json:"brokenAt"`
	Problem  string `json:"problem"`
	// Audited says the chain's last MAC matched the one in the audit
	// trail; false while recording or when that entry is gone.
	Audited bool `json:"audited"`
}

// HoldInput sets or clears a legal hold.
type HoldInput struct {
	Hold   bool   `json:"hold"`
	Reason string `json:"reason"`
}

// ShareInput lets one person watch a recording for a while.
type ShareInput struct {
	UserID string `json:"userId"`
	Hours  int    `json:"hours"`
}

// Share is a time-limited share of a recording.
type Share struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
}

// TerminateInput says why an administrator ends a session.
type TerminateInput struct {
	Reason string `json:"reason"`
}

// watchScope is what a person may watch: live sessions and recordings
// (remote.watch). Administrators, by their own role, may watch all; anyone
// else needs Watch access to the connection or a folder above it. Watch
// is a right of its own: Connect access does not give it.
type watchScope struct {
	all     bool
	servers bool
	conns   []string
	set     map[string]bool
}

func (w watchScope) covers(connection string) bool {
	if w.all {
		return true
	}
	if connection == "" {
		return false
	}
	return w.set[connection] || w.servers && isInventory(connection)
}

func isInventory(id string) bool { return strings.HasPrefix(id, inventoryPrefix) }

func (m *Module) watchScope(ctx context.Context, u platform.User) (watchScope, error) {
	if u.Role == "admin" {
		return watchScope{all: true}, nil
	}
	w := watchScope{set: map[string]bool{}}
	grants, err := m.grantsFor(ctx, u, "watch")
	if err != nil || len(grants) == 0 {
		return w, err
	}
	w.servers = grants["folder:"+ServersFolder]
	folders, err := m.folders(ctx)
	if err != nil {
		return w, err
	}
	saved, err := m.saved(ctx)
	if err != nil {
		return w, err
	}
	for _, c := range saved {
		if granted(grants, folders, c) {
			w.set[c.ID] = true
		}
	}
	for g := range grants {
		if id, ok := strings.CutPrefix(g, "connection:"+inventoryPrefix); ok {
			w.set[inventoryPrefix+id] = true
		}
	}
	for id := range w.set {
		w.conns = append(w.conns, id)
	}
	return w, nil
}

// sessionColumns are a session's columns, s being remote_sessions.
const sessionColumns = `s.id::text,s.terminal_id,s.connection_id,s.name,s.environment_id,s.target,s.protocol,s.user_id,s.username,s.started_at,s.ended_at,s.end_reason,s.exit_code,COALESCE(s.recording_id::text,'')`

func scanSession(row pgx.Row) (Session, error) {
	var s Session
	err := row.Scan(&s.ID, &s.TerminalID, &s.ConnectionID, &s.Name, &s.EnvironmentID, &s.Target, &s.Protocol, &s.UserID, &s.Username, &s.StartedAt, &s.EndedAt, &s.EndReason, &s.ExitCode, &s.RecordingID)
	s.Recorded = s.RecordingID != ""
	return s, err
}

// listSessions lists the sessions the caller may see, newest first:
// administrators see all; anyone else their own and those they may watch.
// state live or ended filters; before pages by start time.
func (m *Module) listSessions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := person(r)
	scope, err := m.watchScope(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	limit := pageLimit(r)
	args := []any{int64(tenant.Of(ctx)), limit}
	where := ""
	switch r.URL.Query().Get("state") {
	case "live":
		where += " AND s.ended_at IS NULL"
	case "ended":
		where += " AND s.ended_at IS NOT NULL"
	}
	if t, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("before")); err == nil {
		args = append(args, t)
		where += fmt.Sprintf(" AND s.started_at<$%d", len(args))
	}
	if !scope.all {
		args = append(args, u.ID, scope.conns, scope.servers)
		n := len(args)
		where += fmt.Sprintf(" AND (s.user_id=$%d OR s.connection_id=ANY($%d) OR ($%d AND s.connection_id LIKE 'server:%%'))", n-2, n-1, n)
	}
	rows, err := m.DB.Query(ctx, `SELECT `+sessionColumns+` FROM remote_sessions s WHERE s.tenant_id=$1`+where+` ORDER BY s.started_at DESC LIMIT $2`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load sessions")
			return
		}
		watch := scope.covers(s.ConnectionID)
		s.Live = s.EndedAt == nil && m.Running != nil && m.Running(s.TerminalID)
		s.CanWatch = watch && s.Live
		s.CanTerminate = scope.all && s.Live
		if !watch {
			s.RecordingID = ""
		}
		out = append(out, s)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load sessions")
		return
	}
	platform.JSON(w, 200, out)
}

func pageLimit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n < 1 || n > 500 {
		return 100
	}
	return n
}

// session finds a session the caller may see, or answers 404.
func (m *Module) session(w http.ResponseWriter, r *http.Request, scope watchScope) (Session, bool) {
	ctx := r.Context()
	s, err := scanSession(m.DB.QueryRow(ctx, `SELECT `+sessionColumns+` FROM remote_sessions s WHERE s.id::text=$1 AND s.tenant_id=$2`, r.PathValue("id"), int64(tenant.Of(ctx))))
	if err != nil || !scope.covers(s.ConnectionID) && s.UserID != person(r).ID {
		platform.Error(w, 404, "Session not found")
		return s, false
	}
	return s, true
}

// watchSession streams a live session to someone who may watch it, read
// only: what they type is never sent.
func (m *Module) watchSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, err := m.watchScope(ctx, person(r))
	if err != nil {
		platform.Error(w, 500, "Could not check access")
		return
	}
	s, ok := m.session(w, r, scope)
	if !ok {
		return
	}
	if !scope.covers(s.ConnectionID) {
		platform.Error(w, 403, "You may not watch this session")
		return
	}
	if s.EndedAt != nil || m.Watch == nil || m.Running == nil || !m.Running(s.TerminalID) {
		platform.Error(w, 409, "The session has ended")
		return
	}
	// The watch ends when the watcher loses Watch access.
	who := person(r)
	check := func(ctx context.Context) error {
		now, err := m.watchScope(tenant.With(ctx, tenant.Of(r.Context())), who)
		if err != nil || !now.covers(s.ConnectionID) {
			return errors.New("Your Watch access to this session ended")
		}
		return nil
	}
	m.Watch(w, r, s.TerminalID, check, func() error {
		return m.audit(r, "remote.session.watch", "remote-session:"+s.ID, "success", map[string]any{"terminal": s.TerminalID, "user": s.Username})
	})
}

// terminate ends a live session (administrators).
func (m *Module) terminate(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators end other people's sessions")
		return
	}
	var in TerminateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, ok := cleanText(in.Reason, 500)
	if !ok {
		platform.Error(w, 400, "Use a reason of up to 500 characters without control characters")
		return
	}
	s, found := m.session(w, r, watchScope{all: true})
	if !found {
		return
	}
	end := "Terminated by " + platform.CurrentUser(r).Username
	if reason != "" {
		end += ": " + reason
	}
	if s.EndedAt != nil || m.Terminate == nil || !m.Terminate(s.TerminalID, end) {
		platform.Error(w, 409, "The session has ended")
		return
	}
	m.audit(r, "remote.session.terminate", "remote-session:"+s.ID, "success", map[string]any{"terminal": s.TerminalID, "user": s.Username, "reason": reason})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// audit writes an entry; callers that must not go on unaudited (replay,
// export, watch) refuse when it fails.
func (m *Module) audit(r *http.Request, action, resource, outcome string, details any) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, resource, outcome, details))
	if err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not write an audit entry", "action", action, "error", err)
	}
	return err
}

// recordingColumns are a recording's columns: r is remote_recordings, s
// its session; $1 is the tenant.
const recordingColumns = `r.id::text,r.session_id::text,s.connection_id,s.name,s.target,s.protocol,s.username,r.state,r.stop_reason,r.required,r.input_recorded,
 r.bytes,r.raw_bytes,r.events,r.chunks,r.duration_ms,r.cols,r.rows,r.legal_hold,r.hold_reason,r.created_at,r.ended_at,r.chain_head,
 r.ended_at+make_interval(days=>COALESCE((SELECT st.retention_days FROM remote_recording_settings st WHERE st.tenant_id=$1),90))`

func scanRecording(row pgx.Row) (Recording, error) {
	var c Recording
	err := row.Scan(&c.ID, &c.SessionID, &c.ConnectionID, &c.Name, &c.Target, &c.Protocol, &c.Username, &c.State, &c.StopReason, &c.Required, &c.InputRecorded,
		&c.Bytes, &c.RawBytes, &c.Events, &c.Chunks, &c.DurationMs, &c.Cols, &c.Rows, &c.LegalHold, &c.HoldReason, &c.CreatedAt, &c.EndedAt, &c.head, &c.ExpiresAt)
	if c.LegalHold {
		c.ExpiresAt = nil
	}
	return c, err
}

// listRecordings lists the recordings the caller may watch, newest first:
// q matches the name, target or person.
func (m *Module) listRecordings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := person(r)
	scope, err := m.watchScope(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not load recordings")
		return
	}
	args := []any{int64(tenant.Of(ctx)), pageLimit(r), u.ID, m.now()}
	where := ""
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" && len(q) <= 200 {
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(strings.ToLower(q))+"%")
		where += fmt.Sprintf(" AND (lower(s.name) LIKE $%[1]d OR lower(s.target) LIKE $%[1]d OR lower(s.username) LIKE $%[1]d)", len(args))
	}
	if t, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("before")); err == nil {
		args = append(args, t)
		where += fmt.Sprintf(" AND r.created_at<$%d", len(args))
	}
	if !scope.all {
		args = append(args, scope.conns, scope.servers)
		n := len(args)
		where += fmt.Sprintf(" AND (s.connection_id=ANY($%d) OR ($%d AND s.connection_id LIKE 'server:%%') OR sh.expires_at IS NOT NULL)", n-1, n)
	}
	rows, err := m.DB.Query(ctx, `SELECT `+recordingColumns+`,sh.expires_at FROM remote_recordings r JOIN remote_sessions s ON s.id=r.session_id
 LEFT JOIN LATERAL (SELECT max(x.expires_at) expires_at FROM remote_recording_shares x WHERE x.recording_id=r.id AND x.user_id::text=$3 AND x.expires_at>$4) sh ON true
 WHERE r.tenant_id=$1`+where+` ORDER BY r.created_at DESC LIMIT $2`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load recordings")
		return
	}
	defer rows.Close()
	out := []Recording{}
	for rows.Next() {
		var c Recording
		err := rows.Scan(&c.ID, &c.SessionID, &c.ConnectionID, &c.Name, &c.Target, &c.Protocol, &c.Username, &c.State, &c.StopReason, &c.Required, &c.InputRecorded,
			&c.Bytes, &c.RawBytes, &c.Events, &c.Chunks, &c.DurationMs, &c.Cols, &c.Rows, &c.LegalHold, &c.HoldReason, &c.CreatedAt, &c.EndedAt, &c.head, &c.ExpiresAt, &c.SharedUntil)
		if err != nil {
			platform.Error(w, 500, "Could not load recordings")
			return
		}
		if c.LegalHold {
			c.ExpiresAt = nil
		}
		c.Manage = scope.all
		out = append(out, c)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load recordings")
		return
	}
	platform.JSON(w, 200, out)
}

// recording finds a recording the caller may watch, or answers 404 as for
// one that does not exist: whether it exists is only told to people who
// may watch it.
func (m *Module) recording(w http.ResponseWriter, r *http.Request) (Recording, watchScope, bool) {
	ctx := r.Context()
	u := person(r)
	scope, err := m.watchScope(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not check access")
		return Recording{}, scope, false
	}
	c, err := scanRecording(m.DB.QueryRow(ctx, `SELECT `+recordingColumns+` FROM remote_recordings r JOIN remote_sessions s ON s.id=r.session_id
 WHERE r.id::text=$2 AND r.tenant_id=$1`, int64(tenant.Of(ctx)), r.PathValue("id")))
	if err == nil && !scope.covers(c.ConnectionID) {
		var until time.Time
		if m.DB.QueryRow(ctx, `SELECT max(expires_at) FROM remote_recording_shares WHERE recording_id::text=$1 AND user_id::text=$2 AND expires_at>$3 AND tenant_id=$4`,
			c.ID, u.ID, m.now(), int64(tenant.Of(ctx))).Scan(&until) != nil {
			err = errors.New("not shared")
		} else {
			c.SharedUntil = &until
		}
	}
	if err != nil {
		platform.Error(w, 404, "Recording not found")
		return c, scope, false
	}
	c.Manage = scope.all
	return c, scope, true
}

func (m *Module) getRecording(w http.ResponseWriter, r *http.Request) {
	if c, _, ok := m.recording(w, r); ok {
		platform.JSON(w, 200, c)
	}
}

// verifyRecording checks a recording's chain.
func (m *Module) verifyRecording(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.recording(w, r)
	if !ok {
		return
	}
	in, err := m.integrity(r.Context(), c)
	if err != nil {
		platform.Error(w, 500, "Could not check the recording")
		return
	}
	platform.JSON(w, 200, in)
}

// integrity walks the chain once: each chunk's number follows the one
// before and its MAC matches, the last MAC is the recording's, and, once
// the recording has ended, the one the audit trail holds.
func (m *Module) integrity(ctx context.Context, c Recording) (Integrity, error) {
	out := Integrity{}
	if m.seal == nil {
		out.Problem = "This Core cannot open recordings"
		return out, nil
	}
	broken := func(at int, problem string) (Integrity, error) {
		out.BrokenAt, out.Problem = &at, problem
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT seq,mac,data FROM remote_recording_chunks WHERE recording_id::text=$1 AND tenant_id=$2 ORDER BY seq`, c.ID, int64(tenant.Of(ctx)))
	if err != nil {
		return out, err
	}
	var prev []byte
	n := 0
	for rows.Next() {
		var seq int
		var mac, data []byte
		if err = rows.Scan(&seq, &mac, &data); err != nil {
			rows.Close()
			return out, err
		}
		if seq != n {
			rows.Close()
			return broken(n, "A chunk is missing or out of order")
		}
		want := m.seal.link(c.ID, seq, prev, data)
		if !hmac.Equal(mac, want) {
			rows.Close()
			return broken(n, "A chunk was changed")
		}
		prev = mac
		n++
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	out.Chunks = n
	if n != c.Chunks || !hmac.Equal(prev, c.head) {
		return broken(n, "Chunks were removed or added")
	}
	if c.State != "recording" {
		var head string
		var chunks int
		err = m.DB.QueryRow(ctx, `SELECT COALESCE(details->>'chainHead',''),COALESCE((details->>'chunks')::int,-1) FROM audit
 WHERE action='remote.session.end' AND resource=$1 ORDER BY id DESC LIMIT 1`, "remote-session:"+c.SessionID).Scan(&head, &chunks)
		switch {
		case err == nil && (head != hex.EncodeToString(prev) || chunks != n):
			return broken(n, "The recording does not match the audit trail")
		case err == nil:
			out.Audited = true
		case !errors.Is(err, pgx.ErrNoRows):
			return out, err
		}
	}
	out.OK = true
	return out, nil
}

// cast streams a recording as asciicast v2 for replay; export sends the
// same as a download. Both are audited and both check the chain first: a
// recording that fails it is not served.
func (m *Module) cast(w http.ResponseWriter, r *http.Request) { m.serveCast(w, r, false) }

func (m *Module) export(w http.ResponseWriter, r *http.Request) { m.serveCast(w, r, true) }

func (m *Module) serveCast(w http.ResponseWriter, r *http.Request, download bool) {
	c, _, ok := m.recording(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	action := "remote.recording.view"
	if download {
		action = "remote.recording.export"
	}
	in, err := m.integrity(ctx, c)
	if err != nil {
		platform.Error(w, 500, "Could not read the recording")
		return
	}
	if !in.OK {
		m.audit(r, action, "remote-recording:"+c.ID, "failure", map[string]any{"problem": in.Problem})
		platform.Error(w, 409, "The recording failed its integrity check: "+in.Problem)
		return
	}
	if m.audit(r, action, "remote-recording:"+c.ID, "success", map[string]any{"session": c.SessionID, "user": c.Username, "name": c.Name}) != nil {
		platform.Error(w, 500, "Could not record this in the audit trail, so the recording is not shown")
		return
	}
	h := w.Header()
	// The body is terminal output from the host, never a page.
	h.Set("Content-Type", "application/x-asciicast")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "no-store")
	if download {
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="recording-%s.cast"`, c.ID))
	}
	if err = m.writeCast(ctx, w, c); err != nil {
		slog.WarnContext(ctx, "Remote Access: a recording stopped streaming", "recording", c.ID, "error", err)
	}
}

func (m *Module) writeCast(ctx context.Context, w io.Writer, c Recording) error {
	header := map[string]any{"version": 2, "width": max(c.Cols, 1), "height": max(c.Rows, 1), "timestamp": c.CreatedAt.Unix(),
		"title": c.Name, "env": map[string]string{"TERM": "xterm-256color"}}
	cw, err := newCastWriter(w, header, c.InputRecorded)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT seq,data FROM remote_recording_chunks WHERE recording_id::text=$1 AND tenant_id=$2 ORDER BY seq`, c.ID, int64(tenant.Of(ctx)))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var data []byte
		if err = rows.Scan(&seq, &data); err != nil {
			return err
		}
		plain, err := m.seal.open(c.ID, seq, data)
		if err != nil {
			return err
		}
		evs, err := decodeEvents(plain)
		if err != nil {
			return err
		}
		for _, e := range evs {
			if err = cw.write(e); err != nil {
				return err
			}
		}
	}
	return rows.Err()
}

// hold sets or clears a legal hold: a held recording is kept past
// retention and cannot be removed.
func (m *Module) hold(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators place legal holds")
		return
	}
	var in HoldInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, ok := cleanText(in.Reason, 500)
	if !ok || in.Hold && reason == "" {
		platform.Error(w, 400, "Give a reason of up to 500 characters for the hold")
		return
	}
	c, _, found := m.recording(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the hold")
		return
	}
	defer tx.Rollback(ctx)
	if !in.Hold {
		reason = ""
	}
	if _, err = tx.Exec(ctx, `UPDATE remote_recordings SET legal_hold=$2,hold_reason=$3 WHERE id::text=$1 AND tenant_id=$4`, c.ID, in.Hold, reason, int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not save the hold")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.recording.hold", "remote-recording:"+c.ID, "success", HoldInput{Hold: c.LegalHold, Reason: c.HoldReason}, HoldInput{Hold: in.Hold, Reason: reason}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the hold")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// removeRecording deletes a recording that has ended and is not on hold.
func (m *Module) removeRecording(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators remove recordings")
		return
	}
	c, _, found := m.recording(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the recording")
		return
	}
	defer tx.Rollback(ctx)
	var state string
	var held bool
	if err = tx.QueryRow(ctx, `SELECT state,legal_hold FROM remote_recordings WHERE id::text=$1 AND tenant_id=$2 FOR UPDATE`, c.ID, int64(tenant.Of(ctx))).Scan(&state, &held); err != nil {
		platform.Error(w, 404, "Recording not found")
		return
	}
	switch {
	case held:
		platform.Error(w, 409, "The recording is on legal hold; clear the hold first")
		return
	case state == "recording":
		platform.Error(w, 409, "The session is still being recorded")
		return
	}
	if _, err = tx.Exec(ctx, `DELETE FROM remote_recordings WHERE id::text=$1 AND tenant_id=$2`, c.ID, int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not remove the recording")
		return
	}
	before := map[string]any{"session": c.SessionID, "name": c.Name, "user": c.Username, "createdAt": c.CreatedAt, "chunks": c.Chunks, "chainHead": hex.EncodeToString(c.head)}
	if err = platform.AuditTx(ctx, tx, r, "remote.recording.delete", "remote-recording:"+c.ID, "success", before, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the recording")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) listShares(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators share recordings")
		return
	}
	c, _, found := m.recording(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT x.id::text,x.user_id::text,COALESCE(u.username,''),x.expires_at,x.created_by,x.created_at FROM remote_recording_shares x
 LEFT JOIN users u ON u.id=x.user_id WHERE x.recording_id::text=$1 AND x.tenant_id=$2 AND x.expires_at>$3 ORDER BY x.created_at`, c.ID, int64(tenant.Of(ctx)), m.now())
	if err != nil {
		platform.Error(w, 500, "Could not load shares")
		return
	}
	defer rows.Close()
	out := []Share{}
	for rows.Next() {
		var s Share
		if err = rows.Scan(&s.ID, &s.UserID, &s.Username, &s.ExpiresAt, &s.CreatedBy, &s.CreatedAt); err != nil {
			platform.Error(w, 500, "Could not load shares")
			return
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

// share lets one person watch a recording for 1 to 168 hours, through
// its link, without Watch access.
func (m *Module) share(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators share recordings")
		return
	}
	var in ShareInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Hours < 1 || in.Hours > 168 {
		platform.Error(w, 400, "Share for 1 to 168 hours")
		return
	}
	c, _, found := m.recording(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	principal, err := m.checkPrincipal(ctx, "user:"+in.UserID)
	if err != nil {
		platform.Error(w, 400, "Choose a person who exists")
		return
	}
	user := strings.TrimPrefix(principal, "user:")
	until := m.now().Add(time.Duration(in.Hours) * time.Hour)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not share the recording")
		return
	}
	defer tx.Rollback(ctx)
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO remote_recording_shares(recording_id,user_id,expires_at,created_by,tenant_id) VALUES($1::uuid,$2::uuid,$3,$4,$5) RETURNING id::text`,
		c.ID, user, until, platform.CurrentUser(r).Username, int64(tenant.Of(ctx))).Scan(&id); err != nil {
		platform.Error(w, 500, "Could not share the recording")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.recording.share", "remote-recording:"+c.ID, "success", nil, map[string]any{"share": id, "user": user, "expiresAt": until}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not share the recording")
		return
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) unshare(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators share recordings")
		return
	}
	c, _, found := m.recording(w, r)
	if !found {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the share")
		return
	}
	defer tx.Rollback(ctx)
	var user string
	if err = tx.QueryRow(ctx, `DELETE FROM remote_recording_shares WHERE id::text=$1 AND recording_id::text=$2 AND tenant_id=$3 RETURNING user_id::text`,
		r.PathValue("share"), c.ID, int64(tenant.Of(ctx))).Scan(&user); err != nil {
		platform.Error(w, 404, "Share not found")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "remote.recording.unshare", "remote-recording:"+c.ID, "success", map[string]any{"share": r.PathValue("share"), "user": user}, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the share")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Run removes recordings past retention, ends sessions a stopped Core left
// open and closes recordings no Core writes any more.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		m.Sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Sweep is one pass of Run. Each pass removes at most 500 recordings, so
// its work stays bounded; the next pass continues.
func (m *Module) Sweep(ctx context.Context) {
	now := m.now()
	stale := now.Add(-heartbeat - 10*time.Minute)
	if _, err := m.DB.Exec(ctx, `UPDATE remote_recordings SET state='interrupted',stop_reason='Core stopped while recording',ended_at=updated_at WHERE state='recording' AND updated_at<$1`, stale); err != nil {
		slog.Warn("Remote Access: could not close stale recordings", "error", err)
	}
	// A session whose recording a stopped Core left behind ended then too.
	// Sessions without a recording are left to the Core that runs them:
	// with several replicas, another one may still hold them.
	if _, err := m.DB.Exec(ctx, `UPDATE remote_sessions s SET ended_at=r.ended_at,end_reason='Ended while Core was stopped' FROM remote_recordings r
 WHERE r.session_id=s.id AND r.state='interrupted' AND s.ended_at IS NULL`); err != nil {
		slog.Warn("Remote Access: could not close stale sessions", "error", err)
	}
	rows, err := m.DB.Query(ctx, `DELETE FROM remote_recordings WHERE id IN (SELECT r.id FROM remote_recordings r WHERE NOT r.legal_hold AND r.state<>'recording'
 AND r.ended_at<($1::timestamptz-make_interval(days=>COALESCE((SELECT st.retention_days FROM remote_recording_settings st WHERE st.tenant_id=r.tenant_id),90))) LIMIT 500)
 RETURNING id::text,session_id::text,tenant_id`, now)
	if err != nil {
		slog.Warn("Remote Access: could not apply recording retention", "error", err)
		return
	}
	type removed struct {
		id, session string
		tenant      int64
	}
	var gone []removed
	for rows.Next() {
		var x removed
		if rows.Scan(&x.id, &x.session, &x.tenant) == nil {
			gone = append(gone, x)
		}
	}
	rows.Close()
	for _, x := range gone {
		e := platform.AuditEntry{Actor: "system", Action: "remote.recording.delete", Resource: "remote-recording:" + x.id, Outcome: "success",
			Details: map[string]any{"session": x.session, "reason": "retention"}}
		if err := platform.WriteAudit(tenant.With(ctx, tenant.ID(x.tenant)), m.DB, e); err != nil {
			slog.Warn("Remote Access: could not audit a retention removal", "error", err)
		}
	}
}
