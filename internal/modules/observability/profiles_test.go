package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/collector"
	"wemanageit/internal/telemetry/profiles"
)

// fakeStore stands in for the Pyroscope add-on: it keeps what it was sent.
type fakeStore struct {
	mu     sync.Mutex
	status int
	got    map[string][]byte
	srv    *httptest.Server
}

func newFakeStore(t *testing.T) *fakeStore {
	f := &fakeStore{status: 200, got: map[string][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.got[r.URL.Path] = body
		if r.URL.RawQuery != "" {
			f.got[r.URL.Path+"?"] = []byte(r.URL.RawQuery)
		}
		status := f.status
		f.mu.Unlock()
		w.WriteHeader(status)
		if strings.HasSuffix(r.URL.Path, "SelectMergeStacktraces") {
			_, _ = io.WriteString(w, `{"flamegraph":{"names":["total","main"],"levels":[{"values":[0,5,0,0]},{"values":[0,5,5,1]}],"total":"5","maxSelf":"5"}}`)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeStore) body(path string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got[path]
}

func (f *fakeStore) use(m *Module) {
	m.Addons = func(context.Context) []AddonState {
		return []AddonState{{ID: "dep-p", Name: "pyroscope", Signal: "profiles", Installed: true, URL: f.srv.URL, State: "running"}}
	}
}

// issue inserts an ingest token as Core issues them.
func issue(t *testing.T, m *Module, signals []string, env, managedBy string) string {
	t.Helper()
	tok, d := newToken()
	if _, err := m.DB.Exec(context.Background(), `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,environment_id,managed_by) VALUES(gen_random_uuid(),'t',$1,$2,$3,nullif($4,'')::uuid,$5)`,
		d, tok[:len(tokenPrefix)+4], signals, env, managedBy); err != nil {
		t.Fatal(err)
	}
	return tok
}

func pushOf(labels [][2]string) []byte { return pushWith(labels, []byte{0x1f, 0x8b, 1, 2, 3}) }

func pushWith(labels [][2]string, profile []byte) []byte {
	var series []byte
	for _, l := range labels {
		var lb []byte
		lb = protowire.AppendTag(lb, 1, protowire.BytesType)
		lb = protowire.AppendString(lb, l[0])
		lb = protowire.AppendTag(lb, 2, protowire.BytesType)
		lb = protowire.AppendString(lb, l[1])
		series = protowire.AppendTag(series, 1, protowire.BytesType)
		series = protowire.AppendBytes(series, lb)
	}
	var sample []byte
	sample = protowire.AppendTag(sample, 1, protowire.BytesType)
	sample = protowire.AppendBytes(sample, profile)
	series = protowire.AppendTag(series, 2, protowire.BytesType)
	series = protowire.AppendBytes(series, sample)
	var out []byte
	out = protowire.AppendTag(out, 1, protowire.BytesType)
	return protowire.AppendBytes(out, series)
}

func send(h http.Handler, method, path, token, ctype string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func labelsOf(t *testing.T, body []byte) map[string]string {
	t.Helper()
	p, err := profiles.DecodePush(body, false)
	if err != nil || len(p.Series) != 1 {
		t.Fatalf("store got %d series: %v", len(p.Series), err)
	}
	out := map[string]string{}
	for _, l := range p.Series[0].Labels {
		out[l.Name] = l.Value
	}
	return out
}

func TestProfilePush(t *testing.T) {
	m, db := testModule(t)
	_, _ = db.Exec(context.Background(), `INSERT INTO environments VALUES($1,'web-a')`, envA)
	_, public := mux(m)
	const path = "/push.v1.PusherService/Push"
	tok := issue(t, m, []string{"profiles"}, envA, "")
	metricsOnly := issue(t, m, []string{"metrics"}, envA, "")
	body := pushOf([][2]string{{"__name__", "process_cpu"}, {"service_name", "api"}, {"wmi_environment", envB}, {"wmi_target", "x"}})

	if w := send(public, "POST", path, metricsOnly, "application/proto", body); w.Code != 403 {
		t.Fatalf("metrics token pushed profiles: %d", w.Code)
	}
	// Without a store the profile is dropped and the sender told all is well.
	if w := send(public, "POST", path, tok, "application/proto", body); w.Code != 200 {
		t.Fatalf("push without a store: %d %s", w.Code, w.Body)
	}
	store := newFakeStore(t)
	store.use(m)
	if w := send(public, "POST", path, tok, "application/proto", body); w.Code != 200 {
		t.Fatalf("push: %d %s", w.Code, w.Body)
	}
	got := labelsOf(t, store.body(path))
	if got["wmi_environment"] != envA || got["service_name"] != "api" || got["wmi_target"] != "" || got["__name__"] != "process_cpu" {
		t.Fatalf("stamped labels %v", got)
	}
	// The store's troubles become retryable or not for the sender.
	store.status = 500
	if w := send(public, "POST", path, tok, "application/proto", body); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("store down: %d", w.Code)
	}
	store.status = 400
	if w := send(public, "POST", path, tok, "application/proto", body); w.Code != 400 {
		t.Fatalf("store refused: %d", w.Code)
	}
	store.status = 200
	if w := send(public, "POST", path, tok, "application/proto", []byte{0xff, 0xff}); w.Code != 400 {
		t.Fatalf("garbage push: %d", w.Code)
	}
	// The older /ingest carries labels in its name.
	w := send(public, "POST", "/ingest?name="+`app.cpu{wmi_environment="`+envB+`",region="eu"}`+"&format=pprof&spyName=gospy", tok, "", []byte("pprof"))
	if w.Code != 200 {
		t.Fatalf("legacy ingest: %d %s", w.Code, w.Body)
	}
	q := string(store.body("/ingest?"))
	if !strings.Contains(q, "spyName=gospy") || !strings.Contains(q, "wmi_environment%3D"+envA) || strings.Contains(q, envB) {
		t.Fatalf("legacy query %s", q)
	}
}

func TestProfileTargetsStamp(t *testing.T) {
	m, db := testModule(t)
	_, _ = db.Exec(context.Background(), `INSERT INTO environments VALUES($1,'web-a')`, envA)
	private, public := mux(m)
	store := newFakeStore(t)
	store.use(m)
	m.CoreURL = func(context.Context) string { return "https://wmi.example.com/core/" }

	// Profile Targets are for administrators.
	in := map[string]any{"service": "billing", "url": "http://10.0.0.5:6060/app", "environmentId": envA, "enabled": true}
	if w := call(t, private, "POST", "/api/observe/profiles/targets", in, viewerUser, nil); w.Code != 403 {
		t.Fatalf("viewer created a target: %d", w.Code)
	}
	if w := call(t, private, "POST", "/api/observe/profiles/targets", map[string]any{"service": "x", "url": "ftp://h:1"}, adminUser, nil); w.Code != 400 {
		t.Fatalf("ftp target accepted: %d", w.Code)
	}
	w := call(t, private, "POST", "/api/observe/profiles/targets", in, adminUser, nil)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var pt ProfileTarget
	_ = json.Unmarshal(w.Body.Bytes(), &pt)

	gateway := issue(t, m, []string{"metrics", "logs", "profiles", signalPprof}, "", "addon:dep-g")
	profiler := issue(t, m, []string{"profiles"}, envA, "addon:dep-x")
	list := func(token, kind string) (int, []profileSD) {
		w := send(public, "GET", collector.TargetsPath+"?kind="+kind, token, "", nil)
		var out []profileSD
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if c, out := list(gateway, collector.TargetsCore); c != 200 || len(out) != 1 || out[0].Targets[0] != "wmi.example.com:443" ||
		out[0].Labels["__profile_path_prefix__"] != "/core"+collector.PprofPath {
		t.Fatalf("core target: %d %+v", c, out)
	}
	if c, out := list(gateway, collector.TargetsHTTP); c != 200 || len(out) != 1 || out[0].Targets[0] != "10.0.0.5:6060" ||
		out[0].Labels[profiles.TargetLabel] != pt.ID || out[0].Labels["__profile_path_prefix__"] != "/app" {
		t.Fatalf("http targets: %d %+v", c, out)
	}
	if _, out := list(gateway, collector.TargetsHTTPS); len(out) != 0 {
		t.Fatalf("https targets: %+v", out)
	}
	// A Profiler may not read the Gateway's lists, nor the Gateway a Server's.
	if c, _ := list(profiler, collector.TargetsCore); c != 403 {
		t.Fatalf("profiler read Core's target: %d", c)
	}
	if c, _ := list(gateway, collector.TargetsContainers); c != 403 {
		t.Fatalf("gateway read containers: %d", c)
	}
	if c, _ := list(gateway, "other"); c != 400 {
		t.Fatalf("unknown kind: %d", c)
	}
	m.Containers = func(_ context.Context, env string) ([]map[string]any, error) {
		if env != envA {
			t.Fatalf("containers of %s", env)
		}
		return []map[string]any{
			{"Id": "0123456789abcdef", "State": "running", "Names": []any{"/api-1"}, "Labels": map[string]any{"com.docker.compose.service": "api",
				profileScrapeLabel: "true", profilePortLabel: "6060"}, "NetworkSettings": map[string]any{"Networks": map[string]any{"b": map[string]any{"IPAddress": "172.18.0.3"}}}},
			{"Id": "fedcba9876543210", "State": "exited", "Names": []any{"/old"}},
		}, nil
	}
	if c, out := list(profiler, collector.TargetsContainers); c != 200 || len(out) != 1 || out[0].Labels["__container_id__"] != "0123456789abcdef" || out[0].Labels["service_name"] != "api" {
		t.Fatalf("containers: %d %+v", c, out)
	}
	if _, out := list(profiler, collector.TargetsScrape); len(out) != 1 || out[0].Targets[0] != "172.18.0.3:6060" {
		t.Fatalf("scrape: %+v", out)
	}

	// The Gateway's scrapes name their target, which Core turns into its Server.
	const path = "/push.v1.PusherService/Push"
	if w := send(public, "POST", path, gateway, "application/proto", pushOf([][2]string{{"service_name", "spoofed"}, {profiles.TargetLabel, pt.ID}})); w.Code != 200 {
		t.Fatalf("gateway push: %d %s", w.Code, w.Body)
	}
	if got := labelsOf(t, store.body(path)); got["wmi_environment"] != envA || got["service_name"] != "billing" {
		t.Fatalf("gateway labels %v", got)
	}
	// A Profiler's token is bound to its Server: wmi_target means nothing.
	if w := send(public, "POST", path, profiler, "application/proto", pushOf([][2]string{{"service_name", "api"}, {profiles.TargetLabel, pt.ID}})); w.Code != 200 {
		t.Fatalf("profiler push: %d", w.Code)
	}
	if got := labelsOf(t, store.body(path)); got["wmi_environment"] != envA || got["service_name"] != "api" {
		t.Fatalf("profiler labels %v", got)
	}

	// Editing needs the current version.
	in["version"] = pt.Version + 5
	if w := call(t, private, "PUT", "/api/observe/profiles/targets/"+pt.ID, in, adminUser, nil); w.Code != 409 {
		t.Fatalf("stale edit: %d", w.Code)
	}
	if w := call(t, private, "DELETE", "/api/observe/profiles/targets/"+pt.ID, nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	if _, out := list(gateway, collector.TargetsHTTP); len(out) != 0 {
		t.Fatalf("deleted target still listed: %+v", out)
	}
}

func TestCorePprof(t *testing.T) {
	m, _ := testModule(t)
	_, public := mux(m)
	gateway := issue(t, m, []string{"profiles", signalPprof}, "", "addon:dep-g")
	sdk := issue(t, m, []string{"profiles"}, "", "")
	if w := send(public, "GET", collector.PprofPath+"/debug/pprof/heap", sdk, "", nil); w.Code != 403 {
		t.Fatalf("a profiles token read Core's heap: %d", w.Code)
	}
	if w := send(public, "GET", collector.PprofPath+"/debug/pprof/heap", "", "", nil); w.Code != 401 {
		t.Fatalf("no token: %d", w.Code)
	}
	if w := send(public, "GET", collector.PprofPath+"/debug/pprof/cmdline", gateway, "", nil); w.Code != 404 {
		t.Fatalf("cmdline served: %d", w.Code)
	}
	if w := send(public, "GET", collector.PprofPath+"/debug/pprof/goroutine", gateway, "", nil); w.Code != 200 || w.Body.Len() == 0 {
		t.Fatalf("goroutine: %d", w.Code)
	}
	if w := send(public, "GET", collector.PprofPath+"/debug/pprof/profile?seconds=1", gateway, "", nil); w.Code != 200 || w.Body.Len() == 0 {
		t.Fatalf("cpu: %d", w.Code)
	}
}

func TestProfileQueryScope(t *testing.T) {
	m, db := testModule(t)
	_, _ = db.Exec(context.Background(), `INSERT INTO environments VALUES($1,'web-a'),($2,'db-b')`, envA, envB)
	private, _ := mux(m)
	q := map[string]any{"profileType": "process_cpu:cpu:nanoseconds:cpu:nanoseconds", "selector": `{service_name="api"}`, "from": "now-1h", "to": "now"}
	// Without the add-on, people are told to install it.
	if w := call(t, private, "POST", "/api/observe/profiles/flamegraph", q, adminUser, nil); w.Code != 404 || !strings.Contains(w.Body.String(), "Pyroscope") {
		t.Fatalf("no store: %d %s", w.Code, w.Body)
	}
	store := newFakeStore(t)
	store.use(m)
	selector := func(u platform.User, reach platform.Reach) string {
		w := call(t, private, "POST", "/api/observe/profiles/flamegraph", q, u, reach)
		if w.Code != 200 {
			t.Fatalf("flamegraph: %d %s", w.Code, w.Body)
		}
		var fg struct {
			Nodes []struct{ Label string }
			Total float64
		}
		_ = json.Unmarshal(w.Body.Bytes(), &fg)
		if fg.Total != 5 || len(fg.Nodes) != 2 {
			t.Fatalf("flame graph %s", w.Body)
		}
		var sent struct{ LabelSelector string }
		_ = json.Unmarshal(store.body("/querier.v1.QuerierService/SelectMergeStacktraces"), &sent)
		return sent.LabelSelector
	}
	if s := selector(adminUser, nil); s != `{service_name="api"}` {
		t.Fatalf("admin selector %s", s)
	}
	s := selector(viewerUser, onlyA)
	if !strings.Contains(s, `wmi_environment=~"`+envA+`"`) || strings.Contains(s, envB) {
		t.Fatalf("viewer selector %s", s)
	}
	// A spoofed matcher can't widen the scope.
	q["selector"] = `{wmi_environment="` + envB + `"}`
	if s := selector(viewerUser, onlyA); !strings.Contains(s, `wmi_environment=~"`+envA+`"`) {
		t.Fatalf("spoofed selector %s", s)
	}
	if w := call(t, private, "POST", "/api/observe/profiles/flamegraph", map[string]any{"profileType": "x", "selector": "{a=~\"(\"}"}, adminUser, nil); w.Code != 400 {
		t.Fatalf("bad selector: %d", w.Code)
	}
}
