package traceql

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

// A trace: web GET / (root, server) -> api query (client, error) -> db select
// (200ms), and web -> cache get (sibling of api query).
func sample() []model.Span {
	ms := int64(time.Millisecond)
	return []model.Span{
		{TraceID: "t1", SpanID: "a", Service: "web", Name: "GET /", Kind: 2, Start: 0, Duration: 400 * ms, Status: 1,
			Attrs: map[string]string{"http.route": "/", "http.status_code": "200"}, Resource: map[string]string{"compose_project": "shop"},
			Labels: model.Labels{{Name: model.Environment, Value: "e1"}}},
		{TraceID: "t1", SpanID: "b", ParentSpanID: "a", Service: "api", Name: "query", Kind: 3, Start: 10 * ms, Duration: 300 * ms, Status: 2,
			Attrs: map[string]string{"retries": "3"}},
		{TraceID: "t1", SpanID: "c", ParentSpanID: "b", Service: "db", Name: "select", Kind: 3, Start: 20 * ms, Duration: 200 * ms,
			Attrs: map[string]string{"db.system": "postgresql", "rows": "12"}},
		{TraceID: "t1", SpanID: "d", ParentSpanID: "a", Service: "cache", Name: "get", Kind: 3, Start: 15 * ms, Duration: 2 * ms,
			Attrs: map[string]string{"cache.hit": "true"}},
	}
}

