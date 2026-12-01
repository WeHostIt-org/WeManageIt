package fileshare

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"wemanageit/internal/hostinfo"
)

// A file session (design §6.3) is one protocol connection's view of the
// shares: the account, how it signed in, and its access, re-checked every
// 60 seconds and at once after a grant or share change. Every protocol
// shows the same tree (§6.4): / lists the shares as folders named by slug,
// and /slug/… is inside that share. / itself is read-only.

// sessionRecheck is how often a session re-reads the account and grants.
const sessionRecheck = time.Minute

// Session is one protocol connection's access.
type Session struct {
	m      *Module
	Caller Caller
	// Method is how the account signed in (file-access-password,
	// account-password, directory-password or ssh-key); Secret is the file
	// access secret used, when one was.
	Method    string
	Secret    string
	authEpoch int64

	mu      sync.Mutex
	epoch   int64
	checked time.Time
	access  map[string]Access
	order   []string
	opened  map[string]*ShareFS
	ended   error
	// anonymous sessions sign in as nobody: shares open anonymously, read
	// only, with limit on the connection's bandwidth.
	anonymous bool
	limit     *rate.Limiter
	released  bool
	// only limits a LAN connector's session to the shares it presents (by
	// id); readOnly keeps it to reading.
	only     map[string]bool
	readOnly bool
	// onEnd is called once when the session loses its account, its secret,
	// or access to a share it opened: the connection is closed.
	onEnd func(error)
}

var errSessionEnded = &hostinfo.Error{Status: 403, Message: "This file session has ended: sign in again"}

// NewSession starts a file session for a signed-in caller. Its session id
// is set on the caller for Activity.
func (m *Module) NewSession(ctx context.Context, c Caller, method, secret string) (*Session, error) {
	if c.Session == "" {
		c.Session = newSessionID(c.Protocol)
	}
	s := &Session{m: m, Caller: c, Method: method, Secret: secret}
	_ = m.DB.QueryRow(ctx, `SELECT auth_epoch FROM users WHERE id::text=$1`, c.UserID).Scan(&s.authEpoch)
	if err := s.refresh(ctx, true); err != nil {
		return nil, err
	}
	return s, nil
}

func newSessionID(protocol string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return protocol + "-" + hex.EncodeToString(b)
}

// OnEnd sets what happens when the session ends.
func (s *Session) OnEnd(f func(error)) {
	s.mu.Lock()
	s.onEnd = f
	s.mu.Unlock()
}

func (m *Module) currentEpoch() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}

