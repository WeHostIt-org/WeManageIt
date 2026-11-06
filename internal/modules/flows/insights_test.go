package flows

import "testing"

func TestSavedSeconds(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want int
		ok   bool
	}{{0, 0, true}, {1.5, 90, true}, {0.1, 6, true}, {10080, 604800, true}, {1.55, 0, false}, {-1, 0, false}, {10080.1, 0, false}} {
		got, ok := savedSeconds(&c.in)
		if ok != c.ok || (ok && *got != c.want) {
			t.Errorf("savedSeconds(%v) = %v, %v", c.in, got, ok)
		}
		if ok && *savedMinutes(got) != c.in {
			t.Errorf("savedMinutes(%d) = %v, want %v", *got, *savedMinutes(got), c.in)
		}
	}
	if got, ok := savedSeconds(nil); !ok || got != nil {
		t.Errorf("nil clears: %v %v", got, ok)
	}
}

func TestInsightRow(t *testing.T) {
	var row insightRow
	one, slow := 0.8, 4000.0
	row.add("succeeded", &one, 90)
	row.add("failed", &slow, 90)
	row.add("cancelled", nil, 90)
	if row.succeeded != 1 || row.failed != 1 || row.cancelled != 1 || row.timed != 2 || row.saved != 90 || row.seconds != 4000.8 {
		t.Fatalf("row %+v", row)
	}
	// 0.8 s is in the 1 s bucket; 4000 s is above every bucket (+Inf only).
	var total int64
	for _, n := range row.buckets {
		total += n
	}
	if row.buckets[bucketOf(1)] != 1 || total != 1 || bucketOf(4000) != len(DurationBuckets) {
		t.Fatalf("buckets %v", row.buckets)
	}
}
