package server

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// hangingEngine is an engine that stops answering while hang is set, as one
// behind a dead agent or a black-holed address does.
type hangingEngine struct {
	*speedEngine
	hang atomic.Bool
}

func (e *hangingEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if e.hang.Load() {
		// Until Core gives up; draining the body lets the server notice.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
		return
	}
	e.speedEngine.ServeHTTP(w, r)
}

type healthAnswer struct {
	State, Error, Name, CheckedAt string
	Stale                         bool
	CPUs                          int
}

// TestHealthWait covers GET /api/environments/{id}/health?wait=: a Server
// that never answers is an "unreachable" answer within the wait, with the
// last known facts once there are any, and never holds the request open.
func TestHealthWait(t *testing.T) {
	engine := &hangingEngine{speedEngine: newSpeedEngine(3, 1, 1, 1)}
	f := newInfraFixture(t, "healthwait", engine)
	path := "/api/environments/" + f.env + "/health"
	read := func(path string) (healthAnswer, *http.Response) {
		t.Helper()
		start := time.Now()
		res, err := f.rawGet(f.admin, path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if took := time.Since(start); res.StatusCode != 200 || took > 5*time.Second {
			t.Fatalf("%s: %d in %s: %s", path, res.StatusCode, took, b)
		}
		var h healthAnswer
		f.decode(b, &h)
		return h, res
	}

	for _, bad := range []string{"0", "31", "soon", ""} {
		f.call(f.admin, "GET", path+"?wait="+bad, nil, 400)
	}
	f.call(f.admin, "GET", "/api/environments/00000000-0000-4000-8000-000000000000/health?wait=1", nil, 404)

	// Nothing known, and it hangs.
	engine.hang.Store(true)
	f.app.State.Invalidate(f.ctx, f.env)
	h, res := read(path + "?wait=1")
	if h.State != "unreachable" || h.Stale || h.CheckedAt != "" || !strings.Contains(h.Error, "engine did not answer in time") {
		t.Fatalf("hanging engine: %+v", h)
	}
	if st := res.Header.Get("Server-Timing"); !strings.Contains(st, `agent;desc="Agent"`) || !strings.Contains(st, "total;") || !strings.Contains(st, `db;desc="Database"`) {
		t.Errorf("Server-Timing %q", st)
	}
	if res.Header.Get("X-Request-ID") == "" {
		t.Error("no request ID")
	}

	// It answers: connected, with its facts.
	engine.hang.Store(false)
	f.app.State.Invalidate(f.ctx, f.env)
	if h, _ = read(path + "?wait=3"); h.State != "connected" || h.Stale || h.Error != "" || h.CheckedAt == "" {
		t.Fatalf("answering engine: %+v", h)
	}
	known := h

	// It goes away: the last known facts, marked stale, and the time they
	// were read.
	f.engine.CloseClientConnections()
	f.engine.Close()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		f.app.State.Refresh(f.env, "host")
		if h, res = read(path + "?wait=1"); h.State == "unreachable" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %+v after the engine went away", h)
		}
	}
	if !h.Stale || h.Name != known.Name || h.CPUs != known.CPUs || h.CheckedAt == "" || h.Error == "" || res.Header.Get("X-WMI-State-Error") == "" {
		t.Fatalf("gone engine: %+v, was %+v", h, known)
	}
	// Clients that only look at the status are told as before.
	f.app.State.Invalidate(f.ctx, f.env)
	f.call(f.admin, "GET", path, nil, 502)
}

// TestClusterHealthWait is the same for a Kubernetes cluster, whose last
// known health Core keeps in memory.
func TestClusterHealthWait(t *testing.T) {
	f := newInfraFixture(t, "clusterwait", nil)
	k := newKubeAPI(f)
	id := f.addCluster("prod", k)
	path := "/api/environments/" + id + "/health?wait=5"
	var h healthAnswer
	f.decode(f.call(f.admin, "GET", path, nil, 200), &h)
	if h.State != "connected" || h.Stale || h.Name != "prod" {
		t.Fatalf("cluster: %+v", h)
	}
	k.Close()
	f.decode(f.call(f.admin, "GET", path, nil, 200), &h)
	if h.State != "unreachable" || !h.Stale || h.Name != "prod" || h.Error == "" || h.CheckedAt == "" {
		t.Fatalf("cluster gone: %+v", h)
	}
}
