package plugins

import (
	"context"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

// A probe without an answer is asked again after a growing pause, a no much
// later, and only a yes is kept.
func TestDenoProbeRetries(t *testing.T) {
	var a ability
	clock := time.Unix(1_000_000, 0)
	now := func() time.Time { return clock }
	reply, asked := unsure, 0
	var limits []time.Duration
	get := func() answer {
		return a.get(context.Background(), now, func(ctx context.Context) answer {
			asked++
			end, _ := ctx.Deadline()
			limits = append(limits, time.Until(end).Round(30*time.Second))
			return reply
		})
	}
	expect := func(what string, want answer, n int) {
		t.Helper()
		if got := get(); got != want || asked != n {
			t.Fatalf("%s: answer %d after %d rounds, not %d after %d", what, got, asked, want, n)
		}
	}
	expect("the first round times out", unsure, 1)
	expect("right after it", unsure, 1)
	pause := probeRetry
	for n := 2; n < 12; n++ {
		clock = clock.Add(pause - time.Millisecond)
		expect("before the pause is over", unsure, n-1)
		clock = clock.Add(time.Millisecond)
		expect("after the pause", unsure, n)
		pause = min(pause*2, probeMaxRetry)
	}
	if limits[0] != probeTimeout || limits[1] != 2*probeTimeout || limits[10] != probeMaxTimeout {
		t.Fatalf("time to answer: %v", limits)
	}
	reply = no
	clock = clock.Add(probeMaxRetry)
	expect("a no", no, 12)
	clock = clock.Add(probeAgain - time.Second)
	expect("while the no counts", no, 12)
	reply = yes
	clock = clock.Add(time.Second)
	expect("after an update of Deno", yes, 13)
	reply = no
	clock = clock.Add(1000 * time.Hour)
	expect("a yes is kept", yes, 13)
}

// Callers share one round, and a caller that gives up does not end it.
func TestDenoProbeShared(t *testing.T) {
	var a ability
	var asked atomic.Int32
	started, finish := make(chan struct{}), make(chan struct{})
	ask := func(context.Context) answer {
		asked.Add(1)
		close(started)
		<-finish
		return yes
	}
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan answer, 1)
	go func() { first <- a.get(ctx, time.Now, ask) }()
	<-started
	cancel()
	if got := <-first; got != unsure {
		t.Fatalf("a caller that gave up was told %d", got)
	}
	second := make(chan answer, 1)
	go func() { second <- a.get(context.Background(), time.Now, ask) }()
	close(finish)
	if got := <-second; got != yes || asked.Load() != 1 {
		t.Fatalf("answer %d after %d rounds", got, asked.Load())
	}
}

// TestHelperProbe is the program TestDenoProbeRuns starts.
func TestHelperProbe(t *testing.T) {
	switch os.Getenv("WMI_PROBE_HELPER") {
	case "hang":
		time.Sleep(time.Minute)
	case "refuse":
		os.Exit(1)
	}
}

func TestDenoProbeRuns(t *testing.T) {
	try := func(mode string, limit time.Duration) answer {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHelperProbe$")
		cmd.Env = append(os.Environ(), "WMI_PROBE_HELPER="+mode)
		return runs(ctx, cmd)
	}
	if got := try("", time.Minute); got != yes {
		t.Errorf("a program that ends well: %d", got)
	}
	if got := try("refuse", time.Minute); got != no {
		t.Errorf("a program that refuses its flags: %d", got)
	}
	if got := try("hang", time.Second); got != unsure {
		t.Errorf("a program that is too slow: %d", got)
	}
	if got := runs(context.Background(), exec.Command("wemanageit-no-such-program")); got != unsure {
		t.Errorf("a program that cannot start: %d", got)
	}
}
