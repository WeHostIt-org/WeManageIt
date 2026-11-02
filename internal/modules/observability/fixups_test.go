package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// TestAgentHTTPVia: requests go to the relay with their method, URL,
// headers and body; what Core can check is refused before anything is sent.
func TestAgentHTTPVia(t *testing.T) {
	if AgentHTTPVia(nil) != nil {
		t.Fatal("no relay must leave AgentHTTP unset")
	}
	var got struct {
		env, method, target, auth string
		body                      []byte
	}
	do := AgentHTTPVia(func(ctx context.Context, env, method, target string, h http.Header, body []byte) (*http.Response, error) {
		got.env, got.method, got.target, got.auth, got.body = env, method, target, h.Get("Authorization"), body
		if strings.Contains(target, "fail") {
			return nil, errors.New("dial http://user:secret@x failed")
		}
		return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	req, _ := http.NewRequest("POST", "http://10.0.0.9:9090/api/v1/query", strings.NewReader("query=up"))
	req.Header.Set("Authorization", "Bearer t")
	res, err := do(context.Background(), envA, req)
	if err != nil || res.StatusCode != 204 || res.Request != req || res.Header == nil {
		t.Fatalf("relay: %v %+v", err, res)
	}
	if got.env != envA || got.method != "POST" || got.target != "http://10.0.0.9:9090/api/v1/query" || got.auth != "Bearer t" || string(got.body) != "query=up" {
		t.Fatalf("relayed %+v", got)
	}
	for name, target := range map[string]string{
		"metadata": "http://169.254.169.254/latest/meta-data",
		"userinfo": "http://user:pw@10.0.0.9/",
		"scheme":   "file:///etc/passwd",
	} {
		r, _ := http.NewRequest("GET", target, nil)
		got.target = ""
		if _, err := do(context.Background(), envA, r); err == nil || got.target != "" {
			t.Errorf("%s: sent %q (err %v)", name, got.target, err)
		}
	}
	r, _ := http.NewRequest("GET", "http://x/", nil)
	if _, err := do(context.Background(), "", r); err == nil {
		t.Error("no server accepted")
	}
	big, _ := http.NewRequest("POST", "http://x/", strings.NewReader(strings.Repeat("a", maxAgentBody+1)))
	if _, err := do(context.Background(), envA, big); err == nil {
		t.Error("oversized body accepted")
	}
	f, _ := http.NewRequest("GET", "http://fail/", nil)
	if _, err := do(context.Background(), envA, f); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error not scrubbed: %v", err)
	}
}

// TestDatasourceViaAgent: a data source reached through an agent is
// checked through the relay.
func TestDatasourceViaAgent(t *testing.T) {
	m, _ := testModule(t)
	var targets []string
	m.AgentHTTP = AgentHTTPVia(func(ctx context.Context, env, method, target string, h http.Header, body []byte) (*http.Response, error) {
		if env != envA {
			return nil, fmt.Errorf("wrong server %s", env)
		}
		targets = append(targets, target)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"status":"success","data":{"version":"2.53.0"}}`))}, nil
	})
	private, _ := mux(m)
	w := call(t, private, "POST", "/api/observe/datasources", map[string]any{"name": "Remote Prom", "kind": "prometheus", "url": "http://prometheus.internal:9090", "viaAgent": envA}, adminUser, nil)
	if w.Code != 201 && w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var ds Datasource
	_ = json.Unmarshal(w.Body.Bytes(), &ds)
	w = call(t, private, "POST", "/api/observe/datasources/"+ds.UID+"/test", nil, adminUser, nil)
	var h Health
	_ = json.Unmarshal(w.Body.Bytes(), &h)
	if w.Code != 200 || h.OK == nil || !*h.OK {
		t.Fatalf("health: %d %s", w.Code, w.Body)
	}
	if len(targets) == 0 || !strings.HasPrefix(targets[0], "http://prometheus.internal:9090/api/v1/status/buildinfo") {
		t.Fatalf("relayed %q", targets)
	}
}

func dockerRow(name, state string, labels map[string]any, ip string, ports ...[2]int) map[string]any {
	var ps []any
	for _, p := range ports {
		pm := map[string]any{"PrivatePort": float64(p[0]), "Type": "tcp"}
		if p[1] > 0 {
			pm["PublicPort"], pm["IP"] = float64(p[1]), "0.0.0.0"
		}
		ps = append(ps, pm)
	}
	nets := map[string]any{}
	if ip != "" {
		nets["bridge"] = map[string]any{"IPAddress": ip}
	}
	return map[string]any{"Id": "id-" + name, "Names": []any{"/" + name}, "State": state, "Labels": labels, "Ports": ps,
		"NetworkSettings": map[string]any{"Networks": nets}}
}

func TestContainerTargets(t *testing.T) {
	j := ScrapeJob{Name: "apps", Scheme: "http", MetricsPath: "/metrics"}
	rows := []map[string]any{
		dockerRow("web", "running", map[string]any{"prometheus.io/scrape": "true", "prometheus.io/port": "8080", "prometheus.io/path": "/stats", "team": "a"}, "172.17.0.2", [2]int{8080, 18080}, [2]int{9000, 0}),
		dockerRow("lowest", "running", map[string]any{"prometheus.io/scrape": "true"}, "172.17.0.3", [2]int{9100, 0}, [2]int{3000, 0}),
		dockerRow("off", "running", map[string]any{"team": "a"}, "172.17.0.4", [2]int{80, 0}),
		dockerRow("stopped", "exited", map[string]any{"prometheus.io/scrape": "true"}, "172.17.0.5", [2]int{80, 0}),
		dockerRow("noport", "running", map[string]any{"prometheus.io/scrape": "true"}, "172.17.0.6"),
		dockerRow("hostnet", "running", map[string]any{"prometheus.io/scrape": "true", "prometheus.io/port": "9256"}, ""),
	}
	byName := func(ts []map[string]string) map[string]map[string]string {
		out := map[string]map[string]string{}
		for _, d := range ts {
			out[d["container"]] = d
		}
		return out
	}
	agent := byName(containerTargets(rows, j, true, ""))
	if len(agent) != 3 {
		t.Fatalf("agent targets %v", agent)
	}
	if d := agent["web"]; d[ingest.AddressLabel] != "172.17.0.2:8080" || d[ingest.MetricsPathLabel] != "/stats" || d["__meta_docker_container_label_team"] != "a" ||
		d["__meta_docker_port_public"] != "18080" || d["__meta_docker_network_name"] != "bridge" {
		t.Errorf("web %v", d)
	}
	if d := agent["lowest"]; d[ingest.AddressLabel] != "172.17.0.3:3000" || d[ingest.MetricsPathLabel] != "/metrics" {
		t.Errorf("lowest port %v", d)
	}
	if d := agent["hostnet"]; d[ingest.AddressLabel] != "127.0.0.1:9256" {
		t.Errorf("host networking %v", d)
	}
	core := byName(containerTargets(rows, j, false, "srv.example"))
	if core["web"][ingest.AddressLabel] != "srv.example:18080" || core["lowest"][ingest.AddressLabel] != "172.17.0.3:3000" {
		t.Errorf("core %v", core)
	}
	if _, ok := core["hostnet"]; ok {
		t.Error("Core cannot reach a host-networked container without a published port")
	}

	for in, want := range map[string]string{"tcp://10.1.2.3:2376": "10.1.2.3", "ssh://root@host.example": "host.example", "unix:///var/run/docker.sock": "", "agent://x": "", "": ""} {
		if got := EndpointHost(in); got != want {
			t.Errorf("EndpointHost(%q) = %q, want %q", in, got, want)
		}
	}
	rt := ingest.ResolvedTarget{Address: "h:1", Scheme: "http", Path: "/metrics"}
	if agentTarget(j, rt) != "h:1" {
		t.Error("plain target should stay host:port")
	}
	rt.Path = "/stats"
	if agentTarget(j, rt) != "http://h:1/stats" {
		t.Errorf("custom path: %s", agentTarget(j, rt))
	}
}

func TestCSVName(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"Daily ops", "CPU / load"}:     "Daily-ops-CPU-load.csv",
		{"../..", "\r\n"}:               "panel-3.csv",
		{strings.Repeat("a", 150), "p"}: strings.Repeat("a", 100) + ".csv",
	} {
		if got := csvName(in[0], in[1], 3); got != want {
			t.Errorf("csvName(%q) = %q, want %q", in, got, want)
		}
	}
}

func insertJob(t *testing.T, m *Module, j ScrapeJob) string {
	t.Helper()
	id := uuid.NewString()
	targets, _ := json.Marshal(j.Targets)
	disc, _ := json.Marshal(j.Discovery)
	rel, _ := json.Marshal(j.Relabel)
	mrel, _ := json.Marshal(j.MetricRelabel)
	if _, err := m.DB.Exec(context.Background(), `INSERT INTO obs_scrape_jobs(id,name,scraper,agent_environment,targets,discovery,interval_s,timeout_s,metrics_path,scheme,honor_labels,
		relabel,metric_relabel,sealed,allow_private,sample_limit,environment_id,enabled) VALUES($1,$2,$3,nullif($4,'')::uuid,$5,$6,15,5,$7,$8,false,$9,$10,'{}',true,50000,nullif($11,'')::uuid,true)`,
		id, j.Name, j.Scraper, j.AgentServer, targets, disc, j.MetricsPath, j.Scheme, rel, mrel, j.EnvironmentID); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestScrapeDiscoveryRelabel: a Core scrape finds a labelled container,
// relabels it and stores its series with the target's labels.
func TestScrapeDiscoveryRelabel(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/custom" || r.URL.Query().Get("format") != "prom" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, "# TYPE app_hits_total counter\napp_hits_total 42\napp_debug 1\n")
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	m.Containers = func(ctx context.Context, env string) ([]map[string]any, error) {
		if env != envA {
			return nil, nil
		}
		return []map[string]any{dockerRow("billing", "running", map[string]any{"prometheus.io/scrape": "true", "prometheus.io/port": port, "prometheus.io/path": "/custom", "team": "pay"}, "127.0.0.1")}, nil
	}
	j := ScrapeJob{Name: "containers", Scraper: "core", Scheme: "http", MetricsPath: "/metrics", EnvironmentID: envA, Discovery: Discovery{Containers: true},
		Relabel: []ingest.RelabelConfig{
			{SourceLabels: []string{"__meta_docker_container_label_team"}, TargetLabel: "team", Replacement: ingest.DefaultReplacement},
			{TargetLabel: "__param_format", Replacement: "prom"},
		},
		MetricRelabel: []ingest.RelabelConfig{{SourceLabels: []string{"__name__"}, Regex: "app_debug", Action: ingest.RelabelDrop}},
	}
	id := insertJob(t, m, j)
	jobs, seals, err := m.loadJobs(context.Background(), `WHERE id::text=$1`, id)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	m.scrapeJob(context.Background(), jobs[0], seals[0])
	private, _ := mux(m)
	w := call(t, private, "GET", "/api/observe/scrape-jobs/"+id+"/targets", nil, adminUser, nil)
	var states []TargetState
	_ = json.Unmarshal(w.Body.Bytes(), &states)
	if len(states) != 1 || !states[0].Up {
		t.Fatalf("targets %s", w.Body)
	}
	if err := m.Store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	res := m.queryLabels(t, `app_hits_total{team="pay",container="billing",job="containers"}`)
	if len(res) != 1 {
		t.Fatalf("relabelled series missing: %v", res)
	}
	if got := m.queryLabels(t, `app_debug`); len(got) != 0 {
		t.Errorf("metric relabel ignored: %v", got)
	}
}

// queryLabels runs an instant query as admin and returns the series' labels.
func (m *Module) queryLabels(t *testing.T, expr string) []map[string]string {
	t.Helper()
	private, _ := mux(m)
	w := call(t, private, "GET", "/api/prom/api/v1/query?query="+url.QueryEscape(expr), nil, adminUser, nil)
	var out struct {
		Data struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
			} `json:"result"`
		} `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("query %s: %d %s", expr, w.Code, w.Body)
	}
	var res []map[string]string
	for _, r := range out.Data.Result {
		res = append(res, r.Metric)
	}
	return res
}

// TestAgentScrapeRelabel: an agent is sent relabelled targets (full URLs
// where the path changed), and its check-ins get the target's labels.
func TestAgentScrapeRelabel(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	m.Containers = func(ctx context.Context, env string) ([]map[string]any, error) {
		return []map[string]any{dockerRow("cache", "running", map[string]any{"prometheus.io/scrape": "true", "prometheus.io/port": "9121", "prometheus.io/path": "/m"}, "172.18.0.7")}, nil
	}
	insertJob(t, m, ScrapeJob{Name: "edge", Scraper: "agent", AgentServer: envB, Scheme: "http", MetricsPath: "/metrics", Targets: []string{"10.0.0.1:9100", "10.0.0.2:9100"},
		Discovery: Discovery{Containers: true},
		Relabel: []ingest.RelabelConfig{
			{SourceLabels: []string{ingest.AddressLabel}, Regex: "10.0.0.2:.*", Action: ingest.RelabelDrop},
			{SourceLabels: []string{"container"}, Regex: "(.+)", TargetLabel: "instance", Replacement: "ctr-${1}"},
		}})
	jobs := m.agentScrapes(context.Background(), envB)
	if len(jobs) != 1 || strings.Join(jobs[0].Targets, ",") != "10.0.0.1:9100,http://172.18.0.7:9121/m" {
		t.Fatalf("agent jobs %+v", jobs)
	}
	payload, _ := json.Marshal(AgentPayload{Scrapes: []AgentScrape{
		{Job: "edge", Instance: "http://172.18.0.7:9121/m", Text: "redis_up 1\n"},
		{Job: "edge", Instance: "10.0.0.1:9100", Text: "node_up 1\n"},
	}})
	m.AgentCheckin(context.Background(), envB, payload)
	if err := m.Store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := m.queryLabels(t, `redis_up{instance="ctr-cache",container="cache",job="edge"}`); len(got) != 1 {
		t.Errorf("container series labels: %v", m.queryLabels(t, `redis_up`))
	}
	if got := m.queryLabels(t, `node_up{instance="10.0.0.1:9100",job="edge"}`); len(got) != 1 {
		t.Errorf("static series labels: %v", m.queryLabels(t, `node_up`))
	}
}

// TestQueryExemplars: the Prometheus-style exemplar endpoint returns the
// exemplars of matching series in the caller's scope.
func TestQueryExemplars(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	now := time.Now()
	s := model.Series{Labels: model.FromMap(map[string]string{"__name__": "http_request_duration_seconds_bucket", "le": "0.5"}),
		Samples: []model.Sample{{T: now.Add(-time.Minute).UnixMilli(), V: 3}}}
	ex := map[int][]model.Exemplar{0: {{Labels: model.FromMap(map[string]string{"trace_id": "abc123"}), T: now.Add(-time.Minute).UnixMilli(), V: 0.42}}}
	if err := m.write(context.Background(), ingest.Sender{Environment: envA, Source: "agent", Agent: envA}, ingest.Batch{Series: []model.Series{s}, Exemplars: ex}); err != nil {
		t.Fatal(err)
	}
	private, _ := mux(m)
	get := func(reach func(kind, id string) bool) []map[string]any {
		w := call(t, private, "GET", "/api/prom/api/v1/query_exemplars?query="+url.QueryEscape(`http_request_duration_seconds_bucket`), nil, adminUser, reach)
		var out struct {
			Status string           `json:"status"`
			Data   []map[string]any `json:"data"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Status != "success" {
			t.Fatalf("exemplars: %d %s", w.Code, w.Body)
		}
		return out.Data
	}
	// Unflushed exemplars are read too; flush and read again.
	for _, flush := range []bool{false, true} {
		if flush {
			if err := m.Store.Flush(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		data := get(nil)
		if len(data) != 1 {
			t.Fatalf("flushed=%v: %v", flush, data)
		}
		exs, _ := data[0]["exemplars"].([]any)
		e, _ := exs[0].(map[string]any)
		if len(exs) != 1 || e["value"] != "0.42" || e["labels"].(map[string]any)["trace_id"] != "abc123" {
			t.Fatalf("flushed=%v: %v", flush, data)
		}
	}
	if data := get(func(kind, id string) bool { return kind == "server" && id == envB }); len(data) != 0 {
		t.Errorf("out-of-scope exemplars returned: %v", data)
	}
	w := call(t, private, "GET", "/api/prom/api/v1/query_exemplars?query=sum(", nil, adminUser, nil)
	if w.Code != 400 {
		t.Errorf("bad query: %d", w.Code)
	}
}
