package schedules

import (
	"context"
	"time"
)

// Upcoming is one future occurrence of a Schedule, for the change
// calendar.
type Upcoming struct {
	ScheduleID string
	Name       string
	// TargetKind is procedure, flow or action; ReadOnly marks an Action
	// that does not make changes.
	TargetKind string
	TargetID   string
	TargetName string
	ReadOnly   bool
	At         time.Time
}

// Upcoming lists the occurrences of enabled Schedules in [from, to) that
// are still to come, at most limit in all. Missed occurrences waiting for
// a freeze to end are listed at the time they were due.
func (m *Module) Upcoming(ctx context.Context, from, to time.Time, limit int) ([]Upcoming, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+`,COALESCE(p.name,f.name,a.name,''),COALESCE(NOT a.makes_changes,false)
 FROM schedules s JOIN users u ON u.id=s.owner_id LEFT JOIN procedures p ON p.id=s.procedure_id LEFT JOIN flows f ON f.id=s.flow_id LEFT JOIN actions a ON a.id=s.action_id
 WHERE s.enabled ORDER BY s.next_run`)
	if err != nil {
		return nil, err
	}
	type entry struct {
		s        Schedule
		name     string
		readOnly bool
	}
	var list []entry
	for rows.Next() {
		var e entry
		var s Schedule
		var args, state []byte
		if err = rows.Scan(&s.ID, &s.Name, &s.ProcedureID, &s.FlowID, &s.ActionID, &s.Kind, &s.Expression, &s.Timezone, &s.RunAt, &s.MissedPolicy, &s.Enabled,
			&s.Version, &s.NextRun, &s.Owner, &args, &s.Primary, &s.CheckActionID, &state, &s.ErrorHandlerID, &s.RecoveryHandlerID, &s.Failures, &s.WorkspaceID, &s.FolderID, &s.NodeID, &s.EndsAt,
			&e.name, &e.readOnly); err != nil {
			rows.Close()
			return nil, err
		}
		e.s = s
		list = append(list, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out := []Upcoming{}
	for _, e := range list {
		kind, _, id := e.s.target()
		add := func(at time.Time) bool {
			if len(out) >= limit || e.s.EndsAt != nil && at.After(*e.s.EndsAt) {
				return false
			}
			out = append(out, Upcoming{ScheduleID: e.s.ID, Name: e.s.Name, TargetKind: kind, TargetID: id, TargetName: e.name, ReadOnly: kind == "action" && e.readOnly, At: at})
			return true
		}
		// The next run is due now or later; one already due is waiting.
		if !e.s.NextRun.Before(from) && e.s.NextRun.Before(to) {
			if !add(e.s.NextRun) {
				break
			}
		}
		if e.s.Kind == "once" {
			continue
		}
		c, err := parse(e.s.Expression, e.s.Timezone)
		if err != nil {
			continue
		}
		t := e.s.NextRun
		if t.Before(from) {
			t = from
		}
		for n := 0; n < 500; n++ {
			t = c.Next(t)
			if t.IsZero() || !t.Before(to) || !add(t) {
				break
			}
		}
	}
	return out, nil
}
