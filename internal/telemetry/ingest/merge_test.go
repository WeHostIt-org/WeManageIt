package ingest

import (
	"testing"
	"time"
)

// A message broker's messages: JSON, plain numbers and text through one
// mapping format, labelled from their topic, and joined into one batch.
func TestAutoFormatAndMerge(t *testing.T) {
	now := time.UnixMilli(1_700_000_000_000)
	m := Mapping{Format: "auto", Signal: "metrics", Metrics: []MetricMap{{Name: "temp", Value: "$.t"}}, Labels: map[string]string{"line": "$.line"}}
	a, rep, err := m.Apply([]byte(`{"t":21.5,"line":"own"}`), "", now)
	if err != nil || rep.Accepted != 1 {
		t.Fatalf("json: %v %+v", err, rep)
	}
	a.AddLabels(map[string]string{"line": "topic", "machine": "press-4"})
	if l := a.Series[0].Labels; l.Get("line") != "own" || l.Get("machine") != "press-4" {
		t.Fatalf("labels: %s", l)
	}

	plain := Mapping{Format: "auto", Signal: "metrics", Metrics: []MetricMap{{Name: "temp", Value: "$"}}}
	var all []Batch
	for i, body := range []string{"3", "1.5", " 2 "} {
		b, rep, err := plain.Apply([]byte(body), "", now.Add(-time.Duration(i)*time.Second))
		if err != nil || rep.Accepted != 1 {
			t.Fatalf("%q: %v %+v", body, err, rep)
		}
		all = append(all, b)
	}
	got := Merge(all)
	if len(got.Series) != 1 || len(got.Metadata) != 1 || len(got.Series[0].Samples) != 3 {
		t.Fatalf("merged: %+v", got)
	}
	for i, v := range []float64{2, 1.5, 3} {
		if got.Series[0].Samples[i].V != v {
			t.Fatalf("samples not in time order: %+v", got.Series[0].Samples)
		}
	}

	logs := Mapping{Format: "auto", Signal: "logs", Body: "$", Level: "$.sev"}
	for body, level := range map[string]string{"{\"b\": 1,  \"a\": \"x\", \"sev\":\"error\"}": "error", "[1, 2]": "", "line one": ""} {
		b, _, err := logs.Apply([]byte(body), "", now)
		if err != nil || len(b.Logs) != 1 || b.Logs[0].Body != body {
			t.Fatalf("%q kept as %+v (%v)", body, b.Logs, err)
		}
		if level != "" && b.Logs[0].Severity != level {
			t.Fatalf("level: %q", b.Logs[0].Severity)
		}
	}
	if _, _, err := logs.Apply([]byte{0xff, 0xfe, 0x00}, "", now); err == nil {
		t.Fatal("bytes that are not text were kept")
	}
}
