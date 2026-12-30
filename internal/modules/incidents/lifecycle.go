package incidents

import (
	"context"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

var (
	errState = errors.New("that change is not allowed from the incident's current state")
	errMerge = errors.New("both incidents must be open, and different, to merge")
)

// pending collects incident changes made in a transaction, told to
// Changed once it commits.
type pending struct {
	mu   sync.Mutex
	list [][2]string
}

type pendingKey struct{}

func withPending(ctx context.Context) (context.Context, *pending) {
	p := &pending{}
	return context.WithValue(ctx, pendingKey{}, p), p
}

// reset drops changes of a transaction that rolled back.
func (p *pending) reset() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.list = nil
	p.mu.Unlock()
}

// afterCommit queues a change notice for when the transaction commits.
func (m *Module) afterCommit(ctx context.Context, event, id string) {
	if p, ok := ctx.Value(pendingKey{}).(*pending); ok {
		p.mu.Lock()
		p.list = append(p.list, [2]string{event, id})
		p.mu.Unlock()
	}
}

// fire tells Changed about committed changes.
func (m *Module) fire(ctx context.Context, p *pending) {
	if p == nil {
		return
	}
	p.mu.Lock()
	list := p.list
	p.list = nil
	p.mu.Unlock()
	if len(list) > 0 {
		m.signal()
	}
	if inTenant(ctx) {
		// Flows, ChatOps and Notifications routes are the platform's; open
		// pages of the tenant refresh.
		if len(list) > 0 && m.Refresh != nil {
			m.Refresh(ctx)
		}
		return
	}
	// The alert raised when nobody could be paged closes once someone
	// takes the incident.
	for _, c := range list {
		if (c[0] == "incident.acknowledged" || c[0] == "incident.resolved" || c[0] == "incident.investigating" || c[0] == "incident.mitigated") && m.Alerts != nil {
			_ = m.Alerts.Resolve(ctx, "incident:unrouted:"+c[1], "The incident was taken")
		}
	}
	if m.Changed == nil {
		return
	}
	for _, c := range list {
		var i Incident
		err := m.DB.QueryRow(ctx, `SELECT id::text,number,title,severity,state FROM incidents WHERE id::text=$1`, c[1]).Scan(&i.ID, &i.Number, &i.Title, &i.Severity, &i.State)
		if err != nil {
			continue
		}
		m.Changed(ctx, Change{Event: c[0], ID: i.ID, Number: i.Number, Title: i.Title, Severity: i.Severity, State: i.State, URL: m.URL(ctx, i.Number), At: m.now()})
	}
}

