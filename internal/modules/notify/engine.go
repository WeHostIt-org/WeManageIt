package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Channels queues route sends on the alerts module's delivery queue.
type Channels interface {
	QueueEvent(ctx context.Context, tx pgx.Tx, d alerts.EventDelivery) error
	EventDeliveries(ctx context.Context, eventID int64) ([]alerts.ChannelDelivery, error)
	// AddInbox puts an event in a person's inbox.
	AddInbox(ctx context.Context, tx pgx.Tx, e alerts.InboxEntry) error
}

// Run is one route working on one event. State is waiting (for its next
// step: due at once, or after a delay or quiet hours), done, cancelled or
// failed. Trace records every decision.
type Run struct {
	ID           int64        `json:"id"`
	EventID      int64        `json:"eventId"`
	RouteID      string       `json:"routeId"`
	Route        string       `json:"route"`
	RouteVersion int          `json:"routeVersion"`
	State        string       `json:"state"`
	Step         int          `json:"step"`
	ResumeAt     *time.Time   `json:"resumeAt"`
	Trace        []TraceEntry `json:"trace"`
	CreatedAt    time.Time    `json:"createdAt"`
	// DigestID is the digest the event went into, or the digest this run
	// sends.
	DigestID *int64 `json:"digestId,omitempty"`
	// IncidentID is the incident an Escalate step opened or joined, and
	// IncidentOpen whether it is still open.
	IncidentID     string     `json:"incidentId,omitempty"`
	IncidentOpen   bool       `json:"incidentOpen,omitempty"`
	AcknowledgedAt *time.Time `json:"acknowledgedAt,omitempty"`
	AcknowledgedBy string     `json:"acknowledgedBy,omitempty"`
}

// TraceEntry is one decision of a run: matched, passed, stopped, waiting,
// held, throttled, sent, skipped, cancelled or failed (simulations say
// would-wait, would-hold and would-send).
type TraceEntry struct {
	At       time.Time `json:"at"`
	StepID   string    `json:"stepId,omitempty"`
	Kind     string    `json:"kind"`
	Decision string    `json:"decision"`
	Detail   string    `json:"detail"`
	// Group is the throttle group the event counted in.
	Group string `json:"group,omitempty"`
}

// EventDetail is an event with its route runs and deliveries.
type EventDetail struct {
	Event
	Runs       []Run                    `json:"runs"`
	Deliveries []alerts.ChannelDelivery `json:"deliveries"`
	// Unmatched are the enabled routes that did not take the event now, and
	// why (routes as they are now, not when the event arrived).
	Unmatched []RouteTrace `json:"unmatched"`
}

// ---- templates over events ------------------------------------------------------

func compileExpr(name, src string) (*template.Template, error) {
	return compileLimited(name, src, 4000)
}

// compileLimited compiles a route or template text of at most limit
// characters.
func compileLimited(name, src string, limit int) (*template.Template, error) {
	if len(src) > limit {
		return nil, fmt.Errorf("%s must be under %d characters", name, limit)
	}
	return alerts.CompileTemplate(name, src)
}

// eventData is what route templates read: .type, .severity, .action,
// .title, .body, .link, .dedupKey, .subject (kind, id, name,
// environmentId), .fields, .source (id, name) and .receivedAt.
func eventData(e Event) map[string]any {
	fields := map[string]any{}
	for k, v := range e.Fields {
		fields[k] = v
	}
	data := map[string]any{"id": e.ID, "type": e.Type, "severity": e.Severity, "action": e.Action, "title": e.Title, "body": e.Body, "link": e.Link,
		"dedupKey": e.DedupKey, "receivedAt": e.ReceivedAt.UTC().Format(time.RFC3339), "fields": fields, "source": map[string]any{"id": e.SourceID, "name": e.Source},
		"subject": map[string]any{"kind": e.Subject.Kind, "id": e.Subject.ID, "name": e.Subject.Name, "environmentId": e.Subject.EnvironmentID}}
	if len(e.Digest) > 0 {
		// A digest's own events, for a Send step's text: .events and .count.
		data["events"], data["count"] = digestEvents(e), len(e.Digest)
	}
	return data
}

