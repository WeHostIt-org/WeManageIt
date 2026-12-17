package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// oldCore is a Core from before safe re-offers, as far as the hand-over
// goes. With leases it is the Core of the first hand-over fix: it offers a
// task again, with the same ID, until a lease or a result arrives, and
// takes a lease from any process. Without, it is a Core from before
// leases (404), which never offers a task again. It counts the times each
// task ran: a result with sequence 0 that is not a retry is a run.
type oldCore struct {
	leases bool
	mu     sync.Mutex
	tasks  map[string]*oldTask
	// delay is how long every request takes (a slow Core); reoffer how
	// long an unconfirmed task waits before it is offered again.
	delay, reoffer time.Duration
	// loseAnswers poll answers and loseResults result answers are lost.
	loseAnswers, loseResults int
	// gone is set once Core restarted: it knows no task.
	gone bool
	// goneOnLease restarts Core at the first lease; afterGone counts the
	// results sent after it restarted.
	goneOnLease bool
	afterGone   int
}

type oldTask struct {
	task                 agentprotocol.Task
	offered              time.Time
	confirmed, done      bool
	sequence, lost, runs int
}

func newOldCore(leases bool, ids ...string) *oldCore {
	c := &oldCore{leases: leases, tasks: map[string]*oldTask{}, reoffer: 100 * time.Millisecond}
	for _, id := range ids {
		c.tasks[id] = &oldTask{task: agentprotocol.Task{ID: id, Kind: "probe", Deadline: time.Now().Add(time.Hour)}, lost: -1}
	}
	return c
}

