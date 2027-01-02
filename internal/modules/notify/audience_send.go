package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/sections"
)

// target is one contact method a Send step reaches a subscriber through.
type target struct {
	sub     Subscriber
	contact alerts.ContactRef
}

func (t target) name() string { return t.sub.Name + " · " + t.contact.Label }

// sendAudiences delivers a Send step to its audiences: each subscriber
// once, however many audiences name them, through their verified contact
// methods in the formats their preferences choose. Their minimum level and
// mute suppress it (unless the step is Required), an unsubscribe removes a
// method, quiet hours hold it until they end, and a digest collects it
// (critical events are neither held nor collected). Every decision is in
// the trace.
//
// window, after a Per Subscriber Digest step, puts each event into each
// person's own digest: after their preference's window, or this one.
func (m *Module) sendAudiences(ctx context.Context, q queryer, tx pgx.Tx, s Step, e Event, run *Run, now time.Time, dry bool, window time.Duration,
	message func(kind string) alerts.Notification, add func(Step, string, string)) error {
	seen := map[string]bool{}
	subs := []string{}
	// People an on-call audience reaches get the page even from a section they
	// hid; so does everyone for a Required step or a critical event.
	oncall := map[string]bool{}
	silencer := sections.NewSilencer(q)
	for _, id := range s.Audiences {
		a, err := m.audience(ctx, q, id)
		if err != nil {
			add(s, "skipped", "An audience that no longer exists")
			continue
		}
		if a.DeletedAt != nil {
			add(s, "skipped", "The audience "+a.Name+" is in Trash")
			continue
		}
		ids, err := m.reach(ctx, q, a)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			add(s, "skipped", "The audience "+a.Name+" reaches nobody now")
		}
		for _, sid := range ids {
			if a.Kind == "oncall" {
				oncall[sid] = true
			}
			if !seen[sid] {
				seen[sid] = true
				subs = append(subs, sid)
			}
		}
	}
	for _, sid := range subs {
		if err := m.sendSubscriber(ctx, q, tx, s, e, run, now, dry, window, message, add, sid, oncall[sid], silencer, inboxLink(e.ID)); err != nil {
			return err
		}
	}
	return nil
}

