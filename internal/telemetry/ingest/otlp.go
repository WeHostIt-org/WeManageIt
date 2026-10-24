package ingest

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"strconv"
	"strings"
)

// OTLP/HTTP decoding (design §5.3): ExportMetricsServiceRequest,
// ExportLogsServiceRequest and ExportTraceServiceRequest, as protobuf or as
// OTLP JSON, optionally gzip-compressed. Both encodings decode into the
// intermediate shapes below, which otlp_convert.go turns into a Batch.
//
// Field numbers, from opentelemetry-proto (v1.x):
//
//	common/v1/common.proto
//	  AnyValue: string_value=1 bool_value=2 int_value=3 double_value=4
//	            array_value=5 kvlist_value=6 bytes_value=7
//	  ArrayValue: values=1          KeyValueList: values=1
//	  KeyValue: key=1 value=2
//	  InstrumentationScope: name=1 version=2 attributes=3 (not used)
//	resource/v1/resource.proto
//	  Resource: attributes=1 dropped_attributes_count=2
//	metrics/v1/metrics.proto
//	  ExportMetricsServiceRequest: resource_metrics=1
//	  ResourceMetrics: resource=1 scope_metrics=2 schema_url=3
//	  ScopeMetrics: scope=1 metrics=2 schema_url=3
//	  Metric: name=1 description=2 unit=3 gauge=5 sum=7 histogram=9
//	          exponential_histogram=10 summary=11 metadata=12
//	  Gauge: data_points=1
//	  Sum: data_points=1 aggregation_temporality=2 is_monotonic=3
//	  Histogram, ExponentialHistogram: data_points=1 aggregation_temporality=2
//	  Summary: data_points=1
//	  AggregationTemporality: UNSPECIFIED=0 DELTA=1 CUMULATIVE=2
//	  NumberDataPoint: start_time_unix_nano=2 (fixed64) time_unix_nano=3
//	          (fixed64) as_double=4 exemplars=5 as_int=6 (sfixed64)
//	          attributes=7 flags=8
//	  HistogramDataPoint: start=2 time=3 count=4 (fixed64) sum=5 (double)
//	          bucket_counts=6 (packed fixed64) explicit_bounds=7 (packed
//	          double) exemplars=8 attributes=9 flags=10 min=11 max=12
//	  ExponentialHistogramDataPoint: attributes=1 start=2 time=3 count=4
//	          sum=5 scale=6 (sint32) zero_count=7 (fixed64) positive=8
//	          negative=9 flags=10 exemplars=11 min=12 max=13
//	          zero_threshold=14
//	    Buckets: offset=1 (sint32) bucket_counts=2 (packed uint64)
//	  SummaryDataPoint: start=2 time=3 count=4 (fixed64) sum=5
//	          quantile_values=6 attributes=7 flags=8
//	    ValueAtQuantile: quantile=1 value=2
//	  Exemplar: time_unix_nano=2 as_double=3 span_id=4 trace_id=5
//	          as_int=6 filtered_attributes=7
//	  DataPointFlags: NO_RECORDED_VALUE=1
//	logs/v1/logs.proto
//	  ExportLogsServiceRequest: resource_logs=1
//	  ResourceLogs: resource=1 scope_logs=2 schema_url=3
//	  ScopeLogs: scope=1 log_records=2 schema_url=3
//	  LogRecord: time_unix_nano=1 (fixed64) severity_number=2
//	          severity_text=3 body=5 attributes=6 dropped_attributes_count=7
//	          flags=8 (fixed32) trace_id=9 span_id=10
//	          observed_time_unix_nano=11 (fixed64) event_name=12
//	trace/v1/trace.proto
//	  ExportTraceServiceRequest: resource_spans=1
//	  ResourceSpans: resource=1 scope_spans=2 schema_url=3
//	  ScopeSpans: scope=1 spans=2 schema_url=3
//	  Span: trace_id=1 span_id=2 trace_state=3 parent_span_id=4 name=5
//	          kind=6 start_time_unix_nano=7 end_time_unix_nano=8
//	          attributes=9 dropped_attributes_count=10 events=11
//	          dropped_events_count=12 links=13 dropped_links_count=14
//	          status=15 flags=16 (fixed32)
//	  Span.Event: time_unix_nano=1 name=2 attributes=3
//	  Span.Link: trace_id=1 span_id=2 trace_state=3 attributes=4 flags=6
//	  Status: message=2 code=3 (1 is reserved)
//	  SpanKind: UNSPECIFIED=0 INTERNAL=1 SERVER=2 CLIENT=3 PRODUCER=4
//	          CONSUMER=5        StatusCode: UNSET=0 OK=1 ERROR=2

