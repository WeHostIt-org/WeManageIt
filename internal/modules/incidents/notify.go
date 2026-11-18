package incidents

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Escalation is what a Notifications route's Escalate step asks for
// (docs/NOTIFICATIONS.md#escalate): open an incident for an event, or join
// the one already open for the same group.
type Escalation struct {
	// Route names the route, for the incident's facts.
	Route string
	// Key is the event's group (its source and group), which open
	// incidents are joined by.
	Key     string
	Title   string
	Summary string
	// Level is the event's level; Severity, when 1–4, is used instead.
	Level    string
	Severity int
	PolicyID string
	// JoinMinutes is how recently an open incident with the same key must
	// have opened to be joined; 0 never joins.
	JoinMinutes int
	// AutoResolve resolves the incident once every event that opened or
	// joined it has resolved.
	AutoResolve bool
	EventID     int64
	Resources   []Resource
}

// EscalationResult is the incident an Escalate step opened or joined.
type EscalationResult struct {
	ID       string
	Number   int64
	Severity int
	State    string
	Joined   bool
	// Policy is the escalation policy's name; PolicyGone says the step's
	// policy no longer exists, so nobody is paged.
	Policy     string
	PolicyGone bool
	// OnCall are the people the policy's first step pages now.
	OnCall []string
}

// NotifyOrigin is the Notifications route that opened an incident and the
// events that opened or joined it.
type NotifyOrigin struct {
	Route  string         `json:"route"`
	Events []NotifySignal `json:"events"`
}

// NotifySignal is one event of an incident opened by a route.
type NotifySignal struct {
	EventID    int64      `json:"eventId"`
	Title      string     `json:"title"`
	How        string     `json:"how"`
	At         time.Time  `json:"at"`
	ResolvedAt *time.Time `json:"resolvedAt"`
}

func (in Escalation) severity() int {
	if in.Severity >= 1 && in.Severity <= 4 {
		return in.Severity
	}
	return severityOf(in.Level)
}

// policy reads the step's policy: its name, or that it no longer exists,
// and who its first step pages now.
func (m *Module) policyNow(ctx context.Context, q rowsQuerier, id string, res *EscalationResult) error {
	if id == "" {
		return nil
	}
	err := q.QueryRow(ctx, `SELECT name FROM escalation_policies WHERE id::text=$1`, id).Scan(&res.Policy)
	if errors.Is(err, pgx.ErrNoRows) {
		res.PolicyGone = true
		return nil
	}
	if err != nil {
		return err
	}
	steps, err := m.whoNow(ctx, id)
	if err == nil && len(steps) > 0 {
		for _, p := range steps[0].People {
			res.OnCall = append(res.OnCall, p.Name)
		}
	}
	return nil
}

