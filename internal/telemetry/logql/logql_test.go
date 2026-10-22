package logql

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

type memStore []model.LogLine

func (m memStore) Logs(_ context.Context, r Request) (Page, error) {
	var out []model.LogLine
	for _, l := range m {
		if l.T < r.From || l.T > r.To || !promql.MatchLabels(r.Matchers, l.Labels) {
			continue
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if r.Forward {
			return out[i].T < out[j].T
		}
		return out[i].T > out[j].T
	})
	start := 0
	if r.Cursor != "" {
		start, _ = strconv.Atoi(r.Cursor)
	}
	out = out[start:]
	page := Page{Scanned: int64(len(out))}
	if r.Limit > 0 && len(out) > r.Limit {
		out = out[:r.Limit]
		page.Cursor = strconv.Itoa(start + r.Limit)
	}
	page.Lines = out
	for i := range out {
		page.After = append(page.After, strconv.Itoa(start+i+1))
	}
	return page, nil
}

func lines() memStore {
	var m memStore
	for i := 0; i < 120; i++ {
		app := "api"
		if i%3 == 0 {
			app = "web"
		}
		level := "info"
		if i%10 == 0 {
			level = "error"
		}
		body := `level=` + level + ` msg="request done" status=` + strconv.Itoa(200+i%2*300) + ` duration=` + strconv.Itoa(i) + `ms`
		if app == "web" {
			body = `{"level":"` + level + `","path":"/x/` + strconv.Itoa(i) + `","bytes":` + strconv.Itoa(i*10) + `}`
		}
		m = append(m, model.LogLine{T: int64(i) * int64(5*time.Second), Body: body,
			Labels: model.FromMap(map[string]string{"app": app, model.Environment: map[bool]string{true: "e1", false: "e2"}[i%2 == 0]})})
	}
	return m
}