func (c *oldCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case <-time.After(c.delay):
	case <-r.Context().Done():
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/poll"):
		for _, t := range c.tasks {
			if c.gone || t.done || t.confirmed || (!t.offered.IsZero() && (!c.leases || time.Since(t.offered) < c.reoffer)) {
				continue
			}
			t.offered = time.Now()
			if c.loseAnswers > 0 {
				c.loseAnswers--
				break
			}
			json.NewEncoder(w).Encode(t.task)
			return
		}
		c.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		c.mu.Lock()
		w.WriteHeader(http.StatusNoContent)
	case strings.HasSuffix(r.URL.Path, "/lease"):
		var in agentprotocol.Lease
		json.NewDecoder(r.Body).Decode(&in)
		t := c.tasks[in.ID]
		if c.goneOnLease {
			c.gone = true
		}
		switch {
		case !c.leases:
			w.WriteHeader(http.StatusNotFound)
		case c.gone || t == nil || t.done:
			w.WriteHeader(http.StatusGone)
		default:
			t.confirmed = true
			w.Write([]byte(`{"ok":true}`))
		}
	case strings.HasSuffix(r.URL.Path, "/result"):
		var in agentprotocol.Result
		json.NewDecoder(r.Body).Decode(&in)
		t := c.tasks[in.ID]
		if c.gone {
			c.afterGone++
		}
		switch {
		case c.gone || t == nil:
			w.WriteHeader(http.StatusGone)
		case in.Sequence != t.sequence:
			if in.Sequence == 0 && t.lost != 0 {
				t.runs++ // a second run, not a retry
			}
			if in.Sequence == t.lost {
				t.lost = -1
			}
			w.WriteHeader(http.StatusConflict)
		case t.done:
			w.WriteHeader(http.StatusGone)
		default:
			if in.Sequence == 0 {
				t.runs++
			}
			t.sequence++
			t.confirmed, t.done = true, in.Done
			if c.loseResults > 0 {
				c.loseResults--
				t.lost = in.Sequence
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Write([]byte(`{"ok":true}`))
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// task returns a task's state.
func (c *oldCore) task(id string) oldTask {
	c.mu.Lock()
	defer c.mu.Unlock()
	return *c.tasks[id]
}

// serveOld serves an agent process for core until the test ends or stop
// is called; state is its state file, shared by its restarts.
func serveOld(t *testing.T, core *httptest.Server, state string) (stop func()) {
	t.Helper()
	c := testClient(t, nil)
	if state != "" {
		c.config.StateFile = state
		c.loadSeen()
	}
	c.config.Core, c.http = core.URL, core.Client()
	c.hostScripts, c.tenantSlots = make(chan struct{}, 1), make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.serve(ctx, "standard") }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// TestNewAgentWithOlderCore runs the agent against a Core from before safe
// re-offers through a lost poll answer, a slow
// Core, a lost final result, an agent restart and a Core restart: a task
// never runs twice, and a task Core no longer has is not started.
func TestNewAgentWithOlderCore(t *testing.T) {
	shortLease(t)
	// Every Core since 1.0 has leases; one without (404) is a proxy, tested
	// in TestLeaseNotRenewedBy404.
	for _, leases := range []bool{true} {
		name := "without leases"
		if leases {
			name = "with leases"
		}
		finished := func(t *testing.T, core *oldCore, id string) oldTask {
			t.Helper()
			waitFor(t, 10*time.Second, func() bool { return core.task(id).done })
			task := core.task(id)
			if task.runs > 1 {
				t.Fatalf("task ran %d times", task.runs)
			}
			return task
		}

		t.Run(name+"/lost poll answer", func(t *testing.T) {
			core := newOldCore(leases, "lost")
			core.loseAnswers = 1
			server := httptest.NewTLSServer(core)
			defer server.Close()
			serveOld(t, server, "")
			if !leases {
				// That Core never offers it again: it does not run.
				time.Sleep(300 * time.Millisecond)
				if core.task("lost").runs != 0 {
					t.Fatal("ran a task whose hand-over was lost")
				}
				return
			}
			if task := finished(t, core, "lost"); task.runs != 1 {
				t.Fatalf("runs %d", task.runs)
			}
		})

		t.Run(name+"/slow core", func(t *testing.T) {
			core := newOldCore(leases, "slow")
			core.delay = 150 * time.Millisecond // longer than reoffer: offered again before the lease arrives
			server := httptest.NewTLSServer(core)
			defer server.Close()
			serveOld(t, server, "")
			if task := finished(t, core, "slow"); task.runs != 1 {
				t.Fatalf("runs %d", task.runs)
			}
		})

		t.Run(name+"/lost final result", func(t *testing.T) {
			core := newOldCore(leases, "result")
			core.loseResults = 1
			server := httptest.NewTLSServer(core)
			defer server.Close()
			serveOld(t, server, "")
			finished(t, core, "result")
			// The agent sends it again until an answer reaches it.
			waitFor(t, 10*time.Second, func() bool { return core.task("result").lost == -1 })
			if task := core.task("result"); task.runs != 1 || task.lost != -1 {
				t.Fatalf("runs %d, result sent again: %v", task.runs, task.lost == -1)
			}
		})

		t.Run(name+"/agent restart", func(t *testing.T) {
			core := newOldCore(leases, "restart")
			server := httptest.NewTLSServer(core)
			defer server.Close()
			state := t.TempDir() + "/identity.json"
			stop := serveOld(t, server, state)
			finished(t, core, "restart")
			stop()
			// The Core offers it again (it missed the confirmation); the
			// restarted agent remembers it from its disk.
			core.mu.Lock()
			core.tasks["restart"].done, core.tasks["restart"].confirmed, core.tasks["restart"].offered = false, false, time.Time{}
			core.mu.Unlock()
			serveOld(t, server, state)
			time.Sleep(300 * time.Millisecond)
			if runs := core.task("restart").runs; runs != 1 {
				t.Fatalf("runs %d after a restart", runs)
			}
		})

		t.Run(name+"/core restart", func(t *testing.T) {
			if !leases {
				return // without leases there is nothing to confirm
			}
			core := newOldCore(leases, "core")
			core.goneOnLease = true // Core restarts before it confirms
			server := httptest.NewTLSServer(core)
			defer server.Close()
			serveOld(t, server, "")
			time.Sleep(300 * time.Millisecond)
			core.mu.Lock()
			defer core.mu.Unlock()
			if core.afterGone != 0 {
				t.Fatal("ran a task Core no longer had")
			}
		})
	}
}
