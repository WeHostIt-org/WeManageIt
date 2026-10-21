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
