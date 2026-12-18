package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestProbes answers liveness while the process serves, and readiness only
// once the database answers, the jobs dispatcher runs and schedules are
// polled, saying which check fails and what to do.
func TestProbes(t *testing.T) {
	f := newBackupFixture(t)
	get := func(path string) (int, Readiness) {
		t.Helper()
		res, err := f.srv.Client().Get(f.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var r Readiness
		json.NewDecoder(res.Body).Decode(&r)
		return res.StatusCode, r
	}
	if code, r := get("/livez"); code != 200 || r.Status != "alive" {
		t.Fatalf("livez %d %+v", code, r)
	}
	// The fixture runs the jobs dispatcher but not the schedules loop.
	// On a busy database the dispatcher's own connection can take a while
	// (it retries on its own), so wait for it before reading the rest.
	code, r := get("/readyz")
	for deadline := time.Now().Add(time.Minute); !r.Checks["jobs"].OK && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		code, r = get("/readyz")
	}
	if code != 503 || r.Status != "not ready" || !r.Checks["database"].OK || !r.Checks["jobs"].OK || r.Checks["schedules"].OK || r.Checks["schedules"].Action == "" {
		t.Fatalf("readyz before schedules %d %+v", code, r)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { defer close(done); f.app.Schedules.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if code, r = get("/readyz"); code == http.StatusOK {
			break
		}
	}
	if code != 200 || r.Status != "ready" || len(r.Checks) != 3 {
		t.Fatalf("readyz %d %+v", code, r)
	}
	if f.app.Jobs.Heartbeat().IsZero() {
		t.Fatal("no dispatcher heartbeat")
	}
}
