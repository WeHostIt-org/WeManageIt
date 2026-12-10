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
	// Postgres is the live detail of a watched Postgres: sessions,
	// standbys, I/O and statements. Only the newest sample of a history
	// carries it.
	Postgres *PostgresDetail `json:"postgres,omitempty"`
	// Valkey is the live detail of a watched Valkey or Redis: commands,
	// clients, slow log, latency, pub/sub and replicas. Only the newest
	// sample of a history carries it.
	Valkey *ValkeyDetail `json:"valkey,omitempty"`
	// Traffic is the database container's network traffic from the
	// agent's container metrics (Postgres has no network counters).
	Traffic *Traffic `json:"traffic,omitempty"`
	// counters are the raw counters, kept for the next sample's rates.
	counters map[string]float64
}

// Traffic is a database container's network bytes in and out per
// second, from the container metrics agents send to Observe. Problem says
// why it is not available.
type Traffic struct {
	Container         string     `json:"container,omitempty"`
	InBytesPerSecond  *float64   `json:"inBytesPerSecond"`
	OutBytesPerSecond *float64   `json:"outBytesPerSecond"`
	At                *time.Time `json:"at,omitempty"`
	Problem           string     `json:"problem,omitempty"`
}

// summary is the sample without its live detail, for history.
func (s Sample) summary() Sample {
	s.Postgres, s.Valkey = nil, nil
	return s
}

// hasDetail reports whether the sample carries the live detail of its
// engine, or failed (a failure has nothing more to wait for).
func (s Sample) hasDetail() bool {
	return !s.OK || s.Postgres != nil || s.Valkey != nil
}

// forViewer is the sample as one viewer may see it: without the right to
// sensitive data (or asking for it masked), query text and command
// arguments are masked, and client addresses and channel names are left
// out. The shared sample is not changed.
func (s Sample) forViewer(rawQueries, addresses bool) Sample {
	if rawQueries && addresses {
		return s
	}
	if s.Valkey != nil {
		s.Valkey = s.Valkey.forViewer(rawQueries, addresses)
	}
	if s.Postgres == nil {
		return s
	}
	d := *s.Postgres
	d.Sessions = make([]Session, len(s.Postgres.Sessions))
	for i, x := range s.Postgres.Sessions {
		if !rawQueries && x.Query != "" {
			x.Query, x.QueryMasked = maskQuery(x.Query), true
		}
		if !addresses && x.Client != "" {
			x.Client, x.ClientHidden = "", true
		}
		d.Sessions[i] = x
	}
	d.Standbys = make([]Standby, len(s.Postgres.Standbys))
	for i, x := range s.Postgres.Standbys {
		if !addresses && x.Client != "" {
			x.Client, x.ClientHidden = "", true
		}
		d.Standbys[i] = x
	}
	if st := s.Postgres.Statements; st != nil && !rawQueries {
		c := *st
		c.Items = make([]Statement, len(st.Items))
		for i, x := range st.Items {
			if x.Query != "" {
				x.Query, x.QueryMasked = maskQuery(x.Query), true
			}
			c.Items[i] = x
		}
		d.Statements = &c
	}
	s.Postgres = &d
	return s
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
