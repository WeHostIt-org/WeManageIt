package servicelogs

import (
	"log/slog"
	"testing"
)

// TestHandler keeps records as lines with their level, message and
// attributes, and leaves out debug records.
func TestHandler(t *testing.T) {
	m := &Module{}
	logger := slog.New(m.Handler("core")).With("component", "http")
	logger.Debug("not kept")
	logger.Warn("Client error", "message", "x\ny", "user_id", "u1")
	logger.Info("Plain")
	if len(m.pending) != 2 {
		t.Fatalf("%d lines: %+v", len(m.pending), m.pending)
	}
	if l := m.pending[0]; l.Source != "core" || l.Level != "warn" || l.Message != `Client error component=http message="x\ny" user_id=u1` {
		t.Errorf("%+v", l)
	}
	if l := m.pending[1]; l.Level != "info" || l.Message != "Plain component=http" {
		t.Errorf("%+v", l)
	}
	if Level("could not connect") != "error" || Level("retrying") != "warn" || Level("hello") != "info" {
		t.Error("Level guesses changed")
	}
}
