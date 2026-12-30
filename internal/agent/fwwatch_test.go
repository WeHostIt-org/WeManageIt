package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// frames collects what a watch writes.
type frames struct {
	mu  sync.Mutex
	raw bytes.Buffer
	err error
}

func (f *frames) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return 0, f.err
	}
	return f.raw.Write(p)
}

func (f *frames) list(t *testing.T) []agentprotocol.FirewallFrame {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	d := json.NewDecoder(bytes.NewReader(f.raw.Bytes()))
	var out []agentprotocol.FirewallFrame
	for {
		var x agentprotocol.FirewallFrame
		if err := d.Decode(&x); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
}

func waitFrames(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("waited for " + what)
}

func quickWatch(t *testing.T, tick, read, quiet time.Duration) {
	a, b, c := fwWatchTick, fwWatchRead, fwWatchQuiet
	fwWatchTick, fwWatchRead, fwWatchQuiet = tick, read, quiet
	t.Cleanup(func() { fwWatchTick, fwWatchRead, fwWatchQuiet = a, b, c })
}

func TestWatchFirewall(t *testing.T) {
	quickWatch(t, 5*time.Millisecond, time.Hour, 20*time.Millisecond)
	var mu sync.Mutex
	st := agentprotocol.FirewallState{State: agentprotocol.FirewallOK, Digest: "a", Rules: []agentprotocol.FirewallRule{{Action: "drop"}, {Action: "accept", Packets: 5}}}
	reads, size, asked := 0, int64(10), 0
	read := func() agentprotocol.FirewallState {
		mu.Lock()
		defer mu.Unlock()
		reads++
		out := st
		out.Rules = append([]agentprotocol.FirewallRule{}, st.Rules...)
		return out
	}
	logs := func(cursor string) ([]agentprotocol.FirewallEvent, string, string, int) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		if cursor == "" {
			return nil, "f|1|" + strconv.FormatInt(size, 10), "f", 0
		}
		return []agentprotocol.FirewallEvent{{Action: "block", Source: "203.0.113.9"}}, "f|1|" + strconv.FormatInt(size, 10), "f", 0
	}
	logSize := func(string) int64 { mu.Lock(); defer mu.Unlock(); return size }
	set := func(f func()) { mu.Lock(); f(); mu.Unlock() }
	out, changed := &frames{}, make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watchFirewall(ctx, out, read, logs, logSize, "", changed) }()
	n := func(want int) func() bool { return func() bool { return len(out.list(t)) >= want } }
	waitFrames(t, "the first state", n(1))
	if f := out.list(t)[0]; f.State == nil || f.State.Digest != "a" || f.LogCursor == "" {
		t.Fatalf("%+v", f)
	}
	// Quiet: nothing is sent, and the log is not read while it does not grow.
	time.Sleep(60 * time.Millisecond)
	if len(out.list(t)) != 1 || reads != 1 || asked > 2 {
		t.Fatalf("%d frames, %d reads, %d log reads", len(out.list(t)), reads, asked)
	}
	// Many changes at once are one read.
	set(func() { st.Digest = "b"; st.Rules = st.Rules[:1] })
	for range 5 {
		select {
		case changed <- struct{}{}:
		default:
		}
		time.Sleep(2 * time.Millisecond)
	}
	waitFrames(t, "the changed ruleset", n(2))
	if f := out.list(t)[1]; f.State == nil || f.State.Digest != "b" || reads != 2 {
		t.Fatalf("%+v after %d reads", f, reads)
	}
	// Counters alone come as counters.
	set(func() { st.Rules = []agentprotocol.FirewallRule{{Action: "drop", Packets: 7, Bytes: 70}} })
	changed <- struct{}{}
	waitFrames(t, "the counters", n(3))
	if f := out.list(t)[2]; f.State != nil || len(f.Counters) != 1 || f.Counters[0] != (agentprotocol.FirewallCounter{Rule: 0, Packets: 7, Bytes: 70}) {
		t.Fatalf("%+v", f)
	}
	// Log lines come without another read of the rules.
	set(func() { size = 99 })
	waitFrames(t, "the log lines", n(4))
	if f := out.list(t)[3]; len(f.Events) != 1 || f.State != nil || f.LogCursor != "f|1|99" || reads != 3 {
		t.Fatalf("%+v after %d reads", f, reads)
	}
	// A closed channel only means that the kernel does not say.
	close(changed)
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestWatchFirewallPace: without word from the kernel the next read finds a
// change; an idle watch still says that it reads, a slow one reads less
// often, and one that cannot read ends.
func TestWatchFirewallPace(t *testing.T) {
	quickWatch(t, 2*time.Millisecond, 10*time.Millisecond, time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	out := &frames{}
	slow := agentprotocol.FirewallState{State: agentprotocol.FirewallOK, TookMillis: 0}
	if err := watchFirewall(ctx, out, func() agentprotocol.FirewallState { return slow }, nil, nil, "", nil); err != nil {
		t.Fatal(err)
	}
	if n := len(out.list(t)); n < 4 {
		t.Fatalf("%d frames of an idle watch", n)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel2()
	out, slow.TookMillis = &frames{}, 700
	_ = watchFirewall(ctx2, out, func() agentprotocol.FirewallState { return slow }, nil, nil, "", nil)
	if l := out.list(t); len(l) != 1 || l[0].Every != 7 {
		t.Fatalf("%+v", l)
	}
	out = &frames{}
	bad := agentprotocol.FirewallState{State: agentprotocol.FirewallUnavailable, Message: "no"}
	if err := watchFirewall(context.Background(), out, func() agentprotocol.FirewallState { return bad }, nil, nil, "", nil); err != nil || len(out.list(t)) != 1 {
		t.Fatal(err)
	}
	if err := watchFirewall(context.Background(), &frames{err: errTaskEnded}, func() agentprotocol.FirewallState { return slow }, nil, nil, "", nil); !errors.Is(err, errTaskEnded) {
		t.Fatal(err)
	}
	var c Client
	if err := c.firewallWatch(context.Background(), agentprotocol.Task{Body: []byte(`{"seconds":99999}`)}, out); err != nil || !strings.Contains(out.list(t)[1].State.Message, "-host-root") {
		t.Fatal(err)
	}
}
