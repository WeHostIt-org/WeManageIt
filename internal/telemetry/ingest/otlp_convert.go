package ingest

import (
	"encoding/hex"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Conversion of decoded OTLP into series, log lines and spans, following
// the OpenTelemetry-to-Prometheus compatibility rules (design §5.3):
//
//   - metric names are sanitized, get the unit as a suffix (_seconds,
//     _bytes, _per_second …), _total for monotonic sums and _ratio for
//     gauges in unit "1";
//   - data point attributes become labels (sanitized; attributes that
//     sanitize to the same name are joined with ";");
//   - every series gets job (service.namespace/service.name) and instance
//     (service.instance.id); the other resource attributes go on a
//     target_info series with value 1;
//   - histograms become _bucket{le} (cumulative), _sum and _count;
//     exponential histograms become classic buckets at a resolution of at
//     most maxExpScale (and at most maxExpBuckets buckets); summaries become
//     {quantile} series, _sum and _count;
//   - delta temporality is accumulated into cumulative values by a
//     DeltaConverter.

const (
	maxExpScale   = 3
	maxExpBuckets = 160
)

var unitWords = map[string]string{
	"d": "days", "h": "hours", "min": "minutes", "s": "seconds",
	"ms": "milliseconds", "us": "microseconds", "ns": "nanoseconds",
	"By": "bytes", "KiBy": "kibibytes", "MiBy": "mebibytes", "GiBy": "gibibytes",
	"TiBy": "tibibytes", "KBy": "kilobytes", "MBy": "megabytes", "GBy": "gigabytes",
	"TBy": "terabytes", "B": "bytes", "KB": "kilobytes", "MB": "megabytes",
	"GB": "gigabytes", "TB": "terabytes", "m": "meters", "V": "volts",
	"A": "amperes", "J": "joules", "W": "watts", "g": "grams", "Cel": "celsius",
	"Hz": "hertz", "%": "percent", "1": "",
}

var perUnitWords = map[string]string{
	"s": "second", "m": "minute", "h": "hour", "d": "day", "w": "week",
	"mo": "month", "y": "year",
}

var unitAnnotation = regexp.MustCompile(`\{[^}]*\}`)

func validNameChar(r rune, first, colon bool) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		return true
	case r >= '0' && r <= '9':
		return !first
	case r == ':':
		return colon
	}
	return false
}

// sanitizeMetricName maps invalid characters to "_", collapses runs of
// "_" and trims them from the ends.
func sanitizeMetricName(s string) string {
	var b strings.Builder
	last := byte(0)
	for _, r := range s {
		c := byte('_')
		if validNameChar(r, false, true) {
			c = byte(r)
		}
		if c == '_' && (last == '_' || b.Len() == 0) {
			last = c
			continue
		}
		b.WriteByte(c)
		last = c
	}
	out := strings.TrimRight(b.String(), "_")
	if out == "" {
		return "_"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "_" + out
	}
	return out
}

// sanitizeLabel maps an attribute key to a label name.
func sanitizeLabel(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if validNameChar(r, false, false) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	switch {
	case out[0] >= '0' && out[0] <= '9':
		out = "key_" + out
	case out[0] == '_' && !strings.HasPrefix(out, "__"):
		out = "key" + out
	}
	return out
}

func unitWord(u string, words map[string]string) string {
	if w, ok := words[u]; ok {
		return w
	}
	return strings.Trim(sanitizeMetricName(u), "_")
}

// unitSuffixes returns the main unit word and the "per" unit word.
func unitSuffixes(unit string) (main, per string) {
	u := strings.TrimSpace(unitAnnotation.ReplaceAllString(unit, ""))
	if u == "" || u == "1" {
		return "", ""
	}
	parts := strings.SplitN(u, "/", 2)
	if p := strings.TrimSpace(parts[0]); p != "" {
		main = unitWord(p, unitWords)
	}
	if len(parts) == 2 {
		if p := strings.TrimSpace(parts[1]); p != "" {
			per = unitWord(p, perUnitWords)
		}
	}
	return main, per
}

func hasToken(name, tok string) bool {
	return name == tok || strings.HasSuffix(name, "_"+tok) || strings.HasPrefix(name, tok+"_") ||
		strings.Contains(name, "_"+tok+"_")
}

