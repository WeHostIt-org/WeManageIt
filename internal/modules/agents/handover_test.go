package agents

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// testHandover are short hand-over bounds for tests.
var testHandover = handover{timeout: 200 * time.Millisecond, offers: 3, lease: 800 * time.Millisecond, every: 20 * time.Millisecond}

// With patient bounds a lost answer is offered again as soon, but a slow
// machine does not make Core give up on an agent that does answer; with
// certain ones it does not offer a task again either.
var (
	patient = handover{timeout: testHandover.timeout, offers: 50, lease: 20 * time.Second, every: testHandover.every}
	certain = handover{timeout: 20 * time.Second, offers: 3, lease: 20 * time.Second, every: testHandover.every}
)

// bind sets Core's hand-over bounds for the operations started from now on,
// until the test ends.
func bind(t *testing.T, m *Module, h handover) {
	set := func(h handover) (was handover) {
		m.mu.Lock()
		defer m.mu.Unlock()
		was, m.handover = m.handover, h
		return was
	}
	was := set(h)
	t.Cleanup(func() { set(was) })
}

// outcome is what the caller of an operation got.
type outcome struct {
	body string
	err  error
}

// runOp runs an operation that changes the server (a Compose run of
// project) and returns where its outcome arrives.
func runOp(m *Module, agent, project string) chan outcome {
	done := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var out bytes.Buffer
		err := m.Compose(ctx, agent, "up", project, "services: {}", &out)
		done <- outcome{out.String(), err}
	}()
	return done
}

// waitOutcome waits for an operation's outcome.
func waitOutcome(t *testing.T, done chan outcome) outcome {
	t.Helper()
	select {
	case o := <-done:
		return o
	case <-time.After(time.Minute):
		t.Fatal("the caller is still waiting")
		return outcome{}
	}
}

// sim is a model of one agent process, of one generation, as far as Core's
// hand-over is concerned. runs counts, by task ID, the times the
// operation's effect happened, across restarts.
type sim struct {
	t        *testing.T
	mux      http.Handler
	identity agentprotocol.Identity
	key      ed25519.PrivateKey
	gen      generation
	instance string
	memory   map[string]bool
	disk     map[string]bool
	runs     map[string]int
}

// generation is an agent generation.
type generation int

const (
	// noMemory agents (before 1.19) run every task they are given.
	noMemory generation = iota
	// memoryOnly agents (1.19 to 1.25) remember task IDs until they restart.
	memoryOnly
	// onDisk agents (from 1.26, before SafeReoffer) remember them on disk.
	onDisk
	// safe agents report SafeReoffer: they keep IDs on disk and run nothing
	// before Core confirmed their first lease.
	safe
)

func (g generation) String() string {
	return [...]string{"no memory", "memory only", "on disk", "safe re-offer"}[g]
}

func newSim(t *testing.T, m *Module, mux http.Handler, token string, g generation) *sim {
	t.Helper()
	identity, key := enroll(t, mux, token, "sim-"+strings.ReplaceAll(g.String(), " ", "-")+"-"+platform.ID()[:8])
	return &sim{t: t, mux: mux, identity: identity, key: key, gen: g, instance: platform.ID(), memory: map[string]bool{}, disk: map[string]bool{}, runs: map[string]int{}}
}

// send makes a signed request; within bounds a poll.
func (s *sim) send(action string, in any, within time.Duration) (int, []byte) {
	body, _ := json.Marshal(in)
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	r := httptest.NewRequest("POST", "/agent/v1/"+action, bytes.NewReader(body)).WithContext(ctx)
	agentprotocol.Sign(r, body, s.identity.Certificate, s.key)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

// poll asks for a task, as its generation does.
func (s *sim) poll(within time.Duration) agentprotocol.Task {
	var in any = struct{}{}
	if s.gen == safe {
		in = agentprotocol.Poll{Mode: "standard", Instance: s.instance, Capabilities: []string{agentprotocol.SafeReoffer}}
	}
	code, body := s.send("poll", in, within)
	var task agentprotocol.Task
	if code == 200 {
		json.Unmarshal(body, &task)
	}
	return task
}

// offered polls until Core offers a task: one poll can end with nothing
// when the machine is too busy to answer it in time.
func (s *sim) offered() agentprotocol.Task {
	s.t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); {
		if task := s.poll(30 * time.Second); task.ID != "" {
			return task
		}
	}
	s.t.Fatalf("%s: no task offered within a minute", s.gen)
	return agentprotocol.Task{}
}

