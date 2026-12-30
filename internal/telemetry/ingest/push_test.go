package ingest

import (
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/snappy"

	"wemanageit/internal/telemetry/model"
)

// Fixtures below are shaped as the named clients send them.

// promtailJSON is a push in the JSON shape Promtail, Grafana Alloy's
// loki.write and Vector send (values with structured metadata).
const promtailJSON = `{"streams":[
 {"stream":{"job":"varlogs","host":"web1","wmi_environment":"forged"},"values":[
   ["1765357200000000000","level=error msg=\"disk full\""],
   ["1765357201000000000","GET /health 200",{"trace_id":"0af7651916cd43dd8448eb211c80319c"}]]},
 {"stream":{"bad-label":"x"},"values":[["1765357200000000000","dropped"]]},
 {"labels":"{app=\"legacy\", level=\"warn\"}","entries":[{"ts":"2026-12-10T09:00:00Z","line":"old shape"}]}]}`

func TestLokiJSON(t *testing.T) {
	b, rep, err := DecodeLokiPush("application/json", []byte(promtailJSON))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Accepted != 3 || rep.Rejected != 1 || !strings.Contains(rep.Rejections[0].Reason, "bad-label") {
		t.Fatalf("report %+v", rep)
	}
	if b.Logs[0].Severity != "error" || b.Logs[1].Severity != "unknown" || b.Logs[2].Severity != "warn" {
		t.Fatalf("levels %s %s %s", b.Logs[0].Severity, b.Logs[1].Severity, b.Logs[2].Severity)
	}
	if b.Logs[1].TraceID != "0af7651916cd43dd8448eb211c80319c" || b.Logs[1].Attrs["trace_id"] == "" {
		t.Fatalf("structured metadata %+v", b.Logs[1])
	}
	if b.Logs[0].T != 1765357200000000000 || b.Logs[0].Labels.Get("host") != "web1" {
		t.Fatalf("line %+v", b.Logs[0])
	}
	// The payload's reserved label is still there; the writer's Stamp
	// replaces it with the token's.
	stamped := Stamp(b.Logs[0].Labels, Sender{Environment: "env-1"})
	if stamped.Get(model.Environment) != "env-1" {
		t.Fatalf("stamp %v", stamped)
	}
}

// lokiProtoBody encodes a PushRequest the way Promtail and the Docker Loki
// logging driver do (protobuf, snappy block format).
func lokiProtoBody(labels string, lines ...string) []byte {
	var e pbEnc
	e.msg(1, func(s *pbEnc) {
		s.stringField(1, labels)
		for i, l := range lines {
			s.msg(2, func(en *pbEnc) {
				en.msg(1, func(ts *pbEnc) {
					ts.varintField(1, uint64(1765357200+i))
					ts.varintField(2, 500)
				})
				en.stringField(2, l)
				en.msg(3, func(md *pbEnc) {
					md.stringField(1, "pod")
					md.stringField(2, "api-7")
				})
			})
		}
	})
	return snappy.Encode(nil, e.b)
}

func TestLokiProtobuf(t *testing.T) {
	body := lokiProtoBody(`{container_name="api", compose_project="shop"}`, `{"level":"warn","msg":"slow"}`, "ERROR boom")
	b, rep, err := DecodeLokiPush("application/x-protobuf", body)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Accepted != 2 || len(b.Logs) != 2 {
		t.Fatalf("report %+v", rep)
	}
	if b.Logs[0].Severity != "warn" || b.Logs[1].Severity != "error" || b.Logs[0].Attrs["pod"] != "api-7" || b.Logs[0].T != 1765357200000000500 {
		t.Fatalf("lines %+v", b.Logs)
	}
	if b.Logs[0].Labels.Get("container_name") != "api" {
		t.Fatalf("labels %v", b.Logs[0].Labels)
	}
	if _, _, err := DecodeLokiPush("application/x-protobuf", []byte("not snappy")); err == nil {
		t.Fatal("garbage accepted")
	}
	// A stream with a broken selector is reported, not fatal.
	_, rep, err = DecodeLokiPush("application/x-protobuf", lokiProtoBody(`{app=web}`, "x"))
	if err != nil || rep.Rejected != 1 {
		t.Fatalf("bad selector: %v %+v", err, rep)
	}
}

