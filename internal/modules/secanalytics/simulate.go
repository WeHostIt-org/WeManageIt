package secanalytics

import (
	"context"
	"sort"
	"time"
)

// TestInput asks how a rule would have done over the last hours.
type TestInput struct {
	Definition Definition `json:"definition"`
	// Hours is 1-168 (24 by default).
	Hours int `json:"hours"`
	// RuleID, when set, applies the rule's active suppressions.
	RuleID string `json:"ruleId,omitempty"`
}

// TestHit is a hit the rule would have recorded.
type TestHit struct {
	EnvironmentID string              `json:"environmentId,omitempty"`
	Server        string              `json:"server,omitempty"`
	Group         map[string]string   `json:"group"`
	First         time.Time           `json:"first"`
	Last          time.Time           `json:"last"`
	Count         int                 `json:"count"`
	Samples       []map[string]string `json:"samples"`
}

// TestResult is what a test found, on the Servers the reader may read.
type TestResult struct {
	From      time.Time `json:"from"`
	To        time.Time `json:"to"`
	Scanned   int       `json:"scanned"`
	Matched   int       `json:"matched"`
	Hits      []TestHit `json:"hits"`
	TotalHits int       `json:"totalHits"`
	// Truncated says the period held more records than a test reads
	// (200,000); the latest were left out.
	Truncated  bool   `json:"truncated"`
	Suppressed int    `json:"suppressed"`
	TookMs     int64  `json:"tookMs"`
	Note       string `json:"note,omitempty"`
}

const (
	testRead    = 200000
	testMaxHits = 100
)

// simulate runs a compiled rule over records of [from, to): matches and
// thresholds in consecutive windows of the rule's size; new values after
// the first quarter of the period, which is learnt.
func simulate(c *compiled, recs []*Record, from, to time.Time) []*hit {
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].At.Before(recs[j].At) })
	switch c.def.Kind {
	case "new_value":
		learnUntil := from.Add(to.Sub(from) / 4)
		known := map[string]bool{}
		var rest []*Record
		for _, r := range recs {
			if r.At.Before(learnUntil) {
				if c.where(r) {
					if k, ok := c.newKeyOf(r); ok {
						known[k] = true
					}
				}
				continue
			}
			rest = append(rest, r)
		}
		return c.evalNewValue(rest, func(k string) bool {
			if known[k] {
				return true
			}
			known[k] = true
			return false
		})
	}
	var out []*hit
	for start := from; start.Before(to); start = start.Add(c.window) {
		end := start.Add(c.window)
		lo := sort.Search(len(recs), func(i int) bool { return !recs[i].At.Before(start) })
		hi := sort.Search(len(recs), func(i int) bool { return !recs[i].At.Before(end) })
		if lo == hi {
			continue
		}
		part := recs[lo:hi]
		if c.def.Kind == "threshold" {
			out = append(out, c.evalThreshold(part, start, end)...)
		} else {
			out = append(out, c.evalMatch(part)...)
		}
	}
	return out
}

// test runs a definition over the last hours in a scope.
func (m *Module) test(ctx context.Context, sc scope, in TestInput) (TestResult, error) {
	start := time.Now()
	c, err := compile(in.Definition)
	if err != nil {
		return TestResult{}, err
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	to := m.now()
	from := to.Add(-time.Duration(in.Hours) * time.Hour)
	res := TestResult{From: from, To: to, Hits: []TestHit{}}
	q := read{scope: sc, From: from, To: to, Push: c.push, Limit: testRead}
	if c.def.Source == "flows" && in.Hours > 24 {
		// Per-minute traffic is kept a few days; longer tests read hours.
		q.Hourly = true
		res.Note = "Traffic over more than 24 hours is read per hour."
	}
	f, err := m.fetch(ctx, c.def.Source, q)
	if err != nil {
		return res, err
	}
	res.Scanned, res.Truncated = len(f.recs), f.more
	recs := f.recs
	if in.RuleID != "" {
		sups, err := m.suppressions(ctx, in.RuleID, true)
		if err == nil && len(sups) > 0 {
			run := &ruleRun{c: c}
			for _, s := range sups {
				if p, _, err := CompileText(c.def.Source, s.Condition); err == nil {
					run.sup = append(run.sup, compiledSuppression{s.ID, p})
				}
			}
			kept := m.unsuppressed(ctx, run, recs, false)
			res.Suppressed = len(recs) - len(kept)
			recs = kept
		}
	}
	for _, r := range recs {
		if c.where(r) {
			res.Matched++
		}
	}
	hits := simulate(c, recs, from, to)
	res.TotalHits = len(hits)
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Last.After(hits[j].Last) })
	if len(hits) > testMaxHits {
		hits = hits[:testMaxHits]
	}
	for _, h := range hits {
		t := TestHit{EnvironmentID: h.Env, Server: h.Server, Group: h.Group, First: h.First, Last: h.Last, Count: h.Count, Samples: []map[string]string{}}
		for _, s := range h.Samples {
			t.Samples = append(t.Samples, sampleOf(s))
		}
		sortSamples(t.Samples)
		res.Hits = append(res.Hits, t)
	}
	res.TookMs = time.Since(start).Milliseconds()
	return res, nil
}
