package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/platform"
)

// TestStatusVantage runs agent-verified checks end to end: the full
// server over TLS with its uptime scheduler, and a real enrolled agent
// started with -uptime. It covers agents asking to be vantage points and
// an administrator approving and trusting them, their plans (credentials
// only for trusted agents), results and on-demand probes; consensus (Core's
// path failing, one agent too few to overrule Core, a verified down,
// agents-only monitors); late and out-of-plan results; the watchers,
// vantage defaults, canary settings and the install option.
func TestStatusVantage(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "vantage_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	// The service the monitors check. Core's own connections can be cut
	// (its path failing) while the agent's still work.
	var healthy, coreBlocked atomic.Bool
	healthy.Store(true)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			http.Error(w, "broken", 503)
			return
		}
		w.Write([]byte("ok"))
	}))
	defer target.Close()
	m := app.Uptime
	m.Env.Dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if coreBlocked.Load() {
			return nil, errors.New("connection timed out")
		}
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	m.CheckCanary = func(ctx context.Context, target string) uptime.Canary {
		return uptime.Canary{Target: target, Up: true, Message: "test", At: time.Now()}
	}
	var alertsMu sync.Mutex
	var alertsSeen []string
	raise := m.Notifier.Raise
	m.Notifier.Raise = func(ctx context.Context, a uptime.Alert) error {
		alertsMu.Lock()
		alertsSeen = append(alertsSeen, a.Type+": "+a.Message)
		alertsMu.Unlock()
		return raise(ctx, a)
	}

	srv := httptest.NewTLSServer(app)
	defer srv.Close()
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() { defer close(runDone); m.Run(runCtx) }()
	defer func() { stopRun(); <-runDone }()

	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		c := *srv.Client()
		c.Jar = jar
		return &c
	}
	admin, viewer := client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	decode := func(b []byte, v any) {
		t.Helper()
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(limit); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "vantage-admin", "password": "vantage-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "vantage-viewer", "password": "vantage-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "vantage-viewer", "password": "vantage-viewer-password"}, 200)

	// The install command can start agents with -uptime.
	var install struct{ Command string }
	decode(call(admin, "POST", "/api/agents/install", map[string]any{"core": srv.URL, "method": "systemd", "uptime": true}, 201), &install)
	if !strings.Contains(install.Command, " --uptime") {
		t.Fatalf("install command %q", install.Command)
	}

	// Without uptime agents, monitors are checked from Core only, and the
	// default agreement is majority.
	var points uptime.VantagePoints
	decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
	if len(points.Agents) != 0 || points.Defaults.Any != 2 || points.Defaults.Quorum != "majority" {
		t.Fatalf("vantage before agents %+v", points)
	}

	// Enroll real agents with -uptime. Posting results does not make them
	// vantage points: each waits as a request until an administrator
	// approves it.
	enroll := func(name string) string {
		t.Helper()
		var key struct{ Key string }
		decode(call(admin, "POST", "/api/agent-keys", map[string]any{"name": "uptime " + name, "days": 1, "maxUses": 1, "autoApprove": true, "tags": []string{"eu"}}, 201), &key)
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
		os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
		worker, err := agent.New(agent.Config{Core: srv.URL, Name: name, KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "identity.json"),
			Socket: filepath.Join(dir, "docker.sock"), CAFile: filepath.Join(dir, "ca.pem"), Uptime: true})
		if err != nil {
			t.Fatal(err)
		}
		agentCtx, stopAgent := context.WithCancel(ctx)
		agentDone := make(chan error, 1)
		go func() { agentDone <- worker.Run(agentCtx) }()
		t.Cleanup(func() { stopAgent(); <-agentDone })
		id := ""
		waitFor(name+"'s request to be a vantage point", 30*time.Second, func() bool {
			decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
			for _, r := range points.Requests {
				if r.Name == name {
					id = r.ID
				}
			}
			return id != ""
		})
		for _, a := range points.Agents {
			if a.ID == id {
				t.Fatalf("%s became a vantage point without approval", name)
			}
		}
		var rows int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM uptime_agents WHERE environment_id=$1`, id).Scan(&rows); err != nil || rows != 0 {
			t.Fatalf("an unapproved post created %d rows (%v)", rows, err)
		}
		if _, status := m.AgentPost(ctx, id, "results", []byte(`{"plan":0,"results":[]}`)); status != 403 {
			t.Fatalf("unapproved post: %d", status)
		}
		call(viewer, "PUT", "/api/uptime/vantage/agents/"+id, map[string]any{"enabled": true}, 403)
		call(admin, "PUT", "/api/uptime/vantage/agents/"+id, map[string]any{"enabled": true}, 200)
		return id
	}
	agentByID := func(id string) *uptime.VantageAgent {
		for i := range points.Agents {
			if points.Agents[i].ID == id {
				return &points.Agents[i]
			}
		}
		return nil
	}
	agentID := enroll("web-01")
	waitFor("web-01 to be a vantage point", 20*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		a := agentByID(agentID)
		return a != nil && a.Online && a.Enabled && len(points.Requests) == 0
	})
	if a := agentByID(agentID); a.Name != "web-01" || a.Trusted || a.EnabledBy != "vantage-admin" {
		t.Fatalf("agent %+v", a)
	}
	edgeID := enroll("edge-02")
	waitFor("both agents to post results", 30*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		return len(points.Agents) == 2 && agentByID(agentID).CoreAddress == srv.URL && agentByID(edgeID).CoreAddress == srv.URL
	})

	// Validation of vantage settings.
	newMonitor := func(name string, v map[string]any, typ string, spec map[string]any) string {
		var mon uptime.Monitor
		body := map[string]any{"name": name, "type": typ, "intervalSeconds": 20, "spec": spec}
		if v != nil {
			body["vantage"] = v
		}
		decode(call(admin, "POST", "/api/uptime/monitors", body, 200), &mon)
		return mon.ID
	}
	httpSpec := map[string]any{"url": target.URL, "timeoutMs": 4000}
	for _, bad := range []map[string]any{
		{"name": "x", "type": "http", "spec": httpSpec, "vantage": map[string]any{"where": "moon"}},
		{"name": "x", "type": "http", "spec": httpSpec, "vantage": map[string]any{"quorum": "most"}},
		{"name": "x", "type": "push", "vantage": map[string]any{"where": "agents"}},
		{"name": "x", "type": "system-service", "spec": map[string]any{"serviceName": "nginx"}, "vantage": map[string]any{"where": "core"}},
	} {
		call(admin, "POST", "/api/uptime/monitors", bad, 400)
	}
	call(viewer, "POST", "/api/uptime/monitors", map[string]any{"name": "x", "type": "http", "spec": httpSpec}, 403)

	// A monitor checked from Core and both agents: their plans hold it and
	// their results arrive. solo is checked from Core and web-01 alone.
	both := newMonitor("api", map[string]any{"where": "core+agents", "agents": []string{agentID, edgeID}, "quorum": "all"}, "http", httpSpec)
	solo := newMonitor("solo", map[string]any{"where": "core+agents", "agents": []string{agentID}, "quorum": "all"}, "http", httpSpec)
	agentsOnly := newMonitor("internal", map[string]any{"where": "agents"}, "http", httpSpec)
	coreOnly := newMonitor("core only", map[string]any{"where": "core"}, "http", httpSpec)
	// A monitor with credentials is not sent to untrusted agents.
	secret := newMonitor("secret", map[string]any{"where": "core+agents", "agents": []string{agentID}}, "http",
		map[string]any{"url": target.URL, "timeoutMs": 4000, "headers": map[string]string{"Authorization": "Bearer s3cret"}})
	var mv uptime.MonitorVantage
	agentPoint := func(id string) *uptime.VantagePoint {
		decode(call(viewer, "GET", "/api/uptime/monitors/"+id+"/vantage", nil, 200), &mv)
		for i := range mv.Points {
			if mv.Points[i].ID == agentID {
				return &mv.Points[i]
			}
		}
		return nil
	}
	waitFor("the agent's results", 60*time.Second, func() bool {
		p := agentPoint(both)
		return p != nil && p.Status != nil && *p.Status == uptime.Up && p.Fresh && p.Assigned
	})
	if mv.Where != "core+agents" || mv.Quorum != "all" || mv.Points[0].ID != "core" {
		t.Fatalf("vantage %+v", mv)
	}
	waitFor("the agent to run its latest plan", 45*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		a := agentByID(agentID)
		return a.Monitors == 3 && a.RunningPlan == a.Plan && a.Plan >= 1 && a.State == "fresh"
	})
	if a := agentByID(agentID); slices.Contains(a.Names, "secret") {
		t.Fatalf("an untrusted agent got a monitor with credentials: %v", a.Names)
	}
	// Until the plans are built with this monitor, the newest one, it counts
	// as checked from Core. The agent's plan does not say when that is: it
	// has the other three monitors before and after.
	waitFor("the secret monitor's plan", 45*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/monitors/"+secret+"/vantage", nil, 200), &mv)
		return mv.Where == "core+agents"
	})
	if len(mv.Points) != 1 {
		t.Fatalf("secret monitor's vantage %+v", mv)
	}

	// Agents-only monitors are decided by the agents' answers.
	monitor := func(id string) uptime.Monitor {
		var mon uptime.Monitor
		decode(call(viewer, "GET", "/api/uptime/monitors/"+id, nil, 200), &mon)
		return mon
	}
	waitFor("the agents-only monitor to be up", 30*time.Second, func() bool {
		mon := monitor(agentsOnly)
		return mon.State.Status == "up" && strings.Contains(mon.State.Message, "Up from ")
	})

	// Core's path fails while both agents reach the service: up, with an
	// uptime_path alert at the monitor's own level.
	coreBlocked.Store(true)
	call(admin, "POST", "/api/uptime/monitors/"+both+"/check", nil, 200)
	waitFor("Core's path failing", 30*time.Second, func() bool {
		mon := monitor(both)
		return mon.State.Status == "up" && strings.HasPrefix(mon.State.Message, "Core's path failing:")
	})
	waitFor("the path alert", 10*time.Second, func() bool {
		alertsMu.Lock()
		defer alertsMu.Unlock()
		for _, a := range alertsSeen {
			if strings.HasPrefix(a, "uptime_path: WeManageIt cannot reach "+target.URL) && strings.Contains(a, "confirm it is up") {
				return true
			}
		}
		return false
	})
	decode(call(viewer, "GET", "/api/uptime/monitors/"+both+"/vantage", nil, 200), &mv)
	if mv.Decision == nil || mv.Decision.Note != "path" || mv.Decision.Result != "up" || len(mv.Decision.Agents) != 2 || !mv.Decision.Agents[0].Up {
		t.Fatalf("decision %+v", mv.Decision)
	}
	// One agent alone cannot overrule Core: down, disputed.
	call(admin, "POST", "/api/uptime/monitors/"+solo+"/check", nil, 200)
	waitFor("a disputed down", 30*time.Second, func() bool {
		mon := monitor(solo)
		return mon.State.Status == "down" && strings.Contains(mon.State.Message, "web-01 saw it up")
	})

	// The service fails for everyone: down, verified by every point.
	healthy.Store(false)
	call(admin, "POST", "/api/uptime/monitors/"+both+"/check", nil, 200)
	waitFor("a verified down", 30*time.Second, func() bool {
		mon := monitor(both)
		return mon.State.Status == "down" && strings.Contains(mon.State.Message, "verified by 3 of 3 vantage points: WeManageIt, ")
	})
	waitFor("the agents-only monitor to go down", 60*time.Second, func() bool { return monitor(agentsOnly).State.Status == "down" })
	healthy.Store(true)
	coreBlocked.Store(false)

	// Late results from an agent's buffer are stored as such, only for
	// monitors in its plan and not from before it was approved.
	before := time.Now().Add(-10 * time.Second).UTC().Truncate(time.Microsecond)
	beforeApproval := time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	body, _ := json.Marshal(agentprotocol.UptimeResults{Plan: 1, Results: []agentprotocol.UptimeResult{
		{Monitor: both, At: before, Up: true, Message: "200 OK", Late: true},
		{Monitor: both, At: beforeApproval, Up: true, Message: "backdated", Late: true},
		{Monitor: coreOnly, At: before, Up: true, Message: "not in its plan", Late: true},
		{Monitor: secret, At: before, Up: true, Message: "not in its plan"},
	}})
	if _, status := m.AgentPost(ctx, agentID, "results", body); status != 200 {
		t.Fatalf("late results: %d", status)
	}
	var late, stray int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM uptime_beats WHERE monitor_id=$1 AND vantage=$2 AND late AND at=$3`, both, agentID, before).Scan(&late); err != nil || late != 1 {
		t.Fatalf("late beats %d %v", late, err)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM uptime_beats WHERE vantage=$1 AND (monitor_id=ANY($2::uuid[]) OR message='backdated')`, agentID, []string{coreOnly, secret}).Scan(&stray); err != nil || stray != 0 {
		t.Fatalf("results outside the plan or window were kept: %d %v", stray, err)
	}
	if _, status := m.AgentPost(ctx, agentID, "nothing", body); status != 404 {
		t.Fatal("unknown uptime action accepted")
	}

	// Watchers: trusted uptime agents with plain-HTTPS Alerters only.
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer receiver.Close()
	var hook, apprise struct{ ID string }
	decode(call(admin, "POST", "/api/alerters", map[string]any{"name": "ops hook", "kind": "webhook", "enabled": true, "minLevel": "info", "destination": map[string]any{"url": receiver.URL}}, 200), &hook)
	decode(call(admin, "POST", "/api/alerters", map[string]any{"name": "apprise", "kind": "apprise", "enabled": true, "minLevel": "info", "destination": map[string]any{"url": receiver.URL}}, 200), &apprise)
	call(viewer, "PUT", "/api/uptime/watchers", map[string]any{"watchers": []map[string]any{{"agentId": agentID, "alerters": []string{hook.ID}}}}, 403)
	for _, bad := range []map[string]any{
		{"watchers": []map[string]any{{"agentId": agentID, "alerters": []string{apprise.ID}}}},
		{"watchers": []map[string]any{{"agentId": agentID, "alerters": []string{}}}},
		{"watchers": []map[string]any{{"agentId": platform.ID(), "alerters": []string{hook.ID}}}},
		{"watchers": []map[string]any{{"agentId": agentID, "alerters": []string{hook.ID}}, {"agentId": agentID, "alerters": []string{hook.ID}}}},
		// Not trusted yet.
		{"watchers": []map[string]any{{"agentId": agentID, "alerters": []string{hook.ID}}}},
	} {
		call(admin, "PUT", "/api/uptime/watchers", bad, 400)
	}
	call(admin, "PUT", "/api/uptime/vantage/agents/"+agentID, map[string]any{"enabled": true, "trusted": true}, 200)
	waitFor("the trusted agent to get the monitor with credentials", 45*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		return slices.Contains(agentByID(agentID).Names, "secret")
	})
	var watchers struct {
		Watchers []uptime.Watcher
		Kinds    []string
	}
	decode(call(admin, "PUT", "/api/uptime/watchers", map[string]any{"watchers": []map[string]any{{"agentId": agentID, "alerters": []string{hook.ID}}}}, 200), &watchers)
	if len(watchers.Watchers) != 1 || watchers.Watchers[0].Priority != 1 || watchers.Watchers[0].Name != "web-01" || len(watchers.Kinds) != 13 {
		t.Fatalf("watchers %+v", watchers)
	}
	// The watcher's plan carries the Alerter: the plan version moves on and
	// the agent runs it.
	plan := agentByID(agentID).Plan
	waitFor("the watcher's plan", 45*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		a := agentByID(agentID)
		return a.Watcher == 1 && a.Plan > plan && a.RunningPlan == a.Plan
	})
	// Withdrawing an agent drops its trust and its watcher role.
	call(admin, "PUT", "/api/uptime/vantage/agents/"+edgeID, map[string]any{"enabled": false, "trusted": true}, 200)
	decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
	if a := agentByID(edgeID); a.Enabled || a.Trusted {
		t.Fatalf("withdrawn agent %+v", a)
	}
	if _, status := m.AgentPost(ctx, edgeID, "results", []byte(`{"plan":0,"results":[]}`)); status != 403 {
		t.Fatalf("withdrawn agent's post: %d", status)
	}

	// Defaults and canaries.
	call(viewer, "PUT", "/api/uptime/vantage", map[string]any{"any": 1, "quorum": "majority"}, 403)
	call(admin, "PUT", "/api/uptime/vantage", map[string]any{"any": 0, "quorum": "all"}, 400)
	call(admin, "PUT", "/api/uptime/vantage", map[string]any{"any": 1, "quorum": "most"}, 400)
	call(admin, "PUT", "/api/uptime/vantage", map[string]any{"any": 1, "quorum": "majority", "tag": "eu"}, 200)
	var settings uptime.Settings
	decode(call(viewer, "GET", "/api/uptime/settings", nil, 200), &settings)
	if strings.Join(settings.Canaries, ",") != "gateway,1.1.1.1:53,9.9.9.9:53,public" {
		t.Fatalf("canaries %v", settings.Canaries)
	}
	settings.Canaries = []string{"nonsense"}
	call(admin, "PUT", "/api/uptime/settings", settings, 400)
	settings.Canaries = []string{"gateway", "192.0.2.1:443", "https://example.org/health"}
	decode(call(admin, "PUT", "/api/uptime/settings", settings, 200), &settings)
	if len(settings.Canaries) != 3 {
		t.Fatalf("canaries %v", settings.Canaries)
	}
	settings.Canaries = nil
	decode(call(admin, "PUT", "/api/uptime/settings", settings, 200), &settings)
	if len(settings.Canaries) != 3 {
		t.Fatal("omitted canaries were not kept")
	}
	// The age after which status pages say they are out of date: 10 minutes
	// until it is set, kept when a client does not send it.
	if settings.StaleMinutes != 10 {
		t.Fatalf("stale after %d minutes", settings.StaleMinutes)
	}
	settings.StaleMinutes = 10081
	call(admin, "PUT", "/api/uptime/settings", settings, 400)
	settings.StaleMinutes = 45
	decode(call(admin, "PUT", "/api/uptime/settings", settings, 200), &settings)
	settings.StaleMinutes = 0
	decode(call(admin, "PUT", "/api/uptime/settings", settings, 200), &settings)
	if settings.StaleMinutes != 45 {
		t.Fatalf("stale after %d minutes", settings.StaleMinutes)
	}
	waitFor("the canaries", 40*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		return len(points.Core.Canaries) == 3 && !points.Core.Degraded
	})
	// A monitor at the default vantage now uses core+agents.
	def := newMonitor("default", nil, "http", httpSpec)
	waitFor("the default vantage", 20*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/monitors/"+def+"/vantage", nil, 200), &mv)
		return mv.Where == "core+agents" && mv.Quorum == "majority"
	})
}
