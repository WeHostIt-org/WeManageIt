package observability

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/ingest"
)

// Data freshness (docs/OBSERVABILITY.md, "Live data"). Every metrics batch
// the writer accepts records how old its newest points are when they
// arrive, per ingest path, so the Telemetry Storage page can show the p50
// and p95 data age. A point is readable by queries as soon as it is
// accepted: queries on the Core that took it read its unflushed buffer, and
// other Cores read it after the next flush (every 5 s).

// agePaths are the ingest paths data age is kept for, in display order.
var agePaths = []string{"agent", "scrape", "otlp", "remote_write", "import", "core"}

// ageKeep is how many recent ages each path keeps.
const ageKeep = 2048

// ageSample bounds how many series of one batch are measured.
const ageSample = 256

type ageRing struct {
	vals [ageKeep]float64
	n    int // values written, capped at ageKeep for reading
	next int
	last time.Time
}

type ageTracker struct {
	mu    sync.Mutex
	paths map[string]*ageRing
	now   func() time.Time
}

func newAgeTracker() *ageTracker {
	return &ageTracker{paths: map[string]*ageRing{}, now: time.Now}
}

// pathOf maps a sender's source to its ingest path.
func pathOf(source string) string {
	switch {
	case source == "agent":
		return "agent"
	case strings.HasPrefix(source, "scrape:"):
		return "scrape"
	case source == "otlp":
		return "otlp"
	case source == "remote_write":
		return "remote_write"
	case source == "import":
		return "import"
	}
	return "core"
}

// observe records the age of each measured series' newest point.
func (a *ageTracker) observe(source string, b ingest.Batch) {
	if len(b.Series) == 0 {
		return
	}
	now := a.now().UnixMilli()
	stride := 1
	if len(b.Series) > ageSample {
		stride = len(b.Series) / ageSample
	}
	ages := make([]float64, 0, min(len(b.Series), ageSample+1))
	for i := 0; i < len(b.Series); i += stride {
		s := b.Series[i].Samples
		if len(s) == 0 {
			continue
		}
		newest := s[0].T
		for _, p := range s[1:] {
			newest = max(newest, p.T)
		}
		ages = append(ages, math.Max(0, float64(now-newest)/1000))
	}
	if len(ages) == 0 {
		return
	}
	path := pathOf(source)
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.paths[path]
	if r == nil {
		r = &ageRing{}
		a.paths[path] = r
	}
	for _, v := range ages {
		r.vals[r.next] = v
		r.next = (r.next + 1) % ageKeep
		if r.n < ageKeep {
			r.n++
		}
	}
	r.last = a.now()
}

// PathAge is one ingest path's recent data age.
type PathAge struct {
	Path string `json:"path"`
	// P50Seconds and P95Seconds are how old points were on arrival.
	P50Seconds float64 `json:"p50Seconds"`
	P95Seconds float64 `json:"p95Seconds"`
	// Samples counts the measured series behind the figures.
	Samples int `json:"samples"`
	// LastAt is when the path last delivered.
	LastAt time.Time `json:"lastAt"`
}

// report gives each path that delivered, in display order.
func (a *ageTracker) report() []PathAge {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []PathAge{}
	for _, p := range agePaths {
		r := a.paths[p]
		if r == nil || r.n == 0 {
			continue
		}
		vals := append([]float64(nil), r.vals[:r.n]...)
		sort.Float64s(vals)
		out = append(out, PathAge{Path: p, P50Seconds: quantile(vals, 0.5), P95Seconds: quantile(vals, 0.95), Samples: r.n, LastAt: r.last})
	}
	return out
}

// quantile reads q (0 to 1) of sorted values, rounded to 0.1 s.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	i = max(0, min(len(sorted)-1, i))
	return math.Round(sorted[i]*10) / 10
}

// SampleRate is the sample rate the active series would make at one
// collection interval.
type SampleRate struct {
	IntervalSeconds  int     `json:"intervalSeconds"`
	SamplesPerSecond float64 `json:"samplesPerSecond"`
	// Exceeded says the rate is above what Postgres handles comfortably.
	Exceeded bool `json:"exceeded"`
}

// samplesPerSecondLimit is the rate past which an engine serves better
// than Postgres (§4.2 of the design).
const samplesPerSecondLimit = 5000

// sampleRates estimates the instance's sample rate by collection interval.
func sampleRates(activeSeries int64) []SampleRate {
	out := []SampleRate{}
	for _, iv := range []int{5, 10, 15, 30, 60} {
		r := math.Round(float64(activeSeries)/float64(iv)*10) / 10
		out = append(out, SampleRate{IntervalSeconds: iv, SamplesPerSecond: r, Exceeded: r > samplesPerSecondLimit})
	}
	return out
}

// activeSeriesBy counts the series seen in the last hour per server (kind
// agent: the server's agent series) or per scrape job (kind scrape: Core's
// scrapes, by job name).
func (m *Module) activeSeriesBy(ctx context.Context, kind string) map[string]int64 {
	out := map[string]int64{}
	q := `SELECT environment_id, count(*) FROM obs_series WHERE last_seen > now() - interval '1 hour' AND labels->>'wmi_source'='agent' GROUP BY 1`
	if kind == "scrape" {
		q = `SELECT substr(labels->>'wmi_source', 8), count(*) FROM obs_series WHERE last_seen > now() - interval '1 hour' AND labels->>'wmi_source' LIKE 'scrape:%' GROUP BY 1`
	}
	rows, err := m.Store.DB.Query(ctx, q)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int64
		if rows.Scan(&k, &n) == nil {
			out[k] = n
		}
	}
	return out
}

// pushDefaultAgents sends new collection settings to the servers that
// follow the instance's default interval: those with no interval of their
// own, and those whose agent runs a scrape job on the default.
func (m *Module) pushDefaultAgents(ctx context.Context) {
	if m.PushAgentConfig == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT e.id::text FROM environments e LEFT JOIN obs_agent_logs l ON l.environment_id=e.id
		WHERE coalesce(l.metrics_interval_s,0)=0
		UNION SELECT agent_environment::text FROM obs_scrape_jobs WHERE enabled AND scraper='agent' AND interval_s=0 AND agent_environment IS NOT NULL`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		_ = m.PushAgentConfig(ctx, id)
	}
}
