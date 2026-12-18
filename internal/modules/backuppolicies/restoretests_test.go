package backuppolicies

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestLostRestoreTestIsInterrupted checks that a restore test whose Server
// dropped, or whose agent stopped reporting, is recorded as interrupted
// rather than failed, and only while its execution still ran.
func TestLostRestoreTestIsInterrupted(t *testing.T) {
	unknown := fmt.Errorf("agent: %w", agentprotocol.OutcomeUnknown("The server went offline. Its outcome is unknown"))
	for _, c := range []struct {
		name          string
		raw           []byte
		agentErr, ctx error
		status        string
		lost          bool
	}{
		{"outcome unknown", nil, unknown, nil, "interrupted", true},
		{"stream cut", nil, context.Canceled, nil, "interrupted", true},
		{"execution stopped", nil, unknown, context.Canceled, "failed", false},
		{"agent error", nil, errors.New("no such snapshot"), nil, "failed", false},
		{"old agent", nil, nil, nil, "failed", false},
		{"answered", []byte(`{"status":"passed","files":3}`), unknown, nil, "passed", false},
	} {
		res, lost := restoreTestOutcome(c.raw, c.agentErr, c.ctx)
		if res.Status != c.status || lost != c.lost {
			t.Errorf("%s: status %q lost %v, want %q %v", c.name, res.Status, lost, c.status, c.lost)
		}
	}
}
