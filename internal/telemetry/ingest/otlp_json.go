package ingest

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
)

// OTLP JSON (the protobuf JSON mapping as the OTLP spec narrows it): field
// names in lowerCamelCase (snake_case is accepted too), 64-bit integers as
// strings or numbers, enums as integers (names are accepted too), trace and
// span IDs as hex, other bytes as base64, doubles as numbers or the strings
// "NaN", "Infinity" and "-Infinity".

type jobj = map[string]any

type jdec struct{ err error }

func (j *jdec) fail(format string, args ...any) {
	if j.err == nil {
		j.err = fmt.Errorf("ingest: otlp json: "+format, args...)
	}
}

func jsonRoot(raw []byte) (jobj, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root jobj
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("ingest: otlp json: %w", err)
	}
	return root, nil
}

var snakeCache sync.Map

func snake(k string) string {
	if v, ok := snakeCache.Load(k); ok {
		return v.(string)
	}
	var b strings.Builder
	for _, r := range k {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	snakeCache.Store(k, b.String())
	return b.String()
}

func (j *jdec) val(m jobj, k string) any {
	if v, ok := m[k]; ok {
		return v
	}
	return m[snake(k)]
}

func (j *jdec) obj(m jobj, k string) jobj {
	v := j.val(m, k)
	if v == nil {
		return nil
	}
	o, ok := v.(jobj)
	if !ok {
		j.fail("%s: want an object", k)
	}
	return o
}

func (j *jdec) objs(m jobj, k string) []jobj {
	v := j.val(m, k)
	if v == nil {
		return nil
	}
	a, ok := v.([]any)
	if !ok {
		j.fail("%s: want an array", k)
		return nil
	}
	out := make([]jobj, 0, len(a))
	for _, e := range a {
		o, ok := e.(jobj)
		if !ok {
			j.fail("%s: want an array of objects", k)
			return nil
		}
		out = append(out, o)
	}
	return out
}

func (j *jdec) str(m jobj, k string) string {
	v := j.val(m, k)
	if v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		j.fail("%s: want a string", k)
	}
	return s
}

func numText(v any) (string, bool) {
	switch x := v.(type) {
	case json.Number:
		return string(x), true
	case string:
		return x, true
	}
	return "", false
}

