package hoststats

import (
	"context"
	"testing"
	"time"
)

func TestCollectReadsWindows(t *testing.T) {
	s, err := Collect(context.Background(), "", 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if s.MemoryTotal <= 0 || s.MemoryUsed <= 0 || s.MemoryUsed > s.MemoryTotal || s.CPUPercent < 0 || s.CPUPercent > 100 {
		t.Fatalf("sample: %+v", s)
	}
	if len(s.Disks) == 0 || s.Disks[0].Mount != `C:\` || s.Disks[0].Total < s.Disks[0].Used {
		t.Fatalf("disks: %+v", s.Disks)
	}
}
