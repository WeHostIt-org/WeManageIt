package notify

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/sections"
)

// PersonalNote is a notification meant for one person, such as a Work
// issue they watch, decided by the module that raises it (which checks the
// person may see it).
type PersonalNote struct {
	// Type is its event type (such as work.issue.assigned), which the
	// person's preferences match on; Severity is info, warning or critical.
	Type, Severity string
	Title, Body    string
	// Link is where the inbox entry and messages lead (#Page or a URL).
	Link string
	// Context names where it came from in the inbox, such as "Work".
	Context string
	// InboxAlways puts it in the inbox even below the person's minimum
	// level (the inbox is quiet); a mute still stops it.
	InboxAlways bool
	// FromName and FromAddress are who email comes from, when not
	// WeManageIt itself: a service desk writing to its customer. A digest
	// mixes senders and comes from WeManageIt.
	FromName, FromAddress string
}

// QuietUntil is when a person's quiet hours end, if they are on now.
func (m *Module) QuietUntil(ctx context.Context, userID string, now time.Time) (time.Time, bool) {
	sub, err := m.userSubscriber(ctx, m.DB, userID)
	if err != nil {
		return time.Time{}, false
	}
	prefs, err := preferences(ctx, m.DB, sub)
	if err != nil || prefs.QuietHours == nil {
		return time.Time{}, false
	}
	q := prefs.QuietHours
	quiet, end := quietUntil(Step{Timezone: q.Timezone, Days: q.Days, Start: q.Start, End: q.End}, now)
	return end, quiet
}

// Personal sends a person a note through their own preferences for its
// type: minimum level, mute, formats (inbox, email, chat, push, SMS),
// quiet hours and digests, as a Send step reaching them would. It is
// never routed, so no route's Channels or audiences see it, and the event
// row it leaves names only its type (and is left off the Events page):
// the text lives in the person's own
// inbox entry and deliveries.
func (m *Module) Personal(ctx context.Context, userID string, p PersonalNote) error {
	if m == nil || m.DB == nil || p.Type == "" {
		return nil
	}
	if _, ok := levelRank[p.Severity]; !ok {
		p.Severity = "info"
	}
	p.Title, p.Body = clip(p.Title, 500), clip(p.Body, 4000)
	now := m.now()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		sub, err := m.userSubscriber(ctx, tx, userID)
		if err != nil {
			return nil // not an active person
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO notify_events(type,source_id,severity,action,title,fields,routed_at) VALUES($1,$2,$3,'event',$4,'{"personal":"true"}',$5) RETURNING id`,
			p.Type, InternalSource, p.Severity, "Personal notification", now).Scan(&id); err != nil {
			return err
		}
		e := Event{ID: id, Type: p.Type, SourceID: InternalSource, Severity: p.Severity, Title: p.Title, Body: p.Body,
			Link: m.link(ctx, p.Link), ReceivedAt: now}
		n := notification(e)
		n.Title, n.Body = p.Title, p.Body
		n.FromName, n.FromAddress = p.FromName, p.FromAddress
		n.Key = "wmi-personal-" + sub.ID
		if e.Link != "" {
			n.Links = append(n.Links, alerts.Link{Kind: "open", Label: "Open", URL: e.Link})
		}
		if p.InboxAlways {
			prefs, err := preferences(ctx, tx, sub)
			if err != nil {
				return err
			}
			muted := prefs.MutedUntil != nil && prefs.MutedUntil.After(now)
			if !muted && !prefs.wantsInbox(p.Type, p.Severity, now, false) {
				if err := m.Channels.AddInbox(ctx, tx, alerts.InboxEntry{UserID: sub.UserID, EventID: id, Title: p.Title, Body: p.Body,
					Link: p.Link, Severity: p.Severity, Context: p.Context}); err != nil {
					return err
				}
			}
		}
		run := &Run{ID: 0, Route: p.Context}
		step := Step{ID: "personal", Kind: "send"}
		return m.sendSubscriber(ctx, tx, tx, step, e, run, now, false, 0,
			func(string) alerts.Notification { return n }, func(Step, string, string) {}, sub.ID, false, sections.NewSilencer(tx), p.Link)
	})
	if err != nil {
		slog.WarnContext(ctx, "Notifications: a personal notification was not sent", "type", p.Type, "error", err)
		return err
	}
	m.signal()
	return nil
}
