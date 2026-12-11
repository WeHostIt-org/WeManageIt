package patterns

import (
	"fmt"
	"testing"
	"time"
)

func TestPatterns(t *testing.T) {
	m := New()
	for i := 0; i < 300; i++ {
		m.Add(fmt.Sprintf("GET /api/items/%d took %dms status=200", i, i%40), "info", int64(i))
		if i%3 == 0 {
			m.Add(fmt.Sprintf("user %s logged in from 10.0.%d.7", []string{"ann", "bo", "cy"}[i%3], i%250), "info", int64(i))
		}
		if i%10 == 0 {
			m.Add(fmt.Sprintf("level=error msg=\"connection refused\" host=db%d retry=%d", (i/10)%2, i), "error", int64(i))
		}
	}
	ps := m.Patterns()
	if len(ps) != 3 {
		for _, p := range ps {
			t.Log(p.Count, p.Text)
		}
		t.Fatalf("%d patterns, want 3", len(ps))
	}
	if ps[0].Text != "GET <_> took <_> status=<_>" || ps[0].Count != 300 || ps[0].Level() != "info" || ps[0].Last != 299 {
		t.Errorf("first %+v", ps[0])
	}
	if ps[1].Text != "user ann logged in from <_>" || ps[1].Count != 100 {
		t.Errorf("second %q %d", ps[1].Text, ps[1].Count)
	}
	if ps[2].Text != `level=error msg="connection refused" host=<_> retry=<_>` || ps[2].Level() != "error" {
		t.Errorf("third %q", ps[2].Text)
	}
	if m.Total != 430 {
		t.Errorf("total %d", m.Total)
	}
}

func TestPatternLimits(t *testing.T) {
	m := New()
	for i := 0; i < MaxPatterns+50; i++ {
		m.Add(fmt.Sprintf("w%d", i), "", 0)
	}
	if len(m.Patterns()) != MaxPatterns || m.Dropped != 50 {
		t.Fatalf("%d patterns, %d dropped", len(m.Patterns()), m.Dropped)
	}
	long := ""
	for i := 0; i < 500; i++ {
		long += fmt.Sprintf("word%c ", 'a'+i%26)
	}
	if w := words(long); len(w) != MaxWords+1 || w[MaxWords] != Wild {
		t.Fatalf("long line: %d words", len(w))
	}
}

// TestPatternBudget measures grouping the most lines one request reads.
func TestPatternBudget(t *testing.T) {
	lines := make([]string, 5000)
	for i := range lines {
		lines[i] = fmt.Sprintf("2026-12-10T10:00:%02d.123Z level=info msg=\"handled request\" path=/x/%d dur=%dms user=u%d", i%60, i%97, i%500, i%13)
	}
	start := time.Now()
	m := New()
	for i, l := range lines {
		m.Add(l, "info", int64(i))
	}
	_ = m.Patterns()
	took := time.Since(start)
	t.Logf("5000 lines grouped in %v into %d patterns", took, len(m.Patterns()))
	if took > 500*time.Millisecond && !raceEnabled {
		t.Errorf("took %v, budget 500ms", took)
	}
}
