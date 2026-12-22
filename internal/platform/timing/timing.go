// Package timing measures where a request's time goes: in the database, in
// the cache (Valkey) and waiting for a Server or its agent. The request
// middleware puts a Clock in each request's context and sends what it
// measured in the Server-Timing header, so a slow request can be read in the
// browser's network panel (docs/API.md).
package timing

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Header is the response header with the measured times.
const Header = "Server-Timing"

// Part is something a request waits for.
type Part int

const (
	Database Part = iota
	Cache
	// Agent is a Server's engine, asked directly or through its agent.
	Agent
	parts
)

var names = [parts]string{`db;desc="Database"`, `cache;desc="Cache"`, `agent;desc="Agent"`}

// Clock is one request's times. Work of one part that overlaps (queries run
// at once) counts once, so a part is never longer than the request.
type Clock struct {
	start time.Time

	mu     sync.Mutex
	detail bool
	part   [parts]struct {
		active int
		since  time.Time
		total  time.Duration
		used   bool
	}
}

type key struct{}

// With puts a new Clock, started now, in ctx.
func With(ctx context.Context) (context.Context, *Clock) {
	c := &Clock{start: time.Now()}
	return context.WithValue(ctx, key{}, c), c
}

// Of is the Clock in ctx, or nil. Every method accepts a nil Clock.
func Of(ctx context.Context) *Clock {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(key{}).(*Clock)
	return c
}

// Begin starts measuring part p for the request ctx belongs to; Clock.End
// ends it. Without a Clock (background work) it returns nil and does
// nothing.
func Begin(ctx context.Context, p Part) *Clock {
	c := Of(ctx)
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.part[p]
	if s.active == 0 {
		s.since = time.Now()
	}
	s.active++
	s.used = true
	return c
}

// End ends one Begin of part p.
func (c *Clock) End(p Part) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.part[p]
	if s.active == 0 {
		return
	}
	if s.active--; s.active == 0 {
		s.total += time.Since(s.since)
	}
}

// ShowDetail allows the header to name the parts. It is set once the
// request's person is known: to anyone else only the total is sent, so
// sign-in never tells how long its database work took.
func (c *Clock) ShowDetail() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.detail = true
	c.mu.Unlock()
}

// String is the Server-Timing value as of now: the total, then each part
// the request used, in milliseconds.
func (c *Clock) String() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	total := now.Sub(c.start)
	if !c.detail {
		// Whole milliseconds, for the same reason.
		return `total;desc="Total";dur=` + strconv.FormatInt(total.Milliseconds(), 10)
	}
	var b strings.Builder
	b.WriteString(`total;desc="Total";dur=` + millis(total))
	for p := range c.part {
		s := &c.part[p]
		if !s.used {
			continue
		}
		d := s.total
		if s.active > 0 {
			d += now.Sub(s.since)
		}
		b.WriteString(", " + names[p] + ";dur=" + millis(d))
	}
	return b.String()
}

func millis(d time.Duration) string {
	return strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', 1, 64)
}
