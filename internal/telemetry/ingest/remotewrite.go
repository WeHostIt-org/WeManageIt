package ingest

import (
	"fmt"
	"sort"

	"github.com/klauspost/compress/snappy"

	"wemanageit/internal/telemetry/model"
)

// Prometheus remote-write 1.0: a snappy block-compressed WriteRequest.
//
//	WriteRequest: timeseries=1 metadata=3
//	TimeSeries: labels=1 samples=2 exemplars=3 histograms=4 (native
//	            histograms, skipped)
//	Label: name=1 value=2
//	Sample: value=1 (double) timestamp=2 (int64, ms)
//	Exemplar: labels=1 value=2 (double) timestamp=3 (int64, ms)
//	MetricMetadata: type=1 (enum) metric_family_name=2 help=4 unit=5
//	MetricType: UNKNOWN=0 COUNTER=1 GAUGE=2 HISTOGRAM=3 GAUGEHISTOGRAM=4
//	            SUMMARY=5 INFO=6 STATESET=7

var rwTypes = []string{"unknown", "counter", "gauge", "histogram", "gaugehistogram", "summary", "info", "stateset"}

// DecodeRemoteWrite decodes a remote-write 1.0 request body.
func DecodeRemoteWrite(body []byte) (Batch, error) {
	n, err := snappy.DecodedLen(body)
	if err != nil {
		return Batch{}, fmt.Errorf("ingest: remote write: snappy: %w", err)
	}
	if n > MaxDecodedBytes {
		return Batch{}, ErrTooLarge
	}
	raw, err := snappy.Decode(nil, body)
	if err != nil {
		return Batch{}, fmt.Errorf("ingest: remote write: snappy: %w", err)
	}
	var b Batch
	err = pbEach(raw, func(d *pbDec, f, wt int) error {
		switch f {
		case 1:
			return rwSeries(d, wt, &b)
		case 3:
			var md Metadata
			err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 1:
					var x uint64
					x, err = d.u64(wt)
					md.Type = "unknown"
					if x < uint64(len(rwTypes)) {
						md.Type = rwTypes[x]
					}
				case 2:
					md.Metric, err = d.str(wt)
				case 4:
					md.Help, err = d.str(wt)
				case 5:
					md.Unit, err = d.str(wt)
				default:
					err = d.skip(wt)
				}
				return err
			})
			if md.Type == "" {
				md.Type = "unknown"
			}
			b.Metadata = append(b.Metadata, md)
			return err
		}
		return d.skip(wt)
	})
	if err != nil {
		return Batch{}, fmt.Errorf("ingest: remote write: %w", err)
	}
	return b, nil
}

func rwLabel(d *pbDec, wt int, dst *model.Labels) error {
	var l model.Label
	err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
		var err error
		switch f {
		case 1:
			l.Name, err = d.str(wt)
		case 2:
			l.Value, err = d.str(wt)
		default:
			err = d.skip(wt)
		}
		return err
	})
	if l.Value != "" {
		*dst = append(*dst, l)
	}
	return err
}

// rwLabels sorts a label set and refuses empty or repeated names.
func rwLabels(ls model.Labels) (model.Labels, error) {
	sort.SliceStable(ls, func(i, j int) bool { return ls[i].Name < ls[j].Name })
	for i, l := range ls {
		if l.Name == "" {
			return nil, fmt.Errorf("empty label name")
		}
		if i > 0 && ls[i-1].Name == l.Name {
			return nil, fmt.Errorf("duplicate label %q", l.Name)
		}
	}
	return ls, nil
}

func rwSeries(d *pbDec, wt int, b *Batch) error {
	var s model.Series
	var exs []model.Exemplar
	err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
		switch f {
		case 1:
			return rwLabel(d, wt, &s.Labels)
		case 2:
			var smp model.Sample
			err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 1:
					smp.V, err = d.double(wt)
				case 2:
					var x uint64
					x, err = d.u64(wt)
					smp.T = int64(x)
				default:
					err = d.skip(wt)
				}
				return err
			})
			s.Samples = append(s.Samples, smp)
			return err
		case 3:
			var e model.Exemplar
			err := pbSub(d, wt, func(d *pbDec, f, wt int) error {
				var err error
				switch f {
				case 1:
					err = rwLabel(d, wt, &e.Labels)
				case 2:
					e.V, err = d.double(wt)
				case 3:
					var x uint64
					x, err = d.u64(wt)
					e.T = int64(x)
				default:
					err = d.skip(wt)
				}
				return err
			})
			if err != nil {
				return err
			}
			if e.Labels, err = rwLabels(e.Labels); err != nil {
				return err
			}
			exs = append(exs, e)
			return nil
		}
		return d.skip(wt)
	})
	if err != nil {
		return err
	}
	if s.Labels, err = rwLabels(s.Labels); err != nil {
		return err
	}
	if !s.Labels.Has(model.MetricName) {
		return fmt.Errorf("series %s has no metric name", s.Labels)
	}
	if len(s.Samples) == 0 && len(exs) == 0 {
		return nil // e.g. native histograms only
	}
	if len(exs) > 0 {
		if b.Exemplars == nil {
			b.Exemplars = map[int][]model.Exemplar{}
		}
		b.Exemplars[len(b.Series)] = exs
	}
	b.Series = append(b.Series, s)
	return nil
}

// EncodeRemoteWrite encodes a batch's series, exemplars and metadata as a
// remote-write 1.0 request body (logs and spans are not carried).
func EncodeRemoteWrite(b Batch) ([]byte, error) {
	var e pbEnc
	writeLabels := func(e *pbEnc, ls model.Labels) {
		for _, l := range ls {
			e.msg(1, func(e *pbEnc) {
				e.stringField(1, l.Name)
				e.stringField(2, l.Value)
			})
		}
	}
	for i, s := range b.Series {
		e.msg(1, func(e *pbEnc) {
			writeLabels(e, s.Labels)
			for _, smp := range s.Samples {
				e.msg(2, func(e *pbEnc) {
					e.doubleField(1, smp.V)
					e.varintField(2, uint64(smp.T))
				})
			}
			for _, ex := range b.Exemplars[i] {
				e.msg(3, func(e *pbEnc) {
					writeLabels(e, ex.Labels)
					e.doubleField(2, ex.V)
					e.varintField(3, uint64(ex.T))
				})
			}
		})
	}
	for _, md := range b.Metadata {
		e.msg(3, func(e *pbEnc) {
			t := 0
			for i, name := range rwTypes {
				if name == md.Type {
					t = i
				}
			}
			e.varintField(1, uint64(t))
			e.stringField(2, md.Metric)
			if md.Help != "" {
				e.stringField(4, md.Help)
			}
			if md.Unit != "" {
				e.stringField(5, md.Unit)
			}
		})
	}
	return snappy.Encode(nil, e.b), nil
}