// instanceID is what the process sends as its instance: older ones none.
func (s *sim) instanceID() string {
	if s.gen == safe {
		return s.instance
	}
	return ""
}

func (s *sim) lease(id string) int {
	code, _ := s.send("lease", agentprotocol.Lease{ID: id, Instance: s.instanceID()}, 30*time.Second)
	return code
}

func (s *sim) result(id string, sequence int) int {
	code, _ := s.send("result", agentprotocol.Result{ID: id, Sequence: sequence, Status: 200, Body: []byte("done"), Done: true, Instance: s.instanceID()}, 30*time.Second)
	return code
}

// take is what the process does with a task it received: whether the
// operation's effect happens.
func (s *sim) take(task agentprotocol.Task) bool {
	return s.accept(task) && s.run(task)
}

// accept is whether the process takes a task it received: it is not one
// its generation remembers.
func (s *sim) accept(task agentprotocol.Task) bool {
	switch s.gen {
	case memoryOnly:
		if s.memory[task.ID] {
			return false
		}
	case onDisk, safe:
		if s.memory[task.ID] || s.disk[task.ID] {
			return false
		}
		s.disk[task.ID] = true
	}
	s.memory[task.ID] = true
	return true
}

// run runs an accepted task: older agents at once (and confirm it with
// their first lease), a safe one only once Core confirmed it.
func (s *sim) run(task agentprotocol.Task) bool {
	if s.gen == safe && s.lease(task.ID) != 200 {
		return false
	}
	s.runs[task.ID]++
	if s.gen != safe {
		s.lease(task.ID)
	}
	return true
}

// restart starts a new process: memory and instance are new, the disk
// stays.
func (s *sim) restart() {
	s.memory, s.instance = map[string]bool{}, platform.ID()
}

// total is the number of times the effect happened.
func (s *sim) total() int {
	n := 0
	for _, r := range s.runs {
		n += r
	}
	return n
}

// check holds the invariant: the operation's effect happened at most
// once; Core says it did not run only when it did not; a failure after
// it ran says its outcome is unknown; success means it ran once.
func (s *sim) check(o outcome) {
	s.t.Helper()
	runs := s.total()
	for id, n := range s.runs {
		if n > 1 {
			s.t.Fatalf("%s: task %s ran %d times", s.gen, id, n)
		}
	}
	switch {
	case o.err == nil && runs != 1:
		s.t.Fatalf("%s: succeeded with %d runs", s.gen, runs)
	case o.err != nil && strings.Contains(o.err.Error(), "did not run") && runs != 0:
		s.t.Fatalf("%s: Core said it did not run, but it ran: %v", s.gen, o.err)
	case o.err != nil && runs > 0 && !strings.Contains(o.err.Error(), "outcome is unknown"):
		s.t.Fatalf("%s: it ran, and Core failed it without saying its outcome is unknown: %v", s.gen, o.err)
	}
}

// serveUntil polls and runs what it is given, with act choosing what
// happens to each task received, until the operation ends.
func (s *sim) serveUntil(done chan outcome, act func(task agentprotocol.Task)) outcome {
	s.t.Helper()
	deadline := time.Now().Add(time.Minute)
	// Longer after each poll that got nothing: on a busy machine a short one
	// ends before Core can answer it.
	within := 50 * time.Millisecond
	for time.Now().Before(deadline) {
		select {
		case o := <-done:
			return o
		default:
		}
		if task := s.poll(within); task.ID != "" {
			act(task)
			continue
		}
		within = min(2*within, 2*time.Second)
	}
	s.t.Fatalf("%s: the caller is still waiting", s.gen)
	return outcome{}
}

