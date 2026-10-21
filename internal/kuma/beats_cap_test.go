package kuma

import (
	"testing"
	"time"
)

// TestNewestBeats: history is capped to the newest beats, in time order.
func TestNewestBeats(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	beats := []Beat{{Time: t0.Add(2 * time.Minute)}, {Time: t0}, {Time: t0.Add(3 * time.Minute)}, {Time: t0.Add(time.Minute)}}
	got, cut := newestBeats(beats, 2)
	if !cut || len(got) != 2 || !got[0].Time.Equal(t0.Add(2*time.Minute)) || !got[1].Time.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("got %v %v", got, cut)
	}
	if got, cut := newestBeats(beats[:1], 2); cut || len(got) != 1 {
		t.Fatalf("under the cap: %v %v", got, cut)
	}
	if MaxMonitorBeats > MaxBeats {
		t.Fatal("a monitor's cap exceeds the total")
	}
}
