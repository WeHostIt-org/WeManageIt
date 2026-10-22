package metrics

import (
	"context"
	"runtime"
	"time"
)

// started is when this process started, as near as Go can tell.
var started = time.Now()

// Runtime collects Go runtime and process metrics under the names the
// official Prometheus client uses, so existing dashboards apply.
func Runtime(ctx context.Context) []Sample {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	out := []Sample{
		{Name: "go_info", Help: "Information about the Go environment.", Labels: []string{"version", runtime.Version()}, Value: 1},
		{Name: "go_goroutines", Help: "Number of goroutines that currently exist.", Value: float64(runtime.NumGoroutine())},
		{Name: "go_memstats_alloc_bytes", Help: "Number of bytes allocated and still in use.", Value: float64(m.Alloc)},
		{Name: "go_memstats_heap_inuse_bytes", Help: "Number of heap bytes that are in use.", Value: float64(m.HeapInuse)},
		{Name: "go_memstats_sys_bytes", Help: "Number of bytes obtained from the system.", Value: float64(m.Sys)},
		{Name: "go_memstats_heap_objects", Help: "Number of allocated objects.", Value: float64(m.HeapObjects)},
		{Name: "go_memstats_gc_cpu_fraction", Help: "The fraction of this program's available CPU time used by the GC since the program started.", Value: m.GCCPUFraction},
		{Name: "go_gc_cycles_total", Help: "Number of completed GC cycles.", Kind: "counter", Value: float64(m.NumGC)},
		{Name: "go_gc_pause_seconds_total", Help: "Total time spent in GC stop-the-world pauses.", Kind: "counter", Value: float64(m.PauseTotalNs) / 1e9},
		{Name: "process_start_time_seconds", Help: "Start time of the process since unix epoch in seconds.", Value: float64(started.UnixNano()) / 1e9},
	}
	return append(out, process()...)
}
