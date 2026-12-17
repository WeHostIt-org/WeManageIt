package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestHandoverAndLease covers every way an agent's work could leave its
// caller waiting: a poll answer the agent never received is offered again
// (with the same ID), an agent that never confirms ends the wait after a
// bounded number of offers, a lease that stops ends it with a clear error,
// an older agent's refusal of a task it already has is not taken as the
// result, and a poll the agent gave up on gives its task back at once.
func TestHandoverAndLease(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	identity, private := enroll(t, mux, token, "handover")
	m.handover = handover{timeout: 300 * time.Millisecond, offers: 3, lease: 600 * time.Millisecond, every: 20 * time.Millisecond}
	type outcome struct {
		body string
		err  error
	}
	run := func() chan outcome {
		done := make(chan outcome, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res, err := m.Stats(ctx, identity.ID)
			if err != nil {
				done <- outcome{err: err}
				return
			}
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			done <- outcome{string(b), err}
		}()
		return done
	}
	poll := func() agentprotocol.Task {
		t.Helper()
		var task agentprotocol.Task
		json.Unmarshal(signed(t, mux, identity, private, "poll", nil, 200), &task)
		return task
	}
	wait := func(done chan outcome) outcome {
		t.Helper()
		select {
		case o := <-done:
			return o
		case <-time.After(15 * time.Second):
			t.Fatal("the caller is still waiting")
			return outcome{}
		}
	}

	// A lost hand-over: the agent never sees the first answer, so Core
	// offers the same task again and the second hand-over completes it.
	done := run()
	first := poll()
	again := poll()
	if again.ID != first.ID || again.Kind != "stats" {
		t.Fatalf("offered again %+v, first %+v", again, first)
	}
	signed(t, mux, identity, private, "lease", map[string]string{"ID": again.ID}, 200)
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: again.ID, Status: 200, Body: []byte("sample"), Done: true}, 200)
	if o := wait(done); o.err != nil || o.body != "sample" {
		t.Fatalf("after a lost hand-over: %+v", o)
	}

	// Taken (leased) tasks are never offered again.
	done = run()
	taken := poll()
	signed(t, mux, identity, private, "lease", map[string]string{"ID": taken.ID}, 200)
	if o := pollWithin(t, mux, identity, private, 500*time.Millisecond); o.ID != "" {
		t.Fatalf("a leased task was offered again: %+v", o)
	}
	// Its lease then stops (the agent was restarted, or lost Core): the
	// caller gets an error instead of waiting for the task's deadline.
	if o := wait(done); o.err == nil || !strings.Contains(o.err.Error(), "stopped reporting") {
		t.Fatalf("after a lost lease: %+v", o)
	}
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: taken.ID, Status: 200, Done: true}, 410)

	// An agent that never confirms: a bounded number of offers.
	done = run()
	for i := 0; i < 3; i++ {
		poll()
	}
	if o := wait(done); o.err == nil || !strings.Contains(o.err.Error(), "did not confirm") {
		t.Fatalf("never confirmed: %+v", o)
	}

	// An older agent refuses a task it has already accepted; that refusal
	// is not the task's result.
	done = run()
	first = poll()
	again = poll()
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: again.ID, Status: 403, Error: "The agent refused this task: task was already accepted once", Done: true}, 200)
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: first.ID, Status: 200, Body: []byte("late"), Done: true}, 200)
	if o := wait(done); o.err != nil || o.body != "late" {
		t.Fatalf("after an older agent's refusal: %+v", o)
	}

	// A poll whose agent gave up (its client timed out) gives the task back
	// at once.
	done = run()
	waitQueued(t, m, identity.ID)
	gone, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("POST", "/agent/v1/poll", bytes.NewReader([]byte("{}"))).WithContext(gone)
	agentprotocol.Sign(r, []byte("{}"), identity.Certificate, private)
	lost := &goneOnWrite{httptest.NewRecorder(), cancel}
	mux.ServeHTTP(lost, r)
	if !strings.Contains(lost.Body.String(), `"stats"`) {
		t.Fatalf("the dropped poll was not answered with the task: %s", lost.Body)
	}
	back := pollWithin(t, mux, identity, private, 200*time.Millisecond)
	if back.Kind != "stats" {
		t.Fatalf("not given back: %+v", back)
	}
	signed(t, mux, identity, private, "result", agentprotocol.Result{ID: back.ID, Status: 200, Body: []byte("back"), Done: true}, 200)
	if o := wait(done); o.err != nil || o.body != "back" {
		t.Fatalf("after a dropped poll: %+v", o)
	}
}

// waitQueued waits until a task for the agent is queued.
func waitQueued(t *testing.T, m *Module, agent string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		queued := false
		for _, p := range m.tasks {
			queued = queued || (p.agent == agent && !p.delivered)
		}
		m.mu.Unlock()
		if queued {
			return
		}
	}
	t.Fatal("no task queued")
}

// pollWithin polls with a deadline: the task it answers, or none.
func pollWithin(t *testing.T, mux http.Handler, identity agentprotocol.Identity, key []byte, within time.Duration) agentprotocol.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	r := httptest.NewRequest("POST", "/agent/v1/poll", bytes.NewReader([]byte("{}"))).WithContext(ctx)
	agentprotocol.Sign(r, []byte("{}"), identity.Certificate, key)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var task agentprotocol.Task
	if w.Code == 200 {
		json.Unmarshal(w.Body.Bytes(), &task)
	}
	return task
}

// goneOnWrite is an agent that gives up on its poll as the answer is
// written: the answer never reaches it.
type goneOnWrite struct {
	*httptest.ResponseRecorder
	gone context.CancelFunc
}

func (w *goneOnWrite) Write(b []byte) (int, error) {
	w.gone()
	return w.ResponseRecorder.Write(b)
}
