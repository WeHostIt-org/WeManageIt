package logql

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

func run(t *testing.T, m memStore, q string, limit int) []model.LogLine {
	t.Helper()
	pq, err := Parse(q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	res, err := (&Engine{}).SelectLogs(context.Background(), m, pq.Log, 0, int64(time.Hour), limit, true, "")
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return res.Lines
}

func TestExtractionParameters(t *testing.T) {
	m := memStore{{T: 1, Body: `{"req":{"path":"/a","tags":["x","y"]},"level":"warn","n":3}`, Labels: model.FromMap(map[string]string{"app": "x"})},
		{T: 2, Body: `level=info user="ann lee" took=5ms`, Labels: model.FromMap(map[string]string{"app": "y"})}}
	l := run(t, m, `{app="x"} | json path="req.path", tag="req.tags[1]", level`, 5)[0]
	if l.Labels.Get("path") != "/a" || l.Labels.Get("tag") != "y" || l.Labels.Get("level") != "warn" || l.Labels.Has("n") {
		t.Fatalf("json extraction %v", l.Labels)
	}
	l = run(t, m, `{app="y"} | logfmt who="user", took`, 5)[0]
	if l.Labels.Get("who") != "ann lee" || l.Labels.Get("took") != "5ms" || l.Labels.Has("level") {
		t.Fatalf("logfmt extraction %v", l.Labels)
	}
	if n := len(run(t, m, `{app="y"} | logfmt --strict took | took > 1ms`, 5)); n != 1 {
		t.Fatalf("logfmt flag then filter: %d", n)
	}
	// A label filter after an extractions list still works.
	if n := len(run(t, m, `{app="x"} | json level | level="warn"`, 5)); n != 1 {
		t.Fatalf("filter after extraction: %d", n)
	}
	for _, q := range []string{`{app="x"} | json a="x[", b`, `{app="x"} | json --strict`} {
		if _, err := Parse(q); err == nil {
			t.Errorf("%s parsed", q)
		}
	}
	// Round trip.
	q := `{app="x"} | json path="req.path", level`
	pq, _ := Parse(q)
	if pq.Log.String() != q {
		t.Errorf("round trip %q", pq.Log.String())
	}
}

func TestPatternLineFilters(t *testing.T) {
	m := lines()
	if n := len(run(t, m, `{app="api"} |> "level=<_> msg=<_> status=500 <_>"`, 1000)); n != 40 {
		t.Errorf("|> %d", n)
	}
	if n := len(run(t, m, `{app="api"} !> "<_> status=500 <_>"`, 1000)); n != 40 {
		t.Errorf("!> %d", n)
	}
	if n := len(run(t, m, `{app="api"} |> "<_>status=500<_>" or "<_>duration=118ms"`, 1000)); n != 41 {
		t.Errorf("|> or %d", n)
	}
}

func TestIPFilters(t *testing.T) {
	m := memStore{
		{T: 1, Body: `client=10.0.0.7 ok`, Labels: model.FromMap(map[string]string{"app": "x"})},
		{T: 2, Body: `client=192.168.1.20 ok`, Labels: model.FromMap(map[string]string{"app": "x"})},
		{T: 3, Body: `client=2001:db8::1 ok`, Labels: model.FromMap(map[string]string{"app": "x"})},
		{T: 4, Body: `version 1.2.3 no address`, Labels: model.FromMap(map[string]string{"app": "x"})},
	}
	for q, want := range map[string]int{
		`{app="x"} |= ip("10.0.0.0/8")`:                          1,
		`{app="x"} != ip("10.0.0.0/8")`:                          3,
		`{app="x"} |= ip("192.168.1.1-192.168.1.30")`:            1,
		`{app="x"} |= ip("2001:db8::/32")`:                       1,
		`{app="x"} |= ip("10.0.0.7") or ip("192.168.1.20")`:      2,
		`{app="x"} | logfmt | client=ip("192.168.0.0/16")`:       1,
		`{app="x"} | logfmt | client!=ip("192.168.0.0/16")`:      3,
		`{app="x"} | regexp "client=(?P<c>\\S+)" | c=ip("::/0")`: 1,
	} {
		if n := len(run(t, m, q, 10)); n != want {
			t.Errorf("%s: %d, want %d", q, n, want)
		}
	}
	for _, q := range []string{`{app="x"} |= ip("nope")`, `{app="x"} | logfmt | client>ip("1.2.3.4")`, `{app="x"} |= ip("1.2.3.4") or "x"`} {
		if _, err := Parse(q); err == nil {
			t.Errorf("%s parsed", q)
		}
	}
}

func TestTemplateFunctions(t *testing.T) {
	m := memStore{{T: int64(90 * time.Second), Body: `level=info user=ann path=/api/v1/items msg="hello world"`, Labels: model.FromMap(map[string]string{"app": "x"})}}
	for tpl, want := range map[string]string{
		`{{ .missing | default "none" }}`:                  "none",
		`{{ .user | title }}`:                              "Ann",
		`{{ .msg | title }}`:                               "Hello World",
		`{{ .path | replace "/" "." }}`:                    ".api.v1.items",
		`{{ .msg | trunc 5 }}`:                             "hello",
		`{{ .msg | trunc -5 }}`:                            "world",
		`{{ .path | trimPrefix "/api" }}`:                  "/v1/items",
		`{{ .user | alignRight 5 }}|`:                      "  ann|",
		`{{ .user | alignLeft 5 }}|`:                       "ann  |",
		`{{ regexReplaceAll "v(\\d)" .path "version$1" }}`: "/api/version1/items",
		`{{ printf "%s at %s" .user .path }}`:              "ann at /api/v1/items",
		`{{ __timestamp__ | unixEpoch }}`:                  "90",
		`{{ __timestamp__ | date "15:04:05" }}`:            "00:01:30",
		`{{ .level | ToUpper | trunc 2 }}`:                 "IN",
		`{{ .msg | substr 0 4 }}`:                          "hell",
	} {
		lines := run(t, m, `{app="x"} | logfmt | line_format "`+escapeQ(tpl)+`"`, 1)
		if len(lines) != 1 || lines[0].Body != want {
			t.Errorf("%s: got %q, want %q", tpl, lines[0].Body, want)
		}
	}
	for _, tpl := range []string{`{{ .a | nope }}`, `{{ env "HOME" }}`, `{{ .a | replace "x" }}`, `{{ (.a) }}`, `{{ .a.b }}`} {
		if _, err := compileTemplate(tpl); err == nil {
			t.Errorf("%s compiled", tpl)
		}
	}
}

func escapeQ(s string) string {
	out := []byte{}
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			out = append(out, '\\')
		}
		out = append(out, s[i])
	}
	return string(out)
}
