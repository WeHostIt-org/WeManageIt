package ingest

import (
	"bytes"
	"compress/gzip"
	"errors"
	"math"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/model"
)

// ---- fixture helpers: a tiny protobuf encoder on top of pbEnc ----

type pb = pbEnc

// kv writes a KeyValue with a string AnyValue.
func kv(e *pb, field int, k, v string) {
	e.msg(field, func(e *pb) {
		e.stringField(1, k)
		e.msg(2, func(e *pb) { e.stringField(1, v) })
	})
}

// kvInt writes a KeyValue with an int AnyValue.
func kvInt(e *pb, field int, k string, v int64) {
	e.msg(field, func(e *pb) {
		e.stringField(1, k)
		e.msg(2, func(e *pb) { e.varintField(3, uint64(v)) })
	})
}

func packedDoubles(vs ...float64) []byte {
	var e pb
	for _, v := range vs {
		e.b = append(e.b, 0, 0, 0, 0, 0, 0, 0, 0)
		bits := math.Float64bits(v)
		for i := 0; i < 8; i++ {
			e.b[len(e.b)-8+i] = byte(bits >> (8 * i))
		}
	}
	return e.b
}

func packedFixed(vs ...uint64) []byte {
	var e pb
	for _, v := range vs {
		for i := 0; i < 8; i++ {
			e.b = append(e.b, byte(v>>(8*i)))
		}
	}
	return e.b
}

func packedVarints(vs ...uint64) []byte {
	var e pb
	for _, v := range vs {
		e.uvarint(v)
	}
	return e.b
}

const t0 = uint64(1_700_000_000_000_000_000) // ns
const t0ms = int64(1_700_000_000_000)

var traceID = []byte{0x5b, 0x8e, 0xff, 0xf7, 0x98, 0x03, 0x81, 0x03, 0xd2, 0x69, 0xb6, 0x33, 0x81, 0x3f, 0xc6, 0x0c}
var spanID = []byte{0xee, 0xe1, 0x9b, 0x7e, 0xc3, 0xc1, 0xb1, 0x74}

// seriesByString indexes a batch's series by Labels.String().
func seriesByString(b Batch) map[string]model.Series {
	m := map[string]model.Series{}
	for _, s := range b.Series {
		m[s.Labels.String()] = s
	}
	return m
}

func mustValue(t *testing.T, b Batch, key string, want float64) {
	t.Helper()
	s, ok := seriesByString(b)[key]
	if !ok {
		var keys []string
		for k := range seriesByString(b) {
			keys = append(keys, k)
		}
		t.Fatalf("series %s missing; have:\n%s", key, strings.Join(keys, "\n"))
	}
	got := s.Samples[len(s.Samples)-1].V
	if got != want && !(math.IsNaN(got) && math.IsNaN(want)) {
		t.Fatalf("%s = %v, want %v", key, got, want)
	}
}