func (j *jdec) u64v(v any, k string) uint64 {
	if v == nil {
		return 0
	}
	s, ok := numText(v)
	if !ok {
		j.fail("%s: want an integer", k)
		return 0
	}
	if n, err := strconv.ParseUint(s, 10, 64); err == nil {
		return n
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 || f != math.Trunc(f) || f > math.MaxUint64 {
		j.fail("%s: bad unsigned integer %q", k, s)
		return 0
	}
	return uint64(f)
}

func (j *jdec) u64(m jobj, k string) uint64 { return j.u64v(j.val(m, k), k) }

func (j *jdec) i64(m jobj, k string) int64 {
	v := j.val(m, k)
	if v == nil {
		return 0
	}
	s, ok := numText(v)
	if !ok {
		j.fail("%s: want an integer", k)
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) > math.MaxInt64 {
		j.fail("%s: bad integer %q", k, s)
		return 0
	}
	return int64(f)
}

func (j *jdec) f64v(v any, k string) float64 {
	s, ok := numText(v)
	if !ok {
		j.fail("%s: want a number", k)
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		j.fail("%s: bad number %q", k, s)
	}
	return f
}

// f64 reads an optional double; has reports whether it was present.
func (j *jdec) f64(m jobj, k string) (v float64, has bool) {
	x := j.val(m, k)
	if x == nil {
		return 0, false
	}
	return j.f64v(x, k), true
}

func (j *jdec) boolean(m jobj, k string) bool {
	v := j.val(m, k)
	if v == nil {
		return false
	}
	b, ok := v.(bool)
	if !ok {
		j.fail("%s: want a boolean", k)
	}
	return b
}

var otlpEnums = func() map[string]int {
	m := map[string]int{
		"AGGREGATION_TEMPORALITY_UNSPECIFIED": 0,
		"AGGREGATION_TEMPORALITY_DELTA":       1,
		"AGGREGATION_TEMPORALITY_CUMULATIVE":  2,
		"SPAN_KIND_UNSPECIFIED":               0,
		"SPAN_KIND_INTERNAL":                  1,
		"SPAN_KIND_SERVER":                    2,
		"SPAN_KIND_CLIENT":                    3,
		"SPAN_KIND_PRODUCER":                  4,
		"SPAN_KIND_CONSUMER":                  5,
		"STATUS_CODE_UNSET":                   0,
		"STATUS_CODE_OK":                      1,
		"STATUS_CODE_ERROR":                   2,
		"SEVERITY_NUMBER_UNSPECIFIED":         0,
	}
	for i, w := range []string{"TRACE", "DEBUG", "INFO", "WARN", "ERROR", "FATAL"} {
		m["SEVERITY_NUMBER_"+w] = i*4 + 1
		for n := 2; n <= 4; n++ {
			m["SEVERITY_NUMBER_"+w+strconv.Itoa(n)] = i*4 + n
		}
	}
	return m
}()

func (j *jdec) enum(m jobj, k string) int {
	v := j.val(m, k)
	if v == nil {
		return 0
	}
	s, ok := numText(v)
	if !ok {
		j.fail("%s: want an enum", k)
		return 0
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if n, ok := otlpEnums[s]; ok {
		return n
	}
	j.fail("%s: unknown enum value %q", k, s)
	return 0
}

// id reads a trace or span ID in hex.
func (j *jdec) id(m jobj, k string) []byte {
	s := j.str(m, k)
	if s == "" {
		return nil
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		j.fail("%s: bad hex id %q", k, s)
	}
	return b
}

func (j *jdec) attrs(m jobj, k string) []keyValue {
	var out []keyValue
	for _, o := range j.objs(m, k) {
		out = append(out, j.keyValue(o, 0))
	}
	return out
}

func (j *jdec) keyValue(o jobj, depth int) keyValue {
	kv := keyValue{key: j.str(o, "key")}
	if v := j.obj(o, "value"); v != nil {
		kv.val = j.anyValue(v, depth+1)
	}
	return kv
}

func (j *jdec) anyValue(o jobj, depth int) anyValue {
	if depth > maxNesting {
		j.fail("values nested too deeply")
		return anyValue{}
	}
	switch {
	case j.val(o, "stringValue") != nil:
		return anyValue{kind: 's', s: j.str(o, "stringValue")}
	case j.val(o, "boolValue") != nil:
		return anyValue{kind: 'b', b: j.boolean(o, "boolValue")}
	case j.val(o, "intValue") != nil:
		return anyValue{kind: 'i', i: j.i64(o, "intValue")}
	case j.val(o, "doubleValue") != nil:
		f, _ := j.f64(o, "doubleValue")
		return anyValue{kind: 'd', d: f}
	case j.val(o, "bytesValue") != nil:
		b, err := base64.StdEncoding.DecodeString(j.str(o, "bytesValue"))
		if err != nil {
			j.fail("bytesValue: %v", err)
		}
		return anyValue{kind: 'y', raw: b}
	case j.val(o, "arrayValue") != nil:
		v := anyValue{kind: 'a'}
		for _, e := range j.objs(j.obj(o, "arrayValue"), "values") {
			v.arr = append(v.arr, j.anyValue(e, depth+1))
		}
		return v
	case j.val(o, "kvlistValue") != nil:
		v := anyValue{kind: 'k'}
		for _, e := range j.objs(j.obj(o, "kvlistValue"), "values") {
			v.kv = append(v.kv, j.keyValue(e, depth+1))
		}
		return v
	}
	return anyValue{}
}

func (j *jdec) resource(m jobj) []keyValue {
	r := j.obj(m, "resource")
	if r == nil {
		return nil
	}
	return j.attrs(r, "attributes")
}

func (j *jdec) exemplars(m jobj, k string) []exemplar {
	var out []exemplar
	for _, o := range j.objs(m, k) {
		e := exemplar{
			attrs:   j.attrs(o, "filteredAttributes"),
			t:       j.u64(o, "timeUnixNano"),
			traceID: j.id(o, "traceId"),
			spanID:  j.id(o, "spanId"),
		}
		if v, ok := j.f64(o, "asDouble"); ok {
			e.v = v
		} else if j.val(o, "asInt") != nil {
			e.v = float64(j.i64(o, "asInt"))
		}
		out = append(out, e)
	}
	return out
}

func (j *jdec) expBuckets(m jobj, k string) expBuckets {
	o := j.obj(m, k)
	if o == nil {
		return expBuckets{}
	}
	eb := expBuckets{offset: int32(j.i64(o, "offset"))}
	if a, ok := j.val(o, "bucketCounts").([]any); ok {
		for _, v := range a {
			eb.counts = append(eb.counts, j.u64v(v, "bucketCounts"))
		}
	}
	return eb
}

func jsonMetricsRequest(raw []byte) ([]resourceMetrics, error) {
	root, err := jsonRoot(raw)
	if err != nil {
		return nil, err
	}
	j := &jdec{}
	var out []resourceMetrics
	for _, rmo := range j.objs(root, "resourceMetrics") {
		rm := resourceMetrics{res: j.resource(rmo)}
		for _, so := range j.objs(rmo, "scopeMetrics") {
			for _, mo := range j.objs(so, "metrics") {
				rm.metrics = append(rm.metrics, j.metric(mo))
			}
		}
		out = append(out, rm)
	}
	return out, j.err
}

func (j *jdec) metric(mo jobj) metric {
	m := metric{name: j.str(mo, "name"), desc: j.str(mo, "description"), unit: j.str(mo, "unit")}
	var body jobj
	switch {
	case j.val(mo, "gauge") != nil:
		m.typ, body = mGauge, j.obj(mo, "gauge")
	case j.val(mo, "sum") != nil:
		m.typ, body = mSum, j.obj(mo, "sum")
		m.monotonic = j.boolean(body, "isMonotonic")
	case j.val(mo, "histogram") != nil:
		m.typ, body = mHistogram, j.obj(mo, "histogram")
	case j.val(mo, "exponentialHistogram") != nil:
		m.typ, body = mExpHistogram, j.obj(mo, "exponentialHistogram")
	case j.val(mo, "summary") != nil:
		m.typ, body = mSummary, j.obj(mo, "summary")
	default:
		return m
	}
	m.temporality = j.enum(body, "aggregationTemporality")
	for _, p := range j.objs(body, "dataPoints") {
		attrs := j.attrs(p, "attributes")
		start, t := j.u64(p, "startTimeUnixNano"), j.u64(p, "timeUnixNano")
		flags := j.u64(p, "flags")
		switch m.typ {
		case mGauge, mSum:
			dp := numberDP{attrs: attrs, start: start, t: t, flags: flags, ex: j.exemplars(p, "exemplars")}
			if v, ok := j.f64(p, "asDouble"); ok {
				dp.v = v
			} else {
				dp.v = float64(j.i64(p, "asInt"))
			}
			m.nums = append(m.nums, dp)
		case mHistogram:
			dp := histDP{attrs: attrs, start: start, t: t, flags: flags, count: j.u64(p, "count"), ex: j.exemplars(p, "exemplars")}
			dp.sum, dp.hasSum = j.f64(p, "sum")
			if a, ok := j.val(p, "bucketCounts").([]any); ok {
				for _, v := range a {
					dp.buckets = append(dp.buckets, j.u64v(v, "bucketCounts"))
				}
			}
			if a, ok := j.val(p, "explicitBounds").([]any); ok {
				for _, v := range a {
					dp.bounds = append(dp.bounds, j.f64v(v, "explicitBounds"))
				}
			}
			m.hists = append(m.hists, dp)
		case mExpHistogram:
			dp := expDP{attrs: attrs, start: start, t: t, flags: flags, count: j.u64(p, "count"),
				scale: int32(j.i64(p, "scale")), zeroCount: j.u64(p, "zeroCount"),
				pos: j.expBuckets(p, "positive"), neg: j.expBuckets(p, "negative"),
				ex: j.exemplars(p, "exemplars")}
			dp.sum, dp.hasSum = j.f64(p, "sum")
			dp.zeroThreshold, _ = j.f64(p, "zeroThreshold")
			m.exps = append(m.exps, dp)
		case mSummary:
			dp := summaryDP{attrs: attrs, start: start, t: t, flags: flags, count: j.u64(p, "count")}
			dp.sum, _ = j.f64(p, "sum")
			for _, q := range j.objs(p, "quantileValues") {
				qq, _ := j.f64(q, "quantile")
				vv, _ := j.f64(q, "value")
				dp.quantiles = append(dp.quantiles, quantile{qq, vv})
			}
			m.sums = append(m.sums, dp)
		}
	}
	return m
}

func jsonLogsRequest(raw []byte) ([]resourceLogs, error) {
	root, err := jsonRoot(raw)
	if err != nil {
		return nil, err
	}
	j := &jdec{}
	var out []resourceLogs
	for _, rlo := range j.objs(root, "resourceLogs") {
		rl := resourceLogs{res: j.resource(rlo)}
		for _, so := range j.objs(rlo, "scopeLogs") {
			for _, o := range j.objs(so, "logRecords") {
				r := logRecord{
					t:        j.u64(o, "timeUnixNano"),
					observed: j.u64(o, "observedTimeUnixNano"),
					sevNum:   j.enum(o, "severityNumber"),
					sevText:  j.str(o, "severityText"),
					attrs:    j.attrs(o, "attributes"),
					traceID:  j.id(o, "traceId"),
					spanID:   j.id(o, "spanId"),
				}
				if b := j.obj(o, "body"); b != nil {
					r.body = j.anyValue(b, 0)
				}
				rl.records = append(rl.records, r)
			}
		}
		out = append(out, rl)
	}
	return out, j.err
}

func jsonTracesRequest(raw []byte) ([]resourceSpans, error) {
	root, err := jsonRoot(raw)
	if err != nil {
		return nil, err
	}
	j := &jdec{}
	var out []resourceSpans
	for _, rso := range j.objs(root, "resourceSpans") {
		rs := resourceSpans{res: j.resource(rso)}
		for _, so := range j.objs(rso, "scopeSpans") {
			for _, o := range j.objs(so, "spans") {
				s := span{
					traceID:    j.id(o, "traceId"),
					spanID:     j.id(o, "spanId"),
					parent:     j.id(o, "parentSpanId"),
					traceState: j.str(o, "traceState"),
					name:       j.str(o, "name"),
					kind:       j.enum(o, "kind"),
					start:      j.u64(o, "startTimeUnixNano"),
					end:        j.u64(o, "endTimeUnixNano"),
					attrs:      j.attrs(o, "attributes"),
				}
				for _, e := range j.objs(o, "events") {
					s.events = append(s.events, spanEvent{t: j.u64(e, "timeUnixNano"), name: j.str(e, "name"), attrs: j.attrs(e, "attributes")})
				}
				for _, l := range j.objs(o, "links") {
					s.links = append(s.links, spanLink{traceID: j.id(l, "traceId"), spanID: j.id(l, "spanId")})
				}
				if st := j.obj(o, "status"); st != nil {
					s.statusMsg = j.str(st, "message")
					s.statusCode = j.enum(st, "code")
				}
				rs.spans = append(rs.spans, s)
			}
		}
		out = append(out, rs)
	}
	return out, j.err
}
