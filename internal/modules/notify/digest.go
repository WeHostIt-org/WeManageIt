package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/datetime"
)

// A Digest step (docs/NOTIFICATIONS.md#digest) collects a route's events
// for a window, by group, in notify_digests. When the window closes,
// flushDigests starts one run for the digest at the Digest step, and the
// steps after it run once with a digest event listing the events. Per
// Subscriber keeps the route's digest for Channels only: each event goes
// on to the people the Send steps reach, into their own digests.

// digestChoices are the windows a Digest step offers, in seconds.
var digestChoices = []int{300, 900, 1800, 3600, 14400, 43200, 86400}

// windowWords says a digest window as "the last …" reads it.
func windowWords(seconds int) string {
	switch {
	case seconds == 3600:
		return "hour"
	case seconds%3600 == 0:
		return strconv.Itoa(seconds/3600) + " hours"
	}
	return strconv.Itoa(seconds/60) + " minutes"
}

// durationWords says a digest window as "within …" reads it.
func durationWords(seconds int) string {
	if seconds == 3600 {
		return "1 hour"
	}
	return windowWords(seconds)
}

// groupWords is a digest group for a trace: an event without a subject
// leaves "type :" from the default group, which reads as just the type.
func groupWords(group string) string {
	return strings.TrimSuffix(group, " :")
}

// skipsDigest says whether a critical event goes on at once: Critical
// Events Skip The Digest is on unless turned off.
func skipsDigest(s Step, e Event) bool {
	return e.Severity == "critical" && (s.CriticalOverrides == nil || *s.CriticalOverrides)
}

// digestStep is the route's Digest step and its index, if it has one.
func digestStep(rt Route) (Step, int) {
	for i, s := range rt.Steps {
		if s.Kind == "digest" {
			return s, i
		}
	}
	return Step{}, -1
}

// channelsAfter says whether a Send step after index i names Channels.
func channelsAfter(rt Route, i int) bool {
	for _, s := range rt.Steps[i+1:] {
		if s.Kind == "send" && len(s.Channels) > 0 {
			return true
		}
	}
	return false
}

// flushing is the digest a run sends: the events it lists.
type flushing struct {
	id     int64
	events []Event
}

// perSubscriber says how a Send step at index i treats Channels and
// audiences after a Per Subscriber digest: a run for one event leaves
// Channels to the route's digest and sends people their own digests (with
// the step's window unless their preference sets one); the digest's own
// run sends only to Channels.
func perSubscriber(rt Route, i int, e Event, flush *flushing) (skipChannels, skipAudiences bool, window time.Duration) {
	s, d := digestStep(rt)
	if d < 0 || d >= i || !s.PerSubscriber {
		return false, false, 0
	}
	if flush != nil {
		return false, true, 0
	}
	if skipsDigest(s, e) {
		return false, false, 0
	}
	return true, false, time.Duration(s.WindowSeconds) * time.Second
}

// collect adds an event to its group's open digest, opening one when
// none is, and says which and when it goes out.
func collect(ctx context.Context, tx pgx.Tx, rt Route, s Step, group string, e Event, now time.Time) (int64, time.Time, error) {
	var id int64
	var at time.Time
	err := tx.QueryRow(ctx, `INSERT INTO notify_digests(route_id,step_id,group_key,opened_at,flush_at,event_ids) VALUES($1,$2,$3,$4,$5,ARRAY[$6::bigint])
 ON CONFLICT(route_id,step_id,group_key,coalesce(subscriber_id,'00000000-0000-0000-0000-000000000000')) WHERE flushed_at IS NULL
 DO UPDATE SET event_ids=notify_digests.event_ids||EXCLUDED.event_ids RETURNING id,flush_at`,
		rt.ID, s.ID, group, now, now.Add(time.Duration(s.WindowSeconds)*time.Second), e.ID).Scan(&id, &at)
	return id, at, err
}

