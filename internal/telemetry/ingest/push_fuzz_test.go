package ingest

import (
	"testing"
	"time"
)

// Fuzz targets for the push decoders: hostile bodies must never panic.
// Run one with go test -run=^$ -fuzz=FuzzLineProtocol ./internal/telemetry/ingest.

func FuzzLineProtocol(f *testing.F) {
	for _, s := range []string{"cpu,host=a idle=1,name=\"x\" 1700000000000000000\n", "a\\ b,c\\,=d e=1i\n", "m f=t", "m f=\"unterminated", "\\"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		ParseLineProtocol(body, 1, time.Unix(1, 0), InfluxRules{Counters: []string{"*_total"}, BoolAsNumber: true})
	})
}

func FuzzLokiPush(f *testing.F) {
	f.Add("application/json", []byte(`{"streams":[{"stream":{"app":"web"},"values":[["1","x",{"trace_id":"t"}]]}]}`))
	f.Add("application/json", []byte(`{"streams":[{"labels":"{app=\"w\\\"\"}","entries":[{"ts":"2026-01-01T00:00:00Z","line":"x"}]}]}`))
	f.Add("application/x-protobuf", []byte{0x00})
	f.Fuzz(func(t *testing.T, ct string, body []byte) {
		_, _, _ = DecodeLokiPush(ct, body)
	})
}

func FuzzBulk(f *testing.F) {
	f.Add([]byte("{\"index\":{\"_index\":\"x\"}}\n{\"message\":\"m\",\"a\":{\"b\":[1,2]}}\n{\"delete\":{}}\n{\"update\":{}}\n"))
	f.Fuzz(func(t *testing.T, body []byte) {
		DecodeBulk(body, "d", time.Unix(1, 0))
	})
}

func FuzzMapping(f *testing.F) {
	for _, tpl := range MappingTemplates {
		f.Add(tpl.Mapping.Format, tpl.Sample)
	}
	f.Add("form", "payload=%7B%22a%22%3A1%7D")
	f.Fuzz(func(t *testing.T, format, body string) {
		for _, m := range []Mapping{
			{Format: format, Signal: "logs", Records: "$.a[*][*]", Time: "$.t", Body: "{{a}} {{ b[0] }} {{", Labels: map[string]string{"x": "$['y'][-1]"}},
			{Format: format, Signal: "metrics", Metrics: []MetricMap{{NamePath: "n", Value: "v"}}, Time: "t", TimeFormat: "auto"},
		} {
			_, _, _ = m.Apply([]byte(body), "", time.Unix(1, 0))
		}
	})
}

func FuzzListenerPreview(f *testing.F) {
	f.Add("app.web.req:1|c|#env:prod,wmi_tenant:x\nt:2|ms|@0.5\n", "servers.web1.cpu 1 1700000000\nx;tag=v 2")
	f.Fuzz(func(t *testing.T, statsd, graphite string) {
		ts := []Template{{Match: "app.*.req", Name: "requests_$1", Labels: map[string]string{"app": "${1}"}}, {Match: "servers.web*.cpu", Name: "cpu"}}
		PreviewStatsD(statsd, ts, DefaultQuantiles)
		PreviewGraphite(graphite, ts)
	})
}

func FuzzDatadog(f *testing.F) {
	f.Add([]byte(`{"series":[{"metric":"a","type":"count","points":[[1,2]],"tags":["a:b"]}]}`))
	f.Add([]byte(`[{"message":"m","ddtags":"a:b,c","timestamp":1}]`))
	f.Add([]byte("\x0a\x05\x12\x01a\x28\x01"))
	f.Add([]byte("\x0a\x0b\x0a\x01a\x3a\x06\x08\x01\x10\x01\x3a\x01\x02"))
	f.Fuzz(func(t *testing.T, body []byte) {
		conv, now := NewDeltaConverter(10), time.Unix(1, 0)
		_, _, _ = DecodeDatadogSeries(conv, body)
		_, _, _ = DecodeDatadogSketches(conv, body)
		_, _, _ = DecodeDatadogSeriesJSON(conv, body)
		_, _, _ = DecodeDatadogChecks(body, now)
		_, _, _ = DecodeDatadogLogs(body, now)
		_, _, _ = DecodeDatadogEvents(body, now)
	})
}
