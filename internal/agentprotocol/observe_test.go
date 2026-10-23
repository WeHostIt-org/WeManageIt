package agentprotocol

import (
	"crypto/ed25519"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// TestObserveRoundTrip: the collection settings travel signed, and the
// telemetry document survives JSON unchanged.
func TestObserveRoundTrip(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	body := []byte(`{"metricsIntervalSeconds":15,"logs":"errors","redact":true}`)
	task := Task{ID: "o1", Kind: ObserveConfigTask, Body: body, Deadline: time.Now().Add(time.Minute)}
	SignTask("agent-a", &task, key)
	raw, _ := json.Marshal(task)
	var got Task
	_ = json.Unmarshal(raw, &got)
	if err := VerifyTask("agent-a", got, pub, time.Now()); err != nil {
		t.Fatal(err)
	}
	got.Body = []byte(`{"metricsIntervalSeconds":15,"logs":"all","redact":false}`)
	if VerifyTask("agent-a", got, pub, time.Now()) == nil {
		t.Fatal("changed settings verified")
	}
	if ObserveDigest(nil) != NoObserveConfig || ObserveDigest(body) == ObserveDigest(got.Body) || len(ObserveDigest(body)) != 24 {
		t.Fatal("digest")
	}

	in := Telemetry{
		Metrics: []MetricSeries{{Labels: map[string]string{"__name__": "node_load1"}, Samples: [][2]float64{{1700000000000, 0.5}, {1700000015000, 0.75}}}},
		Logs:    []LogEntry{{T: 1700000000123456789, Labels: map[string]string{"unit": "nginx.service"}, Severity: "error", Body: "boom", Attrs: map[string]string{"pid": "1"}}},
		Scrapes: []ScrapeResult{{Job: "app", Instance: "127.0.0.1:9100", Text: "up 1\n", Millis: 1700000000000}},
	}
	raw, _ = json.Marshal(in)
	var out Telemetry
	if err := json.Unmarshal(raw, &out); err != nil || !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip %v\n%+v", err, out)
	}
	var poll Poll
	if json.Unmarshal([]byte(`{"Mode":"standard"}`), &poll) != nil || poll.Observe != "" {
		t.Fatal("old poll body")
	}
}
