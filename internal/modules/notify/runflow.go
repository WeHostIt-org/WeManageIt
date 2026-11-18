package notify

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Flows starts Flows for Run Flow steps (docs/NOTIFICATIONS.md#run-flow).
// It is the flows module.
type Flows interface {
	// StartNotification starts a graph Flow at its Notification Event
	// trigger with item as its input, returning the run's execution ID and
	// the Flow's name.
	StartNotification(ctx context.Context, flowID string, item map[string]any) (job, name string, err error)
}

// fromFlow says whether a Flow's run raised an event: its alerts, and its
// own executions ending. Such events do not start Flows, so a Flow cannot
// start itself over and over.
func fromFlow(e Event) bool {
	return e.SourceID == InternalSource && (e.Type == AlertType("flow") || e.Fields["kind"] == "flow.run")
}

// runFlow runs a Run Flow step. A Flow that cannot start is noted on the
// trace and the route goes on to its next step.
func (m *Module) runFlow(ctx context.Context, q queryer, s Step, e Event, dry bool, add func(Step, string, string)) error {
	var name string
	err := q.QueryRow(ctx, `SELECT name FROM flows WHERE id::text=$1`, s.FlowID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		add(s, "failed", "The Flow no longer exists")
		return nil
	}
	if err != nil {
		return err
	}
	switch {
	case fromFlow(e):
		add(s, "skipped", "Events a Flow's run raised do not start Flows")
	case dry:
		add(s, "would-run-flow", "Would start "+name+" with the event")
	case m.Flows == nil:
		add(s, "failed", "Flows is not available")
	default:
		job, _, err := m.Flows.StartNotification(ctx, s.FlowID, eventData(e))
		if err != nil {
			add(s, "failed", name+" did not start: "+err.Error())
			return nil
		}
		add(s, "ran-flow", "Started "+name+" (execution "+job+")")
	}
	return nil
}
