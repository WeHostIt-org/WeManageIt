package databases

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// History records samples in Observe's metrics store as wmi_postgres_* and
// wmi_valkey_* series (docs/DATABASES.md#history), at most once per
// background interval, from the Core that samples the instance in the
// background. Gauges keep their names; rates computed from counters end in
// _per_second (ratios keep theirs), so a restart is a gap, never a spike.
// Query text, command arguments, key and channel names and addresses are
// never written: only numbers, labelled with the instance.

// historySource is the wmi_source label of the series.
const historySource = "databases"

var metricChars = regexp.MustCompile(`[^a-zA-Z0-9_]`)

// family is the metric prefix of an engine: Redis shares Valkey's.
func family(engine string) string {
	if engine == "postgres" {
		return "wmi_postgres_"
	}
	return "wmi_valkey_"
}

// metricName is the series name of a gauge or a rate.
func metricName(engine, key string, isRate bool) string {
	name := family(engine) + metricChars.ReplaceAllString(key, "_")
	if isRate && !strings.HasSuffix(key, "_ratio") {
		name += "_per_second"
	}
	return name
}

// historyBatch turns one sample into series. A failed sample writes only
// up 0, so charts show the gap and alert rules can see the failure.
func historyBatch(i target, id string, s Sample) ingest.Batch {
	base := map[string]string{"database_id": id, "database_name": i.name, "engine": i.engine}
	if i.container != "" {
		base["container"] = i.container
	}
	at := s.At.UnixMilli()
	var out []model.Series
	add := func(name string, v float64) {
		ls := map[string]string{model.MetricName: name}
		for k, x := range base {
			ls[k] = x
		}
		out = append(out, model.Series{Labels: model.FromMap(ls), Samples: []model.Sample{{T: at, V: v}}})
	}
	up := 0.0
	if s.OK {
		up = 1
	}
	add(family(i.engine)+"up", up)
	if !s.OK {
		return ingest.Batch{Series: out}
	}
	keys := make([]string, 0, len(s.Gauges))
	for k := range s.Gauges {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(metricName(i.engine, k, false), s.Gauges[k])
	}
	keys = keys[:0]
	for k, v := range s.Rates {
		if v != nil && !strings.Contains(k, "|") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(metricName(i.engine, k, true), *s.Rates[k])
	}
	return ingest.Batch{Series: out}
}

// record writes a sample to history and applies the alert rules to it,
// when this Core samples the instance in the background and the last
// time is at least one background interval old: watching an instance
// does not write more history or raise alerts faster. The write runs
// beside the sampler, one at a time, so a slow store never delays the
// next reading; a sample due while one is still being written is skipped.
func (s *sampler) record(sample Sample) {
	m := s.h.m
	s.mu.Lock()
	bg, tgt, last := s.background, s.tgt, s.recorded
	due := bg > 0 && tgt.engine != "" && !s.recording && sample.At.Sub(last) >= bg-bg/10
	if due {
		s.recorded, s.recording = sample.At, true
	}
	s.mu.Unlock()
	if !due {
		return
	}
	go func() {
		defer func() {
			s.mu.Lock()
			s.recording = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if m.History != nil {
			_ = m.History(ctx, tgt.environmentID, historyBatch(tgt, s.id, sample))
		}
		m.alert(ctx, s.id, tgt, sample)
	}()
}
