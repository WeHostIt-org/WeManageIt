package remote

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/terminals"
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
	// Typists are the people the owner lets type (shared typing); CanType
	// says the caller is one, and CanShare that the caller owns a session
	// that can be shared for typing.
	Typists  []terminals.Typist `json:"typists,omitempty"`
	CanType  bool               `json:"canType,omitempty"`
	CanShare bool               `json:"canShare,omitempty"`
	// Replica is the Core that runs a live session. Elsewhere says it is
	// not this one: requests go to the active Core, so it cannot be
	// watched or ended from here (Note says so).
	Replica   string `json:"replica,omitempty"`
	Elsewhere bool   `json:"elsewhere,omitempty"`
	Note      string `json:"note,omitempty"`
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
	// Parts is how many parts the player loads it in (cast?part=N); 1 for
	// all but long recordings.
	Parts     int `json:"parts"`
	head      []byte
	userID    string
	startedAt time.Time
	updatedAt time.Time
	// keyID names the master key its chunks are under, empty for the first.
	keyID string
}

// bind is the recording's session binding (binding).
func (c Recording) bind() string {
	return binding(c.SessionID, c.userID, c.ConnectionID, c.Target, c.startedAt)
}

// Integrity statuses.
const (
	// Verified: every chunk opens, the chain is whole, and the audit
	// trail's start and end entries agree with it.
	Verified = "verified"
	// NotYetVerified: nothing is wrong so far, but the audit trail cannot
	// vouch for the end yet (still recording, or left open by a Core that
	// stopped).
	NotYetVerified = "unverified"
	// DoesNotMatch: a chunk, the chain or the audit trail disagrees.
	DoesNotMatch = "mismatch"
)

// Integrity is a recording's check.
type Integrity struct {
	// OK is set unless the recording Does Not Match.
	OK     bool   `json:"ok"`
	Status string `json:"status"`
	Chunks int    `json:"chunks"`
	// BrokenAt is the first chunk that failed, when one did.
	BrokenAt *int   `json:"brokenAt"`
	Problem  string `json:"problem"`
	// Audited says the audit trail's end entry matched the chain.
	Audited bool `json:"audited"`
}

// partChunks is how many chunks one part of a long recording holds.
const partChunks = 64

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
const sessionColumns = `s.id::text,s.terminal_id,s.connection_id,s.name,s.environment_id,s.target,s.protocol,s.user_id,s.username,s.started_at,s.ended_at,s.end_reason,s.exit_code,COALESCE(s.recording_id::text,''),s.replica`

