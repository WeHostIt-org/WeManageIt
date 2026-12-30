package incidents

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
)

// MaxPageAttempts is how often a page is tried before it is exhausted,
// as for alert deliveries.
const MaxPageAttempts = 8

func pageBackoff(attempts int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempts; i++ {
		d *= 2
		if d > time.Hour {
			return time.Hour
		}
	}
	return d
}

// background runs the paging work: due escalations, lapsed
// acknowledgements, maintenance that ended, and due pages (§6.1).
func (m *Module) background(ctx context.Context) {
	m.endMaintenance(ctx)
	m.sweepSources(ctx)
	m.escalations(ctx)
	m.startShifts(ctx)
}

// escalations is the part of the paging work that tenants have too.
func (m *Module) escalations(ctx context.Context) {
	for n := 0; n < 50; n++ {
		done, err := m.escalateOne(ctx)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Incidents: escalation failed", "error", err)
		}
		if !done {
			break
		}
	}
	m.lapseAcknowledgements(ctx)
	m.confirmPages(ctx)
	if err := m.deliverPages(ctx); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "Incidents: delivering pages failed", "error", err)
	}
}

// EscalateNow runs due escalations and sends due pages once, for tests and
// the background loop.
func (m *Module) EscalateNow(ctx context.Context) { m.background(ctx) }

