package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestFlowInsights runs Flows that succeed, fail and are cancelled, and a
// test run, then checks the insights summary and the wmi_flow_* metrics:
// production runs count once each, tests not at all, and time saved only
// for successful runs.
func TestFlowInsights(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "insights_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{16}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	node := func(id, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": id, "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	graph := func(next map[string]any) map[string]any {
		return map[string]any{"nodes": []any{node("start", "trigger.manual", nil), next},
			"edges": []any{map[string]any{"id": "e1", "source": "start", "target": next["id"]}}}
	}
	save := func(name string, g map[string]any) string {
		return id(call("POST", "/api/flows", map[string]any{"name": name, "kind": "graph", "graph": g}, 200))
	}
	start := func(flow string) string {
		var f struct{ Version int }
		json.Unmarshal(call("GET", "/api/flows/"+flow, nil, 200), &f)
		return id(call("POST", "/api/flows/"+flow+"/run", map[string]any{"version": f.Version}, 202))
	}
	wait := func(job string, states ...string) {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			// A run has no record until it starts.
			var r struct{ State string }
			req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/flow-runs/"+job, nil)
			if res, err := admin.Do(req); err == nil {
				json.NewDecoder(res.Body).Decode(&r)
				res.Body.Close()
			}
			for _, s := range states {
				if r.State == s {
					return
				}
			}
		}
		t.Fatalf("run %s did not reach %v", job, states)
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "insights-admin", "password": "insights-admin-password", "setupToken": "setup"}, 200)

	ok := save("Insight OK", graph(node("pass", "core.noop", nil)))
	bad := save("Insight Fails", graph(node("check", "core.if", map[string]any{"condition": "{{ $json.missing.deep }}"})))
	slow := save("Insight Slow", graph(node("pause", "core.wait", map[string]any{"seconds": 60})))
	idle := save("Insight Idle", graph(node("pass", "core.noop", nil)))

	// Time saved is per Flow, in tenths of a minute, outside its versions.
	var saved struct{ SavedMinutes *float64 }
	json.Unmarshal(call("PUT", "/api/flows/"+ok+"/insights", map[string]any{"savedMinutes": 1.5}, 200), &saved)
	if saved.SavedMinutes == nil || *saved.SavedMinutes != 1.5 {
		t.Fatalf("saved %v", saved.SavedMinutes)
	}
	call("PUT", "/api/flows/"+ok+"/insights", map[string]any{"savedMinutes": 1.55}, 400)
	call("PUT", "/api/flows/"+ok+"/insights", map[string]any{"savedMinutes": -1}, 400)
	call("PUT", "/api/flows/"+bad+"/insights", map[string]any{"savedMinutes": 10}, 200)
	var flow struct {
		Version      int
		SavedMinutes *float64
	}
	json.Unmarshal(call("GET", "/api/flows/"+ok, nil, 200), &flow)
	if flow.Version != 1 || flow.SavedMinutes == nil || *flow.SavedMinutes != 1.5 {
		t.Fatalf("flow %+v", flow)
	}

	for range 2 {
		wait(start(ok), "succeeded")
	}
	wait(start(bad), "failed")
	job := start(slow)
	wait(job, "running")
	call("POST", "/api/flow-runs/"+job+"/cancel", nil, 200)
	wait(job, "cancelled")
	// A test run is not counted.
	test := id(call("POST", "/api/flows/test", map[string]any{"flowId": ok, "kind": "graph", "graph": graph(node("pass", "core.noop", nil))}, 202))
	wait(test, "succeeded")

	type totals struct {
		Runs, Succeeded, Failed, Cancelled int
		AverageSeconds, SavedSeconds       float64
	}
	var in struct {
		Current, Previous totals
		Flows             []struct {
			FlowID string
			totals
		}
		SavedSet bool
	}
	json.Unmarshal(call("GET", "/api/flows/insights?period=24h", nil, 200), &in)
	if in.Current.Runs != 4 || in.Current.Succeeded != 2 || in.Current.Failed != 1 || in.Current.Cancelled != 1 || in.Current.SavedSeconds != 180 ||
		in.Current.AverageSeconds <= 0 || in.Previous.Runs != 0 || !in.SavedSet || len(in.Flows) != 3 {
		t.Fatalf("insights %+v", in)
	}
	for _, f := range in.Flows {
		if f.FlowID == ok && (f.Runs != 2 || f.SavedSeconds != 180) {
			t.Fatalf("ok flow %+v", f)
		}
	}
	// Reading again counts nothing twice.
	json.Unmarshal(call("GET", "/api/flows/insights?period=7d", nil, 200), &in)
	if in.Current.Runs != 4 {
		t.Fatalf("recounted %+v", in.Current)
	}
	call("GET", "/api/flows/insights?period=1y", nil, 400)

	// The Flow Insights template makes a dashboard with its panels, time
	// range and variables.
	var dash struct {
		Widgets   []struct{ Type string }
		Variables []struct{ Name string }
		Time      struct{ From string }
	}
	json.Unmarshal(call("POST", "/api/dashboards", map[string]any{"template": "flow-insights"}, 201), &dash)
	if len(dash.Widgets) != 9 || len(dash.Variables) != 2 || dash.Variables[0].Name != "workspace" || dash.Time.From != "now-7d" {
		t.Fatalf("dashboard %+v", dash)
	}

	var out bytes.Buffer
	if err := app.Metrics.Registry.Write(ctx, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"# TYPE wmi_flow_runs_total counter",
		`wmi_flow_runs_total{workspace="Default",flow="Insight OK",flow_id="` + ok + `",kind="graph",state="succeeded"} 2`,
		`wmi_flow_runs_total{workspace="Default",flow="Insight Fails",flow_id="` + bad + `",kind="graph",state="failed"} 1`,
		`wmi_flow_time_saved_seconds_total{workspace="Default",flow="Insight OK",flow_id="` + ok + `",kind="graph"} 180`,
		// A Flow that never ran is exported at 0, so increase() counts its
		// first runs.
		`wmi_flow_runs_total{workspace="Default",flow="Insight Idle",flow_id="` + idle + `",kind="graph",state="succeeded"} 0`,
		"# TYPE wmi_flow_run_duration_seconds histogram",
		`wmi_flow_run_duration_seconds_count{workspace="Default",flow="Insight OK",flow_id="` + ok + `",kind="graph"} 2`,
		`wmi_flow_run_duration_seconds_bucket{workspace="Default",flow="Insight OK",flow_id="` + ok + `",kind="graph",le="+Inf"} 2`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
	if t.Failed() {
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, "wmi_flow_") {
				t.Log(l)
			}
		}
	}
}