func ids(sp []model.Span) string {
	var out []string
	for _, s := range sp {
		out = append(out, s.SpanID)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestMatch(t *testing.T) {
	for q, want := range map[string]string{
		`{ }`:                               "a,b,c,d",
		`{ resource.service.name = "api" }`: "b",
		`{ .service.name = "db" }`:          "c",
		`{ name = "select" && duration > 100ms }`:  "c",
		`{ duration >= 300ms }`:                    "a,b",
		`{ status = error }`:                       "b",
		`{ status != error && kind = client }`:     "c,d",
		`{ span.http.status_code >= 200 }`:         "a",
		`{ .rows > 10 && .db.system =~ "post.*" }`: "c",
		`{ .db.system !~ "post.*" }`:               "",
		`{ name = "get" || name = "select" }`:      "c,d",
		`{ !(name = "get") && kind = client }`:     "b,c",
		`{ .cache.hit }`:                           "d",
		`{ .cache.hit = false }`:                   "",
		`{ span.retries = nil }`:                   "a,c,d",
		`{ resource.compose_project = "shop" }`:    "a",
		`{ resource.wmi_environment = "e1" }`:      "a",
		`{ traceDuration > 300ms && rootServiceName = "web" && rootName = "GET /" }`: "a,b,c,d",
		`{ name = "GET /" } >> { name = "select" }`:                                  "c",
		`{ name = "GET /" } > { name = "select" }`:                                   "",
		`{ name = "query" } > { name = "select" }`:                                   "c",
		`{ name = "select" } << { kind = server }`:                                   "a",
		`{ name = "select" } < { }`:                                                  "b",
		`{ name = "query" } ~ { }`:                                                   "d",
		`{ name = "query" } && { name = "get" }`:                                     "b,d",
		`{ name = "query" } && { name = "nope" }`:                                    "",
		`{ name = "nope" } || { name = "get" }`:                                      "d",
		`({ name = "nope" } || { name = "get" }) && { status = error }`:              "b,d",
		`{ kind = client } | count() > 2`:                                            "b,c,d",
		`{ kind = client } | count() > 3`:                                            "",
		`{ kind = client } | avg(duration) > 100ms`:                                  "b,c,d",
		`{ kind = client } | max(duration) < 100ms`:                                  "",
		`{ } | by(resource.service.name) | count() > 1`:                              "",
		`{ } | by(kind) | count() > 2`:                                               "b,c,d",
		`{ } | by(kind) | count() = 1`:                                               "a",
		`{ } | sum(.rows) = 12`:                                                      "a,b,c,d",
		`{ } | { duration < 10ms }`:                                                  "d",
		`{ kind = client } | by(status) | min(duration) >= 2ms | count() >= 2`:       "c,d",
	} {
		pq, err := Parse(q)
		if err != nil {
			t.Errorf("%s: %v", q, err)
			continue
		}
		if got := ids(pq.Match(sample())); got != want {
			t.Errorf("%s: got %q, want %q", q, got, want)
		}
		// The printed form reads back to the same query.
		again, err := Parse(pq.String())
		if err != nil || again.String() != pq.String() || ids(again.Match(sample())) != want {
			t.Errorf("%s printed as %s: %v", q, pq.String(), err)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for q, want := range map[string]string{
		`name = "x"`:           "expected {",
		`{ name = "x"`:         "expected }",
		`{ foo = "x" }`:        "unknown attribute",
		`{ duration > "x" }`:   "duration",
		`{ status = 2 }`:       "status compares",
		`{ name =~ "(" }`:      "invalid regular expression",
		`{ } | select(name)`:   "not supported",
		`{ } | count()`:        "needs a comparison",
		`{ } | rate()`:         "not supported",
		`{ a } !>> { }`:        "unknown attribute",
		`{ .a = 1 } !>> { }`:   "not supported",
		`{ event.name = "x" }`: "not supported",
		`{ } | nope`:           "pipeline stage",
		`{ .a = }`:             "expected a value",
	} {
		_, err := Parse(q)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", q, err, want)
		}
		var pe *Error
		if err != nil && !errors.As(err, &pe) {
			t.Errorf("%s: error has no position", q)
		}
	}
}

func TestHint(t *testing.T) {
	cases := []struct {
		q     string
		check func(Hint) bool
	}{
		{`{ resource.service.name = "web" && duration >= 500ms }`, func(h Hint) bool { return h.Service == "web" && h.MinDuration == 500*time.Millisecond && h.Exact }},
		{`{ resource.service.name = "web" && duration > 500ms }`, func(h Hint) bool { return h.Service == "web" && h.MinDuration == 500*time.Millisecond && !h.Exact }},
		{`{ resource.wmi_environment = "e1" && resource.compose_project = "shop" && span.http.route = "/" && status = error }`,
			func(h Hint) bool {
				return h.Environment == "e1" && h.Resource["compose_project"] == "shop" && h.Attrs["http.route"] == "/" && h.ErrorsOnly && h.Exact
			}},
		{`{ name = "a" || name = "b" }`, func(h Hint) bool { return h.Name == "" && !h.Exact }},
		{`{ .x = "1" }`, func(h Hint) bool { return len(h.Attrs) == 0 && !h.Exact }},
		{`{ }`, func(h Hint) bool { return h.Exact }},
		{`{ } | count() > 1`, func(h Hint) bool { return !h.Exact }},
		{`{ name = "a" } >> { resource.service.name = "db" && status = error }`, func(h Hint) bool { return h.Service == "db" && h.ErrorsOnly && !h.Exact }},
		{`{ name = "a" } || { name = "b" }`, func(h Hint) bool { return h.Name == "" && !h.Exact }},
	}
	for _, c := range cases {
		pq, err := Parse(c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.q, err)
		}
		if h := pq.Hint(); !c.check(h) {
			t.Errorf("%s: hint %+v", c.q, h)
		}
	}
}

// TestMatchBudget checks that evaluating a structural query over the most
// spans one query may read stays quick.
func TestMatchBudget(t *testing.T) {
	var spans []model.Span
	for i := 0; i < 20000; i++ {
		p := ""
		if i > 0 {
			p = fmt.Sprint((i - 1) / 4)
		}
		spans = append(spans, model.Span{SpanID: fmt.Sprint(i), ParentSpanID: p, Name: fmt.Sprint("op", i%7), Duration: int64(i)})
	}
	q, _ := Parse(`{ name = "op1" } >> { name = "op3" && duration > 1us } | by(name) | count() > 10`)
	start := time.Now()
	for k := 0; k < 10; k++ {
		if len(q.Match(spans)) == 0 {
			t.Fatal("no match")
		}
	}
	per := time.Since(start) / 10
	t.Logf("20000-span trace: %v per match", per)
	if per > 500*time.Millisecond && !raceEnabled {
		t.Errorf("match took %v, budget 500ms", per)
	}
}
