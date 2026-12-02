package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/incidents"
)

// Incidents opens and joins incidents for Escalate steps
// (docs/NOTIFICATIONS.md#escalate). It is the incidents module.
type Incidents interface {
	EscalateEvent(ctx context.Context, tx pgx.Tx, in incidents.Escalation) (incidents.EscalationResult, error)
	EscalationPreview(ctx context.Context, in incidents.Escalation) (incidents.EscalationResult, error)
	NotifyEventsResolved(ctx context.Context, tx pgx.Tx, events []int64) error
}

// schemaEscalate (version 5) records on a run the digest it went into (or
// sends) and the incident its Escalate step opened or joined, and who
// acknowledged it.
const schemaEscalate = `ALTER TABLE notify_runs ADD COLUMN digest_id bigint,ADD COLUMN incident_id uuid,
 ADD COLUMN incident_open boolean NOT NULL DEFAULT false,ADD COLUMN acknowledged_name text NOT NULL DEFAULT '';
CREATE INDEX notify_runs_incident ON notify_runs(incident_id) WHERE incident_id IS NOT NULL;
CREATE INDEX notify_runs_digest ON notify_runs(digest_id) WHERE digest_id IS NOT NULL;
ALTER TABLE notify_digests ADD COLUMN run_id bigint;
INSERT INTO module_migrations VALUES('notify',5);`

// groupOf is an event's group for a Digest or Escalate step: the step's
// Group By template, or the event type and subject.
func groupOf(s Step, e Event) (string, error) {
	group := e.Type + " " + e.Subject.Kind + ":" + e.Subject.ID
	if s.GroupBy != "" {
		g, err := renderExpr("groupBy", s.GroupBy, e)
		if err != nil {
			return "", err
		}
		group = g
	}
	return clip(group, 200), nil
}

// fromIncidents says whether an event is one of Incidents' own alerts (an
// incident opened, or one nobody could be paged for). Escalating those
// would open an incident about an incident, whose own alert would open
// another.
func fromIncidents(e Event) bool {
	return e.SourceID == InternalSource &&
		(e.Type == AlertType("incident") || e.Type == AlertType(alerts.IncidentUnrouted) || strings.HasPrefix(e.Type, "incident."))
}

// escalation is what an Escalate step asks Incidents for.
func escalation(rt Route, s Step, e Event, group string) (incidents.Escalation, error) {
	title := e.Title
	if s.Title != "" {
		t, err := renderExpr("title", s.Title, e)
		if err != nil {
			return incidents.Escalation{}, err
		}
		if t != "" {
			title = t
		}
	}
	join := 60
	if s.JoinMinutes != nil {
		join = *s.JoinMinutes
	}
	in := incidents.Escalation{Route: rt.Name, Key: e.SourceID + ":" + group, Title: clip(title, 200), Summary: clip(e.Body, 2000), Level: e.Severity,
		Severity: s.Severity, PolicyID: s.PolicyID, JoinMinutes: join, AutoResolve: s.ResolveWithEvent, EventID: e.ID}
	if e.Subject.Kind != "" && e.Subject.ID != "" {
		in.Resources = []incidents.Resource{{Kind: e.Subject.Kind, ID: e.Subject.ID, Name: e.Subject.Name, EnvironmentID: e.Subject.EnvironmentID}}
	}
	return in, nil
}

// escalated says what an Escalate step did, for the trace.
func escalated(res incidents.EscalationResult, policyID string, dry bool) string {
	var b strings.Builder
	switch {
	case dry && res.Joined:
		fmt.Fprintf(&b, "Would join incident #%d", res.Number)
	case dry:
		fmt.Fprintf(&b, "Would open a SEV%d incident", res.Severity)
	case res.Joined:
		fmt.Fprintf(&b, "Joined incident #%d", res.Number)
	default:
		fmt.Fprintf(&b, "Opened incident #%d (SEV%d)", res.Number, res.Severity)
	}
	switch {
	case res.PolicyGone:
		b.WriteString(" with no escalation policy: the step's policy no longer exists, so nobody is paged")
	case res.Policy != "" && len(res.OnCall) > 0:
		fmt.Fprintf(&b, " with %s (on call: %s)", res.Policy, strings.Join(res.OnCall, ", "))
	case res.Policy != "":
		fmt.Fprintf(&b, " with %s", res.Policy)
	case policyID == "" && !res.Joined:
		b.WriteString(" with no escalation policy")
	}
	return b.String()
}