// MaxDecodedBytes caps a request body after decompression.
const MaxDecodedBytes = 64 << 20

var (
	ErrUnsupportedContentType = errors.New("ingest: unsupported content type")
	ErrUnsupportedEncoding    = errors.New("ingest: unsupported content encoding")
	ErrTooLarge               = errors.New("ingest: payload too large")
)

// DecodeOTLPMetrics decodes an OTLP metrics export. Delta temporality is
// converted to cumulative within this request only; use
// DecodeOTLPMetricsWith and a long-lived DeltaConverter to carry totals
// across requests.
func DecodeOTLPMetrics(contentType, contentEncoding string, body []byte) (Batch, error) {
	return DecodeOTLPMetricsWith(nil, contentType, contentEncoding, body)
}

// DecodeOTLPMetricsWith decodes an OTLP metrics export, accumulating delta
// points in conv (nil: a converter local to this request).
func DecodeOTLPMetricsWith(conv *DeltaConverter, contentType, contentEncoding string, body []byte) (Batch, error) {
	isJSON, raw, err := otlpBody(contentType, contentEncoding, body)
	if err != nil {
		return Batch{}, err
	}
	var rms []resourceMetrics
	if isJSON {
		rms, err = jsonMetricsRequest(raw)
	} else {
		rms, err = pbMetricsRequest(raw)
	}
	if err != nil {
		return Batch{}, err
	}
	if conv == nil {
		conv = NewDeltaConverter(0)
	}
	return convertMetrics(rms, conv), nil
}

// DecodeOTLPLogs decodes an OTLP logs export.
func DecodeOTLPLogs(contentType, contentEncoding string, body []byte) (Batch, error) {
	isJSON, raw, err := otlpBody(contentType, contentEncoding, body)
	if err != nil {
		return Batch{}, err
	}
	var rls []resourceLogs
	if isJSON {
		rls, err = jsonLogsRequest(raw)
	} else {
		rls, err = pbLogsRequest(raw)
	}
	if err != nil {
		return Batch{}, err
	}
	return convertLogs(rls), nil
}

// DecodeOTLPTraces decodes an OTLP traces export.
func DecodeOTLPTraces(contentType, contentEncoding string, body []byte) (Batch, error) {
	isJSON, raw, err := otlpBody(contentType, contentEncoding, body)
	if err != nil {
		return Batch{}, err
	}
	var rss []resourceSpans
	if isJSON {
		rss, err = jsonTracesRequest(raw)
	} else {
		rss, err = pbTracesRequest(raw)
	}
	if err != nil {
		return Batch{}, err
	}
	return convertSpans(rss), nil
}

// otlpBody undoes the content encoding and picks the decoder.
func otlpBody(contentType, contentEncoding string, body []byte) (isJSON bool, raw []byte, err error) {
	raw, err = decompress(contentEncoding, body, MaxDecodedBytes)
	if err != nil {
		return false, nil, err
	}
	mt := ""
	if strings.TrimSpace(contentType) != "" {
		mt, _, err = mime.ParseMediaType(contentType)
		if err != nil {
			return false, nil, fmt.Errorf("%w: %q", ErrUnsupportedContentType, contentType)
		}
	}
	switch mt {
	case "", "application/x-protobuf", "application/protobuf":
		return false, raw, nil
	case "application/json":
		return true, raw, nil
	}
	return false, nil, fmt.Errorf("%w: %q", ErrUnsupportedContentType, contentType)
}

// decompress handles identity and gzip, failing beyond max bytes.
func decompress(contentEncoding string, body []byte, max int64) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(contentEncoding)) {
	case "", "identity":
		if int64(len(body)) > max {
			return nil, ErrTooLarge
		}
		return body, nil
	case "gzip", "x-gzip":
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("ingest: gzip: %w", err)
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, max+1))
		if err != nil {
			return nil, fmt.Errorf("ingest: gzip: %w", err)
		}
		if int64(len(out)) > max {
			return nil, ErrTooLarge
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrUnsupportedEncoding, contentEncoding)
}

// ---- intermediate shapes ----

type anyValue struct {
	kind byte // 0 empty, 's' string, 'b' bool, 'i' int, 'd' double, 'a' array, 'k' kvlist, 'y' bytes
	s    string
	b    bool
	i    int64
	d    float64
	arr  []anyValue
	kv   []keyValue
	raw  []byte
}

