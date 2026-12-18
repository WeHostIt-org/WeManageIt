package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestUnknownAgentOutcomeIsInterrupted checks that an execution whose
// handler lost track of agent work (its Server dropped) ends interrupted,
// like one a restart cut, so callers such as Recovery do not take it for a
// plain failure and repeat it on their own; an ordinary failure is not.
func TestUnknownAgentOutcomeIsInterrupted(t *testing.T) {
	m, u := fixture(t)
	m.Handle("lost", func(context.Context, json.RawMessage, io.Writer) error {
		return fmt.Errorf("restore: %w", agentprotocol.OutcomeUnknown("The server went offline during the operation. Its outcome is unknown"))
	})
	m.Handle("broken", func(context.Context, json.RawMessage, io.Writer) error { return errors.New("the snapshot is damaged") })
	runWorker(t, m)
	lost, err := m.Enqueue(context.Background(), u, "lost", "lost", "lost", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	broken, err := m.Enqueue(context.Background(), u, "broken", "broken", "broken", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, m, lost.ID, "failed"); !j.Interrupted || !strings.Contains(j.Output, "outcome is unknown") {
		t.Fatalf("lost agent work: interrupted %v, output %q", j.Interrupted, j.Output)
	}
	if j := waitJob(t, m, broken.ID, "failed"); j.Interrupted {
		t.Fatalf("an ordinary failure was marked interrupted: %+v", j)
	}
}
