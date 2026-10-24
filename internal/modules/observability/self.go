package observability

import (
	"bytes"
	"context"
	"io"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/tracing"
)

// SelfMetrics writes Core's own registry in Prometheus text (metrics
// module); Instance names this Core (replica).
type SelfMetricsFunc func(ctx context.Context, w io.Writer) error

// collectSelf scrapes Core's registry in process into the store (§5.5).
func (m *Module) collectSelf(ctx context.Context) {
	if m.SelfMetrics == nil {
		return
	}
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s := m.Current()
		if !s.Enabled || !s.SelfMetrics {
			continue
		}
		var buf bytes.Buffer
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		if err := m.SelfMetrics(c, &buf); err == nil {
			if b, err := ingest.ParseExposition("text/plain", buf.Bytes(), time.Now().UnixMilli()); err == nil {
				for i := range b.Series {
					b.Series[i].Labels = b.Series[i].Labels.With("job", "wemanageit").With("instance", m.Instance)
				}
				_ = m.write(c, ingest.Sender{Source: "self"}, b)
			}
		}
		cancel()
	}
}

// LocalSpans stores Core's own spans (tracing's local sink).
func (m *Module) LocalSpans(spans []tracing.LocalSpan) {
	s := m.Current()
	if !s.Enabled || !s.LocalTraces || len(spans) == 0 {
		return
	}
	out := make([]model.Span, 0, len(spans))
	for _, sp := range spans {
		out = append(out, model.Span{TraceID: sp.TraceID, SpanID: sp.SpanID, ParentSpanID: sp.ParentSpanID, Service: sp.Service, Name: sp.Name,
			Kind: sp.Kind, Start: sp.Start.UnixNano(), Duration: sp.End.Sub(sp.Start).Nanoseconds(), Status: sp.Status, StatusText: sp.StatusMessage,
			Attrs: sp.Attrs, Resource: map[string]string{"service.instance.id": m.Instance}})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.write(ctx, ingest.Sender{Source: "tracing"}, ingest.Batch{Spans: out})
}

// ServiceLog stores one of Core's service log lines (§5.6). Lines are
// batched by the caller (servicelogs flushes in batches).
func (m *Module) ServiceLogs(lines []model.LogLine) {
	s := m.Current()
	if !s.Enabled || len(lines) == 0 {
		return
	}
	for i := range lines {
		lines[i].Labels = lines[i].Labels.With("service", "wemanageit").With("instance", m.Instance)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = m.write(ctx, ingest.Sender{Source: "servicelogs"}, ingest.Batch{Logs: lines})
}

// logBuffer batches service log lines for ServiceLogs.
type logBuffer struct {
	m     *Module
	lines chan model.LogLine
}

func newLogBuffer(m *Module) *logBuffer {
	return &logBuffer{m: m, lines: make(chan model.LogLine, 10000)}
}

// Add queues a line; when the queue is full the line is dropped.
func (b *logBuffer) Add(at time.Time, level, source, message string) {
	l := model.LogLine{T: at.UnixNano(), Severity: level, Body: message, Labels: model.Labels{{Name: "source", Value: source}}}
	select {
	case b.lines <- l:
	default:
	}
}

func (b *logBuffer) run(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var batch []model.LogLine
	for {
		select {
		case <-ctx.Done():
			b.m.ServiceLogs(batch)
			return
		case l := <-b.lines:
			batch = append(batch, l)
			if len(batch) >= 1000 {
				b.m.ServiceLogs(batch)
				batch = nil
			}
		case <-t.C:
			if len(batch) > 0 {
				b.m.ServiceLogs(batch)
				batch = nil
			}
		}
	}
}

// ServiceLog queues one service log line (servicelogs' export hook).
func (m *Module) ServiceLog(at time.Time, level, source, message string) {
	m.logs.Add(at, level, source, message)
}
