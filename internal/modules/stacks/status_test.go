package stacks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func TestStatusListsEachServerOnceWithLastDeploy(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://test-agent' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"ApiVersion":"1.47"}`
		if strings.Contains(r.URL.Path, "containers/json") {
			calls.Add(1)
			body = `[
{"Id":"a1","State":"running","Status":"Up","Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"web"}},
{"Id":"a2","State":"exited","Status":"Exited (0)","Labels":{"com.docker.compose.project":"app","com.docker.compose.service":"migration"}},
{"Id":"b1","State":"running","Status":"Up","Labels":{"com.docker.compose.project":"half","com.docker.compose.service":"web"}},
{"Id":"b2","State":"exited","Status":"Exited (1)","Labels":{"com.docker.compose.project":"half","com.docker.compose.service":"worker"}},
{"Id":"c1","State":"exited","Status":"Exited (0)","Labels":{"com.docker.compose.project":"down","com.docker.compose.service":"web"}}]`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	ids := map[string]string{}
	for _, name := range []string{"app", "half", "down", "absent"} {
		config := Configuration{Source: "host", HostFiles: []string{"/srv/" + name + "/compose.yaml"}}
		if name == "app" {
			config.IgnoredServices = []string{"migration"}
		}
		raw := stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": name, "definition": "", "configuration": config}, 200)
		var saved struct{ ID string }
		_ = json.Unmarshal(raw, &saved)
		ids[name] = saved.ID
	}
	// app: an older failure, then a success; half: a failure, and a newer
	// validate that is not a deploy; down: a deploy still running.
	job := func(kind, project, state string, finished *time.Time) {
		if _, err := m.DB.Exec(ctx, `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,state,finished_at) VALUES($1,$2,$3,'x',$4,'stack-admin','',$5,$6)`,
			platform.ID(), kind, "compose:agent://test-agent:"+project, u.ID, state, finished); err != nil {
			t.Fatal(err)
		}
	}
	earlier, later := time.Now().Add(-48*time.Hour), time.Now().Add(-time.Hour)
	job("compose.deploy", "app", "failed", &earlier)
	job("compose.deploy", "app", "succeeded", &later)
	job("compose.deploy", "half", "failed", &earlier)
	job("compose.validate", "half", "succeeded", &later)
	job("compose.deploy", "down", "running", nil)

	var out []StackStatus
	_ = json.Unmarshal(stackRequest(t, h, u, "GET", "/api/stacks/status", nil, 200), &out)
	if calls.Load() != 1 {
		t.Fatalf("listed the server's containers %d times, want once", calls.Load())
	}
	got := map[string]StackStatus{}
	for _, s := range out {
		got[s.ID] = s
	}
	want := map[string]struct {
		state        string
		running, all int
		deployed     string
	}{
		"app":    {"running", 1, 1, "succeeded"},
		"half":   {"partial", 1, 2, "failed"},
		"down":   {"stopped", 0, 1, ""},
		"absent": {"stopped", 0, 0, ""},
	}
	for name, w := range want {
		s := got[ids[name]]
		deployed := ""
		if s.LastDeploy != nil {
			deployed = s.LastDeploy.State
		}
		if s.State != w.state || s.Running != w.running || s.Containers != w.all || deployed != w.deployed {
			t.Fatalf("%s: got %+v (deploy %q), want %+v", name, s, deployed, w)
		}
	}

	// A server that does not answer leaves its stacks unknown.
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})
	out = nil
	_ = json.Unmarshal(stackRequest(t, h, u, "GET", "/api/stacks/status", nil, 200), &out)
	for _, s := range out {
		if s.State != "unknown" {
			t.Fatalf("unreachable server reported %+v", s)
		}
		if s.ID == ids["app"] && (s.LastDeploy == nil || s.LastDeploy.State != "succeeded") {
			t.Fatal("last deploy lost when the server is unreachable")
		}
	}
	stackRequest(t, h, platform.User{ID: platform.ID(), Username: "viewer", Role: "viewer"}, "GET", "/api/stacks/status", nil, 403)
}

func TestStackStateCountsWithoutIgnoredServices(t *testing.T) {
	rows := []Container{
		{ID: "1", State: "running", Status: "Up (unhealthy)", Labels: map[string]string{"com.docker.compose.project": "p", "com.docker.compose.service": "web"}},
		{ID: "2", State: "exited", Labels: map[string]string{"com.docker.compose.project": "p", "com.docker.compose.service": "init"}},
	}
	s := stackState(StackStatus{}, rows, "p", []string{"init"})
	if s.State != "partial" || s.Running != 1 || s.Containers != 1 || s.Health != "unhealthy" {
		t.Fatalf("got %+v", s)
	}
}