// promName is the Prometheus family name of an OTLP metric.
func promName(m *metric) string {
	name := sanitizeMetricName(m.name)
	counter := m.typ == mSum && m.monotonic
	if counter {
		name = strings.TrimSuffix(name, "_total")
	}
	main, per := unitSuffixes(m.unit)
	if main != "" && !hasToken(name, main) {
		name += "_" + main
	}
	if per != "" && !strings.Contains(name, "_per_"+per) {
		name += "_per_" + per
	}
	if counter {
		name += "_total"
	}
	if m.typ == mGauge && strings.TrimSpace(m.unit) == "1" && !strings.HasSuffix(name, "_ratio") {
		name += "_ratio"
	}
	return name
}

func promType(m *metric) string {
	switch m.typ {
	case mSum:
		if m.monotonic {
			return "counter"
		}
		return "gauge"
	case mGauge:
		return "gauge"
	case mHistogram, mExpHistogram:
		return "histogram"
	case mSummary:
		return "summary"
	}
	return "unknown"
}

func attrString(attrs []keyValue, key string) string {
	for _, a := range attrs {
		if a.key == key {
			return a.val.String()
		}
	}
	return ""
}

// identity derives job and instance from resource attributes and returns
// the remaining attributes.
func identity(res []keyValue) (job, instance string, rest []keyValue) {
	job = attrString(res, "service.name")
	if ns := attrString(res, "service.namespace"); ns != "" && job != "" {
		job = ns + "/" + job
	}
	instance = attrString(res, "service.instance.id")
	for _, a := range res {
		switch a.key {
		case "service.name", "service.namespace", "service.instance.id":
		default:
			rest = append(rest, a)
		}
	}
	return job, instance, rest
}

// attrLabels turns attributes into a label map.
func attrLabels(attrs []keyValue) map[string]string {
	sorted := append([]keyValue(nil), attrs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].key < sorted[j].key })
	m := make(map[string]string, len(attrs)+4)
	for _, a := range sorted {
		n := sanitizeLabel(a.key)
		if n == "" {
			continue
		}
		v := a.val.String()
		if old, ok := m[n]; ok && old != "" {
			v = old + ";" + v
		}
		m[n] = v
	}
	return m
}

// withName builds the label set for one series from a base map.
func withName(base map[string]string, name string, extra ...string) model.Labels {
	m := make(map[string]string, len(base)+2)
	for k, v := range base {
		m[k] = v
	}
	for i := 0; i+1 < len(extra); i += 2 {
		m[extra[i]] = extra[i+1]
	}
	m[model.MetricName] = name
	return model.FromMap(m)
}

func nsToMs(ns uint64) int64 {
	if ns == 0 {
		return time.Now().UnixMilli()
	}
	return int64(ns / 1e6)
}

func hexID(b []byte) string {
	for _, c := range b {
		if c != 0 {
			return hex.EncodeToString(b)
		}
	}
	return ""
}

func convertExemplar(e exemplar, t int64) model.Exemplar {
	m := attrLabels(e.attrs)
	if id := hexID(e.traceID); id != "" {
		m["trace_id"] = id
	}
	if id := hexID(e.spanID); id != "" {
		m["span_id"] = id
	}
	et := t
	if e.t != 0 {
		et = int64(e.t / 1e6)
	}
	return model.Exemplar{Labels: model.FromMap(m), T: et, V: e.v}
}

// metricConv converts the metrics of one request.
type metricConv struct {
	sb   *seriesBuilder
	conv *DeltaConverter
}

// point appends one sample. For delta points the value is accumulated;
// ok is false when the converter refused an out-of-order point.
func (c *metricConv) point(ls model.Labels, startNS, tNS uint64, v float64, delta, stale bool) (int, bool) {
	t := nsToMs(tNS)
	switch {
	case stale:
		v = model.StaleNaN
	case delta:
		var ok bool
		if v, ok = c.conv.Add(ls.Key(), startNS, tNS, v); !ok {
			return -1, false
		}
	}
	return c.sb.add(ls, model.Sample{T: t, V: v}), true
}