// telegraf is line protocol as Telegraf's influxdb outputs write it.
const telegraf = `cpu,cpu=cpu-total,host=web1 usage_idle=97.5,usage_user=1.25 1765357200000000000
mem,host=web1 available=8123456i,used_percent=41.2,swap_on=true 1765357200000000000
system,host=web1 uptime=86400i,uptime_format="1 day,  0:00" 1765357200000000000
disk,host=web1,path=/var\ lib,fstype=ext4 free=1024u 1765357200000000000
# a comment
cpu,host=web1 usage_idle=oops 1765357200000000000
net,host=web1,wmi_environment=forged bytes_recv=99i 1765357200000000000
`

func TestLineProtocol(t *testing.T) {
	now := time.Unix(1765357300, 0)
	b, rep := ParseLineProtocol([]byte(telegraf), 1, now, InfluxRules{Counters: []string{"net_*"}})
	if rep.Rejected != 1 || rep.Rejections[0].Line != 6 {
		t.Fatalf("rejections %+v", rep.Rejections)
	}
	if rep.Dropped["string field"] != 1 || rep.Dropped["boolean field"] != 1 {
		t.Fatalf("dropped %v", rep.Dropped)
	}
	found := map[string]model.Series{}
	for _, s := range b.Series {
		found[s.Labels.Get(model.MetricName)] = s
	}
	for _, n := range []string{"cpu_usage_idle", "cpu_usage_user", "mem_available", "mem_used_percent", "system_uptime", "disk_free", "net_bytes_recv"} {
		if _, ok := found[n]; !ok {
			t.Fatalf("missing %s in %v", n, found)
		}
	}
	if found["disk_free"].Labels.Get("path") != "/var lib" || found["cpu_usage_idle"].Samples[0].T != 1765357200000 {
		t.Fatalf("disk %+v", found["disk_free"])
	}
	if found["net_bytes_recv"].Labels.Has(model.Environment) {
		t.Fatal("a reserved tag became a label")
	}
	types := map[string]string{}
	for _, md := range b.Metadata {
		types[md.Metric] = md.Type
	}
	if types["net_bytes_recv"] != "counter" || types["cpu_usage_idle"] != "gauge" {
		t.Fatalf("types %v", types)
	}
	if rep.Accepted != 7 {
		t.Fatalf("accepted %d", rep.Accepted)
	}
	// Booleans as numbers, seconds precision, a line without a timestamp.
	unit, _ := InfluxPrecision("s")
	b, rep = ParseLineProtocol([]byte("door open=true 1765357200\ndoor open=f\n"), unit, now, InfluxRules{BoolAsNumber: true})
	if rep.Accepted != 2 || b.Series[0].Samples[0] != (model.Sample{T: 1765357200000, V: 1}) || b.Series[0].Samples[1] != (model.Sample{T: now.UnixMilli(), V: 0}) {
		t.Fatalf("booleans %+v %+v", rep, b.Series)
	}
	if _, err := InfluxPrecision("weeks"); err == nil {
		t.Fatal("bad precision accepted")
	}
	if (InfluxRules{Counters: []string{"["}}).Check() == nil {
		t.Fatal("bad pattern accepted")
	}
}

func TestMappingTemplates(t *testing.T) {
	now := time.Now()
	for _, tpl := range MappingTemplates {
		if err := tpl.Mapping.Check(); err != nil {
			t.Fatalf("%s: %v", tpl.ID, err)
		}
		b, rep, err := tpl.Mapping.Apply([]byte(tpl.Sample), "", now)
		if err != nil || rep.Accepted == 0 {
			t.Fatalf("%s: %v %+v", tpl.ID, err, rep)
		}
		switch tpl.ID {
		case "json-metrics":
			// "n/a" is not a number: one rejection, three samples.
			if rep.Accepted != 3 || rep.Rejected != 1 || !strings.Contains(rep.Rejections[0].Reason, "humidity") {
				t.Fatalf("json-metrics %+v", rep)
			}
		case "ndjson-logs":
			if b.Logs[0].Severity != "error" || b.Logs[0].Labels.Get("app") != "billing" || b.Logs[0].T != 1796893200*1e9 {
				t.Fatalf("ndjson %+v", b.Logs[0])
			}
		case "csv-metrics":
			if len(b.Series) != 2 || b.Metadata[0].Type != "counter" {
				t.Fatalf("csv %+v", b)
			}
		case "github-webhook":
			if b.Logs[0].Body != "example/app CI completed failure" || b.Logs[0].Labels.Get("conclusion") != "failure" {
				t.Fatalf("github %+v", b.Logs[0])
			}
		}
	}
}