// openFor is the open incident an escalation would join.
func openFor(ctx context.Context, q rowsQuerier, in Escalation, res *EscalationResult) (bool, error) {
	if in.JoinMinutes <= 0 {
		return false, nil
	}
	err := q.QueryRow(ctx, `SELECT id::text,number,severity,state FROM incidents WHERE dedup_key=$1 AND state<>'resolved' AND merged_into IS NULL
 AND triggered_at>now()-make_interval(mins=>$2) ORDER BY triggered_at DESC LIMIT 1`, "notify:"+in.Key, in.JoinMinutes).Scan(&res.ID, &res.Number, &res.Severity, &res.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// EscalationPreview says what EscalateEvent would do, without changing
// anything, for a route simulation.
func (m *Module) EscalationPreview(ctx context.Context, in Escalation) (EscalationResult, error) {
	res := EscalationResult{Severity: in.severity()}
	joined, err := openFor(ctx, m.DB, in, &res)
	if err != nil {
		return res, err
	}
	res.Joined = joined
	return res, m.policyNow(ctx, m.DB, in.PolicyID, &res)
}

// EscalateEvent opens an incident for a notification event with the
// step's escalation policy, or joins the open one for the same group, in
// the route run's transaction. Incidents then pages on-call as for any
// incident.
func (m *Module) EscalateEvent(ctx context.Context, tx pgx.Tx, in Escalation) (EscalationResult, error) {
	res := EscalationResult{}
	key := "notify:" + in.Key
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents:' || $1))`, key); err != nil {
		return res, err
	}
	joined, err := openFor(ctx, tx, in, &res)
	if err != nil {
		return res, err
	}
	if joined {
		res.Joined = true
		if err = m.notifySignal(ctx, tx, res.ID, in, "dedup"); err != nil {
			return res, err
		}
		var policy string
		_ = tx.QueryRow(ctx, `SELECT COALESCE(escalation_policy_id::text,'') FROM incidents WHERE id::text=$1`, res.ID).Scan(&policy)
		return res, m.policyNow(ctx, tx, policy, &res)
	}
	if err = m.policyNow(ctx, tx, in.PolicyID, &res); err != nil {
		return res, err
	}
	policy := in.PolicyID
	if res.PolicyGone {
		policy = ""
	}
	res.Severity = in.severity()
	title := strings.TrimSpace(in.Title)
	q := Request{Title: title, Summary: in.Summary, Severity: res.Severity, Source: "event", DedupKey: key, Resources: in.Resources,
		EscalationPolicyID: policy, Actor: system}
	if res.ID, err = m.insert(ctx, tx, q, Rule{AutoResolve: in.AutoResolve, Name: "Notifications route " + in.Route}, "", ""); err != nil {
		return res, err
	}
	if _, err = tx.Exec(ctx, `UPDATE incidents SET notify_route=$2 WHERE id::text=$1`, res.ID, in.Route); err != nil {
		return res, err
	}
	if err = tx.QueryRow(ctx, `SELECT number,state FROM incidents WHERE id::text=$1`, res.ID).Scan(&res.Number, &res.State); err != nil {
		return res, err
	}
	return res, m.notifySignal(ctx, tx, res.ID, in, "rule")
}

// notifySignal attaches a notification event to an incident.
func (m *Module) notifySignal(ctx context.Context, tx pgx.Tx, id string, in Escalation, how string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO incident_signals(incident_id,notify_event_id,how,title) VALUES($1,$2,$3,$4)`, id, in.EventID, how, in.Title); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE incidents SET signal_count=signal_count+1,last_signal_at=now(),updated_at=now() WHERE id::text=$1`, id); err != nil {
		return err
	}
	if err := addResources(ctx, tx, id, in.Resources); err != nil {
		return err
	}
	if how != "rule" {
		_, err := addEvent(ctx, tx, id, "signal", system, "", map[string]any{"how": how, "title": in.Title, "source": "notification"})
		return err
	}
	return nil
}

// NotifyEventsResolved records that notification events resolved, and
// resolves each incident that asked for it once every event and alert
// that opened or joined it has resolved.
func (m *Module) NotifyEventsResolved(ctx context.Context, tx pgx.Tx, events []int64) error {
	if len(events) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `UPDATE incident_signals SET resolved_at=now() WHERE notify_event_id=ANY($1) AND resolved_at IS NULL RETURNING incident_id::text`, events)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	done := map[string]bool{}
	for _, id := range ids {
		if done[id] {
			continue
		}
		done[id] = true
		var auto bool
		var state string
		// Locked, so of two events resolving at once the later one sees the
		// earlier and resolves the incident.
		if err = tx.QueryRow(ctx, `SELECT auto_resolve,state FROM incidents WHERE id::text=$1 FOR UPDATE`, id).Scan(&auto, &state); err != nil {
			return err
		}
		if _, err = addEvent(ctx, tx, id, "signal", system, "", map[string]any{"how": "resolved", "source": "notification"}); err != nil {
			return err
		}
		if !auto || state == "resolved" {
			continue
		}
		var open bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_signals s LEFT JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id::text=$1
 AND ((s.notify_event_id IS NOT NULL AND s.resolved_at IS NULL) OR (s.alert_id IS NOT NULL AND a.resolved_at IS NULL)))`, id).Scan(&open); err != nil {
			return err
		}
		if !open {
			if err = m.transition(ctx, tx, id, "resolved", system, "Every event resolved", "signals"); err != nil {
				return err
			}
		}
	}
	return nil
}

// notifyOrigin reads the route and events of an incident an Escalate step
// opened or joined.
func (m *Module) notifyOrigin(ctx context.Context, id string) *NotifyOrigin {
	o := &NotifyOrigin{Events: []NotifySignal{}}
	_ = m.DB.QueryRow(ctx, `SELECT notify_route FROM incidents WHERE id::text=$1`, id).Scan(&o.Route)
	rows, err := m.DB.Query(ctx, `SELECT notify_event_id,title,how,at,resolved_at FROM incident_signals WHERE incident_id::text=$1 AND notify_event_id IS NOT NULL ORDER BY at,id`, id)
	if err == nil {
		o.Events, _ = pgx.CollectRows(rows, func(row pgx.CollectableRow) (NotifySignal, error) {
			var s NotifySignal
			return s, row.Scan(&s.EventID, &s.Title, &s.How, &s.At, &s.ResolvedAt)
		})
	}
	if o.Route == "" && len(o.Events) == 0 {
		return nil
	}
	if o.Events == nil {
		o.Events = []NotifySignal{}
	}
	return o
}
