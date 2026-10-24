package ingest

import (
	"math"
	"testing"

	"wemanageit/internal/telemetry/model"
)

// The example from the Prometheus exposition format documentation.
const promDocExample = `# HELP http_requests_total The total number of HTTP requests.
# TYPE http_requests_total counter
http_requests_total{method="post",code="200"} 1027 1395066363000
http_requests_total{method="post",code="400"}    3 1395066363000

# Escaping in label values:
msdos_file_access_time_seconds{path="C:\\DIR\\FILE.TXT",error="Cannot find file:\n\"FILE.TXT\""} 1.458255915e9

# Minimalistic line:
metric_without_timestamp_and_labels 12.47

# A weird metric from before the epoch:
something_weird{problem="division by zero"} +Inf -3982045

# A histogram, which has a pretty complex representation in the text format:
# HELP http_request_duration_seconds A histogram of the request duration.
# TYPE http_request_duration_seconds histogram
http_request_duration_seconds_bucket{le="0.05"} 24054
http_request_duration_seconds_bucket{le="0.1"} 33444
http_request_duration_seconds_bucket{le="0.2"} 100392
http_request_duration_seconds_bucket{le="0.5"} 129389
http_request_duration_seconds_bucket{le="1"} 133988
http_request_duration_seconds_bucket{le="+Inf"} 144320
http_request_duration_seconds_sum 53423
http_request_duration_seconds_count 144320

# Finally a summary, which has a complex representation, too:
# HELP rpc_duration_seconds A summary of the RPC duration in seconds.
# TYPE rpc_duration_seconds summary
rpc_duration_seconds{quantile="0.01"} 3102
rpc_duration_seconds{quantile="0.05"} 3272
rpc_duration_seconds{quantile="0.5"} 4773
rpc_duration_seconds{quantile="0.9"} 9001
rpc_duration_seconds{quantile="0.99"} 76656
rpc_duration_seconds_sum 1.7560473e+07
rpc_duration_seconds_count 2693
`

func sampleOf(t *testing.T, b Batch, key string) model.Sample {
	t.Helper()
	s, ok := seriesByString(b)[key]
	if !ok {
		t.Fatalf("series %s missing", key)
	}
	return s.Samples[0]
}

func TestParsePrometheusDocExample(t *testing.T) {
	const now = int64(1700000000000)
	b, err := ParseExposition("text/plain; version=0.0.4; charset=utf-8", []byte(promDocExample), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Series) != 20 {
		t.Fatalf("%d series", len(b.Series))
	}
	if s := sampleOf(t, b, `http_requests_total{code="200", method="post"}`); s != (model.Sample{T: 1395066363000, V: 1027}) {
		t.Fatal(s)
	}
	if s := sampleOf(t, b, `metric_without_timestamp_and_labels{}`); s != (model.Sample{T: now, V: 12.47}) {
		t.Fatal(s)
	}
	if s := sampleOf(t, b, `something_weird{problem="division by zero"}`); s.T != -3982045 || !math.IsInf(s.V, 1) {
		t.Fatal(s)
	}
	var msdos model.Series
	for _, s := range b.Series {
		if s.Labels.Get(model.MetricName) == "msdos_file_access_time_seconds" {
			msdos = s
		}
	}
	if msdos.Labels.Get("path") != `C:\DIR\FILE.TXT` || msdos.Labels.Get("error") != "Cannot find file:\n\"FILE.TXT\"" {
		t.Fatalf("escaping: %q", msdos.Labels)
	}
	if s := sampleOf(t, b, `http_request_duration_seconds_bucket{le="+Inf"}`); s.V != 144320 {
		t.Fatal(s)
	}
	if s := sampleOf(t, b, `rpc_duration_seconds_sum{}`); s.V != 1.7560473e+07 {
		t.Fatal(s)
	}
	want := map[string]Metadata{
		"http_requests_total":           {Metric: "http_requests_total", Type: "counter", Help: "The total number of HTTP requests."},
		"http_request_duration_seconds": {Metric: "http_request_duration_seconds", Type: "histogram", Help: "A histogram of the request duration."},
		"rpc_duration_seconds":          {Metric: "rpc_duration_seconds", Type: "summary", Help: "A summary of the RPC duration in seconds."},
	}
	if len(b.Metadata) != len(want) {
		t.Fatalf("metadata %+v", b.Metadata)
	}
	for _, m := range b.Metadata {
		if want[m.Metric] != m {
			t.Errorf("metadata %+v", m)
		}
	}
}

// An OpenMetrics exposition with exemplars, units and _created series.
const openMetricsExample = `# TYPE foo histogram
foo_bucket{le="0.01"} 0
foo_bucket{le="0.1"} 8 # {} 0.054
foo_bucket{le="1"} 11 # {trace_id="KOO5S4vxi0o"} 0.67
foo_bucket{le="10"} 17 # {trace_id="oHg5SJYRHA0"} 9.8 1520879607.789
foo_bucket{le="+Inf"} 17
foo_count 17
foo_sum 324789.3
foo_created 1520430000.123
# TYPE acme_http_router_request_seconds summary
# UNIT acme_http_router_request_seconds seconds
# HELP acme_http_router_request_seconds Latency though all of ACME's HTTP request router.
acme_http_router_request_seconds_sum{path="/api/v1",method="GET"} 9036.32
acme_http_router_request_seconds_count{path="/api/v1",method="GET"} 807283.0
acme_http_router_request_seconds_created{path="/api/v1",method="GET"} 1605281325.0
# TYPE go_goroutines gauge
go_goroutines 69
# TYPE process_cpu_seconds counter
# UNIT process_cpu_seconds seconds
process_cpu_seconds_total 4.20072246e+06 1520879607.789
# TYPE build info
build_info{version="1.2",quote="say \"hi\""} 1
# TYPE mystery unknown
mystery NaN
# EOF
ignored_after_eof 1
`