func metricsFixture() []byte {
	var req pb
	req.msg(1, func(e *pb) { // ResourceMetrics
		e.msg(1, func(e *pb) { // Resource
			kv(e, 1, "service.name", "api")
			kv(e, 1, "service.namespace", "shop")
			kv(e, 1, "service.instance.id", "pod-1")
			kv(e, 1, "host.name", "h1")
		})
		e.msg(2, func(e *pb) { // ScopeMetrics
			e.msg(1, func(e *pb) { e.stringField(1, "lib") }) // scope, ignored
			// Histogram, cumulative.
			e.msg(2, func(e *pb) {
				e.stringField(1, "http.server.request.duration")
				e.stringField(2, "Request duration")
				e.stringField(3, "s")
				e.msg(9, func(e *pb) {
					e.msg(1, func(e *pb) {
						kv(e, 9, "http.method", "GET")
						e.fixed64Field(2, t0-1e9)
						e.fixed64Field(3, t0)
						e.fixed64Field(4, 6)
						e.doubleField(5, 2.5)
						e.bytesField(6, packedFixed(3, 2, 1))
						e.bytesField(7, packedDoubles(0.1, 1))
						e.msg(8, func(e *pb) { // exemplar
							e.fixed64Field(2, t0)
							e.doubleField(3, 0.5)
							e.bytesField(4, spanID)
							e.bytesField(5, traceID)
						})
						e.varintField(99, 7) // unknown field
					})
					e.varintField(2, temporalityCumulative)
				})
			})
			// Monotonic cumulative sum with an int value.
			e.msg(2, func(e *pb) {
				e.stringField(1, "requests")
				e.stringField(3, "{request}")
				e.msg(7, func(e *pb) {
					e.msg(1, func(e *pb) {
						e.fixed64Field(3, t0)
						e.fixed64Field(6, 42) // as_int
						kv(e, 7, "wmi_environment", "evil")
					})
					e.varintField(2, temporalityCumulative)
					e.varintField(3, 1)
				})
			})
			// Gauge in bytes.
			e.msg(2, func(e *pb) {
				e.stringField(1, "memory.usage")
				e.stringField(3, "By")
				e.msg(5, func(e *pb) {
					e.msg(1, func(e *pb) {
						e.fixed64Field(3, t0)
						e.doubleField(4, 1024)
						kv(e, 7, "state", "used")
						kvInt(e, 7, "1st", 1)
					})
				})
			})
			// Ratio gauge.
			e.msg(2, func(e *pb) {
				e.stringField(1, "cpu.utilization")
				e.stringField(3, "1")
				e.msg(5, func(e *pb) {
					e.msg(1, func(e *pb) {
						e.fixed64Field(3, t0)
						e.doubleField(4, 0.25)
					})
				})
			})
			// Summary.
			e.msg(2, func(e *pb) {
				e.stringField(1, "latency")
				e.stringField(3, "ms")
				e.msg(11, func(e *pb) {
					e.msg(1, func(e *pb) {
						e.fixed64Field(3, t0)
						e.fixed64Field(4, 10)
						e.doubleField(5, 20)
						e.msg(6, func(e *pb) { e.doubleField(1, 0.5); e.doubleField(2, 1) })
						e.msg(6, func(e *pb) { e.doubleField(1, 0.99); e.doubleField(2, 5) })
					})
				})
			})
			// Exponential histogram at scale 0.
			e.msg(2, func(e *pb) {
				e.stringField(1, "payload")
				e.stringField(3, "By")
				e.msg(10, func(e *pb) {
					e.msg(1, func(e *pb) {
						e.fixed64Field(3, t0)
						e.fixed64Field(4, 6)
						e.doubleField(5, 30)
						e.sint32Field(6, 0)
						e.fixed64Field(7, 1)
						e.msg(8, func(e *pb) {
							e.sint32Field(1, 1)
							e.bytesField(2, packedVarints(2, 3))
						})
					})
					e.varintField(2, temporalityCumulative)
				})
			})
		})
	})
	return req.b
}

func TestDecodeOTLPMetricsProtobuf(t *testing.T) {
	b, err := DecodeOTLPMetrics("application/x-protobuf", "", metricsFixture())
	if err != nil {
		t.Fatal(err)
	}
	id := `instance="pod-1", job="shop/api"`
	h := `http_server_request_duration_seconds_bucket{http_method="GET", ` + id
	mustValue(t, b, h+`, le="0.1"}`, 3)
	mustValue(t, b, h+`, le="1"}`, 5)
	mustValue(t, b, h+`, le="+Inf"}`, 6)
	mustValue(t, b, `http_server_request_duration_seconds_count{http_method="GET", `+id+`}`, 6)
	mustValue(t, b, `http_server_request_duration_seconds_sum{http_method="GET", `+id+`}`, 2.5)
	mustValue(t, b, `requests_total{`+id+`, wmi_environment="evil"}`, 42)
	mustValue(t, b, `memory_usage_bytes{`+id+`, key_1st="1", state="used"}`, 1024)
	mustValue(t, b, `cpu_utilization_ratio{`+id+`}`, 0.25)
	mustValue(t, b, `latency_milliseconds{`+id+`, quantile="0.5"}`, 1)
	mustValue(t, b, `latency_milliseconds{`+id+`, quantile="0.99"}`, 5)
	mustValue(t, b, `latency_milliseconds_count{`+id+`}`, 10)
	mustValue(t, b, `latency_milliseconds_sum{`+id+`}`, 20)
	mustValue(t, b, `target_info{host_name="h1", `+id+`}`, 1)
	// Exponential: zero bucket (le 0) 1, (2,4] 2, (4,8] 3.
	p := `payload_bytes_bucket{` + id
	mustValue(t, b, p+`, le="0"}`, 1)
	mustValue(t, b, p+`, le="4"}`, 3)
	mustValue(t, b, p+`, le="8"}`, 6)
	mustValue(t, b, p+`, le="+Inf"}`, 6)
	mustValue(t, b, `payload_bytes_sum{`+id+`}`, 30)

	ser := seriesByString(b)[h+`, le="1"}`]
	if ser.Samples[0].T != t0ms {
		t.Fatalf("timestamp %d, want %d", ser.Samples[0].T, t0ms)
	}
	// The exemplar (0.5) sits on the le="1" bucket.
	found := false
	for i, s := range b.Series {
		for _, ex := range b.Exemplars[i] {
			found = true
			if s.Labels.Get("le") != "1" {
				t.Fatalf("exemplar on le=%q", s.Labels.Get("le"))
			}
			if ex.Labels.Get("trace_id") != "5b8efff798038103d269b633813fc60c" || ex.Labels.Get("span_id") != "eee19b7ec3c1b174" || ex.V != 0.5 || ex.T != t0ms {
				t.Fatalf("exemplar %+v", ex)
			}
		}
	}
	if !found {
		t.Fatal("no exemplar")
	}
	md := map[string]Metadata{}
	for _, m := range b.Metadata {
		md[m.Metric] = m
	}
	if md["requests_total"].Type != "counter" || md["http_server_request_duration_seconds"].Type != "histogram" ||
		md["http_server_request_duration_seconds"].Help != "Request duration" || md["latency_milliseconds"].Type != "summary" {
		t.Fatalf("metadata %+v", b.Metadata)
	}
}

