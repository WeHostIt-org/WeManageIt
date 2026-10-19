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
// started with -uptime. It covers the agent registering as a vantage
// point, its plan, results and on-demand probes; consensus (Core's path
// failing, a verified down, agents-only monitors); late results; the
// watchers, vantage defaults, canary settings and the install option.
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

	// Without uptime agents, monitors are checked from Core only.
	var points uptime.VantagePoints
	decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
	if len(points.Agents) != 0 || points.Defaults.Any != 2 || points.Defaults.Quorum != "all" {
		t.Fatalf("vantage before agents %+v", points)
	}

	// Enroll a real agent with -uptime.
	var key struct{ Key string }
	decode(call(admin, "POST", "/api/agent-keys", map[string]any{"name": "uptime", "days": 1, "maxUses": 1, "tags": []string{"eu"}}, 201), &key)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "key"), []byte(key.Key), 0600)
	os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600)
	worker, err := agent.New(agent.Config{Core: srv.URL, Name: "web-01", KeyFile: filepath.Join(dir, "key"), StateFile: filepath.Join(dir, "identity.json"),
		Socket: filepath.Join(dir, "docker.sock"), CAFile: filepath.Join(dir, "ca.pem"), Uptime: true})
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, stopAgent := context.WithCancel(ctx)
	agentDone := make(chan error, 1)
	go func() { agentDone <- worker.Run(agentCtx) }()
	defer func() { stopAgent(); <-agentDone }()
	var agentID string
	waitFor("the agent to register as a vantage point", 20*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		if len(points.Agents) == 1 && points.Agents[0].Online {
			agentID = points.Agents[0].ID
		}
		return agentID != ""
	})
	if points.Agents[0].Name != "web-01" || points.Agents[0].CoreAddress != srv.URL {
		t.Fatalf("agent %+v", points.Agents[0])
	}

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

	// A monitor checked from Core and the agent: the agent's plan holds it
	// and its results arrive.
	both := newMonitor("api", map[string]any{"where": "core+agents", "agents": []string{agentID}, "quorum": "all"}, "http", httpSpec)
	agentsOnly := newMonitor("internal", map[string]any{"where": "agents"}, "http", httpSpec)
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
		a := points.Agents[0]
		return a.Monitors == 2 && a.RunningPlan == a.Plan && a.Plan >= 1 && a.State == "fresh"
	})

	// Agents-only monitors are decided by the agents' answers.
	monitor := func(id string) uptime.Monitor {
		var mon uptime.Monitor
		decode(call(viewer, "GET", "/api/uptime/monitors/"+id, nil, 200), &mon)
		return mon
	}
	waitFor("the agents-only monitor to be up", 30*time.Second, func() bool {
		mon := monitor(agentsOnly)
		return mon.State.Status == "up" && strings.Contains(mon.State.Message, "Up from web-01")
	})

	// Core's path fails while the agent reaches the service: up, with an
	// uptime_path warning.
	coreBlocked.Store(true)
	call(admin, "POST", "/api/uptime/monitors/"+both+"/check", nil, 200)
	waitFor("Core's path failing", 30*time.Second, func() bool {
		mon := monitor(both)
		return mon.State.Status == "up" && strings.HasPrefix(mon.State.Message, "Core's path failing:")
	})
	waitFor("the path warning", 10*time.Second, func() bool {
		alertsMu.Lock()
		defer alertsMu.Unlock()
		for _, a := range alertsSeen {
			if strings.HasPrefix(a, "uptime_path: WeManageIt cannot reach "+target.URL) && strings.Contains(a, "web-01 confirms it is up") {
				return true
			}
		}
		return false
	})
	decode(call(viewer, "GET", "/api/uptime/monitors/"+both+"/vantage", nil, 200), &mv)
	if mv.Decision == nil || mv.Decision.Note != "path" || mv.Decision.Result != "up" || len(mv.Decision.Agents) != 1 || !mv.Decision.Agents[0].Up {
		t.Fatalf("decision %+v", mv.Decision)
	}

	// The service fails for everyone: down, verified by both points.
	healthy.Store(false)
	call(admin, "POST", "/api/uptime/monitors/"+both+"/check", nil, 200)
	waitFor("a verified down", 30*time.Second, func() bool {
		mon := monitor(both)
		return mon.State.Status == "down" && strings.Contains(mon.State.Message, "verified by 2 of 2 vantage points: WeManageIt, web-01")
	})
	waitFor("the agents-only monitor to go down", 60*time.Second, func() bool { return monitor(agentsOnly).State.Status == "down" })
	healthy.Store(true)
	coreBlocked.Store(false)

	// Late results from an agent's buffer are stored as such.
	before := time.Now().Add(-time.Hour).UTC()
	body, _ := json.Marshal(agentprotocol.UptimeResults{Plan: 1, Results: []agentprotocol.UptimeResult{{Monitor: both, At: before, Up: true, Message: "200 OK", Late: true}}})
	if _, status := m.AgentPost(ctx, agentID, "results", body); status != 200 {
		t.Fatalf("late results: %d", status)
	}
	var late int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM uptime_beats WHERE monitor_id=$1 AND vantage=$2 AND late AND at=$3`, both, agentID, before).Scan(&late); err != nil || late != 1 {
		t.Fatalf("late beats %d %v", late, err)
	}
	if _, status := m.AgentPost(ctx, agentID, "nothing", body); status != 404 {
		t.Fatal("unknown uptime action accepted")
	}

	// Watchers: uptime agents with plain-HTTPS Alerters only.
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
	} {
		call(admin, "PUT", "/api/uptime/watchers", bad, 400)
	}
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
	plan := points.Agents[0].Plan
	waitFor("the watcher's plan", 45*time.Second, func() bool {
		decode(call(viewer, "GET", "/api/uptime/vantage", nil, 200), &points)
		a := points.Agents[0]
		return a.Watcher == 1 && a.Plan > plan && a.RunningPlan == a.Plan
	})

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