// escalate runs an Escalate step. It returns true when the run waits for
// the incident to be acknowledged.
func (m *Module) escalate(ctx context.Context, tx pgx.Tx, rt Route, s Step, e Event, run *Run, i int, now time.Time, dry bool, add func(Step, string, string)) (bool, error) {
	if run.IncidentID != "" && run.Step == i {
		// Resuming after the acknowledgement.
		add(s, "passed", "Acknowledged by "+run.AcknowledgedBy)
		return false, nil
	}
	if e.Action == "resolve" {
		add(s, "skipped", "Resolutions do not open incidents")
		return false, nil
	}
	if fromIncidents(e) {
		add(s, "skipped", "Incidents' own alerts do not open incidents")
		return false, nil
	}
	if m.Incidents == nil {
		add(s, "failed", "Incidents is not available")
		run.State, run.ResumeAt = "failed", nil
		return true, nil
	}
	group, err := groupOf(s, e)
	if err == nil {
		var in incidents.Escalation
		if in, err = escalation(rt, s, e, group); err == nil {
			var res incidents.EscalationResult
			if dry {
				if res, err = m.Incidents.EscalationPreview(ctx, in); err != nil {
					return false, err
				}
				add(s, "would-escalate", escalated(res, s.PolicyID, true))
				return false, nil
			}
			if res, err = m.Incidents.EscalateEvent(ctx, tx, in); err != nil {
				return false, err
			}
			run.IncidentID, run.IncidentOpen = res.ID, res.State != "resolved"
			add(s, "escalated", escalated(res, s.PolicyID, false))
			taken := res.State != "" && res.State != "triggered"
			if s.WaitForAck && !taken {
				add(s, "waiting-ack", "Waiting for the incident to be acknowledged")
				run.State, run.Step, run.ResumeAt = "waiting", i, nil
				return true, nil
			}
			return false, nil
		}
	}
	add(s, "failed", err.Error())
	run.State, run.ResumeAt = "failed", nil
	return true, nil
}

// IncidentChanged follows an incident an Escalate step opened or joined:
// acknowledging (or taking) it acknowledges the runs and lets runs waiting
// for that go on; resolving it before anyone did ends those runs. It is
// called after the incident's change commits.
func (m *Module) IncidentChanged(ctx context.Context, id, event, by string) {
	now := m.now()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		switch event {
		case "incident.acknowledged", "incident.investigating", "incident.mitigated":
			if by == "" {
				by = "someone"
			}
			entry, _ := json.Marshal([]TraceEntry{{At: now, Kind: "escalate", Decision: "acknowledged", Detail: "Acknowledged by " + by}})
			_, err := tx.Exec(ctx, `UPDATE notify_runs SET acknowledged_at=$2,acknowledged_name=$3,trace=trace||$4::jsonb,
 resume_at=CASE WHEN state='waiting' AND resume_at IS NULL THEN $2 ELSE resume_at END
 WHERE incident_id::text=$1 AND acknowledged_at IS NULL`, id, now, by, string(entry))
			return err
		case "incident.resolved":
			entry, _ := json.Marshal([]TraceEntry{{At: now, Kind: "escalate", Decision: "stopped", Detail: "The incident resolved before anyone acknowledged it"}})
			if _, err := tx.Exec(ctx, `UPDATE notify_runs SET state='done',trace=trace||$2::jsonb WHERE incident_id::text=$1 AND state='waiting' AND resume_at IS NULL`, id, string(entry)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE notify_runs SET incident_open=false WHERE incident_id::text=$1`, id)
			return err
		case "incident.triggered", "incident.reopened":
			_, err := tx.Exec(ctx, `UPDATE notify_runs SET incident_open=true WHERE incident_id::text=$1`, id)
			return err
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "Notifications: following an incident change failed", "incident_id", id, "error", err)
		return
	}
	m.signal()
}

// resolveEscalations tells Incidents that the events a resolution
// resolves (the same source and deduplication key) have resolved, for
// incidents that resolve with their events.
func (m *Module) resolveEscalations(ctx context.Context, tx pgx.Tx, e Event) error {
	if m.Incidents == nil || e.Action != "resolve" || e.DedupKey == "" {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT r.event_id FROM notify_runs r JOIN notify_events e ON e.id=r.event_id
 WHERE r.incident_id IS NOT NULL AND e.source_id=$1 AND e.dedup_key=$2 AND e.id<$3`, e.SourceID, e.DedupKey, e.ID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return err
	}
	return m.Incidents.NotifyEventsResolved(ctx, tx, ids)
}