func TestPromName(t *testing.T) {
	cases := []struct {
		m    metric
		want string
	}{
		{metric{name: "http.server.duration", unit: "s", typ: mHistogram}, "http_server_duration_seconds"},
		{metric{name: "process.cpu.time", unit: "s", typ: mSum, monotonic: true}, "process_cpu_time_seconds_total"},
		{metric{name: "requests_total", unit: "1", typ: mSum, monotonic: true}, "requests_total"},
		{metric{name: "bytes_sent_total", unit: "By", typ: mSum, monotonic: true}, "bytes_sent_total"},
		{metric{name: "throughput", unit: "By/s", typ: mGauge}, "throughput_bytes_per_second"},
		{metric{name: "rate", unit: "{packets}/s", typ: mGauge}, "rate_per_second"},
		{metric{name: "uptime_seconds", unit: "s", typ: mGauge}, "uptime_seconds"},
		{metric{name: "queue.depth", unit: "{items}", typ: mSum}, "queue_depth"},
		{metric{name: "disk.utilization", unit: "1", typ: mGauge}, "disk_utilization_ratio"},
		{metric{name: "weird--name..x", typ: mGauge}, "weird_name_x"},
		{metric{name: "9lives", typ: mGauge}, "_9lives"},
	}
	for _, c := range cases {
		if got := promName(&c.m); got != c.want {
			t.Errorf("%s/%s: %s, want %s", c.m.name, c.m.unit, got, c.want)
		}
	}
	if got := sanitizeLabel("k8s.pod.name"); got != "k8s_pod_name" {
		t.Fatal(got)
	}
	if got := sanitizeLabel("_x"); got != "key_x" {
		t.Fatal(got)
	}
}

// The OTLP JSON example from opentelemetry-proto (examples/metrics.json).
const metricsJSON = `{
  "resourceMetrics": [{
    "resource": {"attributes": [{"key": "service.name", "value": {"stringValue": "my.service"}}]},
    "scopeMetrics": [{
      "scope": {"name": "my.library", "version": "1.0.0",
        "attributes": [{"key": "my.scope.attribute", "value": {"stringValue": "some scope attribute"}}]},
      "metrics": [
        {"name": "my.counter", "unit": "1", "description": "I am a Counter",
          "sum": {"aggregationTemporality": 1, "isMonotonic": true,
            "dataPoints": [{"asDouble": 5, "startTimeUnixNano": "1544712660300000000", "timeUnixNano": "1544712660300000000",
              "attributes": [{"key": "my.counter.attr", "value": {"stringValue": "some value"}}]}]}},
        {"name": "my.gauge", "unit": "1", "description": "I am a Gauge",
          "gauge": {"dataPoints": [{"asDouble": 10, "timeUnixNano": "1544712660300000000",
            "attributes": [{"key": "my.gauge.attr", "value": {"stringValue": "some value"}}]}]}},
        {"name": "my.histogram", "unit": "1", "description": "I am a Histogram",
          "histogram": {"aggregationTemporality": 1,
            "dataPoints": [{"startTimeUnixNano": "1544712660300000000", "timeUnixNano": "1544712660300000000",
              "count": 2, "sum": 2, "bucketCounts": [1, 1], "explicitBounds": [1], "min": 0, "max": 2,
              "attributes": [{"key": "my.histogram.attr", "value": {"stringValue": "some value"}}]}]}},
        {"name": "my.exponential.histogram", "unit": "1", "description": "I am an Exponential Histogram",
          "exponentialHistogram": {"aggregationTemporality": 1,
            "dataPoints": [{"startTimeUnixNano": "1544712660300000000", "timeUnixNano": "1544712660300000000",
              "count": 3, "sum": 10, "scale": 0, "zeroCount": 1,
              "positive": {"offset": 1, "bucketCounts": [0, 2]}, "min": 0, "max": 5, "zeroThreshold": 0,
              "attributes": [{"key": "my.exponential.histogram.attr", "value": {"stringValue": "some value"}}]}]}}
      ]
    }]
  }]
}`