// TestHandoverMatrix runs Core against every agent generation through a
// lost poll answer, a slow Core (the agent's first lease arrives late), a
// lost final result, an agent restart and a Core restart, and holds the
// invariant (check) in each.
func TestHandoverMatrix(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	m.handover = testHandover
	for _, g := range []generation{noMemory, memoryOnly, onDisk, safe} {
		s := newSim(t, m, mux, token, g)
		project := func(scenario string) string { return fmt.Sprintf("%s-%d", scenario, g) }

		t.Run(g.String()+"/lost poll answer", func(t *testing.T) {
			s.t, s.runs = t, map[string]int{}
			if g == safe { // older agents are waited for as long as the lease
				bind(t, m, patient)
			}
			done := runOp(m, s.identity.ID, project("lost"))
			waitQueued(t, m, s.identity.ID)
			s.poll(time.Second) // the answer never reaches the process
			o := s.serveUntil(done, func(task agentprotocol.Task) {
				if s.take(task) {
					s.result(task.ID, 0)
				}
			})
			s.check(o)
			if g == safe && o.err != nil {
				t.Fatalf("a safe agent did not get the task again: %v", o.err)
			}
			if g != safe && (o.err == nil || !strings.Contains(o.err.Error(), "outcome is unknown")) {
				t.Fatalf("an older agent's lost hand-over: %+v", o)
			}
		})

		t.Run(g.String()+"/slow core", func(t *testing.T) {
			s.t, s.runs = t, map[string]int{}
			// Bounds far beyond the late lease, so that a loaded runner cannot
			// make Core give up on it.
			bind(t, m, patient)
			done := runOp(m, s.identity.ID, project("slow"))
			o := s.serveUntil(done, func(task agentprotocol.Task) {
				if !s.accept(task) {
					return // offered again while its lease is on the way
				}
				// Its first lease reaches Core only after the hand-over
				// timeout; meanwhile it polls on.
				go func() {
					time.Sleep(2 * testHandover.timeout)
					if s.run(task) {
						s.result(task.ID, 0)
					}
				}()
			})
			s.check(o)
			if o.err != nil {
				t.Fatalf("a slow Core failed the operation: %v", o.err)
			}
		})

		t.Run(g.String()+"/lost final result", func(t *testing.T) {
			s.t, s.runs = t, map[string]int{}
			done := runOp(m, s.identity.ID, project("result"))
			o := s.serveUntil(done, func(task agentprotocol.Task) {
				if !s.take(task) {
					return
				}
				if g != safe {
					return // its result is lost, and it does not send it again
				}
				// Core took it, but the answer was lost: sent again with
				// the same sequence, it is 409, which says it got through.
				s.result(task.ID, 0)
				if code := s.result(task.ID, 0); code != 409 && code != 410 {
					t.Errorf("a result sent again: %d", code)
				}
			})
			s.check(o)
		})

		t.Run(g.String()+"/agent restart", func(t *testing.T) {
			s.t, s.runs = t, map[string]int{}
			done := runOp(m, s.identity.ID, project("restart"))
			o := s.serveUntil(done, func(task agentprotocol.Task) {
				s.take(task)
				s.restart() // before its result: no lease or result follows
			})
			s.check(o)
		})

		t.Run(g.String()+"/agent restart before its lease", func(t *testing.T) {
			s.t, s.runs = t, map[string]int{}
			done := runOp(m, s.identity.ID, project("early"))
			o := s.serveUntil(done, func(task agentprotocol.Task) {
				if g == safe && !s.disk[task.ID] {
					s.disk[task.ID] = true // saved, then the process ends
					s.restart()
					return
				}
				if s.take(task) {
					s.result(task.ID, 0)
				}
			})
			s.check(o)
		})

		t.Run(g.String()+"/core restart", func(t *testing.T) {
			s.t, s.runs = t, map[string]int{}
			// On a busy machine the task can end on its own (its hand-over
			// runs out) before Core "restarts"; then there is nothing to
			// restart away, so the case is tried again with a new task.
			var task agentprotocol.Task
			for attempt := 1; ; attempt++ {
				done := runOp(m, s.identity.ID, project("core"))
				waitQueued(t, m, s.identity.ID)
				task = s.poll(10 * time.Second)
				if task.ID == "" {
					t.Fatal("no task offered within 10 seconds")
				}
				// Core restarts: what it had in memory is gone.
				m.mu.Lock()
				p := m.tasks[task.ID]
				delete(m.tasks, task.ID)
				m.mu.Unlock()
				if p != nil {
					p.fail(fmt.Errorf("Core restarted"))
					<-done
					break
				}
				o := <-done
				if attempt == 5 {
					t.Fatalf("the task ended before Core could restart, 5 times; last outcome %+v", o)
				}
				t.Logf("the task ended before Core could restart (%+v); trying again", o)
			}
			if s.take(task) && g == safe {
				t.Fatal("a safe agent ran a task Core no longer had")
			}
			if code := s.result(task.ID, 0); code != 410 {
				t.Fatalf("a result for a task Core no longer has: %d", code)
			}
		})
	}
}

