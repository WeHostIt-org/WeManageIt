package ingest

import (
	"math"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

// find returns the last value of the series whose name and labels hold.
func ddFind(t *testing.T, b Batch, name string, labels ...string) float64 {
	t.Helper()
	for _, s := range b.Series {
		ok := s.Labels.Get(model.MetricName) == name
		for i := 0; ok && i < len(labels); i += 2 {
			ok = s.Labels.Get(labels[i]) == labels[i+1]
		}
		if ok {
			return s.Samples[len(s.Samples)-1].V
		}
	}
	t.Fatalf("no %s %v in %+v", name, labels, b.Series)
	return 0
}

func TestDatadogSeries(t *testing.T) {
	conv := NewDeltaConverter(0)
	v1 := func(ts string) string {
		return `{"series":[
{"metric":"shop.hits","type":"count","points":[[` + ts + `,3]],"tags":["env:prod","canary","role:a","role:b"],"host":"web1","device":"sda"},
{"metric":"system.cpu.idle","type":"gauge","points":[[` + ts + `,97.5],["x",1]],"host":"web1"},{"metric":"","points":[[1,1]]}]}`
	}
	b, rep, err := DecodeDatadogSeriesJSON(conv, []byte(v1("1765357200")))
	if err != nil || rep.Accepted != 2 || rep.Rejected != 2 {
		t.Fatalf("%v %+v", err, rep)
	}
	if ddFind(t, b, "shop_hits", "env", "prod", "canary", "true", "role", "a,b", "host", "web1", "device", "sda") != 3 || ddFind(t, b, "system_cpu_idle") != 97.5 {
		t.Fatalf("%+v", b.Series)
	}
	// A later count adds up; the same one again does not.
	if b, _, _ = DecodeDatadogSeriesJSON(conv, []byte(v1("1765357210"))); ddFind(t, b, "shop_hits") != 6 {
		t.Fatalf("%+v", b.Series)
	}
	if _, rep, _ = DecodeDatadogSeriesJSON(conv, []byte(v1("1765357210"))); rep.Dropped["repeated count"] != 1 {
		t.Fatalf("%+v", rep)
	}
	// Another sender's series with the same labels has its own total.
	if b, _, _ = DecodeDatadogSeriesJSON(conv.For("other"), []byte(v1("1765357210"))); ddFind(t, b, "shop_hits") != 3 {
		t.Fatalf("%+v", b.Series)
	}
	var e pbEnc
	e.msg(1, func(e *pbEnc) {
		e.msg(1, func(e *pbEnc) { e.stringField(1, "host"); e.stringField(2, "web1") })
		e.stringField(2, "shop.hits")
		e.stringField(3, "env:prod")
		e.msg(4, func(e *pbEnc) { e.doubleField(1, 2); e.varintField(2, 1765357200) })
		e.msg(4, func(e *pbEnc) { e.doubleField(1, 5); e.varintField(2, 1765357210) })
		e.varintField(5, ddCount)
		e.varintField(8, 10)
	})
	b, rep, err = DecodeDatadogSeries(NewDeltaConverter(0), e.b)
	if err != nil || rep.Accepted != 2 || ddFind(t, b, "shop_hits", "host", "web1", "env", "prod") != 7 || b.Metadata[0].Type != "counter" {
		t.Fatalf("%v %+v %+v", err, rep, b)
	}
	b, _, _ = DecodeDatadogSeriesJSON(NewDeltaConverter(0), []byte(`{"series":[{"metric":"a","type":"rate","interval":10,"points":[[1765357200,0.3],[1765357210,0.2]]},{"metric":"b","type":"rate","points":[[1765357200,0.3]]}]}`))
	if ddFind(t, b, "a") != 5 || ddFind(t, b, "b") != 0.3 {
		t.Fatalf("rates %+v", b.Series)
	}
	if _, _, err := DecodeDatadogSeries(conv, []byte("\x0a\xff")); err == nil {
		t.Fatal("broken protobuf accepted")
	}
}

func TestDatadogSketches(t *testing.T) {
	// The bin of a value, as the agent numbers it.
	bin := func(v float64) uint64 {
		k := int64(math.RoundToEven(math.Log(v)/math.Log(ddGamma))) + int64(ddBias)
		return uint64(k<<1) ^ uint64(k>>63)
	}
	var e pbEnc
	e.msg(1, func(e *pbEnc) {
		e.stringField(1, "req.time")
		e.stringField(2, "web1")
		e.stringField(4, "env:prod")
		e.msg(7, func(e *pbEnc) {
			e.varintField(1, 1765357200)
			e.varintField(2, 100)
			e.doubleField(3, 5)
			e.doubleField(4, 900)
			e.doubleField(6, 6000)
			var k, n pbEnc
			for _, x := range []struct {
				v float64
				n uint64
			}{{5, 50}, {40, 45}, {900, 5}} {
				k.uvarint(bin(x.v))
				n.uvarint(x.n)
			}
			e.bytesField(7, k.b)
			e.bytesField(8, n.b)
		})
	})
	b, rep, err := DecodeDatadogSketches(NewDeltaConverter(0), e.b)
	if err != nil || rep.Rejected != 0 || ddFind(t, b, "req_time_count", "host", "web1") != 100 || ddFind(t, b, "req_time_sum") != 6000 {
		t.Fatalf("%v %+v", err, rep)
	}
	for q, want := range map[string]float64{"0": 5, "0.5": 5, "0.75": 40, "0.99": 900, "1": 900} {
		if v := ddFind(t, b, "req_time", "quantile", q, "env", "prod"); math.Abs(v-want) > want*0.01 {
			t.Errorf("quantile %s is %v, want %v", q, v, want)
		}
	}
}

func TestDatadogLogsChecksEvents(t *testing.T) {
	now := time.Unix(1765357200, 0)
	b, rep, err := DecodeDatadogLogs([]byte(`[{"message":"level=error db down","status":"info","timestamp":1765357201000,"hostname":"web1","service":"web","ddsource":"nginx","ddtags":"env:prod,filename:app.log"},
{"message":{"a":1},"status":"warning"},{"status":"info"},7]`), now)
	if err != nil || rep.Accepted != 2 || rep.Rejected != 2 {
		t.Fatalf("%v %+v", err, rep)
	}
	l := b.Logs[0]
	if l.Severity != "error" || l.T != 1765357201e9 || l.Labels.Get("service_name") != "web" || l.Labels.Get("source") != "nginx" || l.Labels.Get("host") != "web1" ||
		l.Labels.Get("env") != "prod" || l.Labels.Get("filename") != "" || l.Attrs["filename"] != "app.log" {
		t.Fatalf("%+v", l)
	}
	if b.Logs[1].Body != `{"a":1}` || b.Logs[1].Severity != "warn" || b.Logs[1].T != now.UnixNano() {
		t.Fatalf("%+v", b.Logs[1])
	}
	if _, rep, err := DecodeDatadogLogs([]byte("{}"), now); err != nil || rep.Rejected != 0 {
		t.Fatalf("connectivity check: %v %+v", err, rep)
	}
	b, rep, err = DecodeDatadogChecks([]byte(`[{"check":"shop.up","host_name":"web1","timestamp":1765357200,"status":2,"tags":["x:y"]},{"check":"bad","status":9}]`), now)
	if err != nil || rep.Rejected != 1 || ddFind(t, b, "datadog_service_check", "check", "shop.up", "host", "web1", "x", "y") != 2 {
		t.Fatalf("%v %+v", err, rep)
	}
	b, _, err = DecodeDatadogEvents([]byte(`{"apiKey":"secret","processes":{},"events":{"api":[{"msg_title":"Deploy","msg_text":"v2 is live","timestamp":1765357200,"alert_type":"warning","host":"web1","tags":["x:y"]}]}}`), now)
	if err != nil || len(b.Logs) != 1 || b.Logs[0].Body != "Deploy\nv2 is live" || b.Logs[0].Severity != "warn" || b.Logs[0].Labels.Get("source") != "datadog_event" || strings.Contains(b.Logs[0].Body, "secret") {
		t.Fatalf("%v %+v", err, b.Logs)
	}
	for body, kind := range map[string]string{`{"series":[{"metric":"a","points":[[1765357200,1]]}]}`: "metric", `{"title":"T","text":"x"}`: "log", `[{"message":"m"}]`: "log", `{"check":"c","status":0}`: "metric"} {
		b, _, err := DecodeDatadogSample(NewDeltaConverter(0), []byte(body), now)
		if err != nil || (kind == "metric") != (len(b.Series) == 1) || (kind == "log") != (len(b.Logs) == 1) {
			t.Errorf("%s: %v %+v", body, err, b)
		}
	}
}
