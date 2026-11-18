package fileshare

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"sort"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// Anonymous protocol access (design §11.4, read-only by decision): the
// username "anonymous" with any password reaches the shares that allow
// anonymous access over that protocol, to list and download. Anonymous
// sessions have their own cap and bandwidth limits per connection and per
// share; 0 means unlimited.

// anonymousProtocols are the protocols a share may open anonymously.
var anonymousProtocols = []string{"sftp", "scp", "webdav", "ftps", "ftp"}

// anonymousName is the username of anonymous access.
const anonymousName = "anonymous"

// FileSettings are File Sharing's instance settings.
type FileSettings struct {
	// AnonConnMbps caps each anonymous connection, in Mbit/s (0: no cap).
	AnonConnMbps int `json:"anonConnMbps"`
	// AnonShareMbps caps all anonymous connections to one share together.
	AnonShareMbps int `json:"anonShareMbps"`
	// AnonSessions caps anonymous connections on this Core.
	AnonSessions int `json:"anonSessions"`
	// AnonActive is the number of anonymous connections now (read-only).
	AnonActive int64     `json:"anonActive"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func (m *Module) fileSettings(ctx context.Context) (FileSettings, error) {
	var s FileSettings
	err := m.DB.QueryRow(ctx, `SELECT anon_conn_mbps,anon_share_mbps,anon_sessions,updated_at FROM file_settings`).Scan(&s.AnonConnMbps, &s.AnonShareMbps, &s.AnonSessions, &s.UpdatedAt)
	s.AnonActive = m.anon.Load()
	return s, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.fileSettings(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) updateSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in FileSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.AnonConnMbps < 0 || in.AnonShareMbps < 0 || in.AnonSessions < 0 || in.AnonConnMbps > 100000 || in.AnonShareMbps > 100000 || in.AnonSessions > 10000 {
		platform.Error(w, 400, "Limits are from 0 (no limit) to 100000 Mbit/s, and 0 to 10000 connections")
		return
	}
	ctx := r.Context()
	before, err := m.fileSettings(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE file_settings SET anon_conn_mbps=$1,anon_share_mbps=$2,anon_sessions=$3,updated_by=$4,updated_at=now()`,
		in.AnonConnMbps, in.AnonShareMbps, in.AnonSessions, nullable(platform.CurrentUser(r).ID)); err != nil {
		fail(w, err)
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "fileshare.settings.update", "file-settings", "success", map[string]any{
		"before": map[string]int{"anonConnMbps": before.AnonConnMbps, "anonShareMbps": before.AnonShareMbps, "anonSessions": before.AnonSessions},
		"after":  map[string]int{"anonConnMbps": in.AnonConnMbps, "anonShareMbps": in.AnonShareMbps, "anonSessions": in.AnonSessions}})); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.mu.Lock()
	m.shareLimits = nil
	m.mu.Unlock()
	out, _ := m.fileSettings(ctx)
	platform.JSON(w, 200, out)
}

// anonymousAccess lists the shares open anonymously over c.Protocol: list
// and download only. A share's own protocols must allow the protocol too.
func (m *Module) anonymousAccess(ctx context.Context, c Caller) ([]Access, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+shareColumns+shareFrom+` WHERE s.state='active' AND s.anonymous->'protocols' ? $1 ORDER BY lower(s.name)`, c.Protocol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Access{}
	for rows.Next() {
		s, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		proto := c.Protocol
		if proto == "ftp" {
			proto = "ftps"
		}
		if !slices.Contains(s.Protocols, proto) || !slices.Contains(s.Anonymous.Protocols, c.Protocol) {
			continue
		}
		a := Access{Share: s, Level: "read", Caps: Caps{List: true, Download: true}}
		switch {
		case s.Source != "remote" && !s.HostManagement:
			a.Unavailable, a.Caps = "Host Management is off on the share's server", Caps{}
		case s.MountChanged:
			a.Unavailable, a.Caps = "A different disk is mounted at the share's folder", Caps{}
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Share.Name < out[j].Share.Name })
	return out, rows.Err()
}

var errAnonymousFull = &hostinfo.Error{Status: 503, Message: "Too many anonymous connections; try again later"}