func TestLogQueries(t *testing.T) {
	en := &Engine{}
	for q, want := range map[string]int{
		`{app="api"}`:                                                                80,
		`{app="api"} |= "status=500"`:                                                40,
		`{app="api"} != "status=500"`:                                                40,
		`{app="api"} |~ "status=5\\d\\d"`:                                            40,
		`{app="api"} | logfmt | status >= 500`:                                       40,
		`{app="api"} | logfmt | duration > 100ms`:                                    13,
		`{app="api"} | logfmt | level="error"`:                                       8,
		`{app="web"} | json | bytes > 1000`:                                          6,
		`{app="web"} | json | level="error" or bytes < 10`:                           4,
		`{app=~"api|web"} |= "error" or "500"`:                                       52,
		`{app="api"} | regexp "status=(?P<code>\\d+)" | code="200"`:                  40,
		`{app="api"} | pattern "level=<lvl> msg=<_> status=<code> <_>" | code="500"`: 40,
	} {
		pq, err := Parse(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		res, err := en.SelectLogs(context.Background(), lines(), pq.Log, 0, int64(time.Hour), 1000, false, "")
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if len(res.Lines) != want {
			t.Errorf("%s: %d lines, want %d", q, len(res.Lines), want)
		}
	}
}

func TestFormattingAndMatches(t *testing.T) {
	pq, err := Parse(`{app="api"} |= "status=500" | logfmt | line_format "{{.level | ToUpper}} {{.status}}" | label_format code=status | drop duration`)
	if err != nil {
		t.Fatal(err)
	}
	res, _ := (&Engine{}).SelectLogs(context.Background(), lines(), pq.Log, 0, int64(time.Hour), 1, false, "")
	if len(res.Lines) != 1 {
		t.Fatal("no line")
	}
	l := res.Lines[0]
	if !strings.HasSuffix(l.Body, " 500") || l.Labels.Get("code") != "500" || l.Labels.Has("duration") || l.Labels.Has("status") {
		t.Fatalf("got %+v", l)
	}
	pq, _ = Parse(`{app="api"} |= "request"`)
	res, _ = (&Engine{}).SelectLogs(context.Background(), lines(), pq.Log, 0, int64(time.Hour), 1, false, "")
	m := res.Lines[0].Matches
	if len(m) != 1 || res.Lines[0].Body[m[0].Start:m[0].End] != "request" {
		t.Fatalf("matches %+v", m)
	}
}

func TestReservedLabelsSurvive(t *testing.T) {
	pq, _ := Parse(`{app="web"} | json | keep level`)
	res, _ := (&Engine{}).SelectLogs(context.Background(), lines(), pq.Log, 0, int64(time.Hour), 5, false, "")
	for _, l := range res.Lines {
		if !l.Labels.Has(model.Environment) {
			t.Fatalf("keep dropped the scope label: %v", l.Labels)
		}
	}
	// A JSON field named like a reserved label is not extracted.
	m := memStore{{T: 1, Body: `{"wmi_environment":"e9"}`, Labels: model.FromMap(map[string]string{"app": "x", model.Environment: "e1"})}}
	pq, _ = Parse(`{app="x"} | json`)
	res, _ = (&Engine{}).SelectLogs(context.Background(), m, pq.Log, 0, 10, 5, false, "")
	if got := res.Lines[0].Labels.Get(model.Environment); got != "e1" {
		t.Fatalf("payload overwrote scope label: %s", got)
	}
}

func TestMetricQueries(t *testing.T) {
	en := &Engine{}
	at := int64(10 * time.Minute / time.Millisecond)
	for q, want := range map[string]float64{
		`count_over_time({app="api"}[10m])`:                                          0, // grouped per stream; checked below
		`sum(count_over_time({app="api"}[10m]))`:                                     80,
		`sum(count_over_time({app=~".+"} |= "status=500" [10m]))`:                    40,
		`sum by (app) (rate({app="web"}[10m]))`:                                      39.0 / 600,
		`max(max_over_time({app="api"} | logfmt | unwrap duration(duration) [10m]))`: 0.119,
		`sum(sum_over_time({app="web"} | json | unwrap bytes [10m])) / 10`:           float64(sum3(0, 117)*10) / 10,
		`quantile_over_time(0.5, {app="web"} | json | unwrap bytes [10m]) by (app)`:  600,
	} {
		pq, err := Parse(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		res, err := en.EvalMetric(context.Background(), lines(), pq, at, at, 0)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if want == 0 {
			if len(res.Series) != 2 {
				t.Errorf("%s: %d series, want one per stream (2)", q, len(res.Series))
			}
			continue
		}
		if len(res.Series) != 1 {
			t.Fatalf("%s: %d series: %+v", q, len(res.Series), res.Series)
		}
		if got := res.Series[0].Samples[0].V; got < want-1e-6 || got > want+1e-6 {
			t.Errorf("%s = %v, want %v", q, got, want)
		}
		if strings.HasPrefix(res.Series[0].Labels.Get(model.MetricName), "__logql") {
			t.Errorf("%s leaked a placeholder name", q)
		}
	}
}

func sum3(from, to int) int {
	n := 0
	for i := from; i <= to; i += 3 {
		n += i
	}
	return n
}

func TestRestrict(t *testing.T) {
	pq, _ := Parse(`sum(count_over_time({app=~".+"}[10m]))`)
	Restrict(pq, promql.Scope{Environments: []string{"e1"}}.Matchers())
	res, err := (&Engine{}).EvalMetric(context.Background(), lines(), pq, 600000, 600000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Series[0].Samples[0].V != 59 {
		t.Fatalf("scoped count %v, want 59", res.Series[0].Samples[0].V)
	}
}

func TestParseErrors(t *testing.T) {
	for q, want := range map[string]string{
		`{}`:                         "at least one matcher",
		`{a=~".*"}`:                  "at least one matcher",
		`sum_over_time({a="b"}[5m])`: "unwrap",
		`count_over_time({a="b"} | unwrap x [5m])`:   "does not use",
		`{a="b"} | line_format "{{ env \"HOME\" }}"`: "unsupported template",
		`{a="b"} | nope`: "expected a comparison",
		`rate({a="b"})`:  "range",
		`foo`:            "stream selector",
	} {
		_, err := Parse(q)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", q, err, want)
		}
	}
}

func TestPagingAndCursor(t *testing.T) {
	pq, _ := Parse(`{app="api"}`)
	en := &Engine{}
	res, err := en.SelectLogs(context.Background(), lines(), pq.Log, 0, int64(time.Hour), 10, false, "")
	if err != nil || len(res.Lines) != 10 || res.Cursor == "" {
		t.Fatalf("first page %d %q %v", len(res.Lines), res.Cursor, err)
	}
}
