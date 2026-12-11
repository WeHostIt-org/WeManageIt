package platform

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

// LiveSocket is a long-lived connection opened with someone's access: a
// terminal session, a browser attached to it, a Kubernetes console, or the
// socket an agent serves a terminal over. Checks at connection time are not
// enough for these, so they are kept in a registry that closes them when
// that access goes (see Live).
type LiveSocket struct {
	// Kind names the socket for logs: terminal, terminal-attach,
	// kubernetes-exec, agent-terminal, agent-files (a file channel).
	Kind string
	// UserID is the person it runs for; Grant is what allowed it, re-checked
	// with the registry's Permits: a delegation grant (server:<id>:execute:terminal,
	// right:…) or role:<role> when the person's role allowed it. Agent
	// sockets have neither.
	UserID, Grant string
	// Agent is the server whose agent serves it, if any.
	Agent string
	// Check, when set, is re-run with the access checks; an error closes the
	// socket with that reason (terminals disabled, DenyTerminals, a revoked
	// agent).
	Check func(ctx context.Context) error
	// Close ends the socket; it may be called more than once.
	Close func(reason string)
}

// LiveGrant is the grant a socket opened by r is re-checked against: the
// delegation that raised the request, or the person's role.
func LiveGrant(r *http.Request) string {
	if d, ok := DelegationFrom(r.Context()); ok {
		return d.Grant
	}
	return "role:" + CurrentUser(r).Role
}

// Registry holds live sockets.
type Registry struct {
	mu    sync.Mutex
	next  int
	items map[int]*LiveSocket
	// Permits re-checks that userID is active and still holds grant
	// (including role:<role>, with an active elevation counting). Auth
	// provides it; while it is nil only the sockets' own checks apply.
	Permits func(ctx context.Context, userID, grant string) bool
}

// Live is the registry modules use when none is given to them.
var Live = NewRegistry()

func NewRegistry() *Registry { return &Registry{items: map[int]*LiveSocket{}} }

// Add registers a socket and returns the function that forgets it, to call
// when it ends.
func (l *Registry) Add(s LiveSocket) (remove func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	id := l.next
	l.items[id] = &s
	return func() {
		l.mu.Lock()
		delete(l.items, id)
		l.mu.Unlock()
	}
}

func (l *Registry) snapshot() map[int]*LiveSocket {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[int]*LiveSocket, len(l.items))
	for id, s := range l.items {
		out[id] = s
	}
	return out
}

func (l *Registry) drop(id int, s *LiveSocket, reason string) {
	l.mu.Lock()
	delete(l.items, id)
	l.mu.Unlock()
	if s.Close != nil {
		s.Close(reason)
	}
}

// CloseWhere closes the sockets match selects and returns how many.
func (l *Registry) CloseWhere(match func(LiveSocket) bool, reason string) int {
	n := 0
	for id, s := range l.snapshot() {
		if match(*s) {
			l.drop(id, s, reason)
			n++
		}
	}
	return n
}

// CloseUser closes a person's sockets, such as when they are suspended.
func (l *Registry) CloseUser(userID, reason string) int {
	return l.CloseWhere(func(s LiveSocket) bool { return userID != "" && s.UserID == userID }, reason)
}

// CloseAgent closes the sockets an agent serves, such as when it is revoked.
func (l *Registry) CloseAgent(agentID, reason string) int {
	return l.CloseWhere(func(s LiveSocket) bool { return agentID != "" && s.Agent == agentID }, reason)
}

// Count counts the sockets match selects.
func (l *Registry) Count(match func(LiveSocket) bool) int {
	n := 0
	for _, s := range l.snapshot() {
		if match(*s) {
			n++
		}
	}
	return n
}

// Revalidate re-checks every socket and closes those whose person lost
// the access that opened them or whose own check now fails. A socket's
// person is checked once per pass, whatever number of sockets they hold.
func (l *Registry) Revalidate(ctx context.Context) {
	permits := l.Permits
	verdicts := map[[2]string]bool{}
	for id, s := range l.snapshot() {
		if s.UserID != "" && permits != nil {
			key := [2]string{s.UserID, s.Grant}
			ok, seen := verdicts[key]
			if !seen {
				ok = permits(ctx, s.UserID, s.Grant)
				verdicts[key] = ok
			}
			if !ok {
				l.drop(id, s, "Your access changed; open it again if you still may")
				continue
			}
		}
		if s.Check != nil {
			if err := s.Check(ctx); err != nil {
				l.drop(id, s, err.Error())
			}
		}
	}
}

// Run revalidates every interval until ctx ends.
func (l *Registry) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			cctx, cancel := context.WithTimeout(ctx, every)
			l.Revalidate(cctx)
			cancel()
		}
	}
}

// CloseReason trims a reason to fit a WebSocket close frame (123 bytes).
func CloseReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if len(reason) > 120 {
		// On a character boundary: a close reason must be valid UTF-8, or
		// the browser fails the connection instead of showing it.
		reason = strings.ToValidUTF8(reason[:120], "")
	}
	return reason
}
