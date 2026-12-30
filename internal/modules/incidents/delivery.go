package incidents

import (
	"context"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/modules/alerts"
)

// deliverPages sends due pages with retries, as alert deliveries are
// sent. A page for an incident that was acknowledged or resolved in the
// meantime is cancelled instead.
func (m *Module) deliverPages(ctx context.Context) error {
	for round := 0; round < 10; round++ {
		rows, err := m.DB.Query(ctx, `UPDATE incident_pages SET next_attempt=now()+interval '5 minutes' WHERE id IN (
 SELECT id FROM incident_pages WHERE state IN ('scheduled','pending','failed') AND next_attempt<=$1 ORDER BY next_attempt,id LIMIT 20 FOR UPDATE SKIP LOCKED)
 RETURNING id,incident_id::text,COALESCE(user_id::text,''),COALESCE(contact_method_id::text,''),COALESCE(alerter_id::text,''),event,attempts`, m.now())
		if err != nil {
			return err
		}
		type due struct {
			id                               int64
			incident, user, contact, alerter string
			event                            string
			attempts                         int
		}
		batch := []due{}
		for rows.Next() {
			var d due
			if err = rows.Scan(&d.id, &d.incident, &d.user, &d.contact, &d.alerter, &d.event, &d.attempts); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, d)
		}
		rows.Close()
		if len(batch) == 0 {
			return rows.Err()
		}
		for _, d := range batch {
			i, err := m.byRef(ctx, m.DB, d.incident)
			if err != nil {
				_, _ = m.DB.Exec(ctx, `UPDATE incident_pages SET state='cancelled',last_error='incident removed' WHERE id=$1`, d.id)
				continue
			}
			if paging(d.event) && i.State != "triggered" {
				_, _ = m.DB.Exec(ctx, `UPDATE incident_pages SET state='cancelled' WHERE id=$1`, d.id)
				continue
			}
			sendCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			err = m.deliverOne(sendCtx, i, d.id, d.user, d.contact, d.alerter, d.event)
			cancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed := err != nil
			if err == nil {
				// A browser may confirm before this is written: delivered_at
				// then says so, and nothing is waited for.
				var set Settings
				if set, err = m.settings(ctx, m.DB); err != nil {
					return err
				}
				_, err = m.DB.Exec(ctx, `UPDATE incident_pages p SET state='sent',attempts=attempts+1,sent_at=now(),last_error='',
 confirm_by=CASE WHEN p.delivered_at IS NULL AND p.event IN ('trigger','escalate','reminder') AND $4>0
 AND EXISTS(SELECT 1 FROM contact_methods c WHERE c.id=p.contact_method_id AND c.kind=$2) THEN $3::timestamptz+make_interval(secs=>$4) END
 WHERE p.id=$1`, d.id, alerts.WebPush, m.now(), set.PushConfirmSeconds)
				if d.contact != "" {
					_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET last_result='sent',last_sent_at=now() WHERE id::text=$1`, d.contact)
				}
			} else {
				state, next := "failed", pageBackoff(d.attempts+1)
				if d.attempts+1 >= MaxPageAttempts || errors.Is(err, errPermanent) {
					state, next = "exhausted", 0
				}
				msg := scrub(err.Error())
				_, err = m.DB.Exec(ctx, `UPDATE incident_pages SET state=$2,attempts=attempts+1,last_error=$3,next_attempt=now()+make_interval(secs=>$4) WHERE id=$1`, d.id, state, msg, int(next.Seconds()))
				if d.contact != "" {
					_, _ = m.DB.Exec(ctx, `UPDATE contact_methods SET last_result=$2 WHERE id::text=$1`, d.contact, msg)
				}
			}
			if err != nil {
				return err
			}
			if failed && d.user != "" {
				if err = m.fallBack(ctx, d.id, "could not be sent"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

var errPermanent = errors.New("cannot be delivered")

func levelOf(severity int) string {
	switch severity {
	case 1, 2:
		return "critical"
	case 3:
		return "warning"
	}
	return "info"
}

// notification is what a page says about an incident.
func (m *Module) notification(ctx context.Context, i Incident, event string) alerts.Notification {
	title := fmt.Sprintf("INC-%d SEV%d: %s", i.Number, i.Severity, i.Title)
	n := alerts.Notification{Event: "open", Alert: alerts.Alert{Type: "incident", Level: levelOf(i.Severity), Title: title, Message: i.Summary,
		StartedAt: i.TriggeredAt, ResolvedAt: i.ResolvedAt, Details: map[string]string{"Incident": fmt.Sprintf("INC-%d", i.Number), "Severity": fmt.Sprintf("SEV%d", i.Severity), "State": i.State}}}
	if n.Alert.Message == "" {
		var first string
		_ = m.DB.QueryRow(ctx, `SELECT title FROM incident_signals WHERE incident_id::text=$1 AND title<>'' ORDER BY at LIMIT 1`, i.ID).Scan(&first)
		n.Alert.Message = first
	}
	paged := []string{}
	for _, p := range i.Responders {
		paged = append(paged, p.Username)
	}
	if len(paged) > 0 {
		n.Alert.Details["Responders"] = joinMax(paged, 6)
	}
	for _, r := range i.Resources {
		if r.Kind == "server" {
			n.Alert.Environment = r.Name
		}
	}
	switch event {
	case "resolve":
		n.Event = "resolve"
	case "acknowledge":
		n.Event = "acknowledge"
		n.Alert.Title = fmt.Sprintf("Acknowledged by %s: %s", i.AcknowledgedBy, title)
	}
	n.Links = append(n.Links, alerts.Link{Kind: "open", Label: "Open", URL: m.URL(ctx, i.Number)})
	var runbook string
	_ = m.DB.QueryRow(ctx, `SELECT b.url FROM asset_runbooks b JOIN incident_resources r ON r.asset_id=b.asset_id WHERE r.incident_id::text=$1 AND b.kind='url' ORDER BY b.position LIMIT 1`, i.ID).Scan(&runbook)
	if runbook != "" {
		n.Links = append(n.Links, alerts.Link{Kind: "runbook", Label: "Runbook", URL: runbook})
	} else if m.RunbookLink != nil && !inTenant(ctx) {
		if name, hash := m.RunbookLink(ctx, &i); hash != "" {
			n.Links = append(n.Links, alerts.Link{Kind: "runbook", Label: "Runbook: " + name, URL: m.base(ctx) + "/" + hash})
		}
	}
	return n
}

func joinMax(list []string, n int) string {
	if len(list) > n {
		return fmt.Sprintf("%s and %d more", joinComma(list[:n]), len(list)-n)
	}
	return joinComma(list)
}

func joinComma(list []string) string {
	out := ""
	for i, s := range list {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}

// deliverOne sends one page: to a person's contact method with an
// acknowledge link, or to a channel Alerter.
func (m *Module) deliverOne(ctx context.Context, i Incident, pageID int64, userID, contact, alerter, event string) error {
	n := m.notification(ctx, i, event)
	if m.TopChanges != nil && n.Event == "open" {
		n.Changes = m.TopChanges(ctx, userID, &i)
	}
	if alerter != "" {
		if m.Alerts == nil {
			return errPermanent
		}
		a, ok := m.Alerts.AlerterByID(ctx, alerter)
		if !ok {
			return fmt.Errorf("the Alerter was removed or disabled: %w", errPermanent)
		}
		return m.Alerts.SendThrough(ctx, a, n)
	}
	var kind, sealed string
	if err := m.DB.QueryRow(ctx, `SELECT kind,destination FROM contact_methods WHERE id::text=$1 AND user_id::text=$2 AND verified_at IS NOT NULL`, contact, userID).Scan(&kind, &sealed); err != nil {
		return fmt.Errorf("the contact method was removed: %w", errPermanent)
	}
	f, err := m.openContact(userID, sealed)
	if err != nil {
		return err
	}
	if event == "trigger" || event == "escalate" || event == "reminder" {
		link, err := m.newAckLink(ctx, i.ID, userID, pageID)
		if err != nil {
			return err
		}
		n.Links = append([]alerts.Link{{Kind: "acknowledge", Label: "Acknowledge", URL: link}}, n.Links...)
		if kind == alerts.WebPush {
			n.Links = append(n.Links, alerts.Link{Kind: "receipt", Label: "Received", URL: m.base(ctx) + "/hooks/incidents/received/" + m.receiptToken(pageID)})
		}
	}
	if kind == "sms" {
		// Short enough for one message where possible.
		n.Alert.Message, n.Alert.Details, n.Changes = "", map[string]string{}, nil
		keep := []alerts.Link{}
		for _, l := range n.Links {
			if l.Kind == "acknowledge" {
				keep = append(keep, l)
			}
		}
		n.Links = keep
	}
	return m.sendContact(ctx, userID, i.ID, kind, f, n)
}
