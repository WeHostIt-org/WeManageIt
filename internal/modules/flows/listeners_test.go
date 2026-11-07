package flows

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// protoResources is a fake Connection Resource of a protocol node, saved
// by an administrator so its loopback test server may be dialled.
func protoResources(kind string, values map[string]any) *fakeResources {
	return &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: kind + "-test", Type: kind, Values: values, AdminSaved: true}}}
}

// testListener runs a listener trigger node with fake resources; its
// runs are the items start receives.
type testListener struct {
	t      *testing.T
	items  chan map[string]any
	up     chan struct{}
	done   chan error
	cancel context.CancelFunc
	// busy makes start report the Flow's run slots taken this many times.
	mu      sync.Mutex
	busy    int
	fail    error
	endOnce sync.Once
	result  error
}

func startListener(t *testing.T, f *fakeResources, typ string, params map[string]any) *testListener {
	t.Helper()
	return startListenerWith(t, f, typ, params, nil)
}

func startListenerWith(t *testing.T, f *fakeResources, typ string, params map[string]any, setup func(*testListener)) *testListener {
	t.Helper()
	n := Node{ID: "node", Name: "Trigger", Type: typ, Parameters: params, Credentials: map[string]string{"credential": "res"}}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	r.actor = platform.User{ID: "u1", Username: "dev", Role: "developer"}
	r.m.Resources, r.m.Credentials = f, f
	r.m.testSettings = &Settings{}
	tl := &testListener{t: t, items: make(chan map[string]any, 100), up: make(chan struct{}), done: make(chan error, 1)}
	if setup != nil {
		setup(tl)
	}
	var once sync.Once
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", creds: &nodeCreds{}}
	l := &listenCall{NodeCall: c, connected: func() { once.Do(func() { close(tl.up) }) }, start: func(ctx context.Context, item map[string]any) error {
		tl.mu.Lock()
		defer tl.mu.Unlock()
		if tl.busy > 0 {
			tl.busy--
			return jobs.ErrBusy
		}
		if tl.fail != nil {
			return tl.fail
		}
		tl.items <- item
		return nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	tl.cancel = cancel
	go func() {
		err := nodeTypes[typ].(listenerNode).listen(ctx, l)
		r.credentialsDone(context.Background(), c.creds, err)
		tl.done <- err
	}()
	t.Cleanup(func() { tl.stop() })
	return tl
}

// ready waits for the listener to connect.
func (tl *testListener) ready() {
	tl.t.Helper()
	select {
	case <-tl.up:
	case err := <-tl.done:
		tl.endOnce.Do(func() { tl.result = err })
		tl.t.Fatalf("the listener ended before it connected: %v", err)
	case <-time.After(20 * time.Second):
		tl.t.Fatal("the listener did not connect")
	}
}

// next waits for the next run's item.
func (tl *testListener) next() map[string]any {
	tl.t.Helper()
	select {
	case it := <-tl.items:
		return it
	case err := <-tl.done:
		tl.endOnce.Do(func() { tl.result = err })
		tl.t.Fatalf("the listener ended: %v", err)
	case <-time.After(20 * time.Second):
		tl.t.Fatal("no run started")
	}
	return nil
}

// none checks that no run starts for a while.
func (tl *testListener) none(d time.Duration) {
	tl.t.Helper()
	select {
	case it := <-tl.items:
		tl.t.Fatalf("a run started with %v", it)
	case <-time.After(d):
	}
}

// stop stops the listener and returns how it ended.
func (tl *testListener) stop() error {
	tl.cancel()
	return tl.ended()
}

// ended waits for the listener to end and returns how it did.
func (tl *testListener) ended() error {
	tl.endOnce.Do(func() {
		select {
		case tl.result = <-tl.done:
		case <-time.After(20 * time.Second):
			tl.t.Error("the listener did not end")
		}
	})
	return tl.result
}

func TestListenerEmit(t *testing.T) {
	busy := 3
	var got []map[string]any
	l := &listenCall{start: func(_ context.Context, item map[string]any) error {
		if busy > 0 {
			busy--
			return jobs.ErrBusy
		}
		got = append(got, item)
		return nil
	}}
	// While the Flow's slots are taken the message waits, then starts.
	if err := l.emit(context.Background(), map[string]any{"payload": "a"}); err != nil || len(got) != 1 || busy != 0 || l.messages != 1 {
		t.Fatalf("emit: %v %v busy=%d", err, got, busy)
	}
	// A listener asked to stop gives up waiting.
	busy = 1000
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := l.emit(ctx, map[string]any{"payload": "b"}); !errors.Is(err, context.DeadlineExceeded) || len(got) != 1 {
		t.Fatalf("a stopped emit: %v %v", err, got)
	}
	// Other errors come back at once.
	boom := errors.New("boom")
	l.start = func(context.Context, map[string]any) error { return boom }
	if err := l.emit(context.Background(), map[string]any{}); !errors.Is(err, boom) {
		t.Fatalf("emit: %v", err)
	}
	// At most listenRate runs start each second.
	n := 0
	l.start = func(context.Context, map[string]any) error { n++; return nil }
	began := time.Now()
	for range 5 {
		_ = l.emit(context.Background(), map[string]any{})
	}
	if d := time.Since(began); d < 4*time.Second/listenRate {
		t.Fatalf("5 runs started in %s", d)
	}
}

func TestBoundItemAndPayloads(t *testing.T) {
	big := strings.Repeat("x", maxItemBytes)
	it := boundItem(map[string]any{"topic": "t", "payload": big})
	if it["payload"] != nil || it["payloadTooLarge"] != true || it["payloadBytes"].(int) < maxItemBytes || it["topic"] != "t" {
		t.Fatalf("a large payload: %v", it["payloadTooLarge"])
	}
	small := map[string]any{"payload": "ok"}
	if got := boundItem(small); got["payload"] != "ok" || got["payloadTooLarge"] != nil {
		t.Fatalf("a small payload: %v", got)
	}
	if v := decodePayload([]byte(`{"a":1}`), true).(map[string]any); v["a"] != 1.0 {
		t.Fatalf("JSON: %v", v)
	}
	if v := decodePayload([]byte(`{"a":1}`), false); v != `{"a":1}` {
		t.Fatalf("unparsed: %v", v)
	}
	if v := decodePayload([]byte{0xff, 0x00}, true).(map[string]any); v["base64"] != "/wA=" {
		t.Fatalf("binary: %v", v)
	}
	for _, c := range []struct {
		in   any
		want string
	}{{"text", "text"}, {map[string]any{"base64": "/wA="}, "\xff\x00"}, {map[string]any{"a": 1.0}, `{"a":1}`}, {3.0, "3"}, {nil, ""}} {
		b, err := encodePayload(c.in)
		if err != nil || string(b) != c.want {
			t.Fatalf("encode %v: %q %v", c.in, b, err)
		}
	}
	if _, err := encodePayload(map[string]any{"base64": "%%"}); err == nil {
		t.Fatal("bad base64 was sent")
	}
}

func TestListenerHash(t *testing.T) {
	f := Flow{WorkspaceID: "ws", UpdatedBy: "dev"}
	n := Node{ID: "n", Type: "trigger.redis", Parameters: map[string]any{"channels": []any{"a"}}, Credentials: map[string]string{"credential": "r1"}}
	h := listenerHash(f, n)
	moved := n
	moved.Position = [2]float64{10, 20}
	moved.Name = "Renamed"
	if listenerHash(f, moved) != h {
		t.Fatal("moving or renaming a node restarts its listener")
	}
	other := n
	other.Credentials = map[string]string{"credential": "r2"}
	if listenerHash(f, other) == h {
		t.Fatal("a new resource keeps the listener")
	}
	f.UpdatedBy = "ops"
	if listenerHash(f, n) == h {
		t.Fatal("a new owner keeps the listener")
	}
}

func TestListenerTriggerItems(t *testing.T) {
	c := &NodeCall{Inputs: [][]Item{{{JSON: map[string]any{listenItemsKey: []any{map[string]any{"payload": "x"}}}}}}}
	if out := listenerTrigger(c); len(out[0]) != 1 || out[0][0].JSON["payload"] != "x" {
		t.Fatalf("listener items: %v", out)
	}
	c = &NodeCall{Inputs: [][]Item{{{JSON: map[string]any{}}}}}
	if out := listenerTrigger(c); len(out[0]) != 1 {
		t.Fatalf("a test run: %v", out)
	}
}

func TestProtocolNodesSkipEvaluations(t *testing.T) {
	for typ := range protocolTypes {
		if !reachesOut(&Node{Type: typ}) {
			t.Errorf("%s runs in evaluations", typ)
		}
	}
}

// checkProblemsJSON is checkProblems with JSON parameters.
func checkProblemsJSON(t *testing.T, typ, params string) string {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		t.Fatal(err)
	}
	return checkProblems(typ, p)
}
