package containers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestManagedBy(t *testing.T) {
	stacks := map[string]bool{"blog": true}
	for _, c := range []struct {
		labels map[string]string
		kind   string
		reason string
	}{
		{map[string]string{"team": "ops"}, "", ""},
		{map[string]string{"io.wemanageit.managed": "true"}, "", ""},
		{map[string]string{"com.docker.compose.project": "blog", "com.docker.compose.service": "web"}, "stack", "Managed by Stack blog; remove it from the Stack"},
		{map[string]string{"com.docker.compose.project": "shop"}, "compose", "Part of Compose project shop; Take Over"},
		// Another tool's labels do not make an owner: WeManageIt manages them.
		{map[string]string{"com.docker.compose.project": "pangolin", "com.docker.compose.project.working_dir": "/etc/komodo/stacks/pangolin"}, "", ""},
		{map[string]string{"com.docker.compose.project": "wiki", "com.docker.compose.project.working_dir": "/data/compose/12"}, "", ""},
		{map[string]string{"komodo.skip": ""}, "", ""},
		{map[string]string{"coolify.managed": "true"}, "", ""},
		// An imported Stack is WeManageIt's, whatever labels Komodo left.
		{map[string]string{"com.docker.compose.project": "blog", "com.docker.compose.project.working_dir": "/etc/komodo/stacks/blog", "komodo.skip": ""}, "stack", "Managed by Stack blog"},
		{map[string]string{"com.docker.swarm.task.id": "x", "com.docker.swarm.service.name": "api"}, "swarm", "Swarm task of service api"},
		{map[string]string{"com.docker.swarm.task.id": "x", "com.docker.swarm.service.name": "api", "komodo.skip": ""}, "swarm", "Swarm task of service api"},
		{map[string]string{"io.kubernetes.pod.name": "web-1", "io.kubernetes.pod.namespace": "prod"}, "kubernetes", "Kubernetes pod prod/web-1"},
	} {
		got := managedBy(c.labels, stacks)
		if c.kind == "" {
			if got != nil {
				t.Errorf("%v: standalone container reported as %v", c.labels, got)
			}
			continue
		}
		if got == nil || got.Kind != c.kind || !strings.HasPrefix(got.Reason, c.reason) {
			t.Errorf("%v: got %+v, want %s %q", c.labels, got, c.kind, c.reason)
		}
	}
}

func TestOriginOf(t *testing.T) {
	stacks := map[string]bool{"blog": true}
	for _, c := range []struct {
		labels        map[string]string
		tool, project string
	}{
		{map[string]string{"team": "ops"}, "", ""},
		{map[string]string{"com.docker.compose.project": "shop"}, "", ""},
		{map[string]string{"com.docker.compose.project": "pangolin", "com.docker.compose.project.working_dir": "/etc/komodo/stacks/pangolin"}, "Komodo", "pangolin"},
		{map[string]string{"com.docker.compose.project": "wiki", "com.docker.compose.project.working_dir": "/data/compose/12"}, "Portainer", "wiki"},
		{map[string]string{"com.docker.compose.project": "wiki", "com.docker.compose.project.working_dir": "/data/compose/web"}, "", ""},
		{map[string]string{"komodo.skip": ""}, "Komodo", ""},
		{map[string]string{"coolify.managed": "true"}, "Coolify", ""},
		// Taken over or imported: WeManageIt's, no warning.
		{map[string]string{"com.docker.compose.project": "blog", "com.docker.compose.project.working_dir": "/etc/komodo/stacks/blog"}, "", ""},
		{map[string]string{"com.docker.swarm.service.name": "api", "komodo.skip": ""}, "", ""},
	} {
		got := originOf(c.labels, stacks)
		if c.tool == "" {
			if got != nil {
				t.Errorf("%v: got origin %+v", c.labels, got)
			}
			continue
		}
		if got == nil || got.Tool != c.tool || got.Project != c.project || !strings.Contains(got.Warning, c.tool+" may still manage") {
			t.Errorf("%v: got %+v, want %s %q", c.labels, got, c.tool, c.project)
		}
	}
}

func TestDescribeRemovalListsVolumes(t *testing.T) {
	var in inspection
	anon := strings.Repeat("a", 64)
	raw := fmt.Sprintf(`{"Id":"%s","Name":"/web","Config":{"Image":"nginx:1","StopTimeout":30,"Labels":{}},"HostConfig":{},"Mounts":[{"Type":"volume","Name":"%s","Destination":"/cache"},{"Type":"volume","Name":"data","Destination":"/data"},{"Type":"bind","Source":"/srv","Destination":"/srv"}],"State":{"Running":true}}`, strings.Repeat("b", 64), anon)
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	r := describeRemoval(&in, "edge", nil)
	if r.Name != "web" || r.Image != "nginx:1" || r.Server != "edge" || r.State != "running" || r.StopTimeout != 30 || r.ManagedBy != nil {
		t.Fatalf("unexpected description: %+v", r)
	}
	if len(r.Volumes) != 2 || !r.Volumes[0].Anonymous || r.Volumes[1].Anonymous || r.Volumes[1].Name != "data" {
		t.Fatalf("volumes: %+v", r.Volumes)
	}
}

