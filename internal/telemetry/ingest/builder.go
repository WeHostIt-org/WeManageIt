package ingest

import (
	"math"
	"sort"
	"strconv"

	"wemanageit/internal/telemetry/model"
)

// seriesBuilder collects samples into a Batch, merging samples that share
// a label set into one series.
type seriesBuilder struct {
	b   Batch
	idx map[string]int
}

func newSeriesBuilder() *seriesBuilder { return &seriesBuilder{idx: map[string]int{}} }

// add appends a sample to the series for ls and returns its index.
func (sb *seriesBuilder) add(ls model.Labels, s model.Sample) int {
	k := ls.Key()
	i, ok := sb.idx[k]
	if !ok {
		i = len(sb.b.Series)
		sb.b.Series = append(sb.b.Series, model.Series{Labels: ls})
		sb.idx[k] = i
	}
	sb.b.Series[i].Samples = append(sb.b.Series[i].Samples, s)
	return i
}

func (sb *seriesBuilder) exemplar(i int, e model.Exemplar) {
	if sb.b.Exemplars == nil {
		sb.b.Exemplars = map[int][]model.Exemplar{}
	}
	sb.b.Exemplars[i] = append(sb.b.Exemplars[i], e)
}

func (sb *seriesBuilder) metadata(md Metadata) {
	for _, m := range sb.b.Metadata {
		if m.Metric == md.Metric {
			return
		}
	}
	sb.b.Metadata = append(sb.b.Metadata, md)
}

// finish orders each series' samples by time, keeping the first sample
// for a repeated timestamp.
func (sb *seriesBuilder) finish() Batch {
	for i := range sb.b.Series {
		ss := sb.b.Series[i].Samples
		sort.SliceStable(ss, func(a, b int) bool { return ss[a].T < ss[b].T })
		out := ss[:0]
		for j, s := range ss {
			if j > 0 && s.T == out[len(out)-1].T {
				continue
			}
			out = append(out, s)
		}
		sb.b.Series[i].Samples = out
	}
	return sb.b
}

// samples counts the samples in a batch.
func (b Batch) samples() int {
	n := 0
	for _, s := range b.Series {
		n += len(s.Samples)
	}
	return n
}

// fmtFloat renders a float the way Prometheus renders le and quantile
// values.
func fmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// formatLe renders a bucket bound.
func formatLe(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return fmtFloat(v)
}