type keyValue struct {
	key string
	val anyValue
}

// String renders the value: strings as they are, scalars in their usual
// form, bytes as base64 and arrays and maps as JSON.
func (v anyValue) String() string {
	switch v.kind {
	case 's':
		return v.s
	case 'b':
		return strconv.FormatBool(v.b)
	case 'i':
		return strconv.FormatInt(v.i, 10)
	case 'd':
		return strconv.FormatFloat(v.d, 'g', -1, 64)
	case 'y':
		return base64.StdEncoding.EncodeToString(v.raw)
	case 'a', 'k':
		b, err := json.Marshal(v.jsonValue())
		if err != nil {
			return ""
		}
		return string(b)
	}
	return ""
}

func (v anyValue) jsonValue() any {
	switch v.kind {
	case 's':
		return v.s
	case 'b':
		return v.b
	case 'i':
		return v.i
	case 'd':
		if math.IsNaN(v.d) || math.IsInf(v.d, 0) {
			return strconv.FormatFloat(v.d, 'g', -1, 64)
		}
		return v.d
	case 'y':
		return base64.StdEncoding.EncodeToString(v.raw)
	case 'a':
		out := make([]any, len(v.arr))
		for i, e := range v.arr {
			out[i] = e.jsonValue()
		}
		return out
	case 'k':
		out := make(map[string]any, len(v.kv))
		for _, e := range v.kv {
			out[e.key] = e.val.jsonValue()
		}
		return out
	}
	return nil
}

type resourceMetrics struct {
	res     []keyValue
	metrics []metric
}

const (
	mGauge = iota + 1
	mSum
	mHistogram
	mExpHistogram
	mSummary
)

const (
	temporalityDelta      = 1
	temporalityCumulative = 2
)

const flagNoRecordedValue = 1

type metric struct {
	name, desc, unit string
	typ              int
	temporality      int
	monotonic        bool
	nums             []numberDP
	hists            []histDP
	exps             []expDP
	sums             []summaryDP
}

type numberDP struct {
	attrs    []keyValue
	start, t uint64
	v        float64
	flags    uint64
	ex       []exemplar
}

type histDP struct {
	attrs    []keyValue
	start, t uint64
	count    uint64
	sum      float64
	hasSum   bool
	buckets  []uint64
	bounds   []float64
	flags    uint64
	ex       []exemplar
}

type expBuckets struct {
	offset int32
	counts []uint64
}

type expDP struct {
	attrs         []keyValue
	start, t      uint64
	count         uint64
	sum           float64
	hasSum        bool
	scale         int32
	zeroCount     uint64
	zeroThreshold float64
	pos, neg      expBuckets
	flags         uint64
	ex            []exemplar
}

type quantile struct{ q, v float64 }

type summaryDP struct {
	attrs     []keyValue
	start, t  uint64
	count     uint64
	sum       float64
	quantiles []quantile
	flags     uint64
}

type exemplar struct {
	attrs           []keyValue
	t               uint64
	v               float64
	traceID, spanID []byte
}

type resourceLogs struct {
	res     []keyValue
	records []logRecord
}

type logRecord struct {
	t, observed     uint64
	sevNum          int
	sevText         string
	body            anyValue
	attrs           []keyValue
	traceID, spanID []byte
}

type resourceSpans struct {
	res   []keyValue
	spans []span
}

type span struct {
	traceID, spanID, parent []byte
	traceState, name        string
	kind                    int
	start, end              uint64
	attrs                   []keyValue
	events                  []spanEvent
	links                   []spanLink
	statusMsg               string
	statusCode              int
}

type spanEvent struct {
	t     uint64
	name  string
	attrs []keyValue
}

type spanLink struct{ traceID, spanID []byte }

// ---- protobuf ----

// pbEach calls fn for every field of a message.
func pbEach(b []byte, fn func(d *pbDec, field, wt int) error) error {
	d := pbDec{b}
	for d.more() {
		f, wt, err := d.key()
		if err != nil {
			return err
		}
		if err := fn(&d, f, wt); err != nil {
			return err
		}
	}
	return nil
}

// pbSub decodes a nested message field with fn.
func pbSub(d *pbDec, wt int, fn func(d *pbDec, field, wt int) error) error {
	b, err := d.bytes(wt)
	if err != nil {
		return err
	}
	return pbEach(b, fn)
}