// escalateOne runs one due escalation step.
func (m *Module) escalateOne(ctx context.Context) (bool, error) {
	ctx, p := withPending(ctx)
	defer m.fire(context.WithoutCancel(ctx), p)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var id, policy string
	var number int64
	var step, round int
	var suppressed string
	err = tx.QueryRow(ctx, `SELECT id::text,number,COALESCE(escalation_policy_id::text,''),escalation_step,escalation_round,suppressed FROM incidents
 WHERE next_escalation_at<=$1 AND state='triggered' ORDER BY next_escalation_at LIMIT 1 FOR UPDATE SKIP LOCKED`, m.now()).Scan(&id, &number, &policy, &step, &round, &suppressed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	unrouted, err := m.escalate(ctx, tx, id, policy, step, round, suppressed)
	if err != nil {
		p.reset()
		// Leave it for the next pass rather than retrying at once.
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE incidents SET next_escalation_at=now()+interval '30 seconds' WHERE id::text=$1`, id)
		return true, err
	}
	if err = tx.Commit(ctx); err != nil {
		p.reset()
		return false, err
	}
	if unrouted && inTenant(ctx) {
		m.tellManagers(ctx, Note{Type: "incident.unrouted", Title: fmt.Sprintf("INC-%d was not acknowledged and nobody else could be paged", number),
			Body: "Open the incident and acknowledge it, or fix its escalation policy.", Link: fmt.Sprintf("#incident/%d", number)})
	} else if unrouted && m.Alerts != nil {
		_ = m.Alerts.Raise(ctx, alerts.Event{Key: "incident:unrouted:" + id, Type: alerts.IncidentUnrouted, Level: "critical",
			Title: fmt.Sprintf("INC-%d was not acknowledged and nobody else could be paged", number), Message: "Open the incident and acknowledge it, or fix its escalation policy.",
			Details: map[string]string{"incident": fmt.Sprintf("INC-%d", number), "url": m.URL(ctx, number)}})
	}
	return true, nil
}

// escalate pages the current step and schedules the next. It reports
// whether the incident fell through every step without anyone to page.
func (m *Module) escalate(ctx context.Context, tx pgx.Tx, id, policyID string, step, round int, suppressed string) (bool, error) {
	if policyID == "" || suppressed != "" {
		_, err := tx.Exec(ctx, `UPDATE incidents SET next_escalation_at=NULL WHERE id::text=$1`, id)
		return false, err
	}
	var resources []Resource
	if inc, err := m.byRef(ctx, tx, id); err == nil {
		resources = inc.Resources
		if w, ok := m.maintenance(ctx, resources, inc.RuleID); ok {
			if _, err = tx.Exec(ctx, `UPDATE incidents SET suppressed='maintenance',suppressed_window=$2,page_after=$3,next_escalation_at=NULL WHERE id::text=$1`, id, nullID(w.ID), w.PageAfter); err != nil {
				return false, err
			}
			_, err = addEvent(ctx, tx, id, "suppressed", system, "", map[string]any{"reason": "maintenance", "window": w.Title})
			return false, err
		}
	}
	policy, err := m.loadPolicy(ctx, tx, policyID)
	if err != nil {
		_, err = tx.Exec(ctx, `UPDATE incidents SET next_escalation_at=NULL WHERE id::text=$1`, id)
		return false, err
	}
	if step == 0 && round == 0 {
		if err = m.channelPosts(ctx, tx, id, "trigger"); err != nil {
			return false, err
		}
	}
	// Steps nobody can be paged on are skipped at once; after the last
	// step the policy repeats, then falls back.
	for tries := 0; tries <= len(policy.Steps)*(policy.Repeats+1); tries++ {
		if step >= len(policy.Steps) {
			if round < policy.Repeats {
				step, round = 0, round+1
				if _, err = addEvent(ctx, tx, id, "escalate", system, "", map[string]any{"round": round + 1, "note": "Repeating the escalation policy"}); err != nil {
					return false, err
				}
				continue
			}
			if _, err = tx.Exec(ctx, `UPDATE incidents SET next_escalation_at=NULL,escalation_step=$2,escalation_round=$3 WHERE id::text=$1`, id, step, round); err != nil {
				return false, err
			}
			if policy.Fallback == "admins" {
				_, err = addEvent(ctx, tx, id, "escalate", system, "", map[string]any{"note": "Nobody acknowledged: administrators are alerted"})
				return true, err
			}
			_, err = addEvent(ctx, tx, id, "escalate", system, "", map[string]any{"note": "Nobody acknowledged and the policy has no fallback"})
			return false, err
		}
		s := policy.Steps[step]
		people, problems := m.resolveTargets(ctx, tx, s.Targets)
		paged, event := 0, map[bool]string{true: "trigger", false: "escalate"}[step == 0 && round == 0]
		// The wait starts when the first message goes out: a step whose
		// people are all in quiet hours does not run out while they sleep.
		from := time.Time{}
		posted, err := m.stepPosts(ctx, tx, id, s.AlerterIDs, event, step, round)
		if err != nil {
			return false, err
		}
		if posted > 0 {
			paged, from = posted, m.now()
		}
		for _, person := range people {
			held, err := m.pagePerson(ctx, tx, id, person.ID, event, step, round, s.Methods)
			if err != nil {
				if errors.Is(err, errUnpageable) {
					problems = append(problems, person.Name+" has no verified contact method")
					continue
				}
				return false, err
			}
			if held.IsZero() {
				held = m.now()
			}
			if from.IsZero() || held.Before(from) {
				from = held
			}
			paged++
			data := map[string]any{"userId": person.ID, "username": person.Name, "step": step + 1, "round": round + 1, "schedule": person.Schedule}
			if held.After(m.now()) {
				data["heldUntil"] = held
			}
			if _, err = addEvent(ctx, tx, id, "page", system, "", data); err != nil {
				return false, err
			}
		}
		if paged == 0 {
			note := fmt.Sprintf("Nobody could be paged at step %d", step+1)
			if len(problems) > 0 {
				note += ": " + strings.Join(problems, "; ")
			}
			if _, err = addEvent(ctx, tx, id, "escalate", system, "", map[string]any{"note": note, "step": step + 1}); err != nil {
				return false, err
			}
			step++
			continue
		}
		_, err = tx.Exec(ctx, `UPDATE incidents SET escalation_step=$2,escalation_round=$3,next_escalation_at=$4,updated_at=now() WHERE id::text=$1`,
			id, step+1, round, from.Add(time.Duration(s.DelayMinutes)*time.Minute))
		m.afterCommit(ctx, "incident.escalated", id)
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE incidents SET next_escalation_at=NULL WHERE id::text=$1`, id)
	return false, err
}

var errUnpageable = errors.New("no verified contact method")

// pageable reports whether a person has a verified contact method.
func (m *Module) pageable(ctx context.Context, q querier, userID string) bool {
	var ok bool
	_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM contact_methods WHERE user_id::text=$1 AND verified_at IS NOT NULL)`, userID).Scan(&ok)
	return ok
}

// cancelPages drops pages not sent yet once an incident is acknowledged
// or resolved, so nobody gets an SMS for an incident a colleague took. The
// pages of whoever took it (by, "" for nobody) count as acknowledged.
func (m *Module) cancelPages(ctx context.Context, tx pgx.Tx, id, by string) error {
	_, err := tx.Exec(ctx, `UPDATE incident_pages SET state='cancelled' WHERE incident_id::text=$1 AND state IN ('scheduled','pending','failed') AND event IN ('trigger','escalate','reminder')`, id)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE incident_pages SET confirm_by=NULL,acknowledged_at=CASE WHEN user_id::text=$2 THEN COALESCE(acknowledged_at,$3) ELSE acknowledged_at END
 WHERE incident_id::text=$1 AND state='sent' AND event IN ('trigger','escalate','reminder')`, id, by, m.now())
	}
	return err
}