// fakeRemovalEngine serves one container that exits stopAfter polls after
// its stop signal (never, when negative) and records the calls it got.
func fakeRemovalEngine(t *testing.T, running bool, stopAfter int) (*Engine, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	signalled, polls := false, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		call := r.Method + " " + r.URL.Path
		if r.URL.RawQuery != "" {
			call += "?" + r.URL.RawQuery
		}
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/json"):
			if signalled {
				polls++
			}
			up := running && (!signalled || stopAfter < 0 || polls <= stopAfter)
			fmt.Fprintf(w, `{"Id":"%s","Name":"/web","Config":{"Labels":{}},"HostConfig":{},"State":{"Running":%t}}`, strings.Repeat("c", 64), up)
			return
		case strings.HasSuffix(r.URL.Path, "/kill"):
			signalled = true
		}
		calls = append(calls, call)
		w.WriteHeader(204)
	}))
	t.Cleanup(srv.Close)
	return &Engine{HTTP: srv.Client(), Base: srv.URL}, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string{}, calls...) }
}

func runningInspection(running bool, timeout int, signal string) *inspection {
	in := &inspection{ID: strings.Repeat("c", 64), Name: "/web", Config: map[string]any{"StopTimeout": float64(timeout)}, HostConfig: map[string]any{}}
	if signal != "" {
		in.Config["StopSignal"] = signal
	}
	in.State.Running = running
	return in
}

func TestRemoveStoppedContainerKeepsVolumesByDefault(t *testing.T) {
	e, calls := fakeRemovalEngine(t, false, 0)
	if _, err := removeContainer(context.Background(), e, runningInspection(false, 10, ""), removeOptions{}, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := calls(); len(got) != 1 || got[0] != "DELETE /containers/"+strings.Repeat("c", 64)+"?force=false&v=false" {
		t.Fatalf("calls: %v", got)
	}
}

func TestRemoveAnonymousVolumes(t *testing.T) {
	e, calls := fakeRemovalEngine(t, false, 0)
	if _, err := removeContainer(context.Background(), e, runningInspection(false, 10, ""), removeOptions{Volumes: true}, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if got := calls(); len(got) != 1 || !strings.HasSuffix(got[0], "?force=false&v=true") {
		t.Fatalf("calls: %v", got)
	}
}

func TestRemoveRunningNeedsForce(t *testing.T) {
	e, calls := fakeRemovalEngine(t, true, 0)
	if _, err := removeContainer(context.Background(), e, runningInspection(true, 10, ""), removeOptions{}, time.Millisecond); err != errRunning {
		t.Fatalf("want errRunning, got %v", err)
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("engine changed: %v", got)
	}
}

func TestStopAndRemoveStopsGracefully(t *testing.T) {
	e, calls := fakeRemovalEngine(t, true, 2)
	graceful, err := removeContainer(context.Background(), e, runningInspection(true, 10, "SIGQUIT"), removeOptions{Force: true, Volumes: true}, time.Millisecond)
	if err != nil || !graceful {
		t.Fatalf("graceful=%t err=%v", graceful, err)
	}
	got := calls()
	if len(got) != 2 || !strings.HasSuffix(got[0], "/kill?signal=SIGQUIT") || !strings.HasSuffix(got[1], "?force=true&v=true") {
		t.Fatalf("calls: %v", got)
	}
}

func TestStopAndRemoveKillsAfterStopTimeout(t *testing.T) {
	e, calls := fakeRemovalEngine(t, true, -1)
	start := time.Now()
	graceful, err := removeContainer(context.Background(), e, runningInspection(true, 1, ""), removeOptions{Force: true}, 50*time.Millisecond)
	if err != nil || graceful {
		t.Fatalf("graceful=%t err=%v", graceful, err)
	}
	if waited := time.Since(start); waited < time.Second || waited > 5*time.Second {
		t.Fatalf("stop timeout not respected: waited %s", waited)
	}
	got := calls()
	if len(got) != 2 || !strings.HasSuffix(got[0], "/kill?signal=SIGTERM") || !strings.HasSuffix(got[1], "?force=true&v=false") {
		t.Fatalf("calls: %v", got)
	}
}

func TestStopTimeoutBounds(t *testing.T) {
	for give, want := range map[float64]int{-1: 180, 0: 0, 25: 25, 3600: 180} {
		if got := stopTimeout(runningInspection(true, int(give), "")); got != want {
			t.Errorf("%v: got %d want %d", give, got, want)
		}
	}
	in := runningInspection(true, 0, "")
	delete(in.Config, "StopTimeout")
	if stopTimeout(in) != 10 {
		t.Error("Docker's default of 10 seconds not used")
	}
}
