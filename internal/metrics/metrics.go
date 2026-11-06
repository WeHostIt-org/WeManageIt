// Package metrics keeps counters and histograms in memory and writes them,
// with values collected at scrape time, in the Prometheus text exposition
// format (version 0.0.4). It is a small replacement for a client library,
// so Core carries no metrics dependency.
package metrics

import (
	"bufio"
	"context"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ContentType is the exposition format's media type.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Sample is one value collected at scrape time. Kind is gauge or counter.
type Sample struct {
	Name string
	Help string
	// Kind is gauge (the default), counter or histogram. A histogram's
	// samples are its _bucket (with an le label), _sum and _count series.
	Kind   string
	Labels []string // name, value, name, value…
	Value  float64
}

// Collector returns samples when scraped. It must honour ctx.
type Collector func(ctx context.Context) []Sample

// Registry holds the metrics Core exposes.
type Registry struct {
	mu         sync.Mutex
	vecs       []*vec
	collectors []Collector
}

// New makes an empty registry.
func New() *Registry { return &Registry{} }

type vec struct {
	name, help, kind string
	labels           []string
	buckets          []float64
	mu               sync.Mutex
	series           map[string]*series
	// limit bounds the number of label combinations; further ones are
	// counted under the value "other" for every label.
	limit int
}

type series struct {
	values []string
	value  float64
	counts []uint64 // per bucket, for histograms
	sum    float64
	count  uint64
}

// MaxSeries bounds each counter's or histogram's label combinations, so a
// label that grows without bound (a new path, a new kind) cannot grow
// Core's memory or a scrape without bound.
const MaxSeries = 2000

func (r *Registry) add(v *vec) *vec {
	v.series, v.limit = map[string]*series{}, MaxSeries
	r.mu.Lock()
	r.vecs = append(r.vecs, v)
	r.mu.Unlock()
	return v
}

// Counter is a monotonically increasing value per label combination.
type Counter struct{ v *vec }

// Counter registers a counter. The name should end in _total.
func (r *Registry) Counter(name, help string, labels ...string) *Counter {
	return &Counter{r.add(&vec{name: name, help: help, kind: "counter", labels: labels})}
}

// Add adds n (which must not be negative) for the label values given in
// the order the counter was registered with.
func (c *Counter) Add(n float64, values ...string) {
	if n < 0 {
		return
	}
	s := c.v.get(values)
	c.v.mu.Lock()
	s.value += n
	c.v.mu.Unlock()
}

// Inc adds one.
func (c *Counter) Inc(values ...string) { c.Add(1, values...) }

// Histogram counts observations in cumulative buckets.
type Histogram struct{ v *vec }

// DurationBuckets suit request and execution durations in seconds.
var DurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300, 1800}

// Histogram registers a histogram with ascending buckets (upper bounds).
func (r *Registry) Histogram(name, help string, buckets []float64, labels ...string) *Histogram {
	b := slices.Clone(buckets)
	sort.Float64s(b)
	return &Histogram{r.add(&vec{name: name, help: help, kind: "histogram", labels: labels, buckets: b})}
}

// Observe records one value.
func (h *Histogram) Observe(x float64, values ...string) {
	if math.IsNaN(x) {
		return
	}
	s := h.v.get(values)
	h.v.mu.Lock()
	if s.counts == nil {
		s.counts = make([]uint64, len(h.v.buckets))
	}
	for i, b := range h.v.buckets {
		if x <= b {
			s.counts[i]++
		}
	}
	s.sum += x
	s.count++
	h.v.mu.Unlock()
}

func (v *vec) get(values []string) *series {
	values = slices.Clone(values)
	for len(values) < len(v.labels) {
		values = append(values, "")
	}
	values = values[:len(v.labels)]
	key := strings.Join(values, "\xff")
	v.mu.Lock()
	defer v.mu.Unlock()
	if s := v.series[key]; s != nil {
		return s
	}
	if len(v.series) >= v.limit {
		for i := range values {
			values[i] = "other"
		}
		key = strings.Join(values, "\xff")
		if s := v.series[key]; s != nil {
			return s
		}
	}
	s := &series{values: values}
	v.series[key] = s
	return s
}