// NewAnonymousSession starts an anonymous file session, within the cap.
// End releases its place.
func (m *Module) NewAnonymousSession(ctx context.Context, c Caller) (*Session, error) {
	set, err := m.fileSettings(ctx)
	if err != nil {
		return nil, err
	}
	if n := m.anon.Add(1); set.AnonSessions > 0 && n > int64(set.AnonSessions) {
		m.anon.Add(-1)
		return nil, errAnonymousFull
	}
	c.UserID, c.Username = "", anonymousName
	if c.Session == "" {
		c.Session = newSessionID(c.Protocol)
	}
	s := &Session{m: m, Caller: c, Method: "anonymous", anonymous: true}
	if set.AnonConnMbps > 0 {
		s.limit = newLimiter(set.AnonConnMbps)
	}
	if err := s.refresh(ctx, true); err != nil {
		s.release()
		return nil, err
	}
	return s, nil
}

// shareLimit is a share's anonymous bandwidth limiter.
type shareLimit struct {
	mbps int
	l    *rate.Limiter
}

func newLimiter(mbps int) *rate.Limiter {
	bps := mbps * 1_000_000 / 8
	return rate.NewLimiter(rate.Limit(bps), max(bps/10, 64<<10))
}

// shareLimiter is the limiter all anonymous sessions on a share share.
func (m *Module) shareLimiter(ctx context.Context, shareID string) *rate.Limiter {
	set, err := m.fileSettings(ctx)
	if err != nil || set.AnonShareMbps == 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shareLimits == nil {
		m.shareLimits = map[string]*shareLimit{}
	}
	sl := m.shareLimits[shareID]
	if sl == nil || sl.mbps != set.AnonShareMbps {
		sl = &shareLimit{mbps: set.AnonShareMbps, l: newLimiter(set.AnonShareMbps)}
		m.shareLimits[shareID] = sl
	}
	return sl.l
}

// throttled limits a file's reads with limiters.
type throttled struct {
	File
	ctx    context.Context
	limits []*rate.Limiter
}

func waitAll(ctx context.Context, limits []*rate.Limiter, n int) error {
	for _, l := range limits {
		for left := n; left > 0; {
			step := min(left, l.Burst())
			if err := l.WaitN(ctx, step); err != nil {
				return err
			}
			left -= step
		}
	}
	return nil
}

// chunk is how much a throttled read takes at once.
const chunk = 32 << 10

func (t *throttled) Read(p []byte) (int, error) {
	if len(p) > chunk {
		p = p[:chunk]
	}
	n, err := t.File.Read(p)
	if n > 0 {
		if werr := waitAll(t.ctx, t.limits, n); werr != nil && err == nil {
			err = werr
		}
	}
	return n, err
}

func (t *throttled) ReadAt(p []byte, off int64) (int, error) {
	if len(p) > chunk {
		p = p[:chunk]
	}
	n, err := t.File.ReadAt(p, off)
	if n > 0 {
		if werr := waitAll(t.ctx, t.limits, n); werr != nil && err == nil {
			err = werr
		}
	}
	return n, err
}

func (t *throttled) WriteTo(w io.Writer) (int64, error) {
	buf := make([]byte, chunk)
	var total int64
	for {
		n, err := t.Read(buf)
		if n > 0 {
			k, werr := w.Write(buf[:n])
			total += int64(k)
			if werr != nil {
				return total, werr
			}
		}
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

// anonymousPermissions signs an SSH client in as anonymous when any share
// allows anonymous SFTP or SCP; otherwise it fails like a wrong password.
func (m *Module) anonymousPermissions(ctx context.Context) (*ssh.Permissions, error) {
	var any bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_shares WHERE state='active' AND (anonymous->'protocols' ? 'sftp' OR anonymous->'protocols' ? 'scp'))`).Scan(&any)
	if !any {
		time.Sleep(200 * time.Millisecond)
		return nil, errors.New("anonymous access is off")
	}
	return &ssh.Permissions{Extensions: map[string]string{extName: anonymousName, extMethod: "anonymous"}}, nil
}
