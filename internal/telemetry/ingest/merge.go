package ingest

import (
	"slices"

	"wemanageit/internal/telemetry/model"
)

// AddLabels gives every series and log line the labels it does not have.
func (b *Batch) AddLabels(labels map[string]string) {
	add := func(ls model.Labels) model.Labels {
		for k, v := range labels {
			if v != "" && !ls.Has(k) {
				ls = ls.With(k, v)
			}
		}
		return ls
	}
	for i := range b.Series {
		b.Series[i].Labels = add(b.Series[i].Labels)
	}
	for i := range b.Logs {
		b.Logs[i].Labels = add(b.Logs[i].Labels)
	}
}

// Merge joins batches of samples and log lines into one, with each series
// once and its samples in time order.
func Merge(batches []Batch) Batch {
	if len(batches) == 1 {
		return batches[0]
	}
	var out Batch
	at, known := map[string]int{}, map[string]bool{}
	for _, b := range batches {
		for _, s := range b.Series {
			k := s.Labels.Key()
			i, ok := at[k]
			if !ok {
				at[k] = len(out.Series)
				out.Series = append(out.Series, model.Series{Labels: s.Labels, Samples: slices.Clone(s.Samples)})
				continue
			}
			out.Series[i].Samples = append(out.Series[i].Samples, s.Samples...)
		}
		for _, m := range b.Metadata {
			if !known[m.Metric] {
				known[m.Metric] = true
				out.Metadata = append(out.Metadata, m)
			}
		}
		out.Logs = append(out.Logs, b.Logs...)
	}
	for i := range out.Series {
		slices.SortStableFunc(out.Series[i].Samples, func(a, b model.Sample) int {
			switch {
			case a.T < b.T:
				return -1
			case a.T > b.T:
				return 1
			}
			return 0
		})
	}
	return out
}