// transition moves an incident to a state (§4.4). reason is set when
// resolving: manual, signals, merged, timeout, agent or event.
func (m *Module) transition(ctx context.Context, tx pgx.Tx, id, to string, a Actor, message, reason string) error {
	var state string
	var policy *string
	if err := tx.QueryRow(ctx, `SELECT state,escalation_policy_id::text FROM incidents WHERE id::text=$1 FOR UPDATE`, id).Scan(&state, &policy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if state == to {
		return nil
	}
	if state == "resolved" {
		return errState
	}
	var userID any
	by := ""
	if a.Kind == "user" || a.Kind == "ack_link" || a.Kind == "service_account" {
		userID, by = a.ID, a.ID
	}
	var err error
	switch to {
	case "acknowledged":
		var timeout int
		if policy != nil {
			_ = tx.QueryRow(ctx, `SELECT ack_timeout_minutes FROM escalation_policies WHERE id::text=$1`, *policy).Scan(&timeout)
		}
		_, err = tx.Exec(ctx, `UPDATE incidents SET state='acknowledged',acknowledged_at=COALESCE(acknowledged_at,now()),acknowledged_by=COALESCE($2,acknowledged_by),
 next_escalation_at=NULL,ack_timeout_at=CASE WHEN $3>0 THEN now()+make_interval(mins=>$3) END,version=version+1,updated_at=now() WHERE id::text=$1`, id, userID, timeout)
		if err == nil && userID != nil {
			_, err = tx.Exec(ctx, `UPDATE incident_responders SET acknowledged_at=COALESCE(acknowledged_at,now()) WHERE incident_id::text=$1 AND user_id::text=$2`, id, userID)
		}
		if err == nil {
			err = m.cancelPages(ctx, tx, id, by)
		}
	case "investigating":
		_, err = tx.Exec(ctx, `UPDATE incidents SET state='investigating',acknowledged_at=COALESCE(acknowledged_at,now()),acknowledged_by=COALESCE(acknowledged_by,$2),
 next_escalation_at=NULL,ack_timeout_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1`, id, userID)
		if err == nil {
			err = m.cancelPages(ctx, tx, id, by)
		}
	case "mitigated":
		_, err = tx.Exec(ctx, `UPDATE incidents SET state='mitigated',mitigated_at=COALESCE(mitigated_at,now()),acknowledged_at=COALESCE(acknowledged_at,now()),
 next_escalation_at=NULL,ack_timeout_at=NULL,version=version+1,updated_at=now() WHERE id::text=$1`, id)
		if err == nil {
			err = m.cancelPages(ctx, tx, id, "")
		}
	case "resolved":
		if reason == "" {
			reason = "manual"
		}
		_, err = tx.Exec(ctx, `UPDATE incidents SET state='resolved',resolved_at=now(),resolved_by=$2,resolve_reason=$3,next_escalation_at=NULL,ack_timeout_at=NULL,
 version=version+1,updated_at=now() WHERE id::text=$1`, id, userID, reason)
		if err == nil {
			err = m.cancelPages(ctx, tx, id, "")
		}
		if err == nil {
			err = m.openReview(ctx, tx, id)
		}
	case "triggered":
		// Only the ack timeout returns an open incident to triggered.
		_, err = tx.Exec(ctx, `UPDATE incidents SET state='triggered',ack_timeout_at=NULL,next_escalation_at=CASE WHEN escalation_policy_id IS NOT NULL AND suppressed='' THEN now() END,
 version=version+1,updated_at=now() WHERE id::text=$1`, id)
	default:
		return errState
	}
	if err != nil {
		return err
	}
	data := map[string]any{"from": state, "to": to}
	if reason != "" && to == "resolved" {
		data["reason"] = reason
	}
	if _, err = addEvent(ctx, tx, id, "state", a, message, data); err != nil {
		return err
	}
	if to == "acknowledged" || to == "resolved" {
		if err = m.channelPosts(ctx, tx, id, map[string]string{"acknowledged": "acknowledge", "resolved": "resolve"}[to]); err != nil {
			return err
		}
	}
	m.afterCommit(ctx, "incident."+to, id)
	return nil
}

// reopen returns a resolved incident to triggered, restarting escalation.
func (m *Module) reopen(ctx context.Context, tx pgx.Tx, id string, a Actor, message string) error {
	var state string
	var resolvedAt any
	if err := tx.QueryRow(ctx, `SELECT state,resolved_at FROM incidents WHERE id::text=$1 FOR UPDATE`, id).Scan(&state, &resolvedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if state != "resolved" {
		return errState
	}
	if _, err := tx.Exec(ctx, `UPDATE incidents SET state='triggered',resolved_at=NULL,resolved_by=NULL,resolve_reason='',escalation_step=0,escalation_round=0,
 next_escalation_at=CASE WHEN escalation_policy_id IS NOT NULL AND suppressed='' THEN now() END,version=version+1,updated_at=now() WHERE id::text=$1`, id); err != nil {
		return err
	}
	if _, err := addEvent(ctx, tx, id, "state", a, message, map[string]any{"from": "resolved", "to": "triggered", "reopened": true, "previousResolvedAt": resolvedAt}); err != nil {
		return err
	}
	m.afterCommit(ctx, "incident.reopened", id)
	return nil
}

// merge moves one incident's signals, resources and responders into
// another and resolves it as merged.
func (m *Module) merge(ctx context.Context, tx pgx.Tx, from, into string, a Actor) error {
	if from == into {
		return errMerge
	}
	var fromState, intoState string
	var fromNumber, intoNumber int64
	if err := tx.QueryRow(ctx, `SELECT state,number FROM incidents WHERE id::text=$1 FOR UPDATE`, from).Scan(&fromState, &fromNumber); err != nil {
		return errNotFound
	}
	if err := tx.QueryRow(ctx, `SELECT state,number FROM incidents WHERE id::text=$1 FOR UPDATE`, into).Scan(&intoState, &intoNumber); err != nil {
		return errNotFound
	}
	if fromState == "resolved" || intoState == "resolved" {
		return errMerge
	}
	for _, sql := range []string{
		`UPDATE incident_signals SET incident_id=$2,how='merge' WHERE incident_id::text=$1`,
		`INSERT INTO incident_resources(incident_id,kind,resource_id,name,environment_id,asset_id) SELECT $2,kind,resource_id,name,environment_id,asset_id FROM incident_resources WHERE incident_id::text=$1 ON CONFLICT DO NOTHING`,
		`INSERT INTO incident_responders(incident_id,user_id,role,added_by,added_at,acknowledged_at) SELECT $2,user_id,CASE WHEN role='commander' THEN 'responder' ELSE role END,added_by,added_at,acknowledged_at
 FROM incident_responders WHERE incident_id::text=$1 ON CONFLICT DO NOTHING`,
		`UPDATE incidents SET signal_count=(SELECT count(*) FROM incident_signals WHERE incident_id::text=$2),last_signal_at=now(),version=version+1,updated_at=now() WHERE id::text=$2 AND $1::text<>''`,
		`UPDATE incidents SET merged_into=$2 WHERE id::text=$1`,
	} {
		if _, err := tx.Exec(ctx, sql, from, into); err != nil {
			return err
		}
	}
	if err := m.transition(ctx, tx, from, "resolved", a, "Merged into INC-"+itoa(intoNumber), "merged"); err != nil {
		return err
	}
	_, err := addEvent(ctx, tx, into, "merge", a, "", map[string]any{"from": from, "fromNumber": fromNumber})
	return err
}

func actorOf(u platform.User) Actor {
	return Actor{Kind: "user", ID: u.ID, Name: u.Username}
}