// Collect adds a collector, called on every scrape.
func (r *Registry) Collect(c Collector) {
	r.mu.Lock()
	r.collectors = append(r.collectors, c)
	r.mu.Unlock()
}

// Write writes every metric in the text format, families in name order.
func (r *Registry) Write(ctx context.Context, out io.Writer) error {
	r.mu.Lock()
	vecs, collectors := slices.Clone(r.vecs), slices.Clone(r.collectors)
	r.mu.Unlock()
	type family struct {
		help, kind string
		lines      []string
	}
	families := map[string]*family{}
	fam := func(name, help, kind string) *family {
		f := families[name]
		if f == nil {
			f = &family{help: help, kind: kind}
			families[name] = f
		}
		return f
	}
	for _, v := range vecs {
		f := fam(v.name, v.help, v.kind)
		v.mu.Lock()
		keys := make([]string, 0, len(v.series))
		for k := range v.series {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s := v.series[k]
			pairs := pairs(v.labels, s.values)
			if v.kind != "histogram" {
				f.lines = append(f.lines, v.name+labels(pairs)+" "+number(s.value))
				continue
			}
			for i, b := range v.buckets {
				var n uint64
				if s.counts != nil {
					n = s.counts[i]
				}
				f.lines = append(f.lines, v.name+"_bucket"+labels(append(slices.Clone(pairs), "le", number(b)))+" "+strconv.FormatUint(n, 10))
			}
			f.lines = append(f.lines, v.name+"_bucket"+labels(append(slices.Clone(pairs), "le", "+Inf"))+" "+strconv.FormatUint(s.count, 10),
				v.name+"_sum"+labels(pairs)+" "+number(s.sum), v.name+"_count"+labels(pairs)+" "+strconv.FormatUint(s.count, 10))
		}
		v.mu.Unlock()
	}
	for _, c := range collectors {
		if ctx.Err() != nil {
			break
		}
		for _, s := range c(ctx) {
			if !validName(s.Name) {
				continue
			}
			kind := s.Kind
			if kind == "" {
				kind = "gauge"
			}
			name := s.Name
			if kind == "histogram" {
				for _, suffix := range []string{"_bucket", "_sum", "_count"} {
					if base, ok := strings.CutSuffix(name, suffix); ok {
						name = base
						break
					}
				}
			}
			f := fam(name, s.Help, kind)
			f.lines = append(f.lines, s.Name+labels(s.Labels)+" "+number(s.Value))
		}
	}
	names := make([]string, 0, len(families))
	for n := range families {
		names = append(names, n)
	}
	sort.Strings(names)
	w := bufio.NewWriter(out)
	for _, n := range names {
		f := families[n]
		if len(f.lines) == 0 {
			continue
		}
		w.WriteString("# HELP " + n + " " + escapeHelp(f.help) + "\n# TYPE " + n + " " + f.kind + "\n")
		for _, l := range f.lines {
			w.WriteString(l + "\n")
		}
	}
	return w.Flush()
}

func pairs(names, values []string) []string {
	out := make([]string, 0, 2*len(names))
	for i, n := range names {
		out = append(out, n, values[i])
	}
	return out
}

func labels(kv []string) string {
	if len(kv) < 2 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(kv[i] + `="` + escapeLabel(kv[i+1]) + `"`)
	}
	b.WriteByte('}')
	return b.String()
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escapeLabel(s string) string { return labelEscaper.Replace(s) }

var helpEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`)

func escapeHelp(s string) string { return helpEscaper.Replace(s) }

func number(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "+Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	case math.IsNaN(f):
		return "NaN"
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if !(c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