func pbAnyValue(b []byte, depth int) (anyValue, error) {
	if depth > maxNesting {
		return anyValue{}, fmt.Errorf("%w: values nested too deeply", errPB)
	}
	var v anyValue
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		switch f {
		case 1:
			s, err := d.str(wt)
			v = anyValue{kind: 's', s: s}
			return err
		case 2:
			x, err := d.u64(wt)
			v = anyValue{kind: 'b', b: x != 0}
			return err
		case 3:
			x, err := d.u64(wt)
			v = anyValue{kind: 'i', i: int64(x)}
			return err
		case 4:
			x, err := d.double(wt)
			v = anyValue{kind: 'd', d: x}
			return err
		case 5: // ArrayValue
			v = anyValue{kind: 'a'}
			return pbSub(d, wt, func(d *pbDec, f, wt int) error {
				if f != 1 {
					return d.skip(wt)
				}
				b, err := d.bytes(wt)
				if err != nil {
					return err
				}
				e, err := pbAnyValue(b, depth+1)
				v.arr = append(v.arr, e)
				return err
			})
		case 6: // KeyValueList
			v = anyValue{kind: 'k'}
			return pbSub(d, wt, func(d *pbDec, f, wt int) error {
				if f != 1 {
					return d.skip(wt)
				}
				b, err := d.bytes(wt)
				if err != nil {
					return err
				}
				kv, err := pbKeyValue(b, depth+1)
				v.kv = append(v.kv, kv)
				return err
			})
		case 7:
			x, err := d.bytes(wt)
			v = anyValue{kind: 'y', raw: x}
			return err
		}
		return d.skip(wt)
	})
	return v, err
}

func pbKeyValue(b []byte, depth int) (keyValue, error) {
	var kv keyValue
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		switch f {
		case 1:
			s, err := d.str(wt)
			kv.key = s
			return err
		case 2:
			x, err := d.bytes(wt)
			if err != nil {
				return err
			}
			kv.val, err = pbAnyValue(x, depth+1)
			return err
		}
		return d.skip(wt)
	})
	return kv, err
}

// pbAttr appends one KeyValue field to attrs.
func pbAttr(d *pbDec, wt int, attrs *[]keyValue) error {
	b, err := d.bytes(wt)
	if err != nil {
		return err
	}
	kv, err := pbKeyValue(b, 0)
	if err != nil {
		return err
	}
	*attrs = append(*attrs, kv)
	return nil
}

func pbResource(d *pbDec, wt int, attrs *[]keyValue) error {
	return pbSub(d, wt, func(d *pbDec, f, wt int) error {
		if f == 1 {
			return pbAttr(d, wt, attrs)
		}
		return d.skip(wt)
	})
}

func pbMetricsRequest(b []byte) ([]resourceMetrics, error) {
	var out []resourceMetrics
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		if f != 1 {
			return d.skip(wt)
		}
		var rm resourceMetrics
		err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
			switch f {
			case 1:
				return pbResource(d, wt, &rm.res)
			case 2: // ScopeMetrics
				return pbSub(d, wt, func(d *pbDec, f, wt int) error {
					if f != 2 {
						return d.skip(wt)
					}
					b, err := d.bytes(wt)
					if err != nil {
						return err
					}
					m, err := pbMetric(b)
					rm.metrics = append(rm.metrics, m)
					return err
				})
			}
			return d.skip(wt)
		})
		out = append(out, rm)
		return err
	})
	return out, err
}

func pbMetric(b []byte) (metric, error) {
	var m metric
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 1:
			m.name, err = d.str(wt)
		case 2:
			m.desc, err = d.str(wt)
		case 3:
			m.unit, err = d.str(wt)
		case 5, 7: // Gauge, Sum
			if f == 5 {
				m.typ = mGauge
			} else {
				m.typ = mSum
			}
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				switch f {
				case 1:
					b, err := d.bytes(wt)
					if err != nil {
						return err
					}
					p, err := pbNumberDP(b)
					m.nums = append(m.nums, p)
					return err
				case 2:
					x, err := d.u64(wt)
					m.temporality = int(x)
					return err
				case 3:
					x, err := d.u64(wt)
					m.monotonic = x != 0
					return err
				}
				return d.skip(wt)
			})
		case 9:
			m.typ = mHistogram
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				switch f {
				case 1:
					b, err := d.bytes(wt)
					if err != nil {
						return err
					}
					p, err := pbHistDP(b)
					m.hists = append(m.hists, p)
					return err
				case 2:
					x, err := d.u64(wt)
					m.temporality = int(x)
					return err
				}
				return d.skip(wt)
			})
		case 10:
			m.typ = mExpHistogram
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				switch f {
				case 1:
					b, err := d.bytes(wt)
					if err != nil {
						return err
					}
					p, err := pbExpDP(b)
					m.exps = append(m.exps, p)
					return err
				case 2:
					x, err := d.u64(wt)
					m.temporality = int(x)
					return err
				}
				return d.skip(wt)
			})
		case 11:
			m.typ = mSummary
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				if f != 1 {
					return d.skip(wt)
				}
				b, err := d.bytes(wt)
				if err != nil {
					return err
				}
				p, err := pbSummaryDP(b)
				m.sums = append(m.sums, p)
				return err
			})
		default:
			err = d.skip(wt)
		}
		return err
	})
	return m, err
}

