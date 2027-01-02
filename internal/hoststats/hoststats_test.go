//go:build !windows

package hoststats

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		p := filepath.Join(root, "proc", name)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const meminfo = "MemTotal:       16000000 kB\nMemFree:         2000000 kB\nMemAvailable:    4000000 kB\nBuffers:          500000 kB\n"
const mountsFile = `sysfs /sys sysfs rw 0 0
/dev/nvme0n1p2 / ext4 rw,relatime 0 0
/dev/nvme0n1p2 /var/lib/docker ext4 rw,relatime 0 0
overlay /var/lib/docker/overlay2/x/merged overlay rw 0 0
/dev/sda1 /mnt/data\040disk xfs rw 0 0
tank/data /tank zfs rw 0 0
/dev/loop0 /snap/core squashfs ro 0 0
tmpfs /run tmpfs rw 0 0
`

func TestCPUMemoryAndMounts(t *testing.T) {
	root := fixture(t, map[string]string{"stat": "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1 2 3 4\n", "meminfo": meminfo, "mounts": mountsFile})
	busy, total, err := cpuTimes(root)
	if err != nil || busy != 150 || total != 1000 {
		t.Fatalf("cpu times: %d %d %v", busy, total, err)
	}
	memTotal, memUsed, err := memory(root)
	if err != nil || memTotal != 16000000*1024 || memUsed != 12000000*1024 {
		t.Fatalf("memory: %d %d %v", memTotal, memUsed, err)
	}
	got := mounts(root)
	want := []Disk{{Mount: "/", Device: "/dev/nvme0n1p2", FSType: "ext4"}, {Mount: "/mnt/data disk", Device: "/dev/sda1", FSType: "xfs"}, {Mount: "/tank", Device: "tank/data", FSType: "zfs"}}
	if len(got) != len(want) {
		t.Fatalf("mounts: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mount %d: %+v", i, got[i])
		}
	}
}

func TestMemoryWithoutMemAvailable(t *testing.T) {
	root := fixture(t, map[string]string{"meminfo": "MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 100 kB\nCached: 200 kB\n"})
	total, used, err := memory(root)
	if err != nil || total != 1000*1024 || used != 600*1024 {
		t.Fatalf("legacy memory: %d %d %v", total, used, err)
	}
	if _, _, err = memory(fixture(t, map[string]string{"meminfo": "MemFree: 1 kB\n"})); err == nil {
		t.Fatal("missing MemTotal accepted")
	}
}

func TestCollectAggregatesDisks(t *testing.T) {
	root := fixture(t, map[string]string{"stat": "cpu  10 0 10 80 0 0 0 0\n", "meminfo": meminfo, "mounts": mountsFile})
	original := Statfs
	defer func() { Statfs = original }()
	Statfs = func(path string) (int64, int64, error) {
		switch path {
		case "/":
			return 1000, 400, nil
		case "/tank":
			return 3000, 600, nil
		}
		return 0, 0, errors.New("permission denied")
	}
	s, err := Collect(context.Background(), root, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// Unchanged counters between the two reads mean no measured CPU activity.
	if s.CPUPercent != 0 || s.DiskTotal != 4000 || s.DiskUsed != 1000 || len(s.Disks) != 2 || s.Disks[1].Mount != "/tank" {
		t.Fatalf("unexpected sample: %+v", s)
	}
	if math.Abs(float64(s.MemoryUsed)/float64(s.MemoryTotal)-0.75) > 1e-9 {
		t.Fatalf("memory ratio: %+v", s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = Collect(ctx, root, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation must stop collection", err)
	}
	if _, err = Collect(context.Background(), t.TempDir(), time.Millisecond); err == nil {
		t.Fatal("missing /proc accepted")
	}
}
