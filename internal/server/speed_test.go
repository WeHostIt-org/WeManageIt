package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// speedEngine is a Docker engine with many objects that answers every
// request after a fixed delay, standing in for a Server reached through
// its agent (each Docker request is a round trip through the agent's poll).
type speedEngine struct {
	delay              atomic.Int64
	calls              atomic.Int64
	containers, images string
	volumes, networks  string
	inspect            map[string]string
}

func newSpeedEngine(containers, images, volumes, networks int) *speedEngine {
	e := &speedEngine{inspect: map[string]string{}}
	var cs, is, vs, ns []map[string]any
	for i := range containers {
		cs = append(cs, map[string]any{"Id": fmt.Sprintf("%064x", i+1), "Names": []string{fmt.Sprintf("/app-%03d", i)}, "Image": fmt.Sprintf("registry.example/app:%d", i%images),
			"ImageID": fmt.Sprintf("sha256:%064x", i%images+1), "State": "running", "Status": "Up 5 minutes", "Created": 1700000000 + i,
			"Labels": map[string]string{"com.docker.compose.project": fmt.Sprintf("stack-%d", i%20), "com.docker.compose.service": "web"},
			"Mounts": []map[string]any{{"Type": "volume", "Name": fmt.Sprintf("vol-%03d", i%volumes), "Destination": "/data", "RW": true}}})
	}
	for i := range images {
		is = append(is, map[string]any{"Id": fmt.Sprintf("sha256:%064x", i+1), "RepoTags": []string{fmt.Sprintf("registry.example/app:%d", i)}, "RepoDigests": []string{}, "Created": 1700000000 + i, "Size": 100 << 20})
	}
	for i := range volumes {
		vs = append(vs, map[string]any{"Name": fmt.Sprintf("vol-%03d", i), "Driver": "local", "Scope": "local", "Mountpoint": fmt.Sprintf("/var/lib/docker/volumes/vol-%03d/_data", i)})
	}
	for i := range networks {
		id := fmt.Sprintf("%064x", 0xabc000+i)
		n := map[string]any{"Id": id, "Name": fmt.Sprintf("net-%02d", i), "Driver": "bridge", "Scope": "local"}
		ns = append(ns, n)
		full := map[string]any{"Id": id, "Name": n["Name"], "Driver": "bridge", "Scope": "local", "IPAM": map[string]any{"Config": []map[string]string{{"Subnet": fmt.Sprintf("10.%d.0.0/16", i)}}},
			"Containers": map[string]any{fmt.Sprintf("%064x", i+1): map[string]string{"Name": fmt.Sprintf("app-%03d", i), "IPv4Address": fmt.Sprintf("10.%d.0.2/16", i)}}}
		raw, _ := json.Marshal(full)
		e.inspect[id] = string(raw)
	}
	enc := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	e.containers, e.images, e.networks = enc(cs), enc(is), enc(ns)
	e.volumes = enc(map[string]any{"Volumes": vs})
	return e
}

func (e *speedEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.calls.Add(1)
	time.Sleep(time.Duration(e.delay.Load()))
	path := r.URL.Path
	if i := strings.Index(path[1:], "/"); strings.HasPrefix(path, "/v1.") && i > 0 {
		path = path[i+1:]
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case path == "/version":
		fmt.Fprint(w, `{"ApiVersion":"1.47","Version":"27.0.0"}`)
	case path == "/info":
		fmt.Fprint(w, `{"Name":"speed","NCPU":8,"MemTotal":17179869184,"OperatingSystem":"Fake Linux","ServerVersion":"27.0.0"}`)
	case path == "/containers/json":
		fmt.Fprint(w, e.containers)
	case path == "/images/json":
		fmt.Fprint(w, e.images)
	case path == "/volumes":
		fmt.Fprint(w, e.volumes)
	case path == "/networks":
		fmt.Fprint(w, e.networks)
	case strings.HasPrefix(path, "/networks/"):
		fmt.Fprint(w, e.inspect[strings.TrimPrefix(path, "/networks/")])
	default:
		w.WriteHeader(404)
		fmt.Fprint(w, `{"message":"unsupported"}`)
	}
}

// TestPageSpeed times the list endpoints behind the Containers, Images,
// Volumes, Networks and Servers pages against an engine that answers each
// request after WMI_SPEED_DELAY (default 60ms, roughly one agent round
// trip). It only measures, and runs with WMI_SPEED=1:
//
//	WMI_SPEED=1 go test ./internal/server -run TestPageSpeed -v
func TestPageSpeed(t *testing.T) {
	if os.Getenv("WMI_SPEED") == "" {
		t.Skip("WMI_SPEED=1 runs the timing report")
	}
	delay := 60 * time.Millisecond
	if raw := os.Getenv("WMI_SPEED_DELAY"); raw != "" {
		var err error
		if delay, err = time.ParseDuration(raw); err != nil {
			t.Fatal(err)
		}
	}
	engine := newSpeedEngine(300, 60, 120, 25)
	f := newInfraFixture(t, "speed", engine)
	for i := range 30 {
		f.addEngine(fmt.Sprintf("other-%02d", i), f.engine.URL)
	}
	engine.delay.Store(int64(delay))
	paths := []string{
		"/api/environments",
		"/api/environments/" + f.env + "/containers/page?limit=50",
		"/api/environments/" + f.env + "/images",
		"/api/environments/" + f.env + "/volumes",
		"/api/environments/" + f.env + "/networks",
		"/api/environments/" + f.env + "/health",
		"/api/environments/" + f.env + "/host",
	}
	t.Logf("engine delay per request: %s", delay)
	for round := 1; round <= 3; round++ {
		for _, p := range paths {
			before := engine.calls.Load()
			start := time.Now()
			body := f.call(f.admin, "GET", p, nil, 200)
			t.Logf("round %d  %-70s %7.1f ms  %3d engine calls  %7d bytes", round, strings.Replace(p, f.env, "{id}", 1), float64(time.Since(start).Microseconds())/1000, engine.calls.Load()-before, len(body))
		}
		time.Sleep(200 * time.Millisecond)
	}
	// A slow Server: every engine request now takes 3 seconds.
	engine.delay.Store(int64(3 * time.Second))
	for _, p := range paths[1:5] {
		start := time.Now()
		res, err := f.rawGet(f.admin, p)
		status := 0
		if err == nil {
			status = res.StatusCode
			res.Body.Close()
		}
		t.Logf("slow     %-70s %7.1f ms  status %d", strings.Replace(p, f.env, "{id}", 1), float64(time.Since(start).Microseconds())/1000, status)
	}
}

func (f *infraFixture) rawGet(c *http.Client, path string) (*http.Response, error) {
	req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+path, nil)
	return c.Do(req)
}