func pbNumberDP(b []byte) (numberDP, error) {
	var p numberDP
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 2:
			p.start, err = d.fix64(wt)
		case 3:
			p.t, err = d.fix64(wt)
		case 4:
			p.v, err = d.double(wt)
		case 5:
			err = pbExemplar(d, wt, &p.ex)
		case 6:
			var x uint64
			x, err = d.fix64(wt)
			p.v = float64(int64(x))
		case 7:
			err = pbAttr(d, wt, &p.attrs)
		case 8:
			p.flags, err = d.u64(wt)
		default:
			err = d.skip(wt)
		}
		return err
	})
	return p, err
}

func pbHistDP(b []byte) (histDP, error) {
	var p histDP
	var bounds []uint64
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 2:
			p.start, err = d.fix64(wt)
		case 3:
			p.t, err = d.fix64(wt)
		case 4:
			p.count, err = d.fix64(wt)
		case 5:
			p.sum, err = d.double(wt)
			p.hasSum = true
		case 6:
			p.buckets, err = d.packedFixed64(wt, p.buckets)
		case 7:
			bounds, err = d.packedFixed64(wt, bounds)
		case 8:
			err = pbExemplar(d, wt, &p.ex)
		case 9:
			err = pbAttr(d, wt, &p.attrs)
		case 10:
			p.flags, err = d.u64(wt)
		default:
			err = d.skip(wt)
		}
		return err
	})
	for _, x := range bounds {
		p.bounds = append(p.bounds, math.Float64frombits(x))
	}
	return p, err
}

func pbExpBuckets(d *pbDec, wt int, eb *expBuckets) error {
	return pbSub(d, wt, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 1:
			eb.offset, err = d.sint32(wt)
		case 2:
			eb.counts, err = d.packedVarint(wt, eb.counts)
		default:
			err = d.skip(wt)
		}
		return err
	})
}

func pbExpDP(b []byte) (expDP, error) {
	var p expDP
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 1:
			err = pbAttr(d, wt, &p.attrs)
		case 2:
			p.start, err = d.fix64(wt)
		case 3:
			p.t, err = d.fix64(wt)
		case 4:
			p.count, err = d.fix64(wt)
		case 5:
			p.sum, err = d.double(wt)
			p.hasSum = true
		case 6:
			p.scale, err = d.sint32(wt)
		case 7:
			p.zeroCount, err = d.fix64(wt)
		case 8:
			err = pbExpBuckets(d, wt, &p.pos)
		case 9:
			err = pbExpBuckets(d, wt, &p.neg)
		case 10:
			p.flags, err = d.u64(wt)
		case 11:
			err = pbExemplar(d, wt, &p.ex)
		case 14:
			p.zeroThreshold, err = d.double(wt)
		default:
			err = d.skip(wt)
		}
		return err
	})
	return p, err
}

func pbSummaryDP(b []byte) (summaryDP, error) {
	var p summaryDP
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 2:
			p.start, err = d.fix64(wt)
		case 3:
			p.t, err = d.fix64(wt)
		case 4:
			p.count, err = d.fix64(wt)
		case 5:
			p.sum, err = d.double(wt)
		case 6:
			var q quantile
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 1:
					q.q, err = d.double(wt)
				case 2:
					q.v, err = d.double(wt)
				default:
					err = d.skip(wt)
				}
				return err
			})
			p.quantiles = append(p.quantiles, q)
		case 7:
			err = pbAttr(d, wt, &p.attrs)
		case 8:
			p.flags, err = d.u64(wt)
		default:
			err = d.skip(wt)
		}
		return err
	})
	return p, err
}

