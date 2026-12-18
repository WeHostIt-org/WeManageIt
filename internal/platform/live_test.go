package platform

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLiveRegistry(t *testing.T) {
	l := NewRegistry()
	allowed := map[string]bool{"ann|server:a:execute:terminal": true, "bob|role:admin": true}
	l.Permits = func(_ context.Context, user, grant string) bool { return allowed[user+"|"+grant] }
	closed := map[string]string{}
	add := func(name string, s LiveSocket) func() {
		s.Close = func(reason string) { closed[name] = reason }
		return l.Add(s)
	}
	add("ann-terminal", LiveSocket{UserID: "ann", Grant: "server:a:execute:terminal", Agent: "a"})
	add("bob-attach", LiveSocket{UserID: "bob", Grant: "role:admin", Agent: "b"})
	denied := errors.New("Terminals are denied on this server")
	deny := false
	add("bob-console", LiveSocket{UserID: "bob", Grant: "role:admin", Check: func(context.Context) error {
		if deny {
			return denied
		}
		return nil
	}})
	forget := add("agent-b", LiveSocket{Agent: "b"})

	l.Revalidate(context.Background())
	if len(closed) != 0 {
		t.Fatalf("nothing changed, yet closed %v", closed)
	}
	// Losing the permission closes the socket at the next pass.
	allowed["ann|server:a:execute:terminal"] = false
	l.Revalidate(context.Background())
	if _, ok := closed["ann-terminal"]; !ok || len(closed) != 1 {
		t.Fatalf("closed %v", closed)
	}
	// A socket's own check closes it with its reason (DenyTerminals).
	deny = true
	l.Revalidate(context.Background())
	if closed["bob-console"] != denied.Error() {
		t.Fatalf("closed %v", closed)
	}
	// Revoking an agent closes what it serves; forgotten sockets stay out.
	forget()
	if n := l.CloseAgent("b", "revoked"); n != 1 || closed["bob-attach"] != "revoked" || closed["agent-b"] != "" {
		t.Fatalf("closed %d: %v", n, closed)
	}
	if n := l.Count(func(LiveSocket) bool { return true }); n != 0 {
		t.Fatalf("%d sockets left", n)
	}
}

func TestLiveGrantAndReaching(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/terminals/x/attach", nil)
	r = r.WithContext(WithUser(r.Context(), User{ID: "u", Role: "operator"}))
	if g := LiveGrant(r); g != "role:operator" {
		t.Fatal(g)
	}
	r = r.WithContext(WithDelegation(r.Context(), Delegation{Grant: "server:s:execute:attach", Role: "viewer"}))
	if g := LiveGrant(r); g != "server:s:execute:attach" {
		t.Fatal(g)
	}
	// A cleared delegation is no delegation.
	if _, ok := DelegationFrom(WithoutDelegation(r.Context())); ok {
		t.Fatal("delegation survived")
	}
	// Without a Reacher everything is reached; with one, its answer.
	if !Everything(Reaching(r, "read")) {
		t.Fatal("no reacher should reach everything")
	}
	r = r.WithContext(WithReacher(r.Context(), func(_ *http.Request, level string) Reach {
		return func(kind, id string) bool { return level == "read" && kind == "server" && id == "s" }
	}))
	reach := Reaching(r, "read")
	if Everything(reach) || !reach("server", "s") || reach("server", "t") || Reaching(r, "write")("server", "s") {
		t.Fatal("reacher not applied")
	}
}

// TestRevalidateUnavailable: a check that could not be made keeps a
// session that was fine for a few passes and closes it only when the
// outage lasts; a refusal closes it at once; each check has its own time
// limit (security review, item 9).
func TestRevalidateUnavailable(t *testing.T) {
	l := NewRegistry()
	var down bool
	closed := map[string]string{}
	add := func(name string, check func(ctx context.Context) error) {
		l.Add(LiveSocket{Kind: "terminal", Check: check, Close: func(reason string) { closed[name] = reason }})
	}
	add("flaky", func(context.Context) error {
		if down {
			return fmt.Errorf("%w: database", ErrCheckUnavailable)
		}
		return nil
	})
	add("refused", func(context.Context) error {
		if down {
			return errors.New("Your access ended")
		}
		return nil
	})
	add("fine", func(context.Context) error { return nil })
	ctx := context.Background()
	down = true
	l.Revalidate(ctx)
	if _, ok := closed["refused"]; !ok {
		t.Fatal("a refusal did not close its session")
	}
	if _, ok := closed["flaky"]; ok {
		t.Fatal("one unavailable check closed a session")
	}
	// It recovers: the count starts again.
	down = false
	l.Revalidate(ctx)
	down = true
	l.Revalidate(ctx)
	l.Revalidate(ctx)
	if _, ok := closed["flaky"]; ok {
		t.Fatal("unavailable checks after a recovery were counted with older ones")
	}
	l.Revalidate(ctx)
	if _, ok := closed["flaky"]; !ok {
		t.Fatal("a lasting outage did not close the session")
	}
	if _, ok := closed["fine"]; ok {
		t.Fatal("a session that was fine closed")
	}
	// One slow check does not use up the time of the others: each gets
	// its own deadline.
	var got time.Duration
	l2 := NewRegistry()
	l2.Add(LiveSocket{Kind: "terminal", Check: func(ctx context.Context) error {
		d, _ := ctx.Deadline()
		got = time.Until(d)
		return nil
	}})
	parent, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	l2.Revalidate(parent)
	if got <= 0 || got > CheckTimeout {
		t.Fatalf("a check's time limit is %v, want at most %v", got, CheckTimeout)
	}
}
