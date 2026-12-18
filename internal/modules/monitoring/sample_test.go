package monitoring

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/hoststats"
	"wemanageit/internal/platform/perfcache"
)

// TestValidSample refuses what would make a batched insert fail, before it
// is stored or kept for a batch.
func TestValidSample(t *testing.T) {
	good := func() hoststats.Sample {
		return hoststats.Sample{CPUPercent: 12, MemoryTotal: 100, MemoryUsed: 50, DiskTotal: 10, DiskUsed: 5,
			Disks: []hoststats.Disk{{Mount: "/", Device: "/dev/sda1", FSType: "ext4", Total: 10, Used: 5}}}
	}
	s := good()
	if err := validSample(&s); err != nil {
		t.Fatal(err)
	}
	many := make([]hoststats.Disk, maxDisks+1)
	for i := range many {
		many[i] = hoststats.Disk{Mount: "/m", Total: 1}
	}
	for name, change := range map[string]func(*hoststats.Sample){
		"NUL in a mount":    func(s *hoststats.Sample) { s.Disks[0].Mount = "/a\x00b" },
		"control in a name": func(s *hoststats.Sample) { s.Disks[0].Device = "sda\n1" },
		"long name":         func(s *hoststats.Sample) { s.Disks[0].FSType = strings.Repeat("x", 513) },
		"bad UTF-8":         func(s *hoststats.Sample) { s.Disks[0].Mount = "\xff" },
		"NaN CPU":           func(s *hoststats.Sample) { s.CPUPercent = math.NaN() },
		"CPU above 100":     func(s *hoststats.Sample) { s.CPUPercent = 101 },
		"negative memory":   func(s *hoststats.Sample) { s.MemoryUsed = -1 },
		"no memory total":   func(s *hoststats.Sample) { s.MemoryTotal = 0 },
		"negative disk":     func(s *hoststats.Sample) { s.Disks[0].Used = -5 },
		"too many disks":    func(s *hoststats.Sample) { s.Disks = many },
	} {
		s := good()
		change(&s)
		if validSample(&s) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// TestWriteSamplesRefusesABatchWithABadSample makes the layer retry the
// batch one by one (perfcache.Layer.FlushSamples), so the bad sample alone
// is dropped.
func TestWriteSamplesRefusesABatchWithABadSample(t *testing.T) {
	m := &Module{}
	p := perfcache.Pending{Tenant: 1, IDs: []string{"11111111-1111-1111-1111-111111111111"}, At: []time.Time{time.Now()},
		Values: [][]byte{[]byte(`{"cpuPercent":5,"memoryTotal":10,"disks":[{"mount":"/a\u0000"}]}`)}}
	if err := m.WriteSamples(context.Background(), p); !errors.Is(err, errInvalidSample) {
		t.Fatalf("WriteSamples = %v", err)
	}
}
