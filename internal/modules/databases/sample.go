package databases

import (
	"sort"
	"time"
)

// Sample is one reading of a database instance. A failed reading has OK
// false and an Error, and carries no values: a page shows it as stale,
// never as fresh numbers.
type Sample struct {
	At         time.Time `json:"at"`
	OK         bool      `json:"ok"`
	Error      string    `json:"error,omitempty"`
	DurationMs int64     `json:"durationMs"`
	// Interval is the sampling interval this sample was taken at, in
	// seconds; Skipped counts the samples skipped since the last one
	// because a reading was still running.
	Interval int    `json:"interval"`
	Skipped  int    `json:"skipped,omitempty"`
	Engine   string `json:"engine"`
	Version  string `json:"version,omitempty"`
	// Role is primary or standby (Postgres), master or replica (Valkey).
	Role          string `json:"role,omitempty"`
	UptimeSeconds int64  `json:"uptimeSeconds,omitempty"`
	// Gauges are values as read; Rates are per second, computed in Core
	// from counter deltas and capture times. A rate is null for the first
	// sample and after a counter reset (a restart): a gap, never a
	// negative spike.
	Gauges map[string]float64  `json:"gauges,omitempty"`
	Rates  map[string]*float64 `json:"rates,omitempty"`
	Info   map[string]string   `json:"info,omitempty"`
	// Missing lists what the monitoring login may not read, with the grant
	// that gives it.
	Missing []Missing `json:"missing,omitempty"`
	// counters are the raw counters, kept for the next sample's rates.
	counters map[string]float64
}

// Missing is something the login lacks and the exact command that grants
// it, to run on the database by someone allowed to.
type Missing struct {
	What  string `json:"what"`
	Grant string `json:"grant"`
}

// rates turns counters into per-second rates against the previous
// sample. Any counter that went down, or an uptime that did, marks a
// restart: those rates are gaps (nil). Rates need two successful samples.
func rates(prev, cur *Sample) map[string]*float64 {
	out := map[string]*float64{}
	keys := make([]string, 0, len(cur.counters))
	for k := range cur.counters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = nil
	}
	if prev == nil || !prev.OK || prev.counters == nil {
		return out
	}
	dt := cur.At.Sub(prev.At).Seconds()
	if dt <= 0 {
		return out
	}
	restarted := cur.UptimeSeconds > 0 && prev.UptimeSeconds > 0 && cur.UptimeSeconds < prev.UptimeSeconds
	for _, k := range keys {
		before, ok := prev.counters[k]
		now := cur.counters[k]
		if !ok || restarted || now < before {
			continue
		}
		r := (now - before) / dt
		out[k] = &r
	}
	return out
}

// ratio is part/(part+other) over the interval from two rates, or nil.
func ratio(part, other *float64) *float64 {
	if part == nil || other == nil || *part+*other == 0 {
		return nil
	}
	r := *part / (*part + *other)
	return &r
}
