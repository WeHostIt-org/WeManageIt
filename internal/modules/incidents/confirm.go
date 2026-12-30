package incidents

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// Pages are followed until someone has them (docs/INCIDENTS.md, "Delivery
// and fallback"). A browser confirms that a push arrived; one that does
// not, like a send that fails, falls back once to the person's next
// method, and when they have none left the incident escalates at once.

// StepMethods are the channels an escalation step may ask for.
var StepMethods = []string{"push", "sms", "email", "chat"}

// channelOf is the channel of a contact method's kind, as notification
// preferences group them.
func channelOf(kind string) string {
	switch kind {
	case "email", "sms":
		return kind
	}
	if alerts.KindGroup(kind) == "push" {
		return "push"
	}
	return "chat"
}

func paging(event string) bool {
	return event == "trigger" || event == "escalate" || event == "reminder"
}

// AddDevice makes the contact method of a browser push notifications were
// turned on in. The browser asked for permission there, so it needs no
// verifying.
func (m *Module) AddDevice(ctx context.Context, tx pgx.Tx, userID, deviceID, name string) (string, error) {
	id := newID()
	_, err := tx.Exec(ctx, `INSERT INTO contact_methods(id,user_id,kind,label,destination,hint,verified_at) VALUES($1,$2,$3,$4,$5,'this browser',now())`,
		id, userID, alerts.WebPush, name, m.sealContact(userID, map[string]string{"device": deviceID}))
	return id, err
}

// RenameDevice names a device's contact method like the device.
func (m *Module) RenameDevice(ctx context.Context, tx pgx.Tx, contactID, name string) error {
	_, err := tx.Exec(ctx, `UPDATE contact_methods SET label=$2,version=version+1 WHERE id::text=$1 AND kind=$3`, contactID, name, alerts.WebPush)
	return err
}

// RemoveDevice removes a device's contact method, unless it is the last
// way to page someone who is on a schedule.
func (m *Module) RemoveDevice(ctx context.Context, tx pgx.Tx, userID, contactID string) error {
	if err := m.lastMethod(ctx, tx, userID, contactID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM contact_methods WHERE id::text=$1 AND user_id::text=$2 AND kind=$3`, contactID, userID, alerts.WebPush)
	return err
}

// lastMethod refuses to take the last verified method from someone on an
// on-call schedule.
func (m *Module) lastMethod(ctx context.Context, q querier, userID, contactID string) error {
	var others int
	if err := q.QueryRow(ctx, `SELECT count(*) FROM contact_methods WHERE user_id::text=$1 AND verified_at IS NOT NULL AND id::text<>$2`, userID, contactID).Scan(&others); err != nil {
		return err
	}
	if others == 0 && m.onSchedule(ctx, q, userID) {
		return httpError{409, "You are on an on-call schedule; add another verified method before removing your last one"}
	}
	return nil
}

// receiptToken lets a device confirm one page without signing in: it
// names the page and nothing else.
func (m *Module) receiptToken(page int64) string {
	id := strconv.FormatInt(page, 10)
	mac := hmac.New(sha256.New, m.Vault.Derive("incidents.page-receipt"))
	mac.Write([]byte(id))
	return base64.RawURLEncoding.EncodeToString([]byte(id)) + "." + hex.EncodeToString(mac.Sum(nil))
}

func (m *Module) receiptPage(token string) (int64, bool) {
	name, _, ok := strings.Cut(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(name)
	if !ok || err != nil {
		return 0, false
	}
	id, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || !hmac.Equal([]byte(token), []byte(m.receiptToken(id))) {
		return 0, false
	}
	return id, true
}

// received records that a page reached the device it was sent to.
func (m *Module) received(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !ackLimit.allow("received "+platform.ClientAddress(r), m.now(), 120) {
		platform.Error(w, 429, "Too many attempts; wait a minute")
		return
	}
	id, ok := m.receiptPage(r.PathValue("token"))
	if !ok {
		platform.Error(w, 404, "Not found")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE incident_pages SET delivered_at=COALESCE(delivered_at,$2),confirm_by=NULL WHERE id=$1 AND state<>'cancelled'`, id, m.now()); err != nil {
		platform.Error(w, 500, "Could not record the delivery")
		return
	}
	w.WriteHeader(204)
}

