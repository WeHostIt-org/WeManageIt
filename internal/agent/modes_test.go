package agent

import (
	"bytes"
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

	"wemanageit/internal/agentprotocol"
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
	watch := &pollWatch{}
	ctx, core, client, engine := startAgent(t, func(c *Client, core *agents.Module) {
		async(c, core)
		// Awake long enough for a live request to arrive on a busy machine.
		core.IdleSleep = 2 * time.Second
	}, func(c *Client, core *agents.Module) {
		watch.next = c.http.Transport
		c.http.Transport = watch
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
	// Settled, as Core also counts it as asleep before its first poll.
	eventually(t, "the agent to sleep", func() bool { return watch.settled() && core.Asleep(ctx, id) })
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
	// Requests through Core name an API version; the agent's own reads for a
	// check-in, which can happen meanwhile, do not.
	for _, seen := range engine.Seen()[before:] {
		if strings.Contains(seen, "/v1.") {
			t.Fatalf("snapshot read reached the engine: %v", engine.Seen()[before:])
		}
	}
	// A live request fails fast with the check-in schedule and wakes the server.
	polled := watch.polled()
	_, err = e.Call(ctx, "POST", "/containers/abc123/restart", nil)
	var asleep *agents.AsleepError
	if !errors.As(err, &asleep) || !strings.Contains(err.Error(), "checks in every 1s") {
		t.Fatalf("live request while asleep: %v", err)
	}
	e.Close()
	// It wakes: it polls at its next check-in. (Counted, as on a busy
	// machine the awake time can pass before the test looks.)
	eventually(t, "the agent to wake", func() bool { return watch.polled() > polled })
	// A live request now reaches it. The poll counted above may not have
	// reached Core yet, and on a busy machine the idle time can pass before
	// the request arrives: one that finds the agent asleep wakes it again
	// and is repeated at once, so that it meets the next time awake.
	restarted := func() bool {
		return strings.Contains(strings.Join(engine.Seen(), ","), "POST /v1.47/containers/abc123/restart")
	}
	for until := time.Now().Add(2 * time.Minute); !restarted(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("no live request reached the engine after waking the agent: %v", err)
		}
		_, err = e.Call(ctx, "POST", "/containers/abc123/restart", nil)
	}
	// Idle: Core lets it sleep again.
	eventually(t, "the agent to sleep again", func() bool { return core.Asleep(ctx, id) })

	// Executions wait for the next check-in instead of failing, and then
	// run live: counted in check-ins, not seconds, as a busy machine is
	// slow but makes the agent check in no more often.
	jobCtx := jobs.WithCurrent(ctx, "job-1")
	mu.Lock()
	seen := len(checkins)
	mu.Unlock()
	e, err = containers.NewEngine(jobCtx, env, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Call(jobCtx, "POST", "/images/create?fromImage=alpine", nil); err != nil {
		t.Fatalf("execution after wake: %v", err)
	}
	e.Close()
	mu.Lock()
	waited := len(checkins) - seen
	mu.Unlock()
	// One check-in wakes it; one more may have been under way already.
	if waited > 2 {
		t.Fatalf("execution ran after %d check-ins, not the first after waking", waited)
	}
	if !strings.Contains(strings.Join(engine.Seen(), ","), "POST /v1.47/images/create") {
		t.Fatalf("the engine did not see the execution's pull: %v", engine.Seen())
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
// for it (its next request would wait for the next check-in), and the
// agent sleeps once idle afterwards.
func TestAsyncAgentLongTask(t *testing.T) {
	watch := &pollWatch{}
	ctx, core, client, _ := startAgent(t, func(c *Client, core *agents.Module) {
		async(c, core)
		core.IdleSleep = 2 * time.Second
		c.docker.Transport = slowPulls{next: c.docker.Transport, delay: 3 * core.IdleSleep}
		watch.next = c.http.Transport
		c.http.Transport = watch
	})
	id := client.identity.ID
	eventually(t, "the agent to sleep", func() bool { return watch.settled() && core.Asleep(ctx, id) })
	env := environments.Environment{ID: id, Name: "edge", Endpoint: "agent://" + id}
	jobCtx := jobs.WithCurrent(ctx, "job-long")
	e, err := containers.NewEngine(jobCtx, env, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	slept := watch.slept()
	// The pull holds the agent for three times the idle time.
	if _, err = e.Call(jobCtx, "POST", "/images/create?fromImage=alpine", nil); err != nil {
		t.Fatalf("pull: %v", err)
	}
	if watch.slept() != slept {
		t.Fatal("Core sent the agent to sleep during the execution's pull")
	}
	eventually(t, "the agent to sleep again", func() bool { return watch.slept() > slept && core.Asleep(ctx, id) })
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
	// Without the fix the wait never ends: it fails at the test's deadline.
	jobCtx := jobs.WithCurrent(ctx, "job-slow-poll")
	e, err := containers.NewEngine(jobCtx, env, nil, core)
	if err != nil {
		t.Fatalf("waiting for the agent: %v", err)
	}
	defer e.Close()
	// Asleep again by now, as on a busy machine, it is answered from the
	// snapshot; asking again wakes it.
	before := len(engine.Seen())
	eventually(t, "the list to reach the engine", func() bool {
		if _, err = e.Call(jobCtx, "GET", "/containers/json?all=true", nil); err != nil {
			t.Fatalf("live list: %v", err)
		}
		// The agent's own reads for a check-in name no API version.
		for _, seen := range engine.Seen()[before:] {
			if strings.Contains(seen, "/v1.") {
				return true
			}
		}
		return false
	})
}

// pollWatch sits between the agent and Core. With hold set it holds the
// first poll after each check-in, as a busy server starts it late. It
// tracks the polls under way and counts the sleep tasks Core sends.
type pollWatch struct {
	next    http.RoundTripper
	hold    time.Duration
	mu      sync.Mutex
	checked bool
	// open counts polls under way (held ones too); quiet counts the
	// check-ins since the last poll ended; sleeps the sleep tasks; polls
	// the polls started.
	open, quiet, sleeps, polls int
	// late is when the last held poll went to Core, and awake how long
	// after that Core sent the last sleep task.
	late  time.Time
	awake time.Duration
}

func (w *pollWatch) RoundTrip(r *http.Request) (*http.Response, error) {
	poll := strings.HasSuffix(r.URL.Path, "/poll")
	w.mu.Lock()
	hold := false
	switch {
	case strings.HasSuffix(r.URL.Path, "/checkin"):
		w.checked = true
		w.quiet++
	case poll:
		hold, w.checked = w.checked && w.hold > 0, false
		w.open++
		w.polls++
	}
	w.mu.Unlock()
	if hold {
		time.Sleep(w.hold)
		w.mu.Lock()
		w.late = time.Now()
		w.mu.Unlock()
	}
	res, err := w.next.RoundTrip(r)
	if !poll {
		return res, err
	}
	sleep := false
	if err == nil && res.StatusCode == http.StatusOK {
		body, readErr := io.ReadAll(res.Body)
		res.Body.Close()
		res.Body = io.NopCloser(bytes.NewReader(body))
		var task agentprotocol.Task
		sleep = readErr == nil && json.Unmarshal(body, &task) == nil && task.Kind == agentprotocol.SleepTask
	}
	w.mu.Lock()
	w.open--
	w.quiet = 0
	if sleep {
		w.sleeps++
		w.awake = time.Since(w.late)
	}
	w.mu.Unlock()
	return res, err
}

// settled reports that the agent only checks in: no poll under way, and
// two check-ins since the last one ended that did not wake it.
func (w *pollWatch) settled() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.open == 0 && w.quiet >= 2
}

// polled counts the polls the agent has started.
func (w *pollWatch) polled() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.polls
}

// slept counts the sleep tasks Core has sent.
func (w *pollWatch) slept() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sleeps
}

// TestAsyncAgentLateWake: an asynchronous agent that starts polling late
// after the check-in that woke it still gets Core's full idle time, rather
// than being sent straight back to sleep.
func TestAsyncAgentLateWake(t *testing.T) {
	late := &pollWatch{}
	ctx, core, client, _ := startAgent(t, func(c *Client, core *agents.Module) {
		async(c, core)
		core.IdleSleep = 2 * time.Second
		late.next, late.hold = c.http.Transport, 3*core.IdleSleep
		c.http.Transport = late
	})
	id := client.identity.ID
	// Asleep with no poll under way when Core wakes it: the next poll
	// starts after the check-in that wakes it.
	eventually(t, "the agent to sleep", func() bool { return late.settled() && core.Asleep(ctx, id) })
	slept := late.slept()
	if err := core.Wake(ctx, id); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(2 * time.Minute); late.slept() == slept; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the agent to wake and sleep again")
		}
	}
	// Measured at the agent, from its late poll to Core's sleep task: a busy
	// machine only makes this longer, and no moment awake can be missed.
	late.mu.Lock()
	awake := late.awake
	late.mu.Unlock()
	if awake < core.IdleSleep {
		t.Fatalf("the agent was sent back to sleep %v after it polled, before the idle time of %v", awake, core.IdleSleep)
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