func pbExemplar(d *pbDec, wt int, dst *[]exemplar) error {
	var e exemplar
	err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 2:
			e.t, err = d.fix64(wt)
		case 3:
			e.v, err = d.double(wt)
		case 4:
			e.spanID, err = d.bytes(wt)
		case 5:
			e.traceID, err = d.bytes(wt)
		case 6:
			var x uint64
			x, err = d.fix64(wt)
			e.v = float64(int64(x))
		case 7:
			err = pbAttr(d, wt, &e.attrs)
		default:
			err = d.skip(wt)
		}
		return err
	})
	*dst = append(*dst, e)
	return err
}

func pbLogsRequest(b []byte) ([]resourceLogs, error) {
	var out []resourceLogs
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		if f != 1 {
			return d.skip(wt)
		}
		var rl resourceLogs
		err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
			switch f {
			case 1:
				return pbResource(d, wt, &rl.res)
			case 2: // ScopeLogs
				return pbSub(d, wt, func(d *pbDec, f, wt int) error {
					if f != 2 {
						return d.skip(wt)
					}
					b, err := d.bytes(wt)
					if err != nil {
						return err
					}
					r, err := pbLogRecord(b)
					rl.records = append(rl.records, r)
					return err
				})
			}
			return d.skip(wt)
		})
		out = append(out, rl)
		return err
	})
	return out, err
}

func pbLogRecord(b []byte) (logRecord, error) {
	var r logRecord
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 1:
			r.t, err = d.fix64(wt)
		case 2:
			var x uint64
			x, err = d.u64(wt)
			r.sevNum = int(x)
		case 3:
			r.sevText, err = d.str(wt)
		case 5:
			var x []byte
			if x, err = d.bytes(wt); err == nil {
				r.body, err = pbAnyValue(x, 0)
			}
		case 6:
			err = pbAttr(d, wt, &r.attrs)
		case 9:
			r.traceID, err = d.bytes(wt)
		case 10:
			r.spanID, err = d.bytes(wt)
		case 11:
			r.observed, err = d.fix64(wt)
		default:
			err = d.skip(wt)
		}
		return err
	})
	return r, err
}

func pbTracesRequest(b []byte) ([]resourceSpans, error) {
	var out []resourceSpans
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		if f != 1 {
			return d.skip(wt)
		}
		var rs resourceSpans
		err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
			switch f {
			case 1:
				return pbResource(d, wt, &rs.res)
			case 2: // ScopeSpans
				return pbSub(d, wt, func(d *pbDec, f, wt int) error {
					if f != 2 {
						return d.skip(wt)
					}
					b, err := d.bytes(wt)
					if err != nil {
						return err
					}
					s, err := pbSpan(b)
					rs.spans = append(rs.spans, s)
					return err
				})
			}
			return d.skip(wt)
		})
		out = append(out, rs)
		return err
	})
	return out, err
}

func pbSpan(b []byte) (span, error) {
	var s span
	err := pbEach(b, func(d *pbDec, f, wt int) error {
		var err error
		var x uint64
		switch f {
		case 1:
			s.traceID, err = d.bytes(wt)
		case 2:
			s.spanID, err = d.bytes(wt)
		case 3:
			s.traceState, err = d.str(wt)
		case 4:
			s.parent, err = d.bytes(wt)
		case 5:
			s.name, err = d.str(wt)
		case 6:
			x, err = d.u64(wt)
			s.kind = int(x)
		case 7:
			s.start, err = d.fix64(wt)
		case 8:
			s.end, err = d.fix64(wt)
		case 9:
			err = pbAttr(d, wt, &s.attrs)
		case 11:
			var e spanEvent
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 1:
					e.t, err = d.fix64(wt)
				case 2:
					e.name, err = d.str(wt)
				case 3:
					err = pbAttr(d, wt, &e.attrs)
				default:
					err = d.skip(wt)
				}
				return err
			})
			s.events = append(s.events, e)
		case 13:
			var l spanLink
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 1:
					l.traceID, err = d.bytes(wt)
				case 2:
					l.spanID, err = d.bytes(wt)
				default:
					err = d.skip(wt)
				}
				return err
			})
			s.links = append(s.links, l)
		case 15:
			err = pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 2:
					s.statusMsg, err = d.str(wt)
				case 3:
					var x uint64
					x, err = d.u64(wt)
					s.statusCode = int(x)
				default:
					err = d.skip(wt)
				}
				return err
			})
		default:
			err = d.skip(wt)
		}
		return err
	})
	return s, err
}