// TestHandoverAndLease covers a safe agent's hand-over: a lost answer is
// offered again with the same ID, a confirmed task never is, a lease from
// another process is refused, an agent that never confirms ends the wait
// after a bounded number of offers as not run, and a lease that stops ends
// it with its outcome unknown.
func TestHandoverAndLease(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	bind(t, m, patient)
	s := newSim(t, m, mux, token, safe)

	// A lost hand-over is offered again, here to another process of the
	// same agent; the first process is refused when it confirms late.
	done := runOp(m, s.identity.ID, "lost")
	waitQueued(t, m, s.identity.ID)
	first := s.offered()
	old := s.instance
	s.restart()
	again := s.offered()
	if again.ID != first.ID {
		t.Fatalf("offered again %+v, first %+v", again, first)
	}
	if code := s.lease(again.ID); code != 200 {
		t.Fatalf("lease: %d", code)
	}
	if code, _ := s.send("lease", agentprotocol.Lease{ID: first.ID, Instance: old}, 30*time.Second); code != 410 {
		t.Fatalf("the first process's late lease: %d", code)
	}
	// Confirmed tasks are never offered again.
	if o := s.poll(2 * testHandover.timeout); o.ID != "" {
		t.Fatalf("a confirmed task was offered again: %+v", o)
	}
	s.result(again.ID, 0)
	if o := waitOutcome(t, done); o.err != nil || o.body != "done" {
		t.Fatalf("after a lost hand-over: %+v", o)
	}

	// Its lease then stops: the caller gets an error saying the outcome is
	// unknown instead of waiting for the task's deadline, and a lease that
	// comes later is refused.
	stops := certain
	stops.lease = testHandover.lease
	bind(t, m, stops)
	done = runOp(m, s.identity.ID, "stopped")
	waitQueued(t, m, s.identity.ID)
	taken := s.offered()
	s.lease(taken.ID)
	o := waitOutcome(t, done)
	if o.err == nil || !strings.Contains(o.err.Error(), "stopped reporting") || !strings.Contains(o.err.Error(), "outcome is unknown") || strings.Contains(o.err.Error(), "try again") {
		t.Fatalf("after a lost lease: %+v", o)
	}
	if code := s.lease(taken.ID); code != 410 {
		t.Fatalf("a lease after Core gave up: %d", code)
	}

	// An agent that never confirms: a bounded number of offers, and then
	// it did not run.
	bind(t, m, testHandover)
	done = runOp(m, s.identity.ID, "never")
	for i := 0; i < testHandover.offers; i++ {
		waitQueued(t, m, s.identity.ID)
		s.offered()
	}
	if o := waitOutcome(t, done); o.err == nil || !strings.Contains(o.err.Error(), "did not confirm") || !strings.Contains(o.err.Error(), "did not run") {
		t.Fatalf("never confirmed: %+v", o)
	}
}