func TestDecodeOTLPMetricsJSON(t *testing.T) {
	b, err := DecodeOTLPMetrics("application/json", "", []byte(metricsJSON))
	if err != nil {
		t.Fatal(err)
	}
	mustValue(t, b, `my_counter_total{job="my.service", my_counter_attr="some value"}`, 5)
	mustValue(t, b, `my_gauge_ratio{job="my.service", my_gauge_attr="some value"}`, 10)
	mustValue(t, b, `my_histogram_bucket{job="my.service", le="1", my_histogram_attr="some value"}`, 1)
	mustValue(t, b, `my_histogram_bucket{job="my.service", le="+Inf", my_histogram_attr="some value"}`, 2)
	mustValue(t, b, `my_histogram_sum{job="my.service", my_histogram_attr="some value"}`, 2)
	e := `my_exponential_histogram_bucket{job="my.service", le="%s", my_exponential_histogram_attr="some value"}`
	mustValue(t, b, strings.Replace(e, "%s", "0", 1), 1)
	mustValue(t, b, strings.Replace(e, "%s", "4", 1), 1)
	mustValue(t, b, strings.Replace(e, "%s", "8", 1), 3)
	mustValue(t, b, strings.Replace(e, "%s", "+Inf", 1), 3)
	if s := seriesByString(b)[`my_gauge_ratio{job="my.service", my_gauge_attr="some value"}`]; s.Samples[0].T != 1544712660300 {
		t.Fatalf("timestamp %d", s.Samples[0].T)
	}
	for _, s := range b.Series {
		if s.Labels.Get(model.MetricName) == "target_info" {
			t.Fatal("no target_info expected without extra resource attributes")
		}
	}
}

