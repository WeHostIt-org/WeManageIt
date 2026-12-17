package agents

import (
	"sync"
	"time"
)

// limiter allows up to max events per window for each key (a client
// address). It tracks at most limiterKeys keys; when full it forgets the
// key seen least recently instead of refusing everyone.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	seen   map[string][]time.Time
}

const limiterKeys = 10000

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, seen: map[string][]time.Time{}}
}

// allow records an event for key at now and reports whether it is within
// the limit.
func (l *limiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.seen[key][:0]
	for _, t := range l.seen[key] {
		if now.Sub(t) < l.window {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.max {
		l.seen[key] = recent
		return false
	}
	if _, ok := l.seen[key]; !ok && len(l.seen) >= limiterKeys {
		oldest, at := "", now
		for k, times := range l.seen {
			if len(times) == 0 {
				oldest = k
				break
			}
			if last := times[len(times)-1]; last.Before(at) {
				oldest, at = k, last
			}
		}
		delete(l.seen, oldest)
	}
	l.seen[key] = append(recent, now)
	return true
}

// Limits on what one agent, or anyone reaching Core, can make it do
// (Security 18): an enrolled agent, even one waiting for approval, could
// otherwise send 16 MiB check-ins in a loop or hold thousands of long polls.
const (
	// checkinsPerMinute allows asynchronous check-ins (30 s apart at the
	// shortest) with room for retries.
	checkinsPerMinute = 6
	// pollsPerAgent is above the agent's own task slots (4).
	pollsPerAgent = 8
	// largeBodies is how many check-in or telemetry bodies Core reads at
	// once, from all agents.
	largeBodies = 32
)

type transportLimits struct {
	checkins *limiter
	bodies   chan struct{}
	mu       sync.Mutex
	polls    map[string]int
}

func (m *Module) limits() *transportLimits {
	m.transportOnce.Do(func() {
		if m.transport == nil {
			perMinute := checkinsPerMinute
			if m.CheckinsPerMinute > 0 {
				perMinute = m.CheckinsPerMinute
			}
			m.transport = &transportLimits{checkins: newLimiter(perMinute, time.Minute), bodies: make(chan struct{}, largeBodies), polls: map[string]int{}}
		}
	})
	return m.transport
}

// pollStart counts a long poll for an agent and reports whether it is
// within the limit; pollEnd ends one that started.
func (l *transportLimits) pollStart(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.polls[id] >= pollsPerAgent {
		return false
	}
	l.polls[id]++
	return true
}

func (l *transportLimits) pollEnd(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.polls[id]--; l.polls[id] <= 0 {
		delete(l.polls, id)
	}
}