// TestPollsThatAreGone: a poll whose request is gone takes nothing and
// uses up no offer; one that goes as it is answered gives the task back at
// once without using up an offer, and the next offer counts. (A review's
// proof: polls the agent had given up on each used up an offer, so the one
// real hand-over failed after a single timeout.)
func TestPollsThatAreGone(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	bind(t, m, patient)
	s := newSim(t, m, mux, token, safe)
	body, _ := json.Marshal(agentprotocol.Poll{Mode: "standard", Instance: s.instance, Capabilities: []string{agentprotocol.SafeReoffer}})
	deadPoll := func(onWrite bool) *httptest.ResponseRecorder {
		gone, cancel := context.WithCancel(context.Background())
		defer cancel()
		if !onWrite {
			cancel()
		}
		r := httptest.NewRequest("POST", "/agent/v1/poll", bytes.NewReader(body)).WithContext(gone)
		agentprotocol.Sign(r, body, s.identity.Certificate, s.key)
		w := &goneOnWrite{httptest.NewRecorder(), cancel}
		mux.ServeHTTP(w, r)
		return w.ResponseRecorder
	}
	done := runOp(m, s.identity.ID, "gone")
	waitQueued(t, m, s.identity.ID)
	for i := 0; i < 5; i++ {
		if w := deadPoll(false); strings.Contains(w.Body.String(), "compose") {
			t.Fatal("a poll that was already gone took the task")
		}
	}
	for i := 0; i < 5; i++ {
		deadPoll(true)
		waitQueued(t, m, s.identity.ID) // given back at once
	}
	m.mu.Lock()
	for _, p := range m.tasks {
		if p.offers != 0 {
			t.Errorf("polls that were gone used up %d offers", p.offers)
		}
	}
	m.mu.Unlock()
	// The real poll gets it; without a confirmation it is offered again.
	real := s.offered()
	again := s.offered()
	if real.ID == "" || again.ID != real.ID {
		t.Fatalf("real %q, again %q", real.ID, again.ID)
	}
	s.lease(again.ID)
	s.result(again.ID, 0)
	if o := waitOutcome(t, done); o.err != nil {
		t.Fatal(o.err)
	}
}

// TestOlderAgentsDoubt: an agent that cannot be offered a task again gets
// it once; when it does not confirm it, the operation fails with its
// outcome unknown, and the same operation on that server waits until the
// agent reports on the first one (or its grace is over).
func TestOlderAgentsDoubt(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	// The lease is also how long Core waits for an older agent to confirm,
	// and then how long it doubts.
	doubts := testHandover
	doubts.lease = 4 * time.Second
	bind(t, m, doubts)
	s := newSim(t, m, mux, token, onDisk)
	done := runOp(m, s.identity.ID, "doubt")
	waitQueued(t, m, s.identity.ID)
	lost := s.offered()
	if again := s.poll(2 * testHandover.timeout); again.ID != "" {
		t.Fatal("an older agent was offered a task again")
	}
	if o := waitOutcome(t, done); o.err == nil || !strings.Contains(o.err.Error(), "outcome is unknown") {
		t.Fatalf("an older agent's lost hand-over: %+v", o)
	}
	// The same operation waits while the first may still run.
	bind(t, m, certain)
	retry := runOp(m, s.identity.ID, "doubt")
	time.Sleep(testHandover.lease / 2)
	m.mu.Lock()
	queued := len(m.tasks)
	m.mu.Unlock()
	if queued != 0 {
		t.Fatal("the same operation was queued while the first one may still run")
	}
	// The agent reports the first one's end (Core answers 410): the retry
	// goes ahead.
	if code := s.result(lost.ID, 0); code != 410 {
		t.Fatalf("late result: %d", code)
	}
	waitQueued(t, m, s.identity.ID)
	task := s.offered()
	s.take(task)
	s.result(task.ID, 0)
	if o := waitOutcome(t, retry); o.err != nil {
		t.Fatal(o.err)
	}
}

// TestQueuedWakesOnlyItsAgent: a task queued for one agent wakes that
// agent's polls, not every agent's.
func TestQueuedWakesOnlyItsAgent(t *testing.T) {
	m, mux := fixture(t)
	_, token := key(t, mux, 0)
	bind(t, m, certain)
	a := newSim(t, m, mux, token, safe)
	b := newSim(t, m, mux, token, safe)
	m.mu.Lock()
	wakeA, wakeB := m.pollWake(a.identity.ID), m.pollWake(b.identity.ID)
	m.mu.Unlock()
	done := runOp(m, a.identity.ID, "wake")
	waitQueued(t, m, a.identity.ID)
	select {
	case <-wakeA:
	default:
		t.Fatal("its agent was not woken")
	}
	select {
	case <-wakeB:
		t.Fatal("another agent was woken")
	default:
	}
	task := a.offered()
	a.take(task)
	a.result(task.ID, 0)
	if o := waitOutcome(t, done); o.err != nil {
		t.Fatal(o.err)
	}
}