func TestDecodeOTLPMetricsJSONVariants(t *testing.T) {
	// snake_case keys, enum names, numeric int64s, NaN as a string.
	body := `{"resource_metrics":[{"scope_metrics":[{"metrics":[
	  {"name":"x","sum":{"aggregation_temporality":"AGGREGATION_TEMPORALITY_CUMULATIVE","is_monotonic":true,
	    "data_points":[{"as_int":7,"time_unix_nano":1700000000000000000}]}},
	  {"name":"y","gauge":{"dataPoints":[{"asDouble":"NaN","timeUnixNano":"1700000000000000000"}]}},
	  {"name":"z","gauge":{"dataPoints":[{"asDouble":1,"timeUnixNano":"1700000000000000000","flags":1}]}}
	]}]}]}`
	b, err := DecodeOTLPMetrics("application/json; charset=utf-8", "", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	mustValue(t, b, `x_total{}`, 7)
	mustValue(t, b, `y{}`, math.NaN())
	if v := seriesByString(b)[`z{}`].Samples[0].V; !model.IsStale(v) {
		t.Fatalf("no recorded value should be stale, got %v", v)
	}
	if _, err := DecodeOTLPMetrics("application/json", "", []byte(`{"resourceMetrics":[{"scopeMetrics":[{"metrics":[{"name":"x","gauge":{"dataPoints":[{"timeUnixNano":"abc"}]}}]}]}]}`)); err == nil {
		t.Fatal("bad integer accepted")
	}
}

func TestDeltaToCumulative(t *testing.T) {
	req := func(start, end uint64, v float64) []byte {
		var e pb
		e.msg(1, func(e *pb) {
			e.msg(2, func(e *pb) {
				e.msg(2, func(e *pb) {
					e.stringField(1, "jobs")
					e.msg(7, func(e *pb) {
						e.msg(1, func(e *pb) {
							e.fixed64Field(2, start)
							e.fixed64Field(3, end)
							e.doubleField(4, v)
						})
						e.varintField(2, temporalityDelta)
						e.varintField(3, 1)
					})
				})
				e.msg(2, func(e *pb) {
					e.stringField(1, "lat")
					e.stringField(3, "s")
					e.msg(9, func(e *pb) {
						e.msg(1, func(e *pb) {
							e.fixed64Field(2, start)
							e.fixed64Field(3, end)
							e.fixed64Field(4, 2)
							e.doubleField(5, v)
							e.bytesField(6, packedFixed(1, 1))
							e.bytesField(7, packedDoubles(1))
						})
						e.varintField(2, temporalityDelta)
					})
				})
			})
		})
		return e.b
	}
	conv := NewDeltaConverter(0)
	steps := []struct {
		start, end uint64
		v, want    float64
		count      float64
	}{
		{t0, t0 + 1e9, 5, 5, 2},
		{t0 + 1e9, t0 + 2e9, 3, 8, 4},
		{t0 + 2e9, t0 + 3e9, 0, 8, 6},
	}
	for i, s := range steps {
		b, err := DecodeOTLPMetricsWith(conv, "", "", req(s.start, s.end, s.v))
		if err != nil {
			t.Fatal(err)
		}
		mustValue(t, b, `jobs_total{}`, s.want)
		mustValue(t, b, `lat_seconds_count{}`, s.count)
		mustValue(t, b, `lat_seconds_bucket{le="1"}`, float64(i+1))
		mustValue(t, b, `lat_seconds_sum{}`, s.want)
	}
	// A retried request is not counted twice.
	b, err := DecodeOTLPMetricsWith(conv, "", "", req(t0+2e9, t0+3e9, 100))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := seriesByString(b)[`jobs_total{}`]; ok {
		t.Fatal("replayed delta point was accepted")
	}

	small := NewDeltaConverter(10)
	for i := 0; i < 50; i++ {
		small.Add(string(rune('a'+i)), 0, 1, 1)
	}
	if n := small.Len(); n > 10 {
		t.Fatalf("converter holds %d series, max 10", n)
	}
}

func TestExpToClassicDownscale(t *testing.T) {
	// Scale 5 is reduced to 3: 8 buckets of scale 5 at offset 0 merge
	// into 2 buckets of scale 3: (1, 2^(1/8)] and (2^(1/8), 2^(2/8)].
	p := expDP{scale: 5, count: 8, pos: expBuckets{offset: 0, counts: []uint64{1, 1, 1, 1, 1, 1, 1, 1}}}
	les, counts := expToClassic(&p)
	if len(les) != 2 || counts[0] != 4 || counts[1] != 8 {
		t.Fatalf("les %v counts %v", les, counts)
	}
	if math.Abs(les[0]-math.Pow(2, 1.0/8)) > 1e-12 || math.Abs(les[1]-math.Pow(2, 2.0/8)) > 1e-12 {
		t.Fatalf("les %v", les)
	}
	// Negative buckets come first, most negative first.
	p = expDP{scale: 0, count: 3, neg: expBuckets{offset: 0, counts: []uint64{1, 2}}}
	les, counts = expToClassic(&p)
	// neg index 1 holds [-4,-2): le -2; index 0 holds [-2,-1): le -1; zero bucket le 0.
	if len(les) != 3 || les[0] != -2 || les[1] != -1 || les[2] != 0 || counts[0] != 2 || counts[1] != 3 || counts[2] != 3 {
		t.Fatalf("les %v counts %v", les, counts)
	}
	// Many buckets are merged down to at most maxExpBuckets.
	big := make([]uint64, 1000)
	for i := range big {
		big[i] = 1
	}
	p = expDP{scale: 3, count: 1000, pos: expBuckets{offset: -500, counts: big}}
	les, counts = expToClassic(&p)
	if len(les) > maxExpBuckets+1 || counts[len(counts)-1] != 1000 {
		t.Fatalf("%d buckets, last %d", len(les), counts[len(counts)-1])
	}
}

// The OTLP JSON example from opentelemetry-proto (examples/logs.json).
const logsJSON = `{
  "resourceLogs": [{
    "resource": {"attributes": [
      {"key": "service.name", "value": {"stringValue": "my.service"}},
      {"key": "k8s.pod.name", "value": {"stringValue": "pod-7"}},
      {"key": "os.type", "value": {"stringValue": "linux"}}]},
    "scopeLogs": [{
      "scope": {"name": "my.library", "version": "1.0.0"},
      "logRecords": [{
        "timeUnixNano": "1544712660300000000",
        "observedTimeUnixNano": "1544712660300000000",
        "severityNumber": 10,
        "severityText": "Information",
        "traceId": "5B8EFFF798038103D269B633813FC60C",
        "spanId": "EEE19B7EC3C1B174",
        "body": {"stringValue": "Example log record"},
        "attributes": [
          {"key": "string.attribute", "value": {"stringValue": "some string"}},
          {"key": "boolean.attribute", "value": {"boolValue": true}},
          {"key": "int.attribute", "value": {"intValue": "10"}},
          {"key": "double.attribute", "value": {"doubleValue": 637.704}},
          {"key": "array.attribute", "value": {"arrayValue": {"values": [{"stringValue": "many"}, {"stringValue": "values"}]}}},
          {"key": "map.attribute", "value": {"kvlistValue": {"values": [{"key": "some.map.key", "value": {"stringValue": "some value"}}]}}}
        ]
      }]
    }]
  }]
}`

func TestDecodeOTLPLogsJSON(t *testing.T) {
	b, err := DecodeOTLPLogs("application/json", "", []byte(logsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Logs) != 1 {
		t.Fatalf("%d logs", len(b.Logs))
	}
	l := b.Logs[0]
	if l.T != 1544712660300000000 || l.Severity != "info" || l.Body != "Example log record" ||
		l.TraceID != "5b8efff798038103d269b633813fc60c" || l.SpanID != "eee19b7ec3c1b174" {
		t.Fatalf("%+v", l)
	}
	if l.Labels.String() != `{k8s_pod_name="pod-7", service_name="my.service"}` {
		t.Fatalf("labels %s", l.Labels)
	}
	want := map[string]string{
		"os.type":           "linux",
		"string.attribute":  "some string",
		"boolean.attribute": "true",
		"int.attribute":     "10",
		"double.attribute":  "637.704",
		"array.attribute":   `["many","values"]`,
		"map.attribute":     `{"some.map.key":"some value"}`,
	}
	for k, v := range want {
		if l.Attrs[k] != v {
			t.Errorf("attr %s = %q, want %q", k, l.Attrs[k], v)
		}
	}
}

func TestOTLPLogsContainerLabel(t *testing.T) {
	body := `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"web"}},{"key":"container.name","value":{"stringValue":"shop-web-1"}}]},
		"scopeLogs":[{"logRecords":[{"timeUnixNano":"1544712660300000000","body":{"stringValue":"hello"}}]}]}]}`
	b, err := DecodeOTLPLogs("application/json", "", []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Logs[0].Labels.String(); got != `{container="shop-web-1", service_name="web"}` {
		t.Fatalf("labels %s", got)
	}
}

func TestDecodeOTLPLogsProtobuf(t *testing.T) {
	var req pb
	req.msg(1, func(e *pb) {
		e.msg(1, func(e *pb) { kv(e, 1, "host.name", "web-1") })
		e.msg(2, func(e *pb) {
			e.msg(2, func(e *pb) {
				e.fixed64Field(11, t0) // only the observed time
				e.varintField(2, 17)
				e.msg(5, func(e *pb) { e.varintField(3, 42) })
				kv(e, 6, "user", "kim")
				e.bytesField(9, traceID)
				e.bytesField(10, make([]byte, 8)) // all-zero span ID: none
				e.fixed32Field(8, 1)
			})
			e.msg(2, func(e *pb) {
				e.fixed64Field(1, t0)
				e.stringField(3, "WARNING")
				e.msg(5, func(e *pb) {
					e.msg(6, func(e *pb) { kv(e, 1, "a", "b") })
				})
			})
		})
	})
	b, err := DecodeOTLPLogs("application/x-protobuf", "", req.b)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Logs) != 2 {
		t.Fatalf("%d logs", len(b.Logs))
	}
	l := b.Logs[0]
	if l.T != int64(t0) || l.Severity != "error" || l.Body != "42" || l.Attrs["user"] != "kim" || l.SpanID != "" ||
		l.TraceID != "5b8efff798038103d269b633813fc60c" {
		t.Fatalf("%+v", l)
	}
	if l.Labels.String() != `{host_name="web-1", service_name="unknown_service"}` {
		t.Fatalf("labels %s", l.Labels)
	}
	if b.Logs[1].Severity != "warn" || b.Logs[1].Body != `{"a":"b"}` {
		t.Fatalf("%+v", b.Logs[1])
	}
}

// The OTLP JSON example from opentelemetry-proto (examples/trace.json).
const traceJSON = `{
  "resourceSpans": [{
    "resource": {"attributes": [{"key": "service.name", "value": {"stringValue": "my.service"}}]},
    "scopeSpans": [{
      "scope": {"name": "my.library", "version": "1.0.0"},
      "spans": [{
        "traceId": "5B8EFFF798038103D269B633813FC60C",
        "spanId": "EEE19B7EC3C1B174",
        "parentSpanId": "EEE19B7EC3C1B173",
        "name": "I'm a server span",
        "startTimeUnixNano": "1544712660000000000",
        "endTimeUnixNano": "1544712661000000000",
        "kind": 2,
        "attributes": [{"key": "my.span.attr", "value": {"stringValue": "some value"}}],
        "status": {"code": "STATUS_CODE_OK"}
      }]
    }]
  }]
}`

func TestDecodeOTLPTracesJSON(t *testing.T) {
	b, err := DecodeOTLPTraces("application/json", "", []byte(traceJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Spans) != 1 {
		t.Fatalf("%d spans", len(b.Spans))
	}
	s := b.Spans[0]
	if s.TraceID != "5b8efff798038103d269b633813fc60c" || s.SpanID != "eee19b7ec3c1b174" || s.ParentSpanID != "eee19b7ec3c1b173" ||
		s.Service != "my.service" || s.Name != "I'm a server span" || s.Kind != 2 || s.Start != 1544712660000000000 ||
		s.Duration != 1e9 || s.Status != 1 || s.Attrs["my.span.attr"] != "some value" || s.Resource["service.name"] != "my.service" {
		t.Fatalf("%+v", s)
	}
}

func TestDecodeOTLPTracesProtobuf(t *testing.T) {
	var req pb
	req.msg(1, func(e *pb) {
		e.msg(1, func(e *pb) {
			kv(e, 1, "service.name", "checkout")
			kv(e, 1, "deployment.environment", "prod")
		})
		e.msg(2, func(e *pb) {
			e.msg(2, func(e *pb) {
				e.bytesField(1, traceID)
				e.bytesField(2, spanID)
				e.stringField(3, "k=v")
				e.stringField(5, "GET /cart")
				e.varintField(6, 3)
				e.fixed64Field(7, t0)
				e.fixed64Field(8, t0+250e6)
				kvInt(e, 9, "http.status_code", 500)
				e.msg(11, func(e *pb) {
					e.fixed64Field(1, t0+1e6)
					e.stringField(2, "exception")
					kv(e, 3, "exception.message", "boom")
				})
				e.msg(13, func(e *pb) {
					e.bytesField(1, traceID)
					e.bytesField(2, []byte{1, 2, 3, 4, 5, 6, 7, 8})
				})
				e.msg(15, func(e *pb) {
					e.stringField(2, "boom")
					e.varintField(3, 2)
				})
				e.fixed32Field(16, 1)
			})
			e.msg(2, func(e *pb) { e.stringField(5, "no ids") }) // dropped
		})
	})
	b, err := DecodeOTLPTraces("application/protobuf", "", req.b)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Spans) != 1 {
		t.Fatalf("%d spans", len(b.Spans))
	}
	s := b.Spans[0]
	if s.Service != "checkout" || s.Kind != 3 || s.Duration != 250e6 || s.Status != 2 || s.StatusText != "boom" ||
		s.Attrs["http.status_code"] != "500" || s.Resource["deployment.environment"] != "prod" {
		t.Fatalf("%+v", s)
	}
	if len(s.Events) != 1 || s.Events[0].Name != "exception" || s.Events[0].T != int64(t0+1e6) || s.Events[0].Attrs["exception.message"] != "boom" {
		t.Fatalf("events %+v", s.Events)
	}
	if len(s.Links) != 1 || s.Links[0].SpanID != "0102030405060708" {
		t.Fatalf("links %+v", s.Links)
	}
}

func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOTLPEncodingAndLimits(t *testing.T) {
	b, err := DecodeOTLPTraces("application/json", "gzip", gz(t, []byte(traceJSON)))
	if err != nil || len(b.Spans) != 1 {
		t.Fatalf("gzip: %v %d", err, len(b.Spans))
	}
	if _, err := DecodeOTLPMetrics("application/x-protobuf", "GZIP", gz(t, metricsFixture())); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeOTLPLogs("application/json", "br", []byte(logsJSON)); !errors.Is(err, ErrUnsupportedEncoding) {
		t.Fatalf("br: %v", err)
	}
	if _, err := DecodeOTLPLogs("text/plain", "", []byte(logsJSON)); !errors.Is(err, ErrUnsupportedContentType) {
		t.Fatalf("text/plain: %v", err)
	}
	if _, err := DecodeOTLPLogs("application/json", "gzip", []byte("not gzip")); err == nil {
		t.Fatal("bad gzip accepted")
	}
	bomb := gz(t, make([]byte, MaxDecodedBytes+1))
	if _, err := DecodeOTLPLogs("application/x-protobuf", "gzip", bomb); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb: %v", err)
	}
	if _, err := decompress("", make([]byte, 11), 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("identity limit: %v", err)
	}
}

func TestMalformedProtobuf(t *testing.T) {
	good := metricsFixture()
	for _, n := range []int{1, 5, 17, len(good) / 2, len(good) - 1} {
		if _, err := DecodeOTLPMetrics("", "", good[:n]); err == nil {
			t.Errorf("truncated at %d accepted", n)
		}
	}
	// Wrong wire type for a known field.
	var e pb
	e.msg(1, func(e *pb) { e.varintField(2, 1) })
	if _, err := DecodeOTLPMetrics("", "", e.b); err == nil {
		t.Fatal("wrong wire type accepted")
	}
	// Deeply nested AnyValue arrays are refused, not recursed forever.
	val := []byte{}
	for i := 0; i < 100; i++ {
		var a pb
		a.msg(5, func(e *pb) { e.bytesField(1, val) })
		val = a.b
	}
	var req pb
	req.msg(1, func(e *pb) {
		e.msg(2, func(e *pb) {
			e.msg(2, func(e *pb) { e.bytesField(5, val) })
		})
	})
	if _, err := DecodeOTLPLogs("", "", req.b); err == nil {
		t.Fatal("deep nesting accepted")
	}
}

func FuzzDecodeOTLP(f *testing.F) {
	f.Add(metricsFixture())
	f.Add([]byte(metricsJSON))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = DecodeOTLPMetrics("", "", b)
		_, _ = DecodeOTLPLogs("", "", b)
		_, _ = DecodeOTLPTraces("", "", b)
		_, _ = DecodeOTLPMetrics("application/json", "", b)
	})
}