func convertMetrics(rms []resourceMetrics, conv *DeltaConverter) Batch {
	c := &metricConv{sb: newSeriesBuilder(), conv: conv}
	for _, rm := range rms {
		job, instance, rest := identity(rm.res)
		var maxT int64
		for i := range rm.metrics {
			if t := c.metric(&rm.metrics[i], job, instance); t > maxT {
				maxT = t
			}
		}
		if len(rest) > 0 && maxT > 0 {
			base := attrLabels(rest)
			if job != "" {
				base["job"] = job
			}
			if instance != "" {
				base["instance"] = instance
			}
			c.sb.add(withName(base, "target_info"), model.Sample{T: maxT, V: 1})
			c.sb.metadata(Metadata{Metric: "target_info", Type: "gauge", Help: "Target metadata"})
		}
	}
	return c.sb.finish()
}

// metric converts one metric and returns its latest timestamp in ms.
func (c *metricConv) metric(m *metric, job, instance string) int64 {
	if m.typ == 0 || m.name == "" {
		return 0
	}
	name := promName(m)
	main, _ := unitSuffixes(m.unit)
	c.sb.metadata(Metadata{Metric: name, Type: promType(m), Unit: main, Help: m.desc})
	delta := m.temporality == temporalityDelta
	var maxT int64
	base := func(attrs []keyValue, t uint64) map[string]string {
		if ms := nsToMs(t); ms > maxT {
			maxT = ms
		}
		b := attrLabels(attrs)
		if job != "" {
			b["job"] = job
		}
		if instance != "" {
			b["instance"] = instance
		}
		return b
	}
	switch m.typ {
	case mGauge, mSum:
		for _, p := range m.nums {
			b := base(p.attrs, p.t)
			i, ok := c.point(withName(b, name), p.start, p.t, p.v, delta && m.typ == mSum, p.flags&flagNoRecordedValue != 0)
			if !ok {
				continue
			}
			for _, e := range p.ex {
				c.sb.exemplar(i, convertExemplar(e, nsToMs(p.t)))
			}
		}
	case mHistogram:
		for _, p := range m.hists {
			b := base(p.attrs, p.t)
			stale := p.flags&flagNoRecordedValue != 0
			les := make([]float64, 0, len(p.bounds)+1)
			counts := make([]uint64, 0, len(p.bounds)+1)
			var cum uint64
			for i, bound := range p.bounds {
				if i < len(p.buckets) {
					cum += p.buckets[i]
				}
				les = append(les, bound)
				counts = append(counts, cum)
			}
			c.histogram(name, b, p.start, p.t, les, counts, p.count, p.sum, p.hasSum, delta, stale, p.ex)
		}
	case mExpHistogram:
		for _, p := range m.exps {
			b := base(p.attrs, p.t)
			les, counts := expToClassic(&p)
			c.histogram(name, b, p.start, p.t, les, counts, p.count, p.sum, p.hasSum, delta, p.flags&flagNoRecordedValue != 0, p.ex)
		}
	case mSummary:
		for _, p := range m.sums {
			b := base(p.attrs, p.t)
			stale := p.flags&flagNoRecordedValue != 0
			for _, q := range p.quantiles {
				c.point(withName(b, name, "quantile", fmtFloat(q.q)), p.start, p.t, q.v, false, stale)
			}
			c.point(withName(b, name+"_sum"), p.start, p.t, p.sum, false, stale)
			c.point(withName(b, name+"_count"), p.start, p.t, float64(p.count), false, stale)
		}
	}
	return maxT
}

// histogram writes classic histogram series: cumulative counts per finite
// le bound, then +Inf, _count and _sum.
func (c *metricConv) histogram(name string, b map[string]string, start, t uint64, les []float64, counts []uint64,
	count uint64, sum float64, hasSum, delta, stale bool, exs []exemplar) {
	idx := make([]int, 0, len(les)+1)
	ok := true
	for i, le := range les {
		var j int
		j, ok = c.point(withName(b, name+"_bucket", "le", formatLe(le)), start, t, float64(counts[i]), delta, stale)
		if !ok {
			return
		}
		idx = append(idx, j)
	}
	j, ok := c.point(withName(b, name+"_bucket", "le", "+Inf"), start, t, float64(count), delta, stale)
	if !ok {
		return
	}
	idx = append(idx, j)
	c.point(withName(b, name+"_count"), start, t, float64(count), delta, stale)
	if hasSum {
		c.point(withName(b, name+"_sum"), start, t, sum, delta, stale)
	}
	for _, e := range exs {
		k := sort.SearchFloat64s(les, e.v) // first le >= v
		c.sb.exemplar(idx[k], convertExemplar(e, nsToMs(t)))
	}
}

