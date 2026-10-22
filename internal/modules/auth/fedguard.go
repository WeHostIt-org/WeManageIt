package auth

import (
	"strings"
	"sync"
	"time"
)

// Guards for trusted-JWT verification: concurrent verifications of one
// token and fetches of one issuer's keys share a single call, callers are
// rate-limited by address, and an issuer's last_error is written at most
// once a minute.

// flightGroup runs one call per key at a time; callers that arrive while
// it runs share its result (a small golang.org/x/sync/singleflight).
type flightGroup struct {
	mu    sync.Mutex
	calls map[string]*flightCall
}

type flightCall struct {
	done chan struct{}
	val  any
	err  error
}

func (g *flightGroup) do(key string, fn func() (any, error)) (any, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = map[string]*flightCall{}
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		<-c.done
		return c.val, c.err
	}
	c := &flightCall{done: make(chan struct{})}
	g.calls[key] = c
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()
	c.val, c.err = fn()
	return c.val, c.err
}

// windowLimiter counts events per key in fixed windows.
type windowLimiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	counts map[string]windowCount
	now    func() time.Time
}

type windowCount struct {
	start time.Time
	n     int
}

func newWindowLimiter(max int, window time.Duration) *windowLimiter {
	return &windowLimiter{max: max, window: window, counts: map[string]windowCount{}, now: time.Now}
}

func (l *windowLimiter) current(key string) windowCount {
	now := l.now()
	if len(l.counts) > 10000 {
		for k, c := range l.counts {
			if now.Sub(c.start) >= l.window {
				delete(l.counts, k)
			}
		}
	}
	c := l.counts[key]
	if now.Sub(c.start) >= l.window {
		c = windowCount{start: now}
	}
	return c
}

// allow counts one event and says whether it is within the limit.
func (l *windowLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.current(key)
	if c.n >= l.max {
		l.counts[key] = c
		return false
	}
	c.n++
	l.counts[key] = c
	return true
}

// blocked says whether the key reached the limit, without counting.
func (l *windowLimiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current(key).n >= l.max
}

// errorThrottle lets an issuer's last_error be written when it changes,
// and at most once a minute.
type errorThrottle struct {
	mu   sync.Mutex
	last map[string]throttled
	now  func() time.Time
}

type throttled struct {
	msg string
	at  time.Time
}

func (t *errorThrottle) shouldWrite(issuer, msg string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		t.last = map[string]throttled{}
	}
	now := time.Now()
	if t.now != nil {
		now = t.now()
	}
	prev, ok := t.last[issuer]
	if ok && (prev.msg == msg || now.Sub(prev.at) < time.Minute) {
		return false
	}
	if len(t.last) > 10000 {
		t.last = map[string]throttled{}
	}
	t.last[issuer] = throttled{msg: msg, at: now}
	return true
}

// clear forgets an issuer's error once a token verifies.
func (t *errorThrottle) clear(issuer string) {
	t.mu.Lock()
	delete(t.last, issuer)
	t.mu.Unlock()
}

var (
	jwtFlights flightGroup
	keyFlights flightGroup
	// jwtRequests limits bearer verifications per address; jwtFailures
	// blocks an address after repeated untrusted tokens.
	jwtRequests  = newWindowLimiter(600, time.Minute)
	jwtFailures  = newWindowLimiter(20, time.Minute)
	issuerErrors errorThrottle
)

// federatedKey says whether an API key was exchanged from a trusted JWT.
// Such keys are always capped: their role is the most they may do, and
// permissions never raise it. protectAPI (accounts.go) must treat a key
// whose source this accepts as capped even when its role equals its
// account's.
func federatedKey(source string) bool {
	return strings.HasPrefix(source, "federation:")
}