func renderExpr(name, src string, e Event) (string, error) {
	t, err := compileLimited(name, src, 20000)
	if err != nil {
		return "", err
	}
	s, err := alerts.RunTemplate(t, eventData(e))
	if err != nil {
		return "", fmt.Errorf("%s: %v", name, err)
	}
	return strings.TrimSpace(strings.ReplaceAll(s, "<no value>", "")), nil
}

// ---- matching -------------------------------------------------------------------

// matches says whether a route takes an event, and why not.
func matches(rt Route, e Event) (bool, string) {
	m := rt.Match
	if len(m.Types) > 0 && !slices.ContainsFunc(m.Types, func(p string) bool { ok, _ := path.Match(p, e.Type); return ok || p == e.Type }) {
		return false, "the event type " + e.Type + " is not selected"
	}
	if len(m.Sources) > 0 && !slices.Contains(m.Sources, e.SourceID) {
		return false, "the source " + e.Source + " is not selected"
	}
	if levelRank[e.Severity] < levelRank[m.MinLevel] {
		return false, "the severity " + e.Severity + " is below " + m.MinLevel
	}
	if len(m.Actions) > 0 && !slices.Contains(m.Actions, e.Action) {
		return false, "the action " + e.Action + " is not selected"
	}
	listed := func(list []Ref) bool {
		for _, r := range list {
			if r.Kind == "environment" && strings.EqualFold(r.ID, e.Subject.EnvironmentID) {
				return true
			}
			if r.Kind == e.Subject.Kind && strings.EqualFold(r.ID, e.Subject.ID) {
				return true
			}
		}
		return false
	}
	if len(m.Allow) > 0 && !listed(m.Allow) {
		return false, "the subject is not on the allow list"
	}
	if listed(m.Block) {
		return false, "the subject is on the block list"
	}
	if m.Filter != "" {
		out, err := renderExpr("match.filter", m.Filter, e)
		if err != nil {
			return false, "the filter failed: " + err.Error()
		}
		if !truthy(out) {
			return false, "the filter was not true"
		}
	}
	return true, ""
}

func describeMatch(rt Route) string {
	parts := []string{}
	if len(rt.Match.Types) > 0 {
		parts = append(parts, strings.Join(rt.Match.Types, ", "))
	} else {
		parts = append(parts, "every event type")
	}
	if rt.Match.MinLevel != "info" {
		parts = append(parts, rt.Match.MinLevel+" or higher")
	}
	return "matched " + rt.Name + " (" + strings.Join(parts, "; ") + ")"
}

// ---- the worker -----------------------------------------------------------------