// stepPosts queues a step's own Alerters, such as a voice call or a
// team's channel, and says how many there were.
func (m *Module) stepPosts(ctx context.Context, tx pgx.Tx, id string, alerterIDs []string, event string, step, round int) (int, error) {
	if len(alerterIDs) == 0 {
		return 0, nil
	}
	tag, err := tx.Exec(ctx, `INSERT INTO incident_pages(incident_id,alerter_id,event,step,round,next_attempt) SELECT $1::uuid,a.id,$3,$4,$5,$6 FROM alerters a WHERE a.id::text=ANY($2) AND a.enabled`,
		id, alerterIDs, event, step, round, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return 0, err
	}
	m.signal()
	_, err = addEvent(ctx, tx, id, "page", system, "", map[string]any{"alerters": tag.RowsAffected(), "step": step + 1, "round": round + 1})
	return int(tag.RowsAffected()), err
}

// channelPosts queues posts to the policy's channel Alerters.
func (m *Module) channelPosts(ctx context.Context, tx pgx.Tx, id, event string) error {
	_, err := tx.Exec(ctx, `INSERT INTO incident_pages(incident_id,alerter_id,event)
 SELECT i.id,a.id,$2 FROM incidents i JOIN escalation_policies p ON p.id=i.escalation_policy_id JOIN alerters a ON a.id=ANY(p.alerter_ids)
 WHERE i.id::text=$1 AND a.enabled AND i.suppressed=''`, id, event)
	if err == nil {
		m.signal()
	}
	return err
}

// lapseAcknowledgements returns acknowledged incidents whose policy's
// acknowledgement timeout passed to triggered, restarting escalation at
// the current step.
func (m *Module) lapseAcknowledgements(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM incidents WHERE state='acknowledged' AND ack_timeout_at<=$1 LIMIT 50`, m.now())
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		pctx, p := withPending(ctx)
		err := m.tx(pctx, func(tx pgx.Tx) error {
			if err := m.transition(pctx, tx, id, "triggered", system, "The acknowledgement lapsed", ""); err != nil {
				return err
			}
			_, err := tx.Exec(pctx, `UPDATE incidents SET escalation_step=GREATEST(escalation_step-1,0),next_escalation_at=$2 WHERE id::text=$1`, id, m.now())
			return err
		})
		if err != nil {
			p.reset()
			continue
		}
		m.fire(context.WithoutCancel(pctx), p)
	}
}

// endMaintenance pages for incidents a maintenance window held back once
// the window is over, when the window says so.
func (m *Module) endMaintenance(ctx context.Context) {
	var active []Window
	if m.Windows != nil {
		active, _ = m.Windows(ctx, m.now())
	}
	on := []string{}
	for _, w := range active {
		on = append(on, w.ID)
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,page_after FROM incidents WHERE suppressed='maintenance' AND state<>'resolved' AND (suppressed_window IS NULL OR NOT suppressed_window::text=ANY($1)) LIMIT 50`, on)
	if err != nil {
		return
	}
	type held struct {
		id   string
		page bool
	}
	list := []held{}
	for rows.Next() {
		var h held
		if rows.Scan(&h.id, &h.page) == nil {
			list = append(list, h)
		}
	}
	rows.Close()
	for _, h := range list {
		_ = m.tx(ctx, func(tx pgx.Tx) error {
			next := any(nil)
			note := "Maintenance ended; the incident stays open without paging"
			if h.page {
				next, note = m.now(), "Maintenance ended; paging starts"
			}
			if _, err := tx.Exec(ctx, `UPDATE incidents SET suppressed='',suppressed_window=NULL,next_escalation_at=CASE WHEN state='triggered' AND escalation_policy_id IS NOT NULL THEN $2::timestamptz END WHERE id::text=$1`, h.id, next); err != nil {
				return err
			}
			_, err := addEvent(ctx, tx, h.id, "suppressed", system, note, map[string]any{"reason": "maintenance ended"})
			return err
		})
	}
}