func scanSession(row pgx.Row) (Session, error) {
	var s Session
	err := row.Scan(&s.ID, &s.TerminalID, &s.ConnectionID, &s.Name, &s.EnvironmentID, &s.Target, &s.Protocol, &s.UserID, &s.Username, &s.StartedAt, &s.EndedAt, &s.EndReason, &s.ExitCode, &s.RecordingID, &s.Replica)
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
		m.place(&s)
		s.CanWatch = watch && s.Live && !s.Elsewhere
		s.CanTerminate = scope.all && s.Live && !s.Elsewhere
		if s.Live && !s.Elsewhere && m.Typists != nil {
			if t := m.Typists(s.TerminalID); len(t) > 0 && (s.UserID == u.ID || scope.all || watch) {
				s.Typists = t
			}
			s.CanType = m.Typing != nil && m.Typing(s.TerminalID, u.ID)
			s.CanShare = s.UserID == u.ID && s.ConnectionID != "" && !terminals.Graphical(s.Protocol) && terminals.Service(s.Protocol) == ""
		}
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

// place says whether a session is live and where: a session this Core
// runs is live while its terminal is; one another Core runs is live while
// the database says so, and is marked Elsewhere.
func (m *Module) place(s *Session) {
	if s.EndedAt != nil {
		s.Replica = ""
		return
	}
	if s.Replica == "" || s.Replica == m.coreID() {
		s.Live = m.Running != nil && m.Running(s.TerminalID)
		return
	}
	s.Live, s.Elsewhere = true, true
	s.Note = "Another Core (" + s.Replica + ") runs this session. Requests go to the active Core, so it cannot be watched or ended from here; it ends when that Core stops."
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
	if isAssist(s.ConnectionID) {
		platform.Error(w, 403, errAssistWatch.Error())
		return
	}
	m.place(&s)
	if s.Elsewhere {
		platform.Error(w, 409, s.Note)
		return
	}
	rec := m.followed(s.TerminalID)
	graphical := terminals.Graphical(s.Protocol)
	if !s.Live || m.Watch == nil || (rec == nil && !graphical) {
		platform.Error(w, 409, "The session has ended")
		return
	}
	// The watch ends when the watcher loses Watch access; a watcher who
	// may type stops typing when they may no longer open the connection or
	// the policies stop allowing shared typing.
	who := person(r)
	// A person the owner lets type is checked as they join, before any key
	// of theirs can reach the session.
	if m.Typing != nil && m.Typing(s.TerminalID, who.ID) {
		if err := m.mayType(ctx, who, s); err != nil {
			if errors.Is(err, platform.ErrCheckUnavailable) {
				platform.Error(w, 503, "Could not check your access")
				return
			}
			if m.Uninvite != nil {
				_ = m.Uninvite(s.TerminalID, "", who.ID)
			}
		}
	}
	check := func(ctx context.Context) error {
		ctx = tenant.With(ctx, tenant.Of(r.Context()))
		now, err := m.watchScope(ctx, who)
		if err != nil || !now.covers(s.ConnectionID) {
			return errors.New("Your Watch access to this session ended")
		}
		if m.Typing != nil && m.Typing(s.TerminalID, who.ID) {
			if err := m.mayType(ctx, who, s); err != nil && !errors.Is(err, platform.ErrCheckUnavailable) && m.Uninvite != nil {
				_ = m.Uninvite(s.TerminalID, "", who.ID)
			}
		}
		return nil
	}
	// Watchers see the recording's masked copy of the output, from their
	// own pool with limits per person and per session.
	feed := func() (terminals.WatchFeed, error) {
		if err := m.watchStart(who.ID); err != nil {
			return terminals.WatchFeed{}, err
		}
		if graphical {
			// A desktop is watched by joining it read only at the gateway,
			// which sends the whole screen first.
			d, release, err := m.watchDesktop(context.WithoutCancel(ctx), s.TerminalID)
			if err != nil {
				m.watchDone(who.ID)
				return terminals.WatchFeed{}, err
			}
			var once sync.Once
			return terminals.WatchFeed{Desktop: d, Stop: func() { once.Do(func() { d.Close(); release(); m.watchDone(who.ID) }) }}, nil
		}
		f, err := rec.watch(who.ID)
		if err != nil {
			m.watchDone(who.ID)
		}
		return f, err
	}
	m.Watch(w, r, s.TerminalID, check, func() error {
		return m.audit(r, "remote.session.watch", "remote-session:"+s.ID, "success", map[string]any{"terminal": s.TerminalID, "user": s.Username})
	}, feed)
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
	m.place(&s)
	if s.Elsewhere {
		platform.Error(w, 409, s.Note)
		return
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
 r.ended_at+make_interval(days=>COALESCE((SELECT st.retention_days FROM remote_recording_settings st WHERE st.tenant_id=$1),90)),s.user_id,s.started_at,r.updated_at,r.key_id`

func scanRecording(row pgx.Row, extra ...any) (Recording, error) {
	var c Recording
	err := row.Scan(append([]any{&c.ID, &c.SessionID, &c.ConnectionID, &c.Name, &c.Target, &c.Protocol, &c.Username, &c.State, &c.StopReason, &c.Required, &c.InputRecorded,
		&c.Bytes, &c.RawBytes, &c.Events, &c.Chunks, &c.DurationMs, &c.Cols, &c.Rows, &c.LegalHold, &c.HoldReason, &c.CreatedAt, &c.EndedAt, &c.head, &c.ExpiresAt,
		&c.userID, &c.startedAt, &c.updatedAt, &c.keyID}, extra...)...)
	if c.LegalHold {
		c.ExpiresAt = nil
	}
	c.Parts = max(1, (c.Chunks+partChunks-1)/partChunks)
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
		var until *time.Time
		c, err := scanRecording(rows, &until)
		if err != nil {
			platform.Error(w, 500, "Could not load recordings")
			return
		}
		c.SharedUntil = until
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

// verifyRecording checks a recording: every chunk opens and decodes, the
// chain is whole, and the audit trail agrees.
func (m *Module) verifyRecording(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.recording(w, r)
	if !ok {
		return
	}
	in, err := m.walk(r.Context(), c, 0, -1, nil)
	if err != nil {
		platform.Error(w, 500, "Could not check the recording")
		return
	}
	platform.JSON(w, 200, in)
}

// chunkPage is how many chunks walk reads per query, so no query holds a
// long snapshot.
const chunkPage = 8

// walk reads chunks from..to (to -1: to the end) in order, a page at a
// time, checking each as it goes: its number follows the one before, its
// MAC links to the one before, and it opens and decodes. fn, when set,
// gets each chunk's events. A walk of the whole recording also checks the
// count and last MAC against the recording and the audit trail (check).
// A failed check is not an error: it is in the Integrity returned.
func (m *Module) walk(ctx context.Context, c Recording, from, to int, fn func(seq int, evs []event) error) (Integrity, error) {
	out := Integrity{Status: DoesNotMatch}
	if m.vault == nil {
		out.Problem = "This Core cannot open recordings"
		return out, nil
	}
	broken := func(at int, problem string) (Integrity, error) {
		out.BrokenAt, out.Problem = &at, problem
		return out, nil
	}
	bind := c.bind()
	var prev []byte
	if from > 0 {
		if err := m.DB.QueryRow(ctx, `SELECT mac FROM remote_recording_chunks WHERE recording_id::text=$1 AND seq=$2 AND tenant_id=$3`,
			c.ID, from-1, int64(tenant.Of(ctx))).Scan(&prev); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return broken(from-1, "A chunk is missing or out of order")
			}
			return out, err
		}
	}
	n := from
	for to < 0 || n < to {
		limit := chunkPage
		if to >= 0 {
			limit = min(limit, to-n)
		}
		rows, err := m.DB.Query(ctx, `SELECT seq,mac,data FROM remote_recording_chunks WHERE recording_id::text=$1 AND tenant_id=$2 AND seq>=$3 ORDER BY seq LIMIT $4`,
			c.ID, int64(tenant.Of(ctx)), n, limit)
		if err != nil {
			return out, err
		}
		type chunk struct {
			seq       int
			mac, data []byte
		}
		var page []chunk
		for rows.Next() {
			var k chunk
			if err = rows.Scan(&k.seq, &k.mac, &k.data); err != nil {
				rows.Close()
				return out, err
			}
			page = append(page, k)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return out, err
		}
		keys := m.sealers()
		for _, k := range page {
			if k.seq != n {
				return broken(n, "A chunk is missing or out of order")
			}
			if !linked(keys, c.ID, k.seq, bind, prev, k.mac, k.data) {
				if m.rekeyed(ctx, c) {
					return out, errRekeyed
				}
				return broken(n, "A chunk was changed, or the session's record no longer matches it")
			}
			plain, err := openChunk(keys, c.ID, k.seq, bind, k.data)
			if err != nil {
				return broken(n, "A chunk cannot be opened")
			}
			evs, err := decodeEvents(plain)
			if err != nil {
				return broken(n, "A chunk cannot be read")
			}
			if fn != nil {
				if err = fn(k.seq, evs); err != nil {
					return out, err
				}
			}
			prev = k.mac
			n++
		}
		if len(page) < limit {
			break
		}
	}
	out.Chunks = n - from
	if to >= 0 {
		// A part checks its own chunks and their links; the whole
		// recording is checked by verify and by a full replay.
		if n != min(to, c.Chunks) {
			return broken(n, "A chunk is missing or out of order")
		}
		out.OK, out.Status = true, NotYetVerified
		return out, nil
	}
	if n != c.Chunks || !hmac.Equal(prev, c.head) {
		if m.rekeyed(ctx, c) {
			return out, errRekeyed
		}
		return broken(n, "Chunks were removed or added")
	}
	return m.check(ctx, c, out, prev)
}

// check compares a whole recording with the audit trail: the entry that
// started it must name it with the same session, person, connection,
// target and start time, and once it has ended the end entry must hold
// its last MAC and chunk count. An open recording no Core has written
// for a while is not verified.
func (m *Module) check(ctx context.Context, c Recording, out Integrity, head []byte) (Integrity, error) {
	n := out.Chunks
	mismatch := func(problem string) (Integrity, error) {
		out.Status, out.OK, out.BrokenAt, out.Problem = DoesNotMatch, false, &n, problem
		return out, nil
	}
	var recording, connection, target, user string
	var started int64
	err := m.DB.QueryRow(ctx, `SELECT COALESCE(details->>'recording',''),COALESCE(details->>'connection',''),COALESCE(details->>'target',''),
 COALESCE(details->>'user',''),COALESCE((details->>'startedAt')::bigint,0) FROM audit
 WHERE action IN ('remote.session.start','remote.session.recorded') AND resource=$1 AND details->>'recording'=$2 ORDER BY id LIMIT 1`,
		"remote-session:"+c.SessionID, c.ID).Scan(&recording, &connection, &target, &user, &started)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return mismatch("The audit trail has no entry that started this recording")
	case err != nil:
		return out, err
	case connection != c.ConnectionID || target != c.Target || user != c.userID || started != c.startedAt.UnixMicro():
		return mismatch("The session's record does not match the audit trail")
	}
	out.OK = true
	if c.State == "recording" {
		out.Status = NotYetVerified
		if m.now().Sub(c.updatedAt) > heartbeat+time.Minute {
			out.Problem = "No Core has written to this recording since " + c.updatedAt.UTC().Format(time.RFC3339) + ", so it cannot be verified"
		}
		return out, nil
	}
	var endHead string
	var chunks int
	var end int64
	err = m.DB.QueryRow(ctx, `SELECT id,COALESCE(details->>'chainHead',''),COALESCE((details->>'chunks')::int,-1) FROM audit
 WHERE action='remote.session.end' AND resource=$1 ORDER BY id DESC LIMIT 1`, "remote-session:"+c.SessionID).Scan(&end, &endHead, &chunks)
	if err == nil {
		endHead, err = m.movedHead(ctx, c, end, endHead)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		out.Status = NotYetVerified
		out.Problem = "The audit trail has no end entry for this recording: its Core stopped while recording"
		return out, nil
	case err != nil:
		return out, err
	case endHead != hex.EncodeToString(head) || chunks != n:
		return mismatch("The recording does not match the audit trail")
	}
	out.Status, out.Audited = Verified, true
	return out, nil
}

// movedHead follows a chain's end from the entry that ended the recording
// over the replacements of the master key since.
func (m *Module) movedHead(ctx context.Context, c Recording, end int64, head string) (string, error) {
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(details->>'chainHeadBefore',''),COALESCE(details->>'chainHead','') FROM audit
 WHERE action=$1 AND resource=$2 AND details->>'recording'=$3 AND id>$4 ORDER BY id`, rekeyAction, "remote-session:"+c.SessionID, c.ID, end)
	if err != nil {
		return head, err
	}
	defer rows.Close()
	for rows.Next() {
		var before, after string
		if err = rows.Scan(&before, &after); err != nil {
			return head, err
		}
		if before == head {
			head = after
		}
	}
	return head, rows.Err()
}

// cast streams a recording as asciicast v2 for replay; export sends the
// same as a download. Both are audited, and both check the recording as
// they stream it, in one pass: what fails before anything is sent is
// refused (409); what fails later aborts the response, so the browser and
// the CLI see an error, never a short recording that looks whole. A
// complete response ends with the trailers X-WMI-Recording-Chunks and
// X-WMI-Recording-Status. ?part=N (from 0) sends one part of a long
// recording (Recording.parts), its times starting at 0.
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
	from, to, part := 0, -1, -1
	if p := r.URL.Query().Get("part"); p != "" && !download {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n >= c.Parts {
			platform.Error(w, 400, fmt.Sprintf("Choose a part from 0 to %d", c.Parts-1))
			return
		}
		part, from, to = n, n*partChunks, (n+1)*partChunks
	}
	details := map[string]any{"session": c.SessionID, "user": c.Username, "name": c.Name}
	if part >= 0 {
		details["part"] = part
	}
	if m.audit(r, action, "remote-recording:"+c.ID, "success", details) != nil {
		platform.Error(w, 500, "Could not record this in the audit trail, so the recording is not shown")
		return
	}
	header := map[string]any{"version": 2, "width": max(c.Cols, 1), "height": max(c.Rows, 1), "timestamp": c.CreatedAt.Unix(),
		"title": c.Name, "env": map[string]string{"TERM": "xterm-256color"}}
	if part >= 0 {
		header["wmi_part"], header["wmi_parts"] = part, c.Parts
	}
	var cw *castWriter
	started := false
	in, err := m.walk(ctx, c, from, to, func(seq int, evs []event) error {
		if !started {
			started = true
			h := w.Header()
			// The body is terminal output from the host, never a page.
			h.Set("Content-Type", "application/x-asciicast")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
			h.Set("Cache-Control", "no-store")
			h.Set("Trailer", "X-WMI-Recording-Chunks, X-WMI-Recording-Status")
			if download {
				h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="recording-%s.cast"`, c.ID))
			}
			if len(evs) > 0 {
				header["wmi_offset"] = float64(evs[0].ms) / 1000
			}
			var err error
			if cw, err = newCastWriter(w, header, c.InputRecorded); err != nil {
				return err
			}
			if len(evs) > 0 {
				cw.base = evs[0].ms
			}
		}
		for _, e := range evs {
			if err := cw.write(e); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && !in.OK {
		m.audit(r, action, "remote-recording:"+c.ID, "failure", map[string]any{"problem": in.Problem})
		if !started {
			platform.Error(w, 409, "The recording failed its integrity check: "+in.Problem)
			return
		}
		err = errors.New(in.Problem)
	}
	if err != nil {
		if !started {
			platform.Error(w, 500, "Could not read the recording")
			return
		}
		slog.WarnContext(ctx, "Remote Access: a recording stopped streaming", "recording", c.ID, "error", err)
		// The client must not take what it got for the whole recording.
		panic(http.ErrAbortHandler)
	}
	if !started {
		// No chunks yet: a header only.
		h := w.Header()
		h.Set("Content-Type", "application/x-asciicast")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		h.Set("Cache-Control", "no-store")
		h.Set("Trailer", "X-WMI-Recording-Chunks, X-WMI-Recording-Status")
		if _, err = newCastWriter(w, header, c.InputRecorded); err != nil {
			return
		}
	}
	w.Header().Set("X-WMI-Recording-Chunks", strconv.Itoa(in.Chunks))
	w.Header().Set("X-WMI-Recording-Status", in.Status)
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
	// The recording may have been removed since it was read: then it is
	// missing, as for anyone.
	tag, err := tx.Exec(ctx, `UPDATE remote_recordings SET legal_hold=$2,hold_reason=$3 WHERE id::text=$1 AND tenant_id=$4`, c.ID, in.Hold, reason, int64(tenant.Of(ctx)))
	if err != nil {
		platform.Error(w, 500, "Could not save the hold")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Recording not found")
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
	// The delete itself checks the hold and the state again, so nothing
	// between the check above and here can let a held recording go.
	tag, err := tx.Exec(ctx, `DELETE FROM remote_recordings WHERE id::text=$1 AND tenant_id=$2 AND NOT legal_hold AND state<>'recording'`, c.ID, int64(tenant.Of(ctx)))
	if err != nil {
		platform.Error(w, 500, "Could not remove the recording")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The recording is on legal hold or still recording")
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

// closeOrphans ends sessions nobody runs any more: this Core's whose
// terminal is gone, and those of a Core that is no longer among the
// replicas (core_replicas, when Core shares its database).
func (m *Module) closeOrphans(ctx context.Context, now time.Time) {
	me := m.coreID()
	rows, err := m.DB.Query(ctx, `SELECT id::text,terminal_id,replica FROM remote_sessions WHERE ended_at IS NULL AND started_at<$1 LIMIT 1000`, now.Add(-time.Minute))
	if err != nil {
		slog.Warn("Remote Access: could not list open sessions", "error", err)
		return
	}
	type open struct{ id, terminal, replica string }
	var list []open
	for rows.Next() {
		var o open
		if rows.Scan(&o.id, &o.terminal, &o.replica) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	alive := map[string]bool{}
	var shared bool
	if m.DB.QueryRow(ctx, `SELECT to_regclass('core_replicas') IS NOT NULL`).Scan(&shared) == nil && shared {
		if rs, err := m.DB.Query(ctx, `SELECT id FROM core_replicas WHERE seen_at>now()-interval '1 minute'`); err == nil {
			for rs.Next() {
				var id string
				if rs.Scan(&id) == nil {
					alive[id] = true
				}
			}
			rs.Close()
		}
	}
	for _, o := range list {
		mine := o.replica == me || o.replica == "" && me == ""
		if mine && m.followed(o.terminal) != nil || !mine && (alive[o.replica] || !shared && o.replica == "") {
			continue
		}
		reason := "Ended while Core was stopped"
		if mine {
			reason = "Ended: its terminal is gone"
		}
		if _, err := m.DB.Exec(ctx, `UPDATE remote_sessions SET ended_at=$2,end_reason=$3 WHERE id::text=$1 AND ended_at IS NULL`, o.id, now, reason); err != nil {
			slog.Warn("Remote Access: could not close a session", "error", err)
		}
	}
}

// Run removes recordings past retention, ends sessions a stopped Core left
// open and closes recordings no Core writes any more.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	// The access sweep (break-glass alerts in the outbox, answers to apply)
	// runs more often.
	access := time.NewTicker(30 * time.Second)
	defer access.Stop()
	m.Sweep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.Sweep(ctx)
		case <-access.C:
			actx, cancel := context.WithTimeout(ctx, 20*time.Second)
			m.SweepAccess(actx)
			cancel()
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
	if _, err := m.DB.Exec(ctx, `UPDATE remote_sessions s SET ended_at=r.ended_at,end_reason='Ended while Core was stopped' FROM remote_recordings r
 WHERE r.session_id=s.id AND r.state='interrupted' AND s.ended_at IS NULL`); err != nil {
		slog.Warn("Remote Access: could not close stale sessions", "error", err)
	}
	m.closeOrphans(ctx, now)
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
