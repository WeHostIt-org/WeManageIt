package agent

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/kubernetes"
)

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func async(c *Client, core *agents.Module) {
	c.config.Async = true
	c.config.CheckinInterval = time.Second
	core.AwakeGrace = 400 * time.Millisecond
	core.IdleSleep = 600 * time.Millisecond
	// One check-in a second is above Core's limit for real agents (six a
	// minute): refused check-ins would leave the test waiting a minute.
	core.CheckinsPerMinute = 600
}

// TestAsyncAgent checks the Edge Async mode end to end through a real enrolled
// agent: snapshots while asleep, waking on demand and sleeping when idle.
func TestAsyncAgent(t *testing.T) {
	var mu sync.Mutex
	var checkins []map[string]json.RawMessage
	ctx, core, client, engine := startAgent(t, async, func(_ *Client, core *agents.Module) {
		core.OnCheckin = func(_ context.Context, _ string, _ time.Time, s map[string]json.RawMessage) {
			mu.Lock()
			checkins = append(checkins, s)
			mu.Unlock()
		}
	})
	id := client.identity.ID
	eventually(t, "a check-in", func() bool { mu.Lock(); defer mu.Unlock(); return len(checkins) > 0 })
	mu.Lock()
	first := checkins[0]
	mu.Unlock()
	for _, key := range []string{"docker:/version", "docker:/info", "docker:/containers/json?all=true", "docker:/images/json"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("snapshot lacks %s: %v", key, first)
		}
	}
	var mode string
	core.DB.QueryRow(ctx, `SELECT mode FROM agents WHERE id=$1`, id).Scan(&mode)
	eventually(t, "the agent to sleep", func() bool { return core.Asleep(ctx, id) })
	if mode != "async" {
		t.Fatalf("mode %q", mode)
	}

	// While asleep, reads come from the snapshot and never reach the engine.
	env := environments.Environment{ID: id, Name: "edge", Endpoint: "agent://" + id}
	before := len(engine.Seen())
	e, err := containers.NewEngine(ctx, env, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := e.Call(ctx, "GET", "/containers/json?all=true", nil)
	if err != nil || !strings.Contains(string(listed), "abc123") {
		t.Fatalf("snapshot list: %s %v", listed, err)
	}
	if len(engine.Seen()) != before {
		t.Fatalf("snapshot read reached the engine: %v", engine.Seen()[before:])
	}
	// A live request fails fast with the check-in schedule and wakes the server.
	_, err = e.Call(ctx, "POST", "/containers/abc123/restart", nil)
	var asleep *agents.AsleepError
	if !errors.As(err, &asleep) || !strings.Contains(err.Error(), "checks in every 1s") {
		t.Fatalf("live request while asleep: %v", err)
	}
	e.Close()
	eventually(t, "the agent to wake", func() bool { return !core.Asleep(ctx, id) })
	if _, err = e.Call(ctx, "POST", "/containers/abc123/restart", nil); errors.As(err, &asleep) {
		t.Fatalf("still asleep after waking: %v", err)
	}
	eventually(t, "the engine to see the restart", func() bool {
		return strings.Contains(strings.Join(engine.Seen(), ","), "POST /v1.47/containers/abc123/restart")
	})
	// Idle: Core lets it sleep again.
	eventually(t, "the agent to sleep again", func() bool { return core.Asleep(ctx, id) })

	// Executions wait for the next check-in instead of failing.
	jobCtx := jobs.WithCurrent(ctx, "job-1")
	started := time.Now()
	e, err = containers.NewEngine(jobCtx, env, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Call(jobCtx, "POST", "/images/create?fromImage=alpine", nil); err != nil {
		t.Fatalf("execution after wake: %v", err)
	}
	e.Close()
	if core.Asleep(ctx, id) || time.Since(started) > 10*time.Second {
		t.Fatalf("execution did not run live after waking (%s)", time.Since(started))
	}
	// Explicit wake through the API marks the next check-in.
	if err = core.Wake(ctx, id); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	stats := checkins[len(checkins)-1]["stats"]
	mu.Unlock()
	if len(stats) == 0 {
		t.Log("host stats unavailable on this platform; snapshot sent without them")
	}
}

// slowPulls holds image pulls on the engine, as a large image does.
type slowPulls struct {
	next  http.RoundTripper
	delay time.Duration
}

func (s slowPulls) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.Contains(r.URL.Path, "/images/create") {
		time.Sleep(s.delay)
	}
	return s.next.RoundTrip(r)
}