func TestParseOpenMetrics(t *testing.T) {
	const now = int64(1700000000000)
	b, err := ParseExposition("application/openmetrics-text; version=1.0.0; charset=utf-8", []byte(openMetricsExample), now)
	if err != nil {
		t.Fatal(err)
	}
	byName := seriesByString(b)
	for k := range byName {
		switch k {
		case `foo_created{}`, `acme_http_router_request_seconds_created{method="GET", path="/api/v1"}`, `ignored_after_eof{}`:
			t.Fatalf("%s should be ignored", k)
		}
	}
	if len(b.Series) != 13 {
		t.Fatalf("%d series", len(b.Series))
	}
	if s := sampleOf(t, b, `process_cpu_seconds_total{}`); s.T != 1520879607789 || s.V != 4.20072246e+06 {
		t.Fatal(s)
	}
	if s := sampleOf(t, b, `mystery{}`); !math.IsNaN(s.V) {
		t.Fatal(s)
	}
	if v := byName[`build_info{quote="say \"hi\"", version="1.2"}`]; len(v.Samples) != 1 {
		t.Fatalf("build_info missing")
	}
	exs := map[string][]model.Exemplar{}
	for i, s := range b.Series {
		if e := b.Exemplars[i]; e != nil {
			exs[s.Labels.Get("le")] = e
		}
	}
	if len(exs) != 3 {
		t.Fatalf("exemplars %+v", exs)
	}
	if e := exs["0.1"][0]; len(e.Labels) != 0 || e.V != 0.054 || e.T != now {
		t.Fatalf("%+v", e)
	}
	if e := exs["10"][0]; e.Labels.Get("trace_id") != "oHg5SJYRHA0" || e.V != 9.8 || e.T != 1520879607789 {
		t.Fatalf("%+v", e)
	}
	md := map[string]Metadata{}
	for _, m := range b.Metadata {
		md[m.Metric] = m
	}
	if m := md["acme_http_router_request_seconds"]; m.Unit != "seconds" || m.Type != "summary" || m.Help != "Latency though all of ACME's HTTP request router." {
		t.Fatalf("%+v", m)
	}
	if md["process_cpu_seconds"].Type != "counter" || md["mystery"].Type != "unknown" || md["build"].Type != "info" {
		t.Fatalf("%+v", md)
	}
}

func TestParseExpositionEdgeCases(t *testing.T) {
	good := []struct {
		name, ct, body, key string
		v                   float64
	}{
		{"untyped", "", "# TYPE x untyped\nx 1\n", `x{}`, 1},
		{"spaces and tabs", "", "  x{ a = \"1\" , }\t 2 \r\n", `x{a="1"}`, 2},
		{"quoted utf8 name", "", "{\"my.metric\", \"a.b\"=\"c\"} 3\n", `my.metric{a.b="c"}`, 3},
		{"negative inf", "", "x -Inf\n", `x{}`, math.Inf(-1)},
		{"unknown escape kept", "", `x{a="\t"} 1`, `x{a="\\t"}`, 1},
		{"no trailing newline", "", "x 5", `x{}`, 5},
		{"colon in name", "", "job:rate5m 7\n", `job:rate5m{}`, 7},
		{"empty label value dropped", "", `x{a=""} 1`, `x{}`, 1},
		{"other comment", "", "# just a comment\nx 1\n", `x{}`, 1},
		{"openmetrics without EOF", ContentTypeOpenMetrics, "x 1\n", `x{}`, 1},
	}
	for _, c := range good {
		b, err := ParseExposition(c.ct, []byte(c.body), 1)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		s, ok := seriesByString(b)[c.key]
		if !ok || s.Samples[0].V != c.v {
			t.Errorf("%s: got %+v", c.name, b.Series)
		}
	}
	bad := []struct{ name, ct, body string }{
		{"no value", "", "x\n"},
		{"too many fields", "", "x 1 2 3\n"},
		{"bad value", "", "x one\n"},
		{"bad timestamp", "", "x 1 1.5\n"},
		{"unterminated labels", "", `x{a="1" 1`},
		{"unterminated value", "", `x{a="1} 1`},
		{"missing equals", "", `x{a "1"} 1`},
		{"unquoted value", "", `x{a=1} 1`},
		{"duplicate label", "", `x{a="1",a="2"} 1`},
		{"bad label name", "", `x{1a="1"} 1`},
		{"bad type", "", "# TYPE x bogus\n"},
		{"exemplar in text format", "", "x 1 # {a=\"b\"} 1\n"},
		{"bad exemplar", ContentTypeOpenMetrics, "x 1 # a 1\n"},
		{"bad metric name", "", "1x 1\n"},
		{"two names", "", `x{"y"} 1`},
		{"om bad ts", ContentTypeOpenMetrics, "x 1 abc\n"},
	}
	for _, c := range bad {
		if _, err := ParseExposition(c.ct, []byte(c.body), 1); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func FuzzParseExposition(f *testing.F) {
	f.Add([]byte(promDocExample))
	f.Add([]byte(openMetricsExample))
	f.Add([]byte(`x{a="\\\"\n"} 1 2`))
	f.Add([]byte(`{"a"} 1 # {"b"="c"} 2 3`))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = ParseExposition("", b, 0)
		_, _ = ParseExposition(ContentTypeOpenMetrics, b, 0)
	})
}
