package pyroscope

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/profiles"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
)

func graph(t *testing.T, s string) wireGraph {
	t.Helper()
	var g wireGraph
	if err := json.Unmarshal([]byte(s), &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func labels(ns []Node) string {
	var b strings.Builder
	for _, n := range ns {
		b.WriteString(strings.Repeat(" ", n.Level) + n.Label + "\n")
	}
	return b.String()
}

func TestDecodeLevels(t *testing.T) {
	// total(10) → A(6, self 1) → C(5), and B(4). Offsets are delta-encoded;
	// int64s arrive as strings, as Connect JSON writes them.
	g := graph(t, `{"names":["total","A","B","C","D"],"levels":[{"values":["0","10","0","0"]},{"values":[0,6,1,1,0,4,4,2]},{"values":[1,3,3,3,0,2,2,4]}],"total":"10"}`)
	ns, err := decodeLevels(g, 4)
	if err != nil {
		t.Fatal(err)
	}
	if got := labels(ns); got != "total\n A\n  C\n  D\n B\n" {
		t.Fatalf("%q", got)
	}
	if ns[1].Total != 6 || ns[1].Self != 1 || ns[4].Total != 4 {
		t.Fatalf("%+v", ns)
	}
	bad := graph(t, `{"names":["total"],"levels":[{"values":[0,1,1,5]}]}`)
	if _, err := decodeLevels(bad, 4); err == nil {
		t.Fatal("name out of range accepted")
	}
}

func TestDecodeDiff(t *testing.T) {
	// Baseline: A 6, B 4. Comparison: A 2, B 8 (B got slower).
	g := graph(t, `{"names":["total","A","B"],"levels":[{"values":[0,10,0,0,10,0,0]},{"values":[0,6,6,0,2,2,1,0,4,4,0,8,8,2]}],"leftTicks":"10","rightTicks":"10"}`)
	ns, err := decodeLevels(g, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got := labels(ns); got != "total\n A\n B\n" {
		t.Fatalf("%q", got)
	}
	if *ns[2].TotalRight != 8 || ns[2].Total != 4 || *ns[1].SelfRight != 2 {
		t.Fatalf("%+v", ns)
	}
}

// fake is a Pyroscope querier that records the requests.
func fake(t *testing.T, got map[string]map[string]any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/querier.v1.QuerierService/")
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		got[method] = body
		switch method {
		case "ProfileTypes":
			_, _ = io.WriteString(w, `{"profileTypes":[{"ID":"goroutines:goroutine:count:goroutine:count","name":"goroutines","sampleType":"goroutine","sampleUnit":"count"},{"ID":"process_cpu:cpu:nanoseconds:cpu:nanoseconds","name":"process_cpu","sampleType":"cpu","sampleUnit":"nanoseconds"}]}`)
		case "LabelNames":
			_, _ = io.WriteString(w, `{"names":["__name__","service_name","wmi_environment"]}`)
		case "SelectMergeStacktraces", "SelectMergeSpanProfile":
			_, _ = io.WriteString(w, `{"flamegraph":{"names":["total","main"],"levels":[{"values":[0,5,0,0]},{"values":[0,5,5,1]}],"total":"5","maxSelf":"5"}}`)
		case "SelectSeries":
			_, _ = io.WriteString(w, `{"series":[{"labels":[{"name":"service_name","value":"api"}],"points":[{"value":3,"timestamp":"1000"}]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func open(t *testing.T, url string) *Source {
	t.Helper()
	s, err := NewClient(sources.Config{Kind: "pyroscope", URL: url, AllowPrivate: true}, sources.Deps{HTTP: guard.Client})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestScopedQueries(t *testing.T) {
	got := map[string]map[string]any{}
	srv := fake(t, got)
	defer srv.Close()
	s := open(t, srv.URL).Scoped(profiles.Scope{Scope: promql.Scope{Environments: []string{"srv-1"}}})
	ctx := context.Background()
	now := time.Now()
	types, err := s.Types(ctx, now.Add(-time.Hour), now)
	if err != nil || len(types) != 2 || types[0].Label != "CPU" || types[1].Label != "Goroutines" || types[0].Unit != "nanoseconds" {
		t.Fatalf("%+v %v", types, err)
	}
	names, _ := s.LabelNames(ctx, `{service_name="api"}`, now.Add(-time.Hour), now)
	if strings.Join(names, ",") != "service_name,wmi_environment" {
		t.Fatal(names)
	}
	if ms := got["LabelNames"]["matchers"].([]any); ms[0] != `{service_name="api", wmi_environment=~"srv-1"}` {
		t.Fatal(ms)
	}
	fg, err := s.Flame(ctx, Range{Type: types[0].ID, Selector: `{service_name="api"}`, From: now.Add(-time.Hour), To: now})
	if err != nil || len(fg.Nodes) != 2 || fg.Total != 5 || fg.Unit != "nanoseconds" {
		t.Fatalf("%+v %v", fg, err)
	}
	if got["SelectMergeStacktraces"]["labelSelector"] != `{service_name="api", wmi_environment=~"srv-1"}` {
		t.Fatal(got["SelectMergeStacktraces"])
	}
	if _, err := s.Flame(ctx, Range{Type: types[0].ID, From: now.Add(-time.Hour), To: now, Spans: []string{"zz"}}); err == nil {
		t.Fatal("bad span ID accepted")
	}
	if _, err := s.Flame(ctx, Range{Type: types[0].ID, From: now.Add(-time.Hour), To: now, Spans: []string{"9a517183f26a089d"}}); err != nil {
		t.Fatal(err)
	}
	if got["SelectMergeSpanProfile"]["spanSelector"].([]any)[0] != "9a517183f26a089d" {
		t.Fatal(got["SelectMergeSpanProfile"])
	}
	if _, err := s.Flame(ctx, Range{Type: "cpu", From: now, To: now}); err == nil {
		t.Fatal("bad profile type accepted")
	}
	// A panel query gives the timeline and the flame graph frame.
	raw, _ := json.Marshal(map[string]any{"refId": "A", "profileTypeId": types[0].ID, "labelSelector": `{service_name="api"}`})
	frames, err := s.Query(ctx, sources.Request{Queries: []sources.Query{{RefID: "A", Raw: raw}}, From: now.Add(-time.Hour), To: now})
	if err != nil || len(frames) != 2 || frames[1].Meta.PreferredVisual != "flamegraph" || frames[1].Fields[3].Values[1] != "main" {
		t.Fatalf("%+v %v", frames, err)
	}
	if frames[0].Fields[1].Labels["service_name"] != "api" {
		t.Fatalf("%+v", frames[0])
	}
}

func TestNotPyroscope(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if err := open(t, srv.URL).Health(context.Background()); err == nil || !strings.Contains(err.Error(), "Pyroscope") {
		t.Fatal(err)
	}
}