// valid checks the account and the secret the session signed in with.
func (s *Session) valid(ctx context.Context) error {
	if s.anonymous {
		return nil
	}
	if err := s.m.accountActive(ctx, s.Caller.UserID); err != nil {
		return err
	}
	var ok bool
	switch {
	case s.Secret != "":
		err := s.m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_access_secrets WHERE id::text=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now()))`, s.Secret).Scan(&ok)
		if err != nil {
			return err
		}
	case s.Method == "account-password":
		// A new password (auth_epoch) ends sessions that used the old one.
		var epoch int64
		if err := s.m.DB.QueryRow(ctx, `SELECT auth_epoch FROM users WHERE id::text=$1`, s.Caller.UserID).Scan(&epoch); err != nil {
			return err
		}
		ok = epoch == s.authEpoch
	default:
		ok = true
	}
	if !ok {
		return errSessionEnded
	}
	return nil
}

// refresh re-reads access when it is due (or forced). Losing the account,
// the secret, or any access a share already opened had ends the session.
func (s *Session) refresh(ctx context.Context, force bool) error {
	s.mu.Lock()
	if s.ended != nil {
		s.mu.Unlock()
		return s.ended
	}
	epoch := s.m.currentEpoch()
	if !force && epoch == s.epoch && time.Since(s.checked) < sessionRecheck {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	err := s.valid(ctx)
	var list []Access
	if err == nil {
		if s.anonymous {
			list, err = s.m.anonymousAccess(ctx, s.Caller)
		} else {
			list, err = s.m.Accessible(ctx, s.Caller)
		}
	}
	if err != nil {
		if errors.Is(err, errNoAccount) || err == errSessionEnded {
			s.end(errSessionEnded)
			return errSessionEnded
		}
		return err
	}
	access := map[string]Access{}
	order := []string{}
	for _, a := range list {
		if s.only != nil && !s.only[a.Share.ID] {
			continue
		}
		if s.readOnly {
			a.Caps.Create, a.Caps.Modify, a.Caps.Manage = false, false, false
			if !a.Caps.Download {
				continue
			}
		}
		access[a.Share.Slug] = a
		order = append(order, a.Share.Slug)
	}
	s.mu.Lock()
	var lost bool
	for slug, fs := range s.opened {
		now, ok := access[slug]
		if !ok || now.Unavailable != "" || now.Share.ID != fs.Access.Share.ID || reduced(fs.Access.Caps, now.Caps) {
			lost = true
		}
	}
	s.access, s.order, s.epoch, s.checked = access, order, epoch, time.Now()
	s.mu.Unlock()
	if lost {
		s.end(errSessionEnded)
		return errSessionEnded
	}
	return nil
}

// reduced reports whether now allows less than before.
func reduced(before, now Caps) bool {
	return (before.List && !now.List) || (before.Download && !now.Download) || (before.Create && !now.Create) ||
		(before.Modify && !now.Modify) || (!before.OwnOnly && now.OwnOnly)
}

func (s *Session) end(err error) {
	s.mu.Lock()
	if s.ended != nil {
		s.mu.Unlock()
		return
	}
	s.ended = err
	f := s.onEnd
	s.mu.Unlock()
	s.release()
	if f != nil {
		f(err)
	}
}

// End ends the session once its connection closed, without calling the
// OnEnd function.
func (s *Session) End() {
	s.mu.Lock()
	if s.ended == nil {
		s.ended = errors.New("closed")
	}
	s.mu.Unlock()
	s.release()
}

// release gives an anonymous session's place back, once.
func (s *Session) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.anonymous && !s.released {
		s.released = true
		s.m.anon.Add(-1)
	}
}

// Watch re-checks the session every few seconds until ctx ends, so a
// revoked grant or secret cuts even an idle or busy connection.
func (s *Session) Watch(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.refresh(ctx, false); errors.Is(err, errSessionEnded) {
				return
			}
		}
	}
}

// Shares lists the shares the session may use, in name order.
func (s *Session) Shares(ctx context.Context) ([]Access, error) {
	if err := s.refresh(ctx, false); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Access, 0, len(s.order))
	for _, slug := range s.order {
		out = append(out, s.access[slug])
	}
	return out, nil
}

// Share opens a share by slug for the session, once.
func (s *Session) Share(ctx context.Context, slug string) (*ShareFS, error) {
	if err := s.refresh(ctx, false); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if fs := s.opened[slug]; fs != nil {
		if a, ok := s.access[slug]; ok {
			// A copy carries the refreshed access: a request still running
			// on this connection reads the one it was given.
			next := *fs
			next.Access = a
			s.opened[slug] = &next
			s.mu.Unlock()
			return &next, nil
		}
	}
	a, ok := s.access[slug]
	s.mu.Unlock()
	if !ok {
		return nil, errNotFound
	}
	fs, err := s.m.OpenShare(ctx, a, s.Caller)
	if err != nil {
		return nil, err
	}
	if s.anonymous {
		fs.Who = anonymousName
		for _, l := range []*rate.Limiter{s.limit, s.m.shareLimiter(ctx, a.Share.ID)} {
			if l != nil {
				fs.limits = append(fs.limits, l)
			}
		}
	}
	s.mu.Lock()
	if s.opened == nil {
		s.opened = map[string]*ShareFS{}
	}
	s.opened[slug] = fs
	s.mu.Unlock()
	return fs, nil
}

// Resolve splits a session path into its share and the path inside it.
// The root (/) has no share: fs is nil and rest is "/".
func (s *Session) Resolve(ctx context.Context, p string) (fs *ShareFS, rest string, err error) {
	clean, err := CleanPath(p)
	if err != nil {
		return nil, "", err
	}
	if clean == "/" {
		if err := s.refresh(ctx, false); err != nil {
			return nil, "", err
		}
		return nil, "/", nil
	}
	slug, inside, _ := strings.Cut(strings.TrimPrefix(clean, "/"), "/")
	fs, err = s.Share(ctx, slug)
	if err != nil {
		return nil, "", err
	}
	return fs, path.Clean("/" + inside), nil
}

// rootEntry is a share as a folder in /.
func rootEntry(a Access) Entry {
	e := Entry{Name: a.Share.Slug, Type: "directory", Modified: a.Share.UpdatedAt}
	if e.Modified.IsZero() {
		e.Modified = time.Now().UTC()
	}
	return e
}

var errRootReadOnly = &hostinfo.Error{Status: 403, Message: "The top folder lists your shares; it cannot be changed"}
