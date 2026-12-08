package agent

import (
	"os"
	"sort"
	"testing"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
)

// TestAgentRoundTripSpeed times Docker reads through a real enrolled agent
// on this machine: what one live read costs on a Server before the engine
// itself does any work. It only measures, and runs with WMI_SPEED=1.
func TestAgentRoundTripSpeed(t *testing.T) {
	if os.Getenv("WMI_SPEED") == "" {
		t.Skip("WMI_SPEED=1 runs the timing report")
	}
	ctx, core, client, _ := startAgent(t)
	env := environments.Environment{Endpoint: "agent://" + client.identity.ID}
	start := time.Now()
	e, err := containers.NewEngine(ctx, env, nil, core)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("engine connect (one /version read): %s", time.Since(start).Round(time.Millisecond))
	var took []time.Duration
	for range 40 {
		start := time.Now()
		if _, err := e.Call(ctx, "GET", "/version", nil); err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Since(start))
		if d := took[len(took)-1]; d > 500*time.Millisecond {
			t.Logf("read %d took %s", len(took), d.Round(time.Millisecond))
		}
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	var sum time.Duration
	for _, d := range took {
		sum += d
	}
	t.Logf("sequential agent reads: n=%d mean=%s p50=%s p90=%s max=%s", len(took), (sum / time.Duration(len(took))).Round(100*time.Microsecond),
		took[len(took)/2].Round(100*time.Microsecond), took[len(took)*9/10].Round(100*time.Microsecond), took[len(took)-1].Round(100*time.Microsecond))
}