func TestMappingPaths(t *testing.T) {
	m := Mapping{Format: "json", Signal: "metrics", Records: "$.data[*]", Time: "$.at", TimeFormat: "unix_ms",
		Metrics: []MetricMap{{NamePath: "$.name", Value: "$['v']"}}, Labels: map[string]string{"zone": "$.tags[0]"}}
	if err := m.Check(); err != nil {
		t.Fatal(err)
	}
	body := `{"data":[{"name":"queue.depth","v":"12","at":1765357200000,"tags":["eu"]},{"name":"x","v":1}]}`
	b, rep, err := m.Apply([]byte(body), "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Accepted != 1 || rep.Rejected != 1 || b.Series[0].Labels.Get(model.MetricName) != "queue_depth" || b.Series[0].Labels.Get("zone") != "eu" {
		t.Fatalf("%+v %+v", rep, b.Series)
	}
	for _, bad := range []Mapping{
		{Format: "xml", Signal: "logs", Body: "a"},
		{Format: "json", Signal: "metrics"},
		{Format: "json", Signal: "logs", Body: "a", Labels: map[string]string{"wmi_environment": "x"}},
		{Format: "json", Signal: "logs", Body: "a[*]"},
		{Format: "json", Signal: "metrics", Metrics: []MetricMap{{Name: "bad name", Value: "v"}}},
	} {
		if bad.Check() == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	// Form bodies, with a JSON payload field.
	f := Mapping{Format: "form", Signal: "logs", Body: "{{action}} {{repo}}"}
	b, _, _ = f.Apply([]byte("payload=%7B%22action%22%3A%22opened%22%2C%22repo%22%3A%22a%2Fb%22%7D"), "", time.Now())
	if len(b.Logs) != 1 || b.Logs[0].Body != "opened a/b" {
		t.Fatalf("form %+v", b.Logs)
	}
	// NDJSON with a broken line.
	n := Mapping{Format: "ndjson", Signal: "logs", Body: "msg"}
	_, rep, _ = n.Apply([]byte("{\"msg\":\"a\"}\nnot json\n"), "", time.Now())
	if rep.Accepted != 1 || rep.Rejected != 1 || rep.Rejections[0].Line != 2 {
		t.Fatalf("ndjson %+v", rep)
	}
}

// fluentBit is a bulk body as Fluent Bit's es output sends it.
const fluentBit = `{"create":{"_index":"logs-app"}}
{"@timestamp":"2026-12-10T09:00:00.000Z","log":"ERROR db down","kubernetes":{"namespace_name":"shop"},"stream":"stderr"}
{"index":{}}
{"message":"plain","log.level":"info","host":{"name":"web1"}}
{"delete":{"_id":"1"}}
{"update":{"_id":"2"}}
{"doc":{"x":1}}
`

func TestBulk(t *testing.T) {
	b, rep, res := DecodeBulk([]byte(fluentBit), "default", time.Unix(1765357200, 0))
	if len(b.Logs) != 2 || rep.Rejected != 2 || len(res) != 4 {
		t.Fatalf("%+v %+v %+v", b.Logs, rep, res)
	}
	if b.Logs[0].Severity != "error" || b.Logs[0].Labels.Get("index") != "logs-app" || b.Logs[0].Labels.Get("kubernetes_namespace_name") != "shop" || b.Logs[0].Attrs["stream"] != "stderr" {
		t.Fatalf("first %+v", b.Logs[0])
	}
	if b.Logs[1].Severity != "info" || b.Logs[1].Labels.Get("index") != "default" || b.Logs[1].Labels.Get("host_name") != "web1" {
		t.Fatalf("second %+v", b.Logs[1])
	}
	if res[2].Status != 400 || res[3].Status != 400 {
		t.Fatalf("results %+v", res)
	}
}

func TestStatsDAndGraphite(t *testing.T) {
	ts := []Template{{Match: "servers.*.cpu.*", Name: "cpu", Labels: map[string]string{"server": "$1", "core": "$2"}}}
	if err := CheckTemplates(ts); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]Template{
		{{Match: "a.*", Name: "x", Labels: map[string]string{"y": "$2"}}},
		{{Match: "a b", Name: "x"}},
		{{Match: "a.*", Name: "x", Labels: map[string]string{"wmi_tenant": "$1"}}},
		{{Match: "a.*", Name: ""}},
	} {
		if CheckTemplates(bad) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	lines, rep := PreviewGraphite("servers.web1.cpu.0 12.5 1765357200\nservers.web1.mem 3\nbroken\nnet.bytes;dc=eu 9", ts)
	if rep.Accepted != 3 || rep.Rejected != 1 {
		t.Fatalf("graphite %+v", rep)
	}
	if lines[0].Metric != "cpu" || lines[0].Labels["server"] != "web1" || lines[0].Labels["core"] != "0" || lines[0].Template != "servers.*.cpu.*" {
		t.Fatalf("mapped %+v", lines[0])
	}
	if lines[1].Metric != "servers_web1_mem" || lines[2].Labels["dc"] != "eu" {
		t.Fatalf("unmapped %+v %+v", lines[1], lines[2])
	}
	sl, rep := PreviewStatsD("servers.a.cpu.1:3|c|@0.5|#env:prod,wmi_environment:x\nreq.time:320|ms\nusers:kim|s\nq:5|g\nx:1|z", ts, DefaultQuantiles)
	if rep.Accepted != 4 || rep.Rejected != 1 || !strings.Contains(rep.Rejections[0].Reason, "unknown type") {
		t.Fatalf("statsd %+v", rep)
	}
	if sl[0].Labels["env"] != "prod" || sl[0].Labels["wmi_environment"] != "" || sl[0].Type != "counter" {
		t.Fatalf("dogstatsd %+v", sl[0])
	}
	if sl[1].Type != "timer" || len(sl[1].Stored) != 5 {
		t.Fatalf("timer %+v", sl[1])
	}
	if sl[2].Type != "set" || sl[2].Value != 1 || sl[2].Metric != "users" {
		t.Fatalf("set %+v", sl[2])
	}
	y := MappingYAML(ts, DefaultQuantiles, true)
	for _, want := range []string{"observer_type: summary", `match: "servers.*.cpu.*"`, `core: "$2"`, "quantile: 0.99"} {
		if !strings.Contains(y, want) {
			t.Fatalf("yaml lacks %q:\n%s", want, y)
		}
	}
	if MappingYAML(nil, nil, false) != "mappings: []\n" {
		t.Fatal("empty mapping")
	}
}

// The set counter's configuration keeps a template's text inside its script
// and leaves no $ for Vector to expand.
func TestSetsConfig(t *testing.T) {
	c := SetsConfig([]Template{{Match: "app-1.*.users", Name: "users_$1", Labels: map[string]string{"app": "${1}x", "note": "a\"'''$b]]"}}}, 10, "0.0.0.0:9125", "0.0.0.0:9598")
	for _, want := range []string{`"^app%-1%.([^.]*)%.users\036"`, `{"users_", 1}`, `["app"] = {1, "x"}`, `"a\034\039\039\039\036b]]"`, "interval_seconds = 10", "flush_period_secs = 20", "sanitize = false"} {
		if !strings.Contains(c, want) {
			t.Fatalf("lacks %s:\n%s", want, c)
		}
	}
	if strings.Contains(strings.ReplaceAll(c, "$$", ""), "$") || strings.Count(c, "'''") != 2 {
		t.Fatalf("bad escaping:\n%s", c)
	}
}

func TestPushReport(t *testing.T) {
	var r PushReport
	for i := 0; i < 60; i++ {
		r.Reject(i+1, "bad", strings.Repeat("x", 300))
	}
	if r.Rejected != 60 || len(r.Rejections) != maxRejections || !strings.HasSuffix(r.Rejections[0].Text, "…") {
		t.Fatalf("%d %d", r.Rejected, len(r.Rejections))
	}
	var total PushReport
	total.Merge(r)
	if total.Rejected != 60 || total.Summary() != "bad (line 1); 59 more rejected" {
		t.Fatalf("merge %d %q", total.Rejected, total.Summary())
	}
}
