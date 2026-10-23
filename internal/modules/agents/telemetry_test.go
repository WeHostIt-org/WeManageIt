package agents

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestTelemetryAction: telemetry posts and asynchronous check-ins reach
// OnTelemetry converted to the observability payload, under the
// authenticated agent's environment whatever the payload says, and posts
// are rate limited.
func TestTelemetryAction(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "telemetry")
	var mu sync.Mutex
	got := map[string][]byte{}
	m.OnTelemetry = func(_ context.Context, env string, raw []byte) {
		mu.Lock()
		got[env] = raw
		mu.Unlock()
	}
	in := agentprotocol.Telemetry{
		Metrics: []agentprotocol.MetricSeries{{Labels: map[string]string{"__name__": "node_load1", "wmi_environment": "someone-else"}, Samples: [][2]float64{{1700000000000, 0.5}}}},
		Logs:    []agentprotocol.LogEntry{{T: 1700000000000000001, Labels: map[string]string{"unit": "nginx.service"}, Severity: "error", Body: "boom"}},
		Scrapes: []agentprotocol.ScrapeResult{{Job: "app", Instance: "127.0.0.1:9100", Text: "up 1\n", Millis: 1700000000000}},
	}
	raw, _ := json.Marshal(in)
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	zw.Write(raw)
	zw.Close()
	post := func(want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/agent/v1/telemetry", bytes.NewReader(zipped.Bytes()))
		r.Header.Set("Content-Encoding", "gzip")
		agentprotocol.Sign(r, zipped.Bytes(), identity.Certificate, private)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("telemetry: got %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	post(200)
	mu.Lock()
	payload := got[identity.ID]
	mu.Unlock()
	var out struct {
		Metrics []struct {
			Labels  []struct{ Name, Value string }
			Samples []struct {
				T int64
				V float64
			}
		}
		Logs []struct {
			T        int64
			Labels   []struct{ Name, Value string }
			Severity string
			Body     string
		}
		Scrapes []struct{ Job, Instance, Text string }
	}
	if err := json.Unmarshal(payload, &out); err != nil || len(out.Metrics) != 1 || len(out.Logs) != 1 || len(out.Scrapes) != 1 {
		t.Fatalf("payload %s %v", payload, err)
	}
	if l := out.Metrics[0].Labels; len(l) != 1 || l[0].Name != "__name__" || out.Metrics[0].Samples[0].T != 1700000000000 || out.Metrics[0].Samples[0].V != 0.5 {
		t.Fatalf("series %+v", out.Metrics[0])
	}
	if out.Logs[0].T != 1700000000000000001 || out.Logs[0].Severity != "error" || out.Logs[0].Body != "boom" || out.Scrapes[0].Text != "up 1\n" {
		t.Fatalf("log or scrape %+v %+v", out.Logs[0], out.Scrapes[0])
	}
	if !bytes.Contains(payload, []byte(`"labels":[{"name":"__name__","value":"node_load1"}]`)) || !bytes.Contains(payload, []byte(`"samples":[{"t":1700000000000,"v":0.5}]`)) {
		t.Fatalf("not the observability JSON: %s", payload)
	}
	// Two posts a second at most.
	post(200)
	post(429)

	// An asynchronous check-in carries the same document.
	delete(got, identity.ID)
	signed(t, mux, identity, private, "checkin", agentprotocol.Checkin{Mode: "async", Interval: 60, Snapshot: map[string]json.RawMessage{agentprotocol.TelemetrySnapshot: raw}}, 200)
	mu.Lock()
	checkin := got[identity.ID]
	mu.Unlock()
	if len(checkin) == 0 {
		t.Fatal("check-in telemetry not delivered")
	}
	var stored string
	m.DB.QueryRow(context.Background(), `SELECT snapshot FROM agents WHERE id=$1`, identity.ID).Scan(&stored)
	if opened, _ := m.Vault.Open(stored); bytes.Contains([]byte(opened), []byte("node_load1")) {
		t.Fatal("telemetry kept in the snapshot")
	}
}

// TestTelemetryConfigPush: an agent that reports other settings than
// Core's gets them as a signed observe.config task on its poll; settings it
// already runs are not sent again; agents predating observability get none.
func TestTelemetryConfigPush(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "observe")
	config := []byte(`{"metricsIntervalSeconds":15,"logs":"errors","redact":true}`)
	calls := 0
	var mu sync.Mutex
	m.TelemetryConfig = func(_ context.Context, env string) ([]byte, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		if env != identity.ID {
			t.Errorf("config for %s", env)
		}
		return config, nil
	}
	if m.observeCheck(identity.ID, "") {
		t.Fatal("old agent sent settings")
	}
	var task agentprotocol.Task
	json.Unmarshal(signed(t, mux, identity, private, "poll", agentprotocol.Poll{Mode: "standard", Observe: agentprotocol.NoObserveConfig}, 200), &task)
	pub, _ := base64.StdEncoding.DecodeString(identity.TaskKey)
	if task.Kind != agentprotocol.ObserveConfigTask || !bytes.Equal(task.Body, config) {
		t.Fatalf("task %+v", task)
	}
	if err := agentprotocol.VerifyTask(identity.ID, task, ed25519.PublicKey(pub), time.Now()); err != nil {
		t.Fatalf("settings not signed: %v", err)
	}
	digest := agentprotocol.ObserveDigest(config)
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: task.ID, Status: 200, Body: []byte(`{"digest":"` + digest + `"}`), Done: true}, 200)
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.observe.mu.Lock()
		confirmed := m.observe.confirmed[identity.ID].digest
		m.observe.mu.Unlock()
		if confirmed == digest {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("delivery not confirmed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if m.observeCheck(identity.ID, digest) {
		t.Fatal("settings the agent runs were sent again")
	}
	// After a change (PushTelemetryConfig) the agent's digest is checked again.
	if err := m.PushTelemetryConfig(context.Background(), identity.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	m.observe.mu.Lock()
	pushing := m.observe.pushing[identity.ID]
	m.observe.mu.Unlock()
	mu.Lock()
	n := calls
	mu.Unlock()
	if n < 2 || pushing {
		t.Fatalf("push after a change: %d calls, pushing %v", n, pushing)
	}
}
