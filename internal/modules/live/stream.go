package live

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
)

// events streams changes as Server-Sent Events: "change" with a list of
// events the person may read, "resync" when changes were missed and every
// view should refetch, and keepalive comments. The stream ends after
// streamLifetime, or at once when its person loses access; the browser
// reconnects.
func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	// The stream re-checks access for as long as it is open: always from
	// PostgreSQL, never from kept permissions (docs/PERFORMANCE.md).
	r = r.WithContext(perfcache.Fresh(r.Context()))
	flusher, ok := w.(http.Flusher)
	if !ok {
		platform.Error(w, 500, "Streaming is not available")
		return
	}
	// A stream inside a tenant is re-checked against the person's standing
	// there with every pass of the live sockets, not only when it opens.
	var check func(context.Context) error
	if tenantOf(r.Context()) != 0 {
		if m.Recheck != nil {
			check = m.Recheck(r)
		}
		if check == nil {
			platform.Error(w, 404, "Not found")
			return
		}
	}
	s, ok := m.subscribe(u.ID, tenantOf(r.Context()))
	if !ok {
		platform.Error(w, 429, "Too many live update streams are open; close a tab or window")
		return
	}
	defer m.unsubscribe(s)
	ctx, cancel := context.WithTimeout(r.Context(), streamLifetime)
	defer cancel()
	sockets := m.Sockets
	if sockets == nil {
		sockets = platform.Live
	}
	remove := sockets.Add(platform.LiveSocket{Kind: "events", UserID: u.ID, Grant: platform.LiveGrant(r), Check: check, Close: func(string) { cancel() }})
	defer remove()

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	write := func(format string, args ...any) bool {
		// The server's write timeout is for ordinary responses; a stream
		// extends it with every write.
		_ = rc.SetWriteDeadline(time.Now().Add(time.Minute))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !write("retry: 3000\nevent: open\ndata: {}\n\n") {
		return
	}
	can := m.reader(r)
	beat := time.NewTicker(heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-beat.C:
			if !write(": keepalive\n\n") {
				return
			}
		case <-s.wake:
			batch, resync := s.take()
			if resync {
				if !write("event: resync\ndata: {}\n\n") {
					return
				}
				continue
			}
			var out []Event
			for _, e := range batch {
				if can(e) {
					out = append(out, e)
				}
			}
			if len(out) == 0 {
				continue
			}
			raw, _ := json.Marshal(out)
			if !write("event: change\ndata: %s\n\n", raw) {
				return
			}
		}
	}
}

// reader decides which events r's person may hear, remembering verdicts
// on API paths for a while: executions go to administrators and to whoever
// started them, API paths to whoever may read them.
func (m *Module) reader(r *http.Request) func(Event) bool {
	u := platform.CurrentUser(r)
	inTenant := tenantOf(r.Context()) != 0
	// An API key's own scopes and role narrow what it hears.
	byKey := r.Header.Get("Authorization") != ""
	type verdict struct {
		ok bool
		at time.Time
	}
	seen := map[string]verdict{}
	return func(e Event) bool {
		switch e.Kind {
		case "job":
			// Executions are not open inside tenants.
			return !inTenant && (u.Role == "admin" || (e.actor != "" && e.actor == u.ID))
		case "api", "state":
			if v, ok := seen[e.ID]; ok && time.Since(v.at) < verdictTTL {
				return v.ok
			}
			if len(seen) > 1000 {
				clear(seen)
			}
			ok := false
			if inTenant && !byKey {
				// The tenant role a route asks for decides, as it does for
				// the request itself. The instance role the person acts
				// with would refuse what a tenant's members may read and
				// the platform keeps to administrators, such as Flows.
				ok = true
			} else if m.CanReadPath != nil {
				ok = m.CanReadPath(r, "/api"+e.ID)
			} else {
				ok = u.Role == "admin"
			}
			if ok && inTenant {
				ok = m.Readable != nil && m.Readable(r.Context(), "/api"+e.ID)
			}
			seen[e.ID] = verdict{ok, time.Now()}
			return ok
		}
		return false
	}
}