// signal wakes the route worker.
func (m *Module) signal() {
	if m.wake == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// work routes new events, advances due runs and releases held deliveries
// until none has work.
func (m *Module) work(ctx context.Context) error {
	if err := m.syncPlugins(ctx); err != nil {
		slog.ErrorContext(ctx, "Notifications: plugin catalog sync failed", "error", err)
	}
	m.pollPlugins(ctx)
	for {
		routed, err := m.routeEvents(ctx)
		if err != nil {
			return err
		}
		ran, err := m.runDue(ctx)
		if err != nil {
			return err
		}
		released, err := m.releaseHeld(ctx)
		if err != nil {
			return err
		}
		flushed, err := m.flushDigests(ctx)
		if err != nil {
			return err
		}
		if routed == 0 && ran == 0 && released == 0 && flushed == 0 {
			return nil
		}
	}
}

// routeEvents starts a run for each route that takes each new event.
func (m *Module) routeEvents(ctx context.Context) (int, error) {
	n := 0
	err := m.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id
 WHERE e.id IN (SELECT id FROM notify_events WHERE routed_at IS NULL ORDER BY id LIMIT 50 FOR UPDATE SKIP LOCKED) ORDER BY e.id`)
		if err != nil {
			return err
		}
		events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Event, error) { return scanEvent(row) })
		if err != nil || len(events) == 0 {
			return err
		}
		routes, err := m.routes(ctx, tx, true)
		if err != nil {
			return err
		}
		now := m.now()
		for _, e := range events {
			if err := m.resolveEscalations(ctx, tx, e); err != nil {
				return err
			}
			for _, rt := range routes {
				ok, _ := matches(rt, e)
				if !ok {
					continue
				}
				trace := []TraceEntry{{At: now, Kind: "match", Decision: "matched", Detail: describeMatch(rt)}}
				if _, err := tx.Exec(ctx, `INSERT INTO notify_runs(event_id,route_id,route_version,state,step,resume_at,trace,created_at) VALUES($1,$2,$3,'waiting',0,$4,$5,$4)`,
					e.ID, rt.ID, rt.Version, now, trace); err != nil {
					return err
				}
				if rt.Stop {
					break
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE notify_events SET routed_at=$2 WHERE id=$1`, e.ID, now); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// runDue advances runs whose next step is due, one transaction each.
func (m *Module) runDue(ctx context.Context) (int, error) {
	n := 0
	for n < 200 {
		found := false
		err := m.tx(ctx, func(tx pgx.Tx) error {
			var run Run
			err := tx.QueryRow(ctx, `SELECT `+runColumns+` FROM notify_runs r LEFT JOIN notify_routes rt ON rt.id=r.route_id
 WHERE r.state='waiting' AND r.resume_at<=$1 ORDER BY r.resume_at,r.id LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, m.now()).Scan(runFields(&run)...)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true
			e, err := scanEvent(tx.QueryRow(ctx, `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id WHERE e.id=$1`, run.EventID))
			if err != nil {
				return err
			}
			rt, err := scanRoute(tx.QueryRow(ctx, `SELECT `+routeColumns+` FROM notify_routes WHERE id::text=$1`, run.RouteID))
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			now := m.now()
			waited := len(run.Trace) > 0 && slices.Contains([]string{"waiting", "held", "waiting-ack", "acknowledged"}, run.Trace[len(run.Trace)-1].Decision)
			if len(run.Trace) > 1 && run.Trace[len(run.Trace)-1].Decision == "acknowledged" {
				// Acknowledged while waiting for something else (a delay).
				waited = slices.Contains([]string{"waiting", "held", "waiting-ack"}, run.Trace[len(run.Trace)-2].Decision)
			}
			switch {
			case err != nil || rt.DeletedAt != nil || !rt.Enabled:
				run.State = "cancelled"
				run.Trace = append(run.Trace, TraceEntry{At: now, Kind: "run", Decision: "cancelled", Detail: "The route was disabled or moved to Trash"})
			case waited && rt.Version != run.RouteVersion:
				run.State = "cancelled"
				run.Trace = append(run.Trace, TraceEntry{At: now, Kind: "run", Decision: "cancelled", Detail: "The route was changed while the run waited"})
			default:
				if err := m.advance(ctx, tx, rt, e, &run, now, false); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE notify_runs SET state=$2,step=$3,resume_at=$4,trace=$5,route_version=$6,digest_id=$7,incident_id=NULLIF($8,'')::uuid,incident_open=$9 WHERE id=$1`,
				run.ID, run.State, run.Step, run.ResumeAt, run.Trace, run.RouteVersion, run.DigestID, run.IncidentID, run.IncidentOpen)
			return err
		})
		if err != nil {
			return n, err
		}
		if !found {
			break
		}
		n++
	}
	return n, nil
}

type queryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// advance runs a route's steps from run.Step until the run waits or ends.
// With dry (simulation) nothing is written or sent, waits are noted and
// passed over, and tx may be nil.
func (m *Module) advance(ctx context.Context, tx pgx.Tx, rt Route, e Event, run *Run, now time.Time, dry bool) error {
	var q queryer = m.DB
	if tx != nil {
		q = tx
	}
	if run.Route == "" {
		run.Route = rt.Name
	}
	add := func(s Step, decision, detail string) {
		run.Trace = append(run.Trace, TraceEntry{At: now, StepID: s.ID, Kind: s.Kind, Decision: decision, Detail: detail})
	}
	// A digest's own run sends the digest event from its Digest step on.
	var flush *flushing
	if !dry {
		var err error
		if flush, err = digestRun(ctx, q, run); err != nil {
			return err
		}
		if flush != nil && len(flush.events) > 0 {
			if s, d := digestStep(rt); d >= 0 {
				e = m.digestEvent(ctx, rt, s, flush)
			}
		}
	}
	for i := run.Step; i < len(rt.Steps); i++ {
		s := rt.Steps[i]
		// The run's last decision, past notes that an incident it opened
		// was acknowledged meanwhile.
		last := TraceEntry{}
		for j := len(run.Trace) - 1; j >= 0; j-- {
			if run.Trace[j].Decision != "acknowledged" {
				last = run.Trace[j]
				break
			}
		}
		resuming := last.StepID == s.ID && last.Decision == "waiting"
		switch s.Kind {
		case "filter":
			out, err := renderExpr("expression", s.Expression, e)
			if err != nil {
				add(s, "failed", err.Error())
				run.State, run.ResumeAt = "failed", nil
				return nil
			}
			if !truthy(out) {
				add(s, "stopped", "The filter was not true")
				run.State, run.ResumeAt = "done", nil
				return nil
			}
			add(s, "passed", "The filter was true")
		case "delay":
			d := time.Duration(s.Seconds) * time.Second
			if dry {
				add(s, "would-wait", "Would wait "+d.String())
				continue
			}
			if !resuming {
				at := now.Add(d)
				add(s, "waiting", "Waiting "+d.String())
				run.State, run.Step, run.ResumeAt = "waiting", i, &at
				return nil
			}
			if s.CancelIfResolved && e.DedupKey != "" && e.Action != "resolve" {
				var resolved bool
				if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM notify_events WHERE source_id=$1 AND dedup_key=$2 AND action='resolve' AND id>$3)`, e.SourceID, e.DedupKey, e.ID).Scan(&resolved); err != nil {
					return err
				}
				if resolved {
					add(s, "cancelled", "It resolved during the delay")
					run.State, run.ResumeAt = "cancelled", nil
					return nil
				}
			}
			add(s, "passed", "Waited "+d.String())
		case "throttle":
			group := e.Type + " " + e.Subject.Kind + ":" + e.Subject.ID
			if s.GroupBy != "" {
				g, err := renderExpr("groupBy", s.GroupBy, e)
				if err != nil {
					add(s, "failed", err.Error())
					run.State, run.ResumeAt = "failed", nil
					return nil
				}
				group = g
			}
			group = clip(group, 200)
			probe, _ := json.Marshal([]map[string]string{{"stepId": s.ID, "decision": "passed", "group": group}})
			var sent int
			if err := q.QueryRow(ctx, `SELECT count(*) FROM notify_runs WHERE route_id::text=$1 AND id<>$2 AND created_at>$3 AND trace @> $4::jsonb`,
				rt.ID, run.ID, now.Add(-time.Duration(s.WindowSeconds)*time.Second), string(probe)).Scan(&sent); err != nil {
				return err
			}
			if sent >= s.Limit {
				add(s, "throttled", fmt.Sprintf("%d already went through in the last %s", sent, time.Duration(s.WindowSeconds)*time.Second))
				run.State, run.ResumeAt = "done", nil
				return nil
			}
			run.Trace = append(run.Trace, TraceEntry{At: now, StepID: s.ID, Kind: s.Kind, Decision: "passed", Group: group,
				Detail: fmt.Sprintf("%d of %d in the window", sent+1, s.Limit)})
		case "digest":
			if flush != nil {
				add(s, "passed", fmt.Sprintf("Sending the digest of %d", max(1, len(flush.events))))
				continue
			}
			if skipsDigest(s, e) {
				add(s, "passed", "Critical events skip the digest")
				continue
			}
			if s.CancelIfResolved && e.Action == "resolve" {
				add(s, "stopped", "Resolutions are left out of the digest")
				run.State, run.ResumeAt = "done", nil
				return nil
			}
			group, err := groupOf(s, e)
			if err != nil {
				add(s, "failed", err.Error())
				run.State, run.ResumeAt = "failed", nil
				return nil
			}
			if dry {
				if s.PerSubscriber {
					add(s, "would-hold", "Would add to each person's own digest, and to the route's digest of "+groupWords(group)+" for Channels")
				} else {
					add(s, "would-hold", "Would add to the digest of "+groupWords(group)+", sent within "+durationWords(s.WindowSeconds))
				}
				continue
			}
			if s.PerSubscriber && !channelsAfter(rt, i) {
				add(s, "passed", "Each person gets their own digest")
				continue
			}
			id, at, err := collect(ctx, tx, rt, s, group, e, now)
			if err != nil {
				return err
			}
			run.DigestID = &id
			if s.PerSubscriber {
				run.Trace = append(run.Trace, TraceEntry{At: now, StepID: s.ID, Kind: s.Kind, Decision: "passed", Group: group,
					Detail: "Each person gets their own digest; Channels get the route's digest at " + at.UTC().Format(time.RFC3339)})
				continue
			}
			run.Trace = append(run.Trace, TraceEntry{At: now, StepID: s.ID, Kind: s.Kind, Decision: "digested", Group: group,
				Detail: "Added to the digest of " + groupWords(group) + ", sent " + at.UTC().Format(time.RFC3339)})
			run.State, run.ResumeAt = "done", nil
			return nil
		case "escalate":
			wait, err := m.escalate(ctx, tx, rt, s, e, run, i, now, dry, add)
			if err != nil || wait {
				return err
			}
		case "run_flow":
			if err := m.runFlow(ctx, q, s, e, dry, add); err != nil {
				return err
			}
		case "quiet_hours":
			quiet, end := quietUntil(s, now)
			switch {
			case !quiet:
				add(s, "passed", "Outside quiet hours")
			case e.Severity == "critical" && (s.CriticalOverrides == nil || *s.CriticalOverrides):
				add(s, "passed", "Critical events override quiet hours")
			case dry:
				add(s, "would-hold", "Would hold until "+end.Format(time.RFC3339))
			default:
				run.Trace = append(run.Trace, TraceEntry{At: now, StepID: s.ID, Kind: s.Kind, Decision: "held", Detail: "Holding until " + end.Format(time.RFC3339)})
				run.State, run.Step, run.ResumeAt = "waiting", i, &end
				return nil
			}
		case "send":
			skipChannels, skipAudiences, window := perSubscriber(rt, i, e, flush)
			names := map[string]string{}
			kinds := map[string]string{}
			enabled := map[string]bool{}
			rows, err := q.Query(ctx, `SELECT id::text,name,kind,enabled AND deleted_at IS NULL FROM alerters WHERE id::text=ANY($1)`, s.Channels)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id, name, kind string
				var on bool
				if err := rows.Scan(&id, &name, &kind, &on); err != nil {
					rows.Close()
					return err
				}
				names[id], kinds[id], enabled[id] = name, kind, on
			}
			rows.Close()
			base, err := m.notificationFor(ctx, q, e)
			if err != nil {
				return err
			}
			var templates []Template
			// A digest listing several events has the standard text, or the
			// step's own; templates are for one event.
			if s.Subject == "" && s.Body == "" && len(e.Digest) == 0 {
				if templates, err = m.liveTemplates(ctx, q); err != nil {
					return err
				}
			}
			// One rendering per format, so a broken template is noted once.
			renderedBy := map[string]*alerts.Notification{}
			message := func(kind string) alerts.Notification {
				format := formatOf(kind)
				if n, ok := renderedBy[format]; ok {
					return *n
				}
				n := base
				subject, body, from := s.Subject, s.Body, "the Send step's text"
				if subject == "" && body == "" {
					t := pick(templates, e.Type, format)
					if t == nil {
						renderedBy[format] = &n
						return n
					}
					subject, body, from = t.Subject, t.Body, "the "+t.EventType+" "+t.Format+" template"
				}
				out, err := render(subject, body, e)
				if err != nil {
					add(s, "template-failed", "Sent the standard text instead of "+from+": "+err.Error())
				} else {
					n.Title, n.Body = out.Subject, out.Body
					add(s, "templated", "Used "+from+" for "+format)
				}
				renderedBy[format] = &n
				return n
			}
			if skipChannels && len(s.Channels) > 0 {
				add(s, "held", "Channels get the route's digest")
			}
			for _, c := range s.Channels {
				if skipChannels {
					break
				}
				name := names[c]
				if name == "" {
					add(s, "skipped", "A Channel that no longer exists")
					continue
				}
				n := message(kinds[c])
				if dry {
					if enabled[c] {
						add(s, "would-send", "Would send to "+name)
					} else {
						add(s, "skipped", name+" is disabled or in Trash")
					}
					continue
				}
				err := m.Channels.QueueEvent(ctx, tx, alerts.EventDelivery{EventID: e.ID, RunID: run.ID, StepID: s.ID, AlerterID: c, Notification: n})
				if errors.Is(err, alerts.ErrChannelUnavailable) {
					add(s, "skipped", name+" is disabled or in Trash")
					continue
				}
				if err != nil {
					return err
				}
				add(s, "sent", "Queued for "+name)
			}
			if len(s.Audiences) > 0 && skipAudiences {
				add(s, "passed", "People got these in their own digests")
			}
			if len(s.Audiences) > 0 && !skipAudiences {
				if err := m.sendAudiences(ctx, q, tx, s, e, run, now, dry, window, message, add); err != nil {
					return err
				}
			}
		}
	}
	run.State, run.Step, run.ResumeAt = "done", len(rt.Steps), nil
	return nil
}

// quietUntil says whether now is within a quiet-hours step's schedule and
// when that stretch ends.
func quietUntil(s Step, now time.Time) (bool, time.Time) {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		loc = time.UTC
	}
	minutes := func(hhmm string) int {
		h, _ := strconv.Atoi(hhmm[:2])
		mm, _ := strconv.Atoi(hhmm[3:])
		return h*60 + mm
	}
	start, end := minutes(s.Start), minutes(s.End)
	t := now.In(loc)
	cur := t.Hour()*60 + t.Minute()
	day := func(offset int) bool { return slices.Contains(s.Days, int(t.AddDate(0, 0, offset).Weekday())) }
	at := func(offset, m int) time.Time {
		d := t.AddDate(0, 0, offset)
		return time.Date(d.Year(), d.Month(), d.Day(), m/60, m%60, 0, 0, loc)
	}
	if start < end {
		if day(0) && cur >= start && cur < end {
			return true, at(0, end)
		}
		return false, time.Time{}
	}
	// Crossing midnight: the stretch started today (evening) or yesterday.
	if day(0) && cur >= start {
		return true, at(1, end)
	}
	if day(-1) && cur < end {
		return true, at(0, end)
	}
	return false, time.Time{}
}

// notification is what a Send step delivers to a Channel.
func notification(e Event) alerts.Notification {
	n := alerts.Notification{Event: "open", Alert: alerts.Alert{ID: e.ID, Type: e.Type, Level: e.Severity, EnvironmentID: e.Subject.EnvironmentID,
		ResourceKind: e.Subject.Kind, ResourceID: e.Subject.ID, ResourceName: e.Subject.Name, Title: e.Title, Message: e.Body,
		Details: e.Fields, StartedAt: e.ReceivedAt}}
	if e.Action == "resolve" {
		at := e.ReceivedAt
		n.Event, n.Alert.ResolvedAt = "resolve", &at
	}
	switch {
	case e.AlertID != nil:
		// The same key as the alert's own deliveries, so providers that
		// group by key (PagerDuty, Opsgenie) see one story.
		n.Key = fmt.Sprintf("wmi-%d", *e.AlertID)
	case e.DedupKey != "":
		sum := sha256.Sum256([]byte(e.SourceID + "\x00" + e.DedupKey))
		n.Key = "wmi-n-" + hex.EncodeToString(sum[:8])
	default:
		n.Key = fmt.Sprintf("wmi-event-%d", e.ID)
	}
	if e.Link != "" {
		n.Links = []alerts.Link{{Kind: "open", Label: "Open", URL: e.Link}}
	}
	return n
}

// notificationFor is notification(e) with the server's name, which the
// standard text shows. For alert events it carries the alert's ID and
// type, so the standard text matches the alert's own deliveries.
func (m *Module) notificationFor(ctx context.Context, q queryer, e Event) (alerts.Notification, error) {
	n := notification(e)
	if e.AlertID != nil {
		n.Alert.ID, n.Alert.Type = *e.AlertID, strings.TrimPrefix(e.Type, "alert.")
		// When the alert started, which the text of a resolution shows.
		err := q.QueryRow(ctx, `SELECT started_at FROM alerts WHERE id=$1`, *e.AlertID).Scan(&n.Alert.StartedAt)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return n, err
		}
	}
	if e.Subject.EnvironmentID != "" {
		err := q.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, e.Subject.EnvironmentID).Scan(&n.Alert.Environment)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return n, err
		}
	}
	return n, nil
}

// ---- simulation -----------------------------------------------------------------

// SimulateInput tries routes on an event without sending anything: a
// recorded event (eventId) or a made-up one (event). Route, when set, is
// tried instead of the saved route (or, without a route in the path,
// instead of every enabled route).
type SimulateInput struct {
	EventID int64       `json:"eventId"`
	Event   *Event      `json:"event"`
	Route   *RouteInput `json:"route"`
}

// RouteTrace is what one route would do with the event.
type RouteTrace struct {
	RouteID string `json:"routeId"`
	Route   string `json:"route"`
	Matched bool   `json:"matched"`
	// Reason says why it did not match.
	Reason string `json:"reason,omitempty"`
	// State is what the run would end as: done, cancelled or failed.
	State string       `json:"state,omitempty"`
	Trace []TraceEntry `json:"trace"`
	// Stopped is true when the route is marked Stop and later routes are
	// not tried.
	Stopped bool `json:"stopped,omitempty"`
}

// Simulation is what the routes would do.
type Simulation struct {
	Event  Event        `json:"event"`
	Routes []RouteTrace `json:"routes"`
}

func (m *Module) simulate(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	var in SimulateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var e Event
	switch {
	case in.EventID != 0:
		var err error
		e, err = scanEvent(m.DB.QueryRow(ctx, `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id WHERE e.id=$1`, in.EventID))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !visible(e, platform.Reaching(r, "read"))) {
			platform.Error(w, 404, "Event not found")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not read the event")
			return
		}
	case in.Event != nil:
		e = *in.Event
		e.Type = strings.ToLower(strings.TrimSpace(e.Type))
		if !eventTypeKey.MatchString(e.Type) {
			platform.Error(w, 400, "event.type must be an event type")
			return
		}
		if e.Severity == "" {
			e.Severity = "info"
		}
		if levelRank[e.Severity] == 0 || (e.Action != "" && !slices.Contains(actions, e.Action)) {
			platform.Error(w, 400, "event.severity is info, warning or critical, and event.action open, update, resolve or event")
			return
		}
		if e.Action == "" {
			e.Action = "event"
		}
		if e.SourceID == "" {
			e.SourceID = InternalSource
		}
		_ = m.DB.QueryRow(ctx, `SELECT name FROM notify_sources WHERE id::text=$1`, e.SourceID).Scan(&e.Source)
		if e.Title == "" {
			e.Title = e.Type
		}
		if e.Fields == nil {
			e.Fields = map[string]string{}
		}
		e.ReceivedAt = m.now()
	default:
		platform.Error(w, 400, "Send eventId, or event with at least a type")
		return
	}
	var routes []Route
	if in.Route != nil {
		if err := validRoute(in.Route); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		rt := Route{ID: r.PathValue("id"), Name: in.Route.Name, Enabled: true, Stop: in.Route.Stop, Match: in.Route.Match, Steps: in.Route.Steps}
		routes = []Route{rt}
	} else if id := r.PathValue("id"); id != "" {
		rt, err := m.route(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 404, "Route not found")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not read the route")
			return
		}
		routes = []Route{rt}
	} else {
		var err error
		if routes, err = m.routes(ctx, m.DB, true); err != nil {
			platform.Error(w, 500, "Could not read routes")
			return
		}
	}
	out := Simulation{Event: e, Routes: []RouteTrace{}}
	for _, rt := range routes {
		t, err := m.dryRun(ctx, rt, e)
		if err != nil {
			platform.Error(w, 500, "Could not simulate the route")
			return
		}
		out.Routes = append(out.Routes, t)
		if t.Stopped {
			break
		}
	}
	platform.JSON(w, 200, out)
}

// dryRun traces a route on an event without writing or sending anything.
func (m *Module) dryRun(ctx context.Context, rt Route, e Event) (RouteTrace, error) {
	t := RouteTrace{RouteID: rt.ID, Route: rt.Name, Trace: []TraceEntry{}}
	ok, reason := matches(rt, e)
	if !ok {
		t.Reason = reason
		return t, nil
	}
	now := m.now()
	run := Run{Trace: []TraceEntry{{At: now, Kind: "match", Decision: "matched", Detail: describeMatch(rt)}}}
	if err := m.advance(ctx, nil, rt, e, &run, now, true); err != nil {
		return t, err
	}
	t.Matched, t.State, t.Trace, t.Stopped = true, run.State, run.Trace, rt.Stop
	return t, nil
}

// ---- runs and event detail ---------------------------------------------------------

// runColumns are a run's columns, with its route's name (rt).
const runColumns = `r.id,r.event_id,r.route_id::text,coalesce(rt.name,''),r.route_version,r.state,r.step,r.resume_at,r.trace,r.created_at,
 r.digest_id,COALESCE(r.incident_id::text,''),r.incident_open,r.acknowledged_at,r.acknowledged_name`

func runFields(x *Run) []any {
	return []any{&x.ID, &x.EventID, &x.RouteID, &x.Route, &x.RouteVersion, &x.State, &x.Step, &x.ResumeAt, &x.Trace, &x.CreatedAt,
		&x.DigestID, &x.IncidentID, &x.IncidentOpen, &x.AcknowledgedAt, &x.AcknowledgedBy}
}

func (m *Module) runs(ctx context.Context, eventID int64) ([]Run, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+runColumns+` FROM notify_runs r LEFT JOIN notify_routes rt ON rt.id=r.route_id WHERE r.event_id=$1 ORDER BY r.id`, eventID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		var x Run
		err := row.Scan(runFields(&x)...)
		if x.Trace == nil {
			x.Trace = []TraceEntry{}
		}
		return x, err
	})
}

// detail adds an event's runs, deliveries and the routes that do not take it.
func (m *Module) detail(ctx context.Context, e Event) (EventDetail, error) {
	d := EventDetail{Event: e, Runs: []Run{}, Deliveries: []alerts.ChannelDelivery{}, Unmatched: []RouteTrace{}}
	var err error
	if d.Runs, err = m.runs(ctx, e.ID); err != nil {
		return d, err
	}
	if m.Channels != nil {
		if d.Deliveries, err = m.Channels.EventDeliveries(ctx, e.ID); err != nil {
			return d, err
		}
	}
	routes, err := m.routes(ctx, m.DB, true)
	if err != nil {
		return d, err
	}
	for _, rt := range routes {
		if ok, reason := matches(rt, e); !ok {
			d.Unmatched = append(d.Unmatched, RouteTrace{RouteID: rt.ID, Route: rt.Name, Reason: reason, Trace: []TraceEntry{}})
		}
	}
	if d.Deliveries == nil {
		d.Deliveries = []alerts.ChannelDelivery{}
	}
	return d, nil
}

// cancelRun stops a run that has not finished; deliveries it already
// queued still go out.
func (m *Module) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	entry, _ := json.Marshal([]TraceEntry{{At: m.now(), Kind: "run", Decision: "cancelled", Detail: "Cancelled by " + u.Username}})
	var eventID int64
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `UPDATE notify_runs SET state='cancelled',resume_at=NULL,trace=trace||$2::jsonb WHERE id=$1 AND state IN ('waiting','running') RETURNING event_id`,
			id, string(entry)).Scan(&eventID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "notify.run.cancel", strconv.FormatInt(id, 10), "success", nil, nil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "The run has already finished, or does not exist")
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "Notifications: cancelling a run failed", "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 500, "Could not cancel the run")
		return
	}
	list, _ := m.runs(ctx, eventID)
	for _, x := range list {
		if x.ID == id {
			platform.JSON(w, 200, x)
			return
		}
	}
	platform.Error(w, 404, "Run not found")
}
