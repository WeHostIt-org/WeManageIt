package servicelogs

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"

	"wemanageit/internal/platform"
)

// Handler is a slog.Handler keeping records from source as service log
// lines: the record's level, and its message followed by its attributes
// as key=value pairs. Debug records are not kept, whatever Core's log
// level: they are for Core's own output only.
func (m *Module) Handler(source string) slog.Handler {
	s := &lineSink{m: m, source: source}
	inner := slog.NewTextHandler(s, &slog.HandlerOptions{Level: slog.LevelInfo, ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		// The row has its own time and level; the message leads the line.
		if len(groups) == 0 && (a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey) {
			return slog.Attr{}
		}
		return a
	}})
	return &lineHandler{sink: s, inner: inner}
}

// lineSink receives the attributes the text handler writes for one record.
type lineSink struct {
	m      *Module
	source string
	mu     sync.Mutex
	buf    bytes.Buffer
}

func (s *lineSink) Write(p []byte) (int, error) { return s.buf.Write(p) }

type lineHandler struct {
	sink  *lineSink
	inner slog.Handler
}

func (h *lineHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *lineHandler) Handle(ctx context.Context, r slog.Record) error {
	h.sink.mu.Lock()
	h.sink.buf.Reset()
	err := h.inner.Handle(ctx, r)
	attrs := strings.TrimSpace(h.sink.buf.String())
	h.sink.mu.Unlock()
	message := r.Message
	if attrs != "" {
		message += " " + attrs
	}
	h.sink.m.Add(Line{At: r.Time, Source: h.sink.source, Level: platform.LevelName(r.Level), Message: message})
	return err
}

func (h *lineHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &lineHandler{sink: h.sink, inner: h.inner.WithAttrs(attrs)}
}

func (h *lineHandler) WithGroup(name string) slog.Handler {
	return &lineHandler{sink: h.sink, inner: h.inner.WithGroup(name)}
}