// TestAsyncAgentLongTask: a task that outlasts Core's idle time does not
// send an awake asynchronous agent to sleep under the execution waiting
// for it, so the execution's next request runs at once instead of after
// the next check-in.
func TestAsyncAgentLongTask(t *testing.T) {
	ctx, core, client, _ := startAgent(t, func(c *Client, core *agents.Module) {
		async(c, core)
		// Check-ins far apart: a request that has to wait for one fails the
		// timing below.
		c.config.CheckinInterval = 4 * time.Second
		next := c.docker.Transport
		c.docker.Transport = slowPulls{next: next, delay: 3 * core.IdleSleep}
	})
	id := client.identity.ID
	eventually(t, "the agent to sleep", func() bool { return core.Asleep(ctx, id) })
	env := environments.Environment{ID: id, Name: "edge", Endpoint: "agent://" + id}
	jobCtx := jobs.WithCurrent(ctx, "job-long")
	e, err := containers.NewEngine(jobCtx, env, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	// The execution waits for a check-in, then the pull holds the agent
	// for three times the idle time.
	if _, err = e.Call(jobCtx, "POST", "/images/create?fromImage=alpine", nil); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if core.Asleep(ctx, id) {
		t.Fatal("the agent went to sleep during the execution's pull")
	}
	started := time.Now()
	if _, err = e.Call(jobCtx, "GET", "/containers/json?all=true", nil); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(started); d > 2*time.Second {
		t.Fatalf("the next request waited %s for a check-in", d)
	}
	// Idle again afterwards, it sleeps.
	eventually(t, "the agent to sleep again", func() bool { return core.Asleep(ctx, id) })
}

// TestAsyncAgentSlowPoll: an execution waiting for an asynchronous agent
// keeps it awake even when its poll starts after Core's idle time (here
// shorter than any check-in to poll gap, as on a busy server). Core counts
// a sleeping agent as asleep at once, so without that the agent would be
// sent back to sleep and the execution would wait until its deadline.
func TestAsyncAgentSlowPoll(t *testing.T) {
	ctx, core, client, engine := startAgent(t, func(c *Client, core *agents.Module) {
		async(c, core)
		core.IdleSleep = time.Millisecond
	})
	id := client.identity.ID
	eventually(t, "the agent to sleep", func() bool { return core.Asleep(ctx, id) })
	env := environments.Environment{ID: id, Name: "edge", Endpoint: "agent://" + id}
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	jobCtx := jobs.WithCurrent(waitCtx, "job-slow-poll")
	e, err := containers.NewEngine(jobCtx, env, nil, core)
	if err != nil {
		t.Fatalf("waiting for the agent: %v", err)
	}
	defer e.Close()
	before := len(engine.Seen())
	if _, err = e.Call(jobCtx, "GET", "/containers/json?all=true", nil); err != nil {
		t.Fatalf("live list: %v", err)
	}
	if len(engine.Seen()) == before {
		t.Fatal("the list did not reach the engine")
	}
}

// latePolls holds the first poll after each check-in, as a busy server
// starts it late, and tracks the polls under way.
type latePolls struct {
	next    http.RoundTripper
	delay   time.Duration
	mu      sync.Mutex
	checked bool
	// open counts polls under way (held ones too); quiet counts the
	// check-ins since the last poll ended.
	open, quiet int
}

func (l *latePolls) RoundTrip(r *http.Request) (*http.Response, error) {
	poll := strings.HasSuffix(r.URL.Path, "/poll")
	l.mu.Lock()
	hold := false
	switch {
	case strings.HasSuffix(r.URL.Path, "/checkin"):
		l.checked = true
		l.quiet++
	case poll:
		hold, l.checked = l.checked, false
		l.open++
	}
	l.mu.Unlock()
	if hold {
		time.Sleep(l.delay)
	}
	res, err := l.next.RoundTrip(r)
	if poll {
		l.mu.Lock()
		l.open--
		l.quiet = 0
		l.mu.Unlock()
	}
	return res, err
}

// settled reports that the agent only checks in: no poll under way, and
// two check-ins since the last one ended that did not wake it.
func (l *latePolls) settled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open == 0 && l.quiet >= 2
}

// TestAsyncAgentLateWake: an asynchronous agent that starts polling late
// after the check-in that woke it still gets Core's full idle time, rather
// than being sent straight back to sleep.
func TestAsyncAgentLateWake(t *testing.T) {
	var late *latePolls
	ctx, core, client, _ := startAgent(t, func(c *Client, core *agents.Module) {
		async(c, core)
		core.IdleSleep = 2 * time.Second
		late = &latePolls{next: c.http.Transport, delay: 3 * core.IdleSleep}
		c.http.Transport = late
	})
	id := client.identity.ID
	// Asleep with no poll under way when Core wakes it: the next poll
	// starts after the check-in that wakes it.
	eventually(t, "the agent to sleep", func() bool { return late.settled() && core.Asleep(ctx, id) })
	if err := core.Wake(ctx, id); err != nil {
		t.Fatal(err)
	}
	waitFor := func(what string, ok func() bool, limit time.Duration) {
		t.Helper()
		for deadline := time.Now().Add(limit); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	waitFor("the agent to wake", func() bool { return !core.Asleep(ctx, id) }, 30*time.Second)
	// Awake for longer than the grace after a poll: the poll stays open.
	for until := time.Now().Add(core.IdleSleep / 2); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if core.Asleep(ctx, id) {
			t.Fatal("the agent was sent back to sleep as soon as it polled")
		}
	}
}

