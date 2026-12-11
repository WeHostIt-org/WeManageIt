package tenancy

import (
	"sync"
	"time"

	"wemanageit/internal/platform/tenant"
)

// rateCounter counts each tenant's API requests in the current minute, for
// the api_requests limit (quota.go). It is per Core: with several Cores a
// tenant may make up to the limit on each. It holds one small entry per
// tenant that made a request this minute, and forgets older minutes.
type rateCounter struct {
	mu     sync.Mutex
	minute int64
	counts map[tenant.ID]int64
}

// take counts one request for id at now and reports whether it is within
// limit, and how many seconds remain in the minute.
func (c *rateCounter) take(id tenant.ID, limit int64, now time.Time) (bool, int) {
	minute := now.Unix() / 60
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil || c.minute != minute {
		c.counts, c.minute = map[tenant.ID]int64{}, minute
	}
	c.counts[id]++
	return c.counts[id] <= limit, int(60 - now.Unix()%60)
}

// current is how many requests id made this minute on this Core.
func (c *rateCounter) current(id tenant.ID, now time.Time) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.minute != now.Unix()/60 {
		return 0
	}
	return c.counts[id]
}