// confirmPages falls back for push pages whose device said nothing in
// time.
func (m *Module) confirmPages(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id FROM incident_pages WHERE confirm_by<=$1 ORDER BY confirm_by LIMIT 100`, m.now())
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return
	}
	for _, id := range ids {
		if err := m.fallBack(ctx, id, "not confirmed by the device"); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Incidents: falling back from an unconfirmed page failed", "error", err)
		}
	}
}

// fallBack uses a person's next contact method after a page failed or was
// not confirmed: the next one their own rules have waiting, else one not
// used yet at this step. With none left, and nobody else at the step
// reached, the incident escalates now rather than after the step's wait.
// It acts once per page.
func (m *Module) fallBack(ctx context.Context, page int64, why string) error {
	return m.tx(ctx, func(tx pgx.Tx) error {
		var id, user, username, kind, state, event string
		var step, round int
		err := tx.QueryRow(ctx, `UPDATE incident_pages p SET fell_back=true,confirm_by=NULL FROM incidents i,users u
 WHERE p.id=$1 AND NOT p.fell_back AND i.id=p.incident_id AND u.id=p.user_id
 RETURNING i.id::text,u.id::text,u.username,COALESCE((SELECT c.kind FROM contact_methods c WHERE c.id=p.contact_method_id),''),i.state,p.event,p.step,p.round`, page).
			Scan(&id, &user, &username, &kind, &state, &event, &step, &round)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, `UPDATE incident_pages SET confirm_by=NULL WHERE id=$1`, page)
			return err
		}
		if err != nil {
			return err
		}
		if state != "triggered" || !paging(event) {
			return nil
		}
		// Another message of the same round already reached them, or may yet.
		var reached bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incident_pages WHERE incident_id::text=$1 AND user_id::text=$2 AND step=$3 AND round=$4 AND id<>$5 AND state='sent' AND confirm_by IS NULL AND NOT fell_back)`,
			id, user, step, round, page).Scan(&reached); err != nil || reached {
			return err
		}
		// 1: what their rules have waiting goes now.
		var next string
		err = tx.QueryRow(ctx, `UPDATE incident_pages SET state='pending',next_attempt=$3 WHERE id=(SELECT id FROM incident_pages
 WHERE incident_id::text=$1 AND user_id::text=$2 AND state='scheduled' AND NOT held ORDER BY next_attempt,id LIMIT 1)
 RETURNING COALESCE((SELECT kind FROM contact_methods c WHERE c.id=contact_method_id),'')`, id, user, m.now()).Scan(&next)
		if errors.Is(err, pgx.ErrNoRows) {
			// 2: a method not tried at this step, of another kind if there is one.
			err = tx.QueryRow(ctx, `INSERT INTO incident_pages(incident_id,user_id,contact_method_id,event,step,round,next_attempt)
 SELECT $1::uuid,$2::uuid,c.id,$3,$4,$5,$6 FROM contact_methods c WHERE c.user_id=$2::uuid AND c.verified_at IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM incident_pages p WHERE p.incident_id=$1::uuid AND p.contact_method_id=c.id AND p.step=$4 AND p.round=$5)
 ORDER BY c.kind=$7,c.created_at LIMIT 1 RETURNING COALESCE((SELECT kind FROM contact_methods c WHERE c.id=contact_method_id),'')`,
				id, user, event, step, round, m.now(), kind).Scan(&next)
		}
		if err == nil {
			m.signal()
			_, err = addEvent(ctx, tx, id, "page", system, "", map[string]any{"userId": user, "username": username, "fallback": next, "after": kind, "why": why, "step": step + 1, "round": round + 1})
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// 3: nothing left for them. Someone else at the step may still answer.
		tag, err := tx.Exec(ctx, `UPDATE incidents i SET next_escalation_at=$4 WHERE i.id::text=$1 AND i.state='triggered' AND i.escalation_step=$2+1 AND i.escalation_round=$3 AND i.next_escalation_at>$4
 AND NOT EXISTS(SELECT 1 FROM incident_pages p WHERE p.incident_id=i.id AND p.step=$2 AND p.round=$3 AND p.event IN ('trigger','escalate','reminder') AND p.user_id IS NOT NULL
 AND (p.state IN ('scheduled','pending') OR (p.state='sent' AND NOT p.fell_back)))`, id, step, round, m.now())
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		m.signal()
		_, err = addEvent(ctx, tx, id, "escalate", system, "", map[string]any{"note": username + " could not be reached: escalating now", "step": step + 1})
		return err
	})
}

