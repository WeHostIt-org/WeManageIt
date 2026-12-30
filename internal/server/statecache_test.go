package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// changingEngine is a speedEngine whose networks can be created, so a test
// can see whether a write shows at once.
type changingEngine struct {
	*speedEngine
	mu    sync.Mutex
	added []map[string]any
}

func (e *changingEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if i := strings.Index(path[1:], "/"); strings.HasPrefix(path, "/v1.") && i > 0 {
		path = path[i+1:]
	}
	switch {
	case path == "/networks/create" && r.Method == "POST":
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		e.mu.Lock()
		id := fmt.Sprintf("%064x", 0xfeed00+len(e.added))
		e.added = append(e.added, map[string]any{"Id": id, "Name": in["Name"], "Driver": "bridge", "Scope": "local"})
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		fmt.Fprintf(w, `{"Id":%q,"Warning":""}`, id)
	case path == "/networks" && r.Method == "GET":
		e.calls.Add(1)
		time.Sleep(time.Duration(e.delay.Load()))
		var list []map[string]any
		_ = json.Unmarshal([]byte(e.networks), &list)
		e.mu.Lock()
		list = append(list, e.added...)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)
	default:
		e.speedEngine.ServeHTTP(w, r)
	}
}

// TestStateCache covers the cache of each Server's state through the API:
// a second read answers from the cache without asking the engine and says
// how old it is; a slow Server does not slow a cached read; a write shows
// at once; and permissions are checked on every request, so cached state
// warmed by an administrator never reaches someone who may not read the
// Server.
func TestStateCache(t *testing.T) {
	engine := &changingEngine{speedEngine: newSpeedEngine(20, 5, 5, 3)}
	// The cache refreshes nothing on its own here: how old an entry is when
	// the test reads it again depends on how busy the machine is.
	f := newInfraFixture(t, "statecache", engine, func(a *App) { a.State.Fresh, a.State.Every = time.Hour, time.Hour })
	base := "/api/environments/" + f.env

	get := func(c *http.Client, path string) (*http.Response, []byte) {
		t.Helper()
		res, err := f.rawGet(c, path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res, b
	}

	// Miss, then hit. Core's own background work reads the state too, such
	// as while the fixture was still being set up.
	f.app.State.Invalidate(f.ctx, f.env)
	res, _ := get(f.admin, base+"/containers/page?limit=50")
	if res.StatusCode != 200 || res.Header.Get("X-WMI-State-Source") != "live" {
		t.Fatalf("first read %d source %q", res.StatusCode, res.Header.Get("X-WMI-State-Source"))
	}
	before := engine.calls.Load()
	res, body := get(f.admin, base+"/containers/page?limit=50")
	if res.StatusCode != 200 || res.Header.Get("X-WMI-State-Source") != "cache" || res.Header.Get("X-WMI-State-At") == "" || res.Header.Get("X-WMI-State-Age") == "" {
		t.Fatalf("second read %d headers %v", res.StatusCode, res.Header)
	}
	if n := engine.calls.Load() - before; n != 0 {
		t.Fatalf("cached read asked the engine %d times", n)
	}
	if !strings.Contains(string(body), "app-000") {
		t.Fatalf("cached page %.300s", body)
	}

	// A slow Server does not slow a cached read.
	get(f.admin, base+"/networks")
	engine.delay.Store(int64(2 * time.Second))
	start := time.Now()
	res, _ = get(f.admin, base+"/networks")
	if took := time.Since(start); res.StatusCode != 200 || took > time.Second {
		t.Fatalf("cached networks on a slow Server: %d in %s", res.StatusCode, took)
	}
	engine.delay.Store(0)

	// A write shows at once.
	f.call(f.admin, "POST", base+"/networks", map[string]any{"name": "fresh-net", "driver": "bridge"}, 201)
	if body := f.call(f.admin, "GET", base+"/networks", nil, 200); !strings.Contains(string(body), "fresh-net") {
		t.Fatalf("network created through the API missing after the write: %.400s", body)
	}

	// Permissions on cached state, in resource mode.
	viewer := f.user("cache-viewer", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	var viewerID string
	for _, u := range users {
		if u.Username == "cache-viewer" {
			viewerID = u.ID
		}
	}
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	for _, p := range []string{"/containers/page?limit=50", "/containers", "/images", "/volumes", "/networks", "/health", "/host"} {
		f.call(f.admin, "GET", base+p, nil, 200)
		res, body := get(viewer, base+p)
		if res.StatusCode != 403 && res.StatusCode != 404 {
			t.Errorf("%s without a grant: %d %.200s", p, res.StatusCode, body)
		}
		if strings.Contains(string(body), "app-0") || strings.Contains(string(body), "net-0") {
			t.Errorf("%s without a grant reveals cached state: %.200s", p, body)
		}
	}
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewerID, "kind": "server", "target": f.env, "level": "read"}, 200)
	if body := f.call(viewer, "GET", base+"/networks", nil, 200); !strings.Contains(string(body), "fresh-net") {
		t.Fatalf("viewer with server read: %.300s", body)
	}
}
