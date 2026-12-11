// Package ingest turns what senders deliver (agent payloads, OTLP,
// Prometheus remote write and exposition text, Core's own registry,
// service logs and spans) into batches for the telemetry writer. Decoders
// here are hand-written so Core carries no protobuf or OpenTelemetry
// dependency.
package ingest

import (
	"context"

	"wemanageit/internal/telemetry/model"
)

// Batch is decoded telemetry from one request.
type Batch struct {
	Series    []model.Series
	Exemplars map[int][]model.Exemplar // by index into Series
	Metadata  []Metadata
	Logs      []model.LogLine
	Spans     []model.Span
}

// Metadata describes a metric family.
type Metadata struct {
	Metric string
	Type   string // counter, gauge, histogram, summary, unknown
	Unit   string
	Help   string
}

// Sender is the authenticated origin of a batch. The writer stamps its
// reserved labels on everything, whatever the payload says.
type Sender struct {
	Environment string // server (environment) ID, or "" for instance level
	Tenant      string // workspace, or ""
	Source      string // agent, otlp, remote_write, scrape:<job>, self, servicelogs, tracing
	Agent       string
	// Owner is the tenant whose container the batch came from ("" for the
	// platform's): only the agent's own record of its containers sets it
	// (observability.AgentCheckin), never a payload.
	Owner string
	// FixedLabels are added to every series, stream and span.
	FixedLabels map[string]string
	// SeriesLimit caps the active series this sender may create (0: the
	// instance default).
	SeriesLimit int
}

// Writer stores batches.
type Writer interface {
	Write(ctx context.Context, from Sender, b Batch) error
}

// WriterFunc adapts a function to Writer.
type WriterFunc func(ctx context.Context, from Sender, b Batch) error

func (f WriterFunc) Write(ctx context.Context, from Sender, b Batch) error { return f(ctx, from, b) }

// Stamp applies the sender's reserved and fixed labels to a label set,
// dropping any reserved label the payload carried.
func Stamp(ls model.Labels, from Sender) model.Labels {
	out := make(model.Labels, 0, len(ls)+4)
	for _, l := range ls {
		if !model.Reserved(l.Name) {
			out = append(out, l)
		}
	}
	for k, v := range from.FixedLabels {
		if !model.Reserved(k) {
			out = out.With(k, v)
		}
	}
	out = out.With(model.Environment, from.Environment)
	out = out.With(model.Tenant, from.Tenant)
	out = out.With(model.Source, from.Source)
	out = out.With(model.Agent, from.Agent)
	out = out.With(model.Owner, from.Owner)
	return out
}