// downscale merges exponential buckets by 2^by.
func downscale(b expBuckets, by int32) expBuckets {
	if by <= 0 || len(b.counts) == 0 {
		return b
	}
	first := int64(b.offset) >> by
	last := (int64(b.offset) + int64(len(b.counts)) - 1) >> by
	out := expBuckets{offset: int32(first), counts: make([]uint64, last-first+1)}
	for k, n := range b.counts {
		out.counts[((int64(b.offset)+int64(k))>>by)-first] += n
	}
	return out
}

// expToClassic converts an exponential histogram point to classic
// cumulative buckets (finite bounds only; +Inf is the total count).
func expToClassic(p *expDP) (les []float64, counts []uint64) {
	scale, pos, neg := p.scale, p.pos, p.neg
	if scale > maxExpScale {
		by := scale - maxExpScale
		pos, neg, scale = downscale(pos, by), downscale(neg, by), maxExpScale
	}
	for len(pos.counts)+len(neg.counts) > maxExpBuckets && scale > -10 {
		pos, neg, scale = downscale(pos, 1), downscale(neg, 1), scale-1
	}
	bound := func(i int64) float64 { return math.Exp2(math.Ldexp(float64(i), -int(scale))) }
	var cum uint64
	// Negative bucket i holds [-base^(i+1), -base^i): highest index first.
	for k := len(neg.counts) - 1; k >= 0; k-- {
		cum += neg.counts[k]
		les = append(les, -bound(int64(neg.offset)+int64(k)))
		counts = append(counts, cum)
	}
	if p.zeroCount > 0 || len(neg.counts) > 0 {
		cum += p.zeroCount
		les = append(les, p.zeroThreshold)
		counts = append(counts, cum)
	}
	// Positive bucket i holds (base^i, base^(i+1)].
	for k, n := range pos.counts {
		cum += n
		le := bound(int64(pos.offset) + int64(k) + 1)
		if len(les) > 0 && le <= les[len(les)-1] {
			counts[len(counts)-1] = cum
			continue
		}
		les = append(les, le)
		counts = append(counts, cum)
	}
	return les, counts
}

// DeltaConverter accumulates delta-temporality points into cumulative
// values per series. It holds at most max series; beyond that the least
// recently used tenth is forgotten (those series restart from zero, which
// PromQL's rate treats as a counter reset). It is safe for concurrent use.
type DeltaConverter struct {
	*deltaTable
	scope string
}

// deltaTable is what a converter and its scopes share.
type deltaTable struct {
	mu   sync.Mutex
	max  int
	tick uint64
	m    map[string]*deltaState
}

type deltaState struct {
	v    float64
	t    uint64 // last point's end time, ns
	used uint64
}

// DefaultDeltaSeries is the converter's default capacity.
const DefaultDeltaSeries = 100_000

// NewDeltaConverter returns a converter for at most max series (0: the
// default).
func NewDeltaConverter(max int) *DeltaConverter {
	if max <= 0 {
		max = DefaultDeltaSeries
	}
	return &DeltaConverter{deltaTable: &deltaTable{max: max, m: map[string]*deltaState{}}}
}

// For returns the converter for one sender's series, such as an ingest
// token's: two senders whose series have the same labels keep their own
// totals.
func (c *DeltaConverter) For(scope string) *DeltaConverter {
	return &DeltaConverter{deltaTable: c.deltaTable, scope: scope + "\x00"}
}

// Add adds a delta ending at tNS to the series key and returns the
// running total. Points at or before the series' last end time are
// refused (ok false), so a retried request is not counted twice.
func (c *DeltaConverter) Add(key string, startNS, tNS uint64, v float64) (float64, bool) {
	_ = startNS
	key = c.scope + key
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick++
	st, ok := c.m[key]
	if !ok {
		if len(c.m) >= c.max {
			c.evict()
		}
		st = &deltaState{}
		c.m[key] = st
	} else if tNS <= st.t {
		st.used = c.tick
		return 0, false
	}
	st.v += v
	st.t = tNS
	st.used = c.tick
	return st.v, true
}