func TestReservedLabelsSurviveDecodingButNotStamp(t *testing.T) {
	b, err := DecodeOTLPMetrics("", "", metricsFixture())
	if err != nil {
		t.Fatal(err)
	}
	var s model.Series
	for _, x := range b.Series {
		if x.Labels.Get(model.MetricName) == "requests_total" {
			s = x
		}
	}
	if s.Labels.Get(model.Environment) != "evil" {
		t.Fatalf("decoder should keep payload labels as they are: %s", s.Labels)
	}
	from := Sender{Environment: "env-1", Source: "otlp", FixedLabels: map[string]string{"team": "a", model.Tenant: "evil"}}
	got := Stamp(s.Labels, from)
	if got.Get(model.Environment) != "env-1" || got.Get(model.Source) != "otlp" || got.Has(model.Tenant) || got.Get("team") != "a" {
		t.Fatalf("stamped %s", got)
	}

	// Remote write and exposition payloads too.
	rw, err := EncodeRemoteWrite(Batch{Series: []model.Series{{
		Labels:  model.FromMap(map[string]string{"__name__": "x", model.Tenant: "t9", model.Agent: "a9"}),
		Samples: []model.Sample{{T: 1, V: 1}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	rb, err := DecodeRemoteWrite(rw)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Series[0].Labels.Get(model.Tenant) != "t9" {
		t.Fatal("remote write dropped a payload label")
	}
	if st := Stamp(rb.Series[0].Labels, Sender{Source: "remote_write"}); st.Has(model.Tenant) || st.Has(model.Agent) {
		t.Fatalf("stamped %s", st)
	}
	eb, err := ParseExposition("", []byte(`x{wmi_source="fake"} 1`+"\n"), 5)
	if err != nil {
		t.Fatal(err)
	}
	if st := Stamp(eb.Series[0].Labels, Sender{Source: "scrape:node"}); st.Get(model.Source) != "scrape:node" {
		t.Fatalf("stamped %s", st)
	}
	// A container's own payload or scrape cannot say which tenant owns it
	// (TN5): the owner label is dropped and only the sender's is applied.
	ob, err := ParseExposition("", []byte(`x{wmi_owner="7"} 1`+"\n"), 5)
	if err != nil {
		t.Fatal(err)
	}
	if st := Stamp(ob.Series[0].Labels, Sender{Source: "scrape:app"}); st.Has(model.Owner) {
		t.Fatalf("a scraped owner label survived: %s", st)
	}
	if st := Stamp(ob.Series[0].Labels, Sender{Source: "agent", Owner: "8"}); st.Get(model.Owner) != "8" {
		t.Fatalf("the sender's owner was not applied: %s", st)
	}
}