// digestRun reads the digest a run sends, if it is a digest's run.
func digestRun(ctx context.Context, q queryer, run *Run) (*flushing, error) {
	if run.DigestID == nil || run.ID == 0 {
		return nil, nil
	}
	var ids []int64
	err := q.QueryRow(ctx, `SELECT event_ids FROM notify_digests WHERE id=$1 AND run_id=$2`, *run.DigestID, run.ID).Scan(&ids)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT `+eventColumns+` FROM notify_events e JOIN notify_sources s ON s.id=e.source_id WHERE e.id=ANY($1) ORDER BY e.id DESC`, ids)
	if err != nil {
		return nil, err
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Event, error) { return scanEvent(row) })
	if err != nil {
		return nil, err
	}
	return &flushing{id: *run.DigestID, events: events}, nil
}

// digestEvent is the event the steps after a Digest see: the one event
// when only one was collected, otherwise one listing them all (at most 20
// lines), newest first, at the highest severity among them. Times use the
// instance's date and time default, since a route's recipients vary.
func (m *Module) digestEvent(ctx context.Context, rt Route, s Step, f *flushing) Event {
	list := f.events
	if len(list) == 1 {
		return list[0]
	}
	d := list[len(list)-1]
	d.AlertID, d.DedupKey, d.Action, d.Fields = nil, "", "event", map[string]string{"count": strconv.Itoa(len(list))}
	d.Title = fmt.Sprintf("%s · %d events in the last %s", rt.Name, len(list), windowWords(s.WindowSeconds))
	lines := []string{}
	dates := datetime.LoadInstance(ctx, m.DB)
	for i, e := range list {
		if i == 20 {
			lines = append(lines, fmt.Sprintf("and %d more", len(list)-20))
			break
		}
		lines = append(lines, "• "+dates.FormatClock(e.ReceivedAt)+" "+e.Title)
		if levelRank[e.Severity] > levelRank[d.Severity] {
			d.Severity = e.Severity
		}
	}
	d.Body = strings.Join(lines, "\n") + "\n(times in " + dates.ZoneName() + ")"
	d.Link = ""
	if m.Base != nil {
		if base := strings.TrimRight(m.Base(ctx), "/"); base != "" {
			d.Link = base + "/#Notification%20events?digest=" + strconv.FormatInt(f.id, 10)
		}
	}
	d.Digest = list
	return d
}

// digestEvents is what route templates read of a digest event: its
// events, newest first.
func digestEvents(e Event) []map[string]any {
	out := make([]map[string]any, len(e.Digest))
	for i, x := range e.Digest {
		out[i] = eventData(x)
	}
	return out
}

// noteDigest adds a line to the trace of each run whose event went into a
// digest (except the digest's own run).
func noteDigest(ctx context.Context, tx pgx.Tx, digest, except int64, decision, detail string, now time.Time) error {
	entry, _ := json.Marshal([]TraceEntry{{At: now, Kind: "digest", Decision: decision, Detail: detail}})
	_, err := tx.Exec(ctx, `UPDATE notify_runs SET trace=trace||$3::jsonb WHERE digest_id=$1 AND id<>$2`, digest, except, string(entry))
	return err
}

// flushDigests starts a run for each digest whose window has closed.
func (m *Module) flushDigests(ctx context.Context) (int, error) {
	n := 0
	err := m.tx(ctx, func(tx pgx.Tx) error {
		now := m.now()
		rows, err := tx.Query(ctx, `SELECT id,route_id::text,step_id,event_ids FROM notify_digests WHERE flushed_at IS NULL AND flush_at<=$1
 ORDER BY flush_at LIMIT 20 FOR UPDATE SKIP LOCKED`, now)
		if err != nil {
			return err
		}
		type due struct {
			id            int64
			route, stepID string
			events        []int64
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (due, error) {
			var d due
			return d, row.Scan(&d.id, &d.route, &d.stepID, &d.events)
		})
		if err != nil {
			return err
		}
		for _, d := range list {
			n++
			if _, err := tx.Exec(ctx, `UPDATE notify_digests SET flushed_at=$2 WHERE id=$1`, d.id, now); err != nil {
				return err
			}
			rt, err := scanRoute(tx.QueryRow(ctx, `SELECT `+routeColumns+` FROM notify_routes WHERE id::text=$1`, d.route))
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			i := slices.IndexFunc(rt.Steps, func(s Step) bool { return s.ID == d.stepID && s.Kind == "digest" })
			if err != nil || rt.DeletedAt != nil || !rt.Enabled || i < 0 {
				if err := noteDigest(ctx, tx, d.id, 0, "cancelled", "The digest was not sent: the route was disabled, moved to Trash or lost its Digest step", now); err != nil {
					return err
				}
				continue
			}
			s := rt.Steps[i]
			// The events still to list: with Leave Out Resolved Events, not
			// the ones resolved meanwhile.
			var keep []int64
			if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(e.id ORDER BY e.id),'{}') FROM notify_events e WHERE e.id=ANY($1)
 AND NOT ($2 AND (e.action='resolve' OR (e.dedup_key<>'' AND EXISTS(SELECT 1 FROM notify_events r WHERE r.source_id=e.source_id AND r.dedup_key=e.dedup_key AND r.action='resolve' AND r.id>e.id))))`,
				d.events, s.CancelIfResolved).Scan(&keep); err != nil {
				return err
			}
			if len(keep) == 0 {
				if err := noteDigest(ctx, tx, d.id, 0, "stopped", "Every event in the digest resolved, so nothing was sent", now); err != nil {
					return err
				}
				continue
			}
			detail := fmt.Sprintf("A digest of %d events", len(keep))
			if len(keep) == 1 {
				detail = "A digest of 1 event"
			}
			trace := []TraceEntry{{At: now, StepID: s.ID, Kind: "digest", Decision: "flushing", Detail: detail}}
			var run int64
			if err := tx.QueryRow(ctx, `INSERT INTO notify_runs(event_id,route_id,route_version,state,step,resume_at,trace,created_at,digest_id) VALUES($1,$2,$3,'waiting',$4,$5,$6,$5,$7) RETURNING id`,
				keep[0], rt.ID, rt.Version, i, now, trace, d.id).Scan(&run); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE notify_digests SET run_id=$2,event_ids=$3 WHERE id=$1`, d.id, run, keep); err != nil {
				return err
			}
			others := len(keep) - 1
			note := "Sent " + now.UTC().Format("15:04 UTC") + " on its own"
			if others > 0 {
				note = fmt.Sprintf("Sent %s in a digest with %d others (event #%d)", now.UTC().Format("15:04 UTC"), others, keep[0])
			}
			if err := noteDigest(ctx, tx, d.id, run, "passed", note, now); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}
