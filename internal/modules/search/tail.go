package search

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/search/query"
)

// Tail limits (§5.3).
const (
	tailsPerUser  = 2
	tailsTotal    = 32
	tailRate      = 200
	tailLifetime  = 15 * time.Minute
	tailRecheck   = 30 * time.Second
	tailHeartbeat = 15 * time.Second
)

type tailCounter struct {
	mu     sync.Mutex
	total  int
	byUser map[string]int
}

func (c *tailCounter) acquire(user string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byUser == nil {
		c.byUser = map[string]int{}
	}
	if c.total >= tailsTotal || c.byUser[user] >= tailsPerUser {
		return false
	}
	c.total++
	c.byUser[user]++
	return true
}

func (c *tailCounter) release(user string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.total--
	if c.byUser[user]--; c.byUser[user] <= 0 {
		delete(c.byUser, user)
	}
}

// tail streams new lines matching q (in:logs or in:audit) as Server-Sent
// Events: "line" events, "skipped" when sampling drops lines, and "end"
// with a reason when the stream stops.
func (m *Module) tail(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("q")
	n, ok := parseQuery(w, raw)
	if !ok {
		return
	}
	s, err := m.scope(r)
	if err != nil {
		platform.Error(w, 500, "Search failed")
		return
	}
	names := query.Fields(n, "in")
	if len(names) != 1 || (names[0] != "logs" && names[0] != "audit") {
		platform.Error(w, 400, "Follow one source: in:logs or in:audit")
		return
	}
	var src *TextSource
	for _, t := range m.textSources() {
		if t.Name == names[0] && t.allowed(r, s) {
			src = t
		}
	}
	if src == nil {
		platform.Error(w, 400, "Unknown source "+names[0])
		return
	}
	tq, err := textQuery(n, time.Now())
	if err != nil {
		queryError(w, err)
		return
	}
	u := workspaces.Caller(r.Context())
	if !m.tails.acquire(u.ID) {
		platform.Error(w, 429, "Too many live tails are open; close one first")
		return
	}
	defer m.tails.release(u.ID)
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tailLifetime)
	defer cancel()
	var lines <-chan LogLine
	if src.Name == "logs" {
		lq, err := logQuery(tq, m.logs().LabelNames())
		if err != nil {
			queryError(w, err)
			return
		}
		if lines, err = m.logs().Tail(ctx, s, lq); err != nil {
			platform.Error(w, 500, "Could not follow the logs")
			return
		}
	} else {
		lines = m.tailAudit(ctx, tq)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	send := func(event string, v any) bool {
		raw, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, raw); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	send("open", map[string]any{"lifetime": tailLifetime.Seconds()})
	recheck := time.NewTicker(tailRecheck)
	defer recheck.Stop()
	beat := time.NewTicker(tailHeartbeat)
	defer beat.Stop()
	second := time.NewTicker(time.Second)
	defer second.Stop()
	sent, skipped := 0, 0
	for {
		select {
		case <-ctx.Done():
			send("end", map[string]string{"reason": "The live tail ends after 15 minutes; start it again to continue."})
			return
		case <-recheck.C:
			// The person may have been suspended or lost access since.
			if !m.stillAllowed(r, src) {
				send("end", map[string]string{"reason": "Your access changed; the live tail stopped."})
				return
			}
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-second.C:
			if skipped > 0 {
				send("skipped", map[string]int{"count": skipped})
			}
			sent, skipped = 0, 0
		case l, ok := <-lines:
			if !ok {
				send("end", map[string]string{"reason": "The source stopped."})
				return
			}
			if sent >= tailRate {
				skipped++
				continue
			}
			sent++
			l.Matches = matchSpans(l.Line, tq.Words, tq.Regexes)
			if !send("line", l) {
				return
			}
		}
	}
}

// stillAllowed re-checks the caller, from the database, during a stream.
func (m *Module) stillAllowed(r *http.Request, src *TextSource) bool {
	u := workspaces.Caller(r.Context())
	if m.Live != nil && !m.Live(r.Context(), u.ID, "role:viewer") {
		return false
	}
	if src.Name == "audit" || m.Logs == nil {
		// Admin-only sources: the person must still be an administrator.
		return m.Live == nil || m.Live(r.Context(), u.ID, "role:admin")
	}
	return true
}

// tailAudit follows new audit entries matching the query.
func (m *Module) tailAudit(ctx context.Context, tq TextQuery) <-chan LogLine {
	out := make(chan LogLine, 256)
	var last int64
	_ = m.read.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM audit`).Scan(&last)
	spec := recordSpec{tsv: auditTSV, columns: map[string]string{"actor": "actor", "action": "action", "resource": "resource", "outcome": "outcome", "address": "address", "category": "category"}, lower: map[string]bool{"actor": true}}
	go func() {
		defer close(out)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			b := &sqlBuilder{}
			cond, err := compileRecord(b, tq.Node, spec)
			if err != nil {
				return
			}
			rows, err := m.read.Query(ctx, `SELECT id,created_at,actor,action,resource,outcome FROM audit WHERE `+cond+` AND id>`+b.arg(last)+` ORDER BY id LIMIT 500`, b.args...)
			if err != nil {
				return
			}
			for rows.Next() {
				var id int64
				var l LogLine
				var actor, action, resource, outcome string
				if rows.Scan(&id, &l.At, &actor, &action, &resource, &outcome) != nil {
					continue
				}
				last = max(last, id)
				l.ID, l.Line = strconv.FormatInt(id, 10), actor+" "+action+" "+resource+" → "+outcome
				l.Labels = map[string]string{"actor": actor, "action": action, "outcome": outcome}
				select {
				case out <- l:
				default:
				}
			}
			rows.Close()
		}
	}()
	return out
}