// sendSubscriber delivers a Send step (or a personal notice) to one
// subscriber, as their preferences say; link is where their inbox entry
// leads.
func (m *Module) sendSubscriber(ctx context.Context, q queryer, tx pgx.Tx, s Step, e Event, run *Run, now time.Time, dry bool, window time.Duration,
	message func(kind string) alerts.Notification, add func(Step, string, string), sid string, oncall bool, silencer *sections.Silencer, link string) error {
	sub, err := m.subscriber(ctx, q, sid)
	if err != nil || sub.DeletedAt != nil {
		return nil
	}
	prefs, err := preferences(ctx, q, sub)
	if err != nil {
		return err
	}
	row := prefs.rowFor(e.Type)
	if !s.Required && levelRank[e.Severity] < levelRank[row.MinLevel] {
		add(s, "suppressed", fmt.Sprintf("%s gets %s and above", sub.Name, row.MinLevel))
		return nil
	}
	if !s.Required && prefs.MutedUntil != nil && prefs.MutedUntil.After(now) {
		add(s, "suppressed", sub.Name+" muted notifications until "+prefs.MutedUntil.Format(time.RFC3339))
		return nil
	}
	if !s.Required && !oncall && sub.Kind == "user" && silencer.Silenced(ctx, sub.UserID, e.Type, e.Severity) {
		add(s, "suppressed", sub.Name+" does not see "+sections.ForEvent(e.Type)+"; only critical events reach them there")
		return nil
	}
	var contacts []alerts.ContactRef
	if m.Contacts != nil {
		if contacts, err = m.Contacts.Reachable(ctx, sub.UserID, map[bool]string{true: sub.ID}[sub.Kind == "external"]); err != nil {
			return err
		}
	}
	rows, err := q.Query(ctx, `SELECT contact_method_id::text FROM notify_unsubscribes WHERE subscriber_id=$1 AND event_type IN ('*',$2)`, sub.ID, e.Type)
	if err != nil {
		return err
	}
	unsubscribed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	targets := []target{}
	for _, c := range contacts {
		if slices.Contains(row.Formats, formatOfContact(c.Kind)) && !slices.Contains(unsubscribed, c.ID) {
			targets = append(targets, target{sub: sub, contact: c})
		}
	}
	inbox := sub.Kind == "user" && slices.Contains(row.Formats, "inbox")
	if len(targets) == 0 && !inbox {
		add(s, "skipped", sub.Name+" has no verified contact method for "+strings.Join(row.Formats, ", "))
		return nil
	}
	// The inbox is quiet, so it is neither held nor collected.
	if inbox {
		n := message("inbox")
		title, body := n.Title, n.Body
		if title == "" {
			title = n.Alert.Title
		}
		if body == "" {
			body = n.Alert.Message
		}
		if dry {
			add(s, "would-send", "Would send to "+sub.Name+" · Inbox")
		} else {
			where := run.Route
			if e.Source != "" {
				where = e.Source + " · " + run.Route
			}
			if err := m.Channels.AddInbox(ctx, tx, alerts.InboxEntry{UserID: sub.UserID, EventID: e.ID, Title: title, Body: body,
				Link: link, Severity: e.Severity, Context: where}); err != nil {
				return err
			}
			add(s, "sent", "Sent to "+sub.Name+" · Inbox")
		}
	}
	hold, reason, until := false, "", time.Time{}
	if e.Severity != "critical" && prefs.QuietHours != nil {
		qh := prefs.QuietHours
		if quiet, end := quietUntil(Step{Timezone: qh.Timezone, Days: qh.Days, Start: qh.Start, End: qh.End}, now); quiet {
			hold, reason, until = true, "quiet", end
		}
	}
	for _, t := range targets {
		n := message(t.contact.Kind)
		if sub.Kind == "external" {
			// They are outside the team: uptime messages go without
			// technical details.
			n = alerts.Plain(n)
			n.FromName = m.senderName(ctx)
			if link := m.unsubscribeLink(ctx, sub.ID, t.contact.ID); link != "" {
				n.Links = append(n.Links, alerts.Link{Kind: "unsubscribe", Label: "Unsubscribe", URL: link})
			}
		}
		why, at := reason, until
		if !hold && e.Severity != "critical" && ((row.Digest != "" && row.Digest != "off") || window > 0) {
			why = "digest"
			if at, err = m.digestRelease(ctx, q, sub, prefs, t.contact.ID, row.Digest, window, now); err != nil {
				return err
			}
		}
		switch {
		case dry && why == "quiet":
			add(s, "would-hold", "Would hold for "+t.name()+" until "+at.Format(time.RFC3339)+" (quiet hours)")
		case dry && why == "digest":
			add(s, "would-hold", "Would add to "+t.name()+"'s digest, sent "+at.Format(time.RFC3339))
		case dry:
			add(s, "would-send", "Would send to "+t.name())
		case why != "":
			raw, _ := json.Marshal(n)
			if _, err := tx.Exec(ctx, `INSERT INTO notify_held(subscriber_id,contact_method_id,event_id,run_id,step_id,reason,release_at,notification,target_name,target_kind)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, sub.ID, t.contact.ID, e.ID, run.ID, s.ID, why, at, raw, t.name(), t.contact.Kind); err != nil {
				return err
			}
			if why == "quiet" {
				add(s, "held", "Held for "+t.name()+" until "+at.Format(time.RFC3339)+" (quiet hours)")
			} else {
				add(s, "held", "Added to "+t.name()+"'s digest, sent "+at.Format(time.RFC3339))
			}
		default:
			if err := m.Channels.QueueEvent(ctx, tx, alerts.EventDelivery{EventID: e.ID, RunID: run.ID, StepID: s.ID, ContactMethodID: t.contact.ID,
				SubscriberID: sub.ID, Target: t.name(), TargetKind: t.contact.Kind, Notification: n}); err != nil {
				return err
			}
			add(s, "sent", "Queued for "+t.name())
		}
	}
	return nil
}

// digestRelease is when a subscriber's digest through a contact method
// goes out: with the digest already collecting, or after the window
// (15m, 1h), or at the next daily digest time (Settings, 08:00 unless
// changed) in their time zone (daily).
func (m *Module) digestRelease(ctx context.Context, q queryer, sub Subscriber, prefs Preferences, contactID, digest string, window time.Duration, now time.Time) (time.Time, error) {
	var at time.Time
	err := q.QueryRow(ctx, `SELECT release_at FROM notify_held WHERE subscriber_id=$1 AND contact_method_id=$2 AND reason='digest' AND released_at IS NULL ORDER BY release_at LIMIT 1`, sub.ID, contactID).Scan(&at)
	if err == nil {
		return at, nil
	}
	if err != pgx.ErrNoRows {
		return at, err
	}
	switch digest {
	case "15m":
		return now.Add(15 * time.Minute), nil
	case "1h":
		return now.Add(time.Hour), nil
	case "daily":
	default:
		// No preference: a Per Subscriber Digest step's window.
		return now.Add(window), nil
	}
	tz := sub.Timezone
	if tz == "" && prefs.QuietHours != nil {
		tz = prefs.QuietHours.Timezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "" {
		loc = time.UTC
	}
	t := now.In(loc)
	hm, _ := time.Parse("15:04", m.Settings(ctx).DailyDigestAt)
	next := time.Date(t.Year(), t.Month(), t.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
	if !next.After(t) {
		next = next.AddDate(0, 0, 1)
	}
	return next, nil
}

// releaseHeld sends what quiet hours and digests held, once due: each
// event held for quiet hours as it was, and each digest as one message
// listing its events. A method unsubscribed meanwhile gets nothing.
func (m *Module) releaseHeld(ctx context.Context) (int, error) {
	n := 0
	err := m.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,subscriber_id::text,contact_method_id::text,event_id,run_id,step_id,reason,notification,target_name,target_kind
 FROM notify_held WHERE released_at IS NULL AND release_at<=$1 ORDER BY subscriber_id,contact_method_id,reason,id LIMIT 500 FOR UPDATE SKIP LOCKED`, m.now())
		if err != nil {
			return err
		}
		type held struct {
			id, event, run                                     int64
			sub, contact, step, reason, targetName, targetKind string
			n                                                  alerts.Notification
		}
		list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
			var h held
			var raw []byte
			err := row.Scan(&h.id, &h.sub, &h.contact, &h.event, &h.run, &h.step, &h.reason, &raw, &h.targetName, &h.targetKind)
			if err == nil {
				err = json.Unmarshal(raw, &h.n)
			}
			return h, err
		})
		if err != nil || len(list) == 0 {
			return err
		}
		queue := func(h held, note alerts.Notification) error {
			var gone bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM notify_unsubscribes WHERE subscriber_id=$1 AND contact_method_id=$2)`, h.sub, h.contact).Scan(&gone); err != nil || gone {
				return err
			}
			return m.Channels.QueueEvent(ctx, tx, alerts.EventDelivery{EventID: h.event, RunID: h.run, StepID: h.step, ContactMethodID: h.contact,
				SubscriberID: h.sub, Target: h.targetName, TargetKind: h.targetKind, Notification: note})
		}
		for i := 0; i < len(list); {
			j := i + 1
			if list[i].reason == "digest" {
				for j < len(list) && list[j].reason == "digest" && list[j].sub == list[i].sub && list[j].contact == list[i].contact {
					j++
				}
			}
			group := list[i:j]
			note := group[0].n
			if len(group) > 1 {
				note = digestOf(group[len(group)-1].n, func(yield func(alerts.Notification) bool) {
					for _, h := range group {
						if !yield(h.n) {
							return
						}
					}
				})
			}
			if err := queue(group[len(group)-1], note); err != nil {
				return err
			}
			for _, h := range group {
				if _, err := tx.Exec(ctx, `UPDATE notify_held SET released_at=now() WHERE id=$1`, h.id); err != nil {
					return err
				}
			}
			n += len(group)
			i = j
		}
		return nil
	})
	return n, err
}

// digestOf is one message listing several notifications, at the highest
// severity among them, with the last one's links (its unsubscribe link).
func digestOf(last alerts.Notification, all func(func(alerts.Notification) bool)) alerts.Notification {
	lines := []string{}
	level, count := "info", 0
	for n := range all {
		count++
		title := n.Title
		if title == "" {
			title = n.Alert.Title
		}
		lines = append(lines, "• "+title)
		if levelRank[n.Alert.Level] > levelRank[level] {
			level = n.Alert.Level
		}
	}
	d := last
	d.Event = "open"
	// A key of its own: the last event's ID must not pass for an alert's.
	d.Key = fmt.Sprintf("wmi-digest-%d", last.Alert.ID)
	d.Title = fmt.Sprintf("%d notifications", count)
	d.Body = strings.Join(lines, "\n")
	d.Alert.Title, d.Alert.Message, d.Alert.Level, d.Alert.Type = d.Title, d.Body, level, "notify.digest"
	d.Links = slices.DeleteFunc(slices.Clone(last.Links), func(l alerts.Link) bool { return l.Kind != "unsubscribe" })
	return d
}