// waitQueued waits until a task for the agent is queued.
func waitQueued(t *testing.T, m *Module, agent string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		m.mu.Lock()
		queued := false
		for _, p := range m.tasks {
			queued = queued || (p.agent == agent && !p.delivered && p.ctx.Err() == nil)
		}
		m.mu.Unlock()
		if queued {
			return
		}
	}
	t.Fatal("no task queued")
}

// pollWithin polls as an older agent, with a deadline: the task it
// answers, or none.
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

// TestDoubtKey: an operation that ended with its outcome unknown holds up
// the same operation on that server, not a different one of the same kind
// (another backup, another Host Script) or another tenant's; a terminal
// holds up nothing. (A review's proof: the key ignored the task's body.)
func TestDoubtKey(t *testing.T) {
	m := &Module{handover: handover{timeout: time.Second, offers: 4, lease: 2 * time.Second, every: 20 * time.Millisecond}}
	h := m.bounds()
	for _, c := range []struct{ kind, first, other string }{
		{"terminal", `{"Mode":"shell"}`, `{"Mode":"exec","Container":"web"}`},
		{"backup", `{"volume":"db"}`, `{"volume":"media"}`},
		{agentprotocol.HostScriptTask, `{"name":"a"}`, `{"name":"b"}`},
	} {
		ctx, cancel := context.WithCancelCause(context.Background())
		first := agentprotocol.Task{ID: "t-" + c.kind, Kind: c.kind, Body: json.RawMessage(c.first)}
		p := &pending{agent: "srv", task: first, ctx: ctx, cancel: func() { cancel(nil) }, fail: cancel, acked: true, delivered: true}
		m.offline(p, h) // the server went offline during it
		held := func(task agentprotocol.Task) bool {
			wait, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer stop()
			return m.awaitDoubt(wait, "srv", task) != nil
		}
		if held(agentprotocol.Task{Kind: c.kind, Body: json.RawMessage(c.other)}) {
			t.Errorf("%s: a different %s on the same server was held up", c.kind, c.kind)
		}
		if held(agentprotocol.Task{Kind: c.kind, Body: json.RawMessage(c.first), Tenant: "7"}) {
			t.Errorf("%s: another tenant's was held up", c.kind)
		}
		if same := held(agentprotocol.Task{Kind: c.kind, Body: json.RawMessage(c.first)}); same != (c.kind != "terminal") {
			t.Errorf("%s: the same operation held up: %v", c.kind, same)
		}
	}
}

// TestDoubtsSwept: the supervisor drops doubts whose time is over, and
// their task IDs.
func TestDoubtsSwept(t *testing.T) {
	m := &Module{doubts: map[string]time.Time{"old": time.Now().Add(-time.Second), "new": time.Now().Add(time.Hour)}, doubtOf: map[string]string{"a": "old", "b": "new"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.supervise(&pending{ctx: ctx}, testHandover)
	if len(m.doubts) != 1 || len(m.doubtOf) != 1 || m.doubtOf["b"] != "new" {
		t.Fatalf("doubts %v, by task %v", m.doubts, m.doubtOf)
	}
}

// TestTerminalRefusalIsNoConfirmation: an older agent's refusal of a task
// ID it already accepted confirms the task, except a terminal's, which
// only its WebSocket confirms.
func TestTerminalRefusalIsNoConfirmation(t *testing.T) {
	for _, kind := range []string{"terminal", "compose"} {
		ctx, cancel := context.WithCancel(context.Background())
		p := &pending{agent: "srv", task: agentprotocol.Task{ID: "t", Kind: kind}, ctx: ctx, cancel: cancel, delivered: true}
		m := &Module{tasks: map[string]*pending{"t": p}}
		w := httptest.NewRecorder()
		m.result(w, httptest.NewRequest("POST", "/agent/v1/result", nil), "srv", agentprotocol.Result{ID: "t", Status: 403, Error: "The agent refused this task: " + duplicateRefusal, Done: true})
		cancel()
		if w.Code != 200 || p.acked != (kind != "terminal") {
			t.Fatalf("%s: %d, confirmed %v", kind, w.Code, p.acked)
		}
	}
}