// Len reports how many series the converter tracks.
func (c *DeltaConverter) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

func (c *DeltaConverter) evict() {
	type kv struct {
		k    string
		used uint64
	}
	all := make([]kv, 0, len(c.m))
	for k, s := range c.m {
		all = append(all, kv{k, s.used})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].used < all[j].used })
	n := len(all)/10 + 1
	for _, e := range all[:min(n, len(all))] {
		delete(c.m, e.k)
	}
}

// ---- logs and traces ----

// logLabelAttr reports whether a resource attribute becomes a stream label.
func logLabelAttr(key string) bool {
	return key == "service.namespace" || key == "host.name" || strings.HasPrefix(key, "k8s.")
}

func severity(text string, num int) string {
	if text != "" {
		if n := model.SeverityNumber(text); n > 0 {
			return model.SeverityText(n)
		}
		return strings.ToLower(text)
	}
	return model.SeverityText(num)
}

func serviceName(res []keyValue) string {
	if s := attrString(res, "service.name"); s != "" {
		return s
	}
	return "unknown_service"
}

func convertLogs(rls []resourceLogs) Batch {
	var b Batch
	for _, rl := range rls {
		lm := map[string]string{"service_name": serviceName(rl.res)}
		resAttrs := map[string]string{}
		for _, a := range rl.res {
			switch {
			case a.key == "service.name":
			case a.key == "container.name":
				// The agent's key, so a container's logs share one selector
				// whoever sent them.
				lm["container"] = a.val.String()
			case logLabelAttr(a.key):
				lm[sanitizeLabel(a.key)] = a.val.String()
			default:
				resAttrs[a.key] = a.val.String()
			}
		}
		labels := model.FromMap(lm)
		for _, r := range rl.records {
			t := r.t
			if t == 0 {
				t = r.observed
			}
			if t == 0 {
				t = uint64(time.Now().UnixNano())
			}
			var attrs map[string]string
			if len(resAttrs)+len(r.attrs) > 0 {
				attrs = make(map[string]string, len(resAttrs)+len(r.attrs))
				for k, v := range resAttrs {
					attrs[k] = v
				}
				for _, a := range r.attrs {
					attrs[a.key] = a.val.String()
				}
			}
			b.Logs = append(b.Logs, model.LogLine{
				T:        int64(t),
				Labels:   labels,
				Severity: severity(r.sevText, r.sevNum),
				Body:     r.body.String(),
				Attrs:    attrs,
				TraceID:  hexID(r.traceID),
				SpanID:   hexID(r.spanID),
			})
		}
	}
	return b
}

func attrMap(attrs []keyValue) map[string]string {
	if len(attrs) == 0 {
		return nil
	}
	m := make(map[string]string, len(attrs))
	for _, a := range attrs {
		m[a.key] = a.val.String()
	}
	return m
}

func convertSpans(rss []resourceSpans) Batch {
	var b Batch
	for _, rs := range rss {
		svc := serviceName(rs.res)
		res := attrMap(rs.res)
		for _, s := range rs.spans {
			tid, sid := hexID(s.traceID), hexID(s.spanID)
			if tid == "" || sid == "" {
				continue // invalid per the spec
			}
			sp := model.Span{
				TraceID:      tid,
				SpanID:       sid,
				ParentSpanID: hexID(s.parent),
				Service:      svc,
				Name:         s.name,
				Kind:         s.kind,
				Start:        int64(s.start),
				Status:       s.statusCode,
				StatusText:   s.statusMsg,
				Attrs:        attrMap(s.attrs),
				Resource:     res,
			}
			if s.end > s.start {
				sp.Duration = int64(s.end - s.start)
			}
			for _, e := range s.events {
				sp.Events = append(sp.Events, model.SpanEvent{T: int64(e.t), Name: e.name, Attrs: attrMap(e.attrs)})
			}
			for _, l := range s.links {
				sp.Links = append(sp.Links, model.SpanLink{TraceID: hexID(l.traceID), SpanID: hexID(l.spanID)})
			}
			b.Spans = append(b.Spans, sp)
		}
	}
	return b
}