// pagedMethod is one message of a page: a contact method, and how long
// after now it goes out.
type pagedMethod struct {
	contact string
	delay   time.Duration
}

// methodsFor picks how to page a person: the step's channels when it
// names some they have, else their own rules for the urgency, else every
// verified method at once.
func (m *Module) methodsFor(ctx context.Context, q rowsQuerier, userID, urgency string, channels []string) ([]pagedMethod, error) {
	rows, err := q.Query(ctx, `SELECT id::text,kind FROM contact_methods WHERE user_id::text=$1 AND verified_at IS NOT NULL ORDER BY created_at,id`, userID)
	if err != nil {
		return nil, err
	}
	all, chosen := []pagedMethod{}, []pagedMethod{}
	for rows.Next() {
		var id, kind string
		if err = rows.Scan(&id, &kind); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, pagedMethod{contact: id})
		if slices.Contains(channels, channelOf(kind)) {
			chosen = append(chosen, pagedMethod{contact: id})
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(all) == 0 || len(chosen) > 0 {
		return chosen, err
	}
	rows, err = q.Query(ctx, `SELECT r.contact_method_id::text,r.delay_minutes FROM notification_rules r JOIN contact_methods c ON c.id=r.contact_method_id
 WHERE r.user_id::text=$1 AND r.urgency=$2 AND c.verified_at IS NOT NULL ORDER BY r.delay_minutes,r.id`, userID, urgency)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p pagedMethod
		var minutes int
		if err = rows.Scan(&p.contact, &minutes); err != nil {
			return nil, err
		}
		p.delay = time.Duration(minutes) * time.Minute
		chosen = append(chosen, p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(chosen) == 0 {
		return all, nil
	}
	return chosen, nil
}

// pagePerson queues pages for one person (methodsFor). It returns when
// they go out if quiet hours hold them, or a zero time. A method that
// already has a message of this incident waiting gets no second one.
func (m *Module) pagePerson(ctx context.Context, tx pgx.Tx, id, userID, event string, step, round int, channels []string) (time.Time, error) {
	var urgency string
	if err := tx.QueryRow(ctx, `SELECT urgency FROM incidents WHERE id::text=$1`, id).Scan(&urgency); err != nil {
		return time.Time{}, err
	}
	set, err := m.settings(ctx, tx)
	if err != nil {
		return time.Time{}, err
	}
	hold := set.HoldLowUrgency
	list, err := m.methodsFor(ctx, tx, userID, urgency, channels)
	if err != nil {
		return time.Time{}, err
	}
	if len(list) == 0 {
		return time.Time{}, errUnpageable
	}
	now := m.now()
	var until time.Time
	if urgency == "low" && hold && m.QuietUntil != nil {
		if end, quiet := m.QuietUntil(ctx, userID, now); quiet {
			until = end
		}
	}
	for _, p := range list {
		due, state := now.Add(p.delay), "pending"
		if due.Before(until) {
			due = until
		}
		if due.After(now) {
			state = "scheduled"
		}
		if _, err = tx.Exec(ctx, `INSERT INTO incident_pages(incident_id,user_id,contact_method_id,event,step,round,state,next_attempt,held)
 SELECT $1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9 WHERE NOT EXISTS(SELECT 1 FROM incident_pages p WHERE p.incident_id=$1::uuid AND p.contact_method_id=$3::uuid
 AND p.state IN ('scheduled','pending','failed') AND p.next_attempt<=$8)`, id, userID, p.contact, event, step, round, state, due, !until.IsZero()); err != nil {
			return time.Time{}, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO incident_responders(incident_id,user_id,role,added_by) VALUES($1,$2,'paged','escalation') ON CONFLICT DO NOTHING`, id, userID)
	m.signal()
	return until, err
}