// TestKubernetesAgent runs the agent in Kubernetes mode against a fake API
// server with a service account token: enrollment creates a Kubernetes
// environment, reads are proxied read-only, and async snapshots answer while
// it sleeps.
func TestKubernetesAgent(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	token := "sa-token-1"
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.RequestURI())
		want := "Bearer " + token
		mu.Unlock()
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/version":
			fmt.Fprint(w, `{"gitVersion":"v1.31.2","platform":"linux/amd64"}`)
		case "/api/v1/nodes":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"node-1","labels":{"node-role.kubernetes.io/control-plane":""}},"status":{"capacity":{"cpu":"4","memory":"8Gi"},"conditions":[{"type":"Ready","status":"True"}],"nodeInfo":{"kubeletVersion":"v1.31.2","osImage":"Ubuntu","architecture":"amd64","containerRuntimeVersion":"containerd://1.7"}}}]}`)
		case "/api/v1/namespaces":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"default"}},{"metadata":{"name":"kube-system"}}]}`)
		case "/api/v1/pods":
			fmt.Fprint(w, `{"metadata":{},"items":[{"status":{"phase":"Running"}},{"status":{"phase":"Pending"}}]}`)
		case "/api/v1/services":
			fmt.Fprint(w, `{"items":[{"metadata":{"name":"kubernetes"}}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	dir := t.TempDir()
	caFile, tokenFile := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "token")
	os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw}), 0600)
	os.WriteFile(tokenFile, []byte(token+"\n"), 0600)
	ctx, core, client, _ := startAgent(t, async, func(c *Client, _ *agents.Module) {
		c.config.Kubernetes, c.config.KubeAPI, c.config.KubeTokenFile, c.config.KubeCAFile = true, api.URL, tokenFile, caFile
		if err := c.configureKubernetes(); err != nil {
			t.Fatal(err)
		}
	})
	id := client.identity.ID
	var kind string
	if err := core.DB.QueryRow(ctx, `SELECT kind FROM environments WHERE id=$1`, id).Scan(&kind); err != nil || kind != "kubernetes" {
		t.Fatalf("enrolled kind %q %v", kind, err)
	}
	eventually(t, "a snapshot", func() bool {
		var at *time.Time
		core.DB.QueryRow(ctx, `SELECT snapshot_at FROM agents WHERE id=$1`, id).Scan(&at)
		return at != nil && core.Asleep(ctx, id)
	})
	module := &kubernetes.Module{Agent: core.Kubernetes}
	env := environments.Environment{ID: id, Name: "cluster", Endpoint: "agent://" + id, Kind: "kubernetes"}
	mu.Lock()
	before := len(paths)
	mu.Unlock()
	o, err := module.Read(ctx, env, nil)
	if err != nil || o.Version != "v1.31.2" || len(o.Nodes) != 1 || o.Nodes[0].Memory != 8<<30 || o.Pods["Running"] != 1 || o.SnapshotAt == nil {
		t.Fatalf("snapshot overview %+v %v", o, err)
	}
	mu.Lock()
	if len(paths) != before {
		t.Fatalf("snapshot read reached the API: %v", paths[before:])
	}
	mu.Unlock()
	// Reads outside the snapshot wait for a check-in inside executions.
	if _, err = core.Kubernetes(ctx, id, "/api/v1/services"); err == nil {
		t.Fatal("live read while asleep should fail fast")
	}
	jobCtx := jobs.WithCurrent(ctx, "job-k8s")
	res, err := core.Kubernetes(jobCtx, id, "/api/v1/services")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), `"kubernetes"`) {
		t.Fatalf("live read: %d %s", res.StatusCode, body)
	}
	// The agent re-reads its rotated token and refuses anything but reads.
	mu.Lock()
	token = "sa-token-2"
	mu.Unlock()
	os.WriteFile(tokenFile, []byte(token), 0600)
	if res, err = core.Kubernetes(jobCtx, id, "/version"); err != nil || res.StatusCode != 200 {
		t.Fatalf("rotated token: %v", err)
	}
	res.Body.Close()
	if _, err = core.Kubernetes(jobCtx, id, "/healthz/../secrets"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("unsafe path: %v", err)
	}
}
