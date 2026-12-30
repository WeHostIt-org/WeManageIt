package incidents

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// responder adds or changes a person on an incident. The person must be
// able to read what the incident names, so adding them never grants sight.
func (m *Module) responder(ctx context.Context, tx pgx.Tx, id string, in ResponderInput, by Actor) error {
	if in.Role == "" {
		in.Role = "responder"
	}
	if !slices.Contains([]string{"commander", "responder", "subscriber"}, in.Role) {
		return httpError{400, "role must be commander, responder or subscriber"}
	}
	var username, role, status string
	if err := tx.QueryRow(ctx, `SELECT username,role,status FROM users WHERE id::text=$1`+member(ctx, "users.id"), in.UserID).Scan(&username, &role, &status); err != nil || status != "active" {
		return httpError{422, "No active person with that ID"}
	}
	if role != "admin" && m.CanRead != nil {
		rows, err := tx.Query(ctx, `SELECT kind,resource_id,COALESCE(environment_id::text,'') FROM incident_resources WHERE incident_id::text=$1`, id)
		if err != nil {
			return err
		}
		type ref struct{ kind, id, env string }
		refs := []ref{}
		for rows.Next() {
			var x ref
			if rows.Scan(&x.kind, &x.id, &x.env) == nil {
				refs = append(refs, x)
			}
		}
		rows.Close()
		for _, x := range refs {
			kind, rid := x.kind, x.id
			switch kind {
			case "asset", "workspace_item":
				continue
			case "container":
				kind, rid = "server", x.env
			}
			if rid != "" && !m.CanRead(ctx, in.UserID, kind, rid) {
				return httpError{422, username + " cannot read everything this incident names; ask an administrator to give them access first"}
			}
		}
	}
	if in.Role == "commander" {
		if _, err := tx.Exec(ctx, `UPDATE incident_responders SET role='responder' WHERE incident_id::text=$1 AND role='commander' AND user_id::text<>$2`, id, in.UserID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO incident_responders(incident_id,user_id,role,added_by) VALUES($1,$2,$3,$4)
 ON CONFLICT(incident_id,user_id) DO UPDATE SET role=EXCLUDED.role`, id, in.UserID, in.Role, by.Name); err != nil {
		return err
	}
	_, err := addEvent(ctx, tx, id, "assign", by, "", map[string]any{"userId": in.UserID, "username": username, "role": in.Role})
	if err == nil && in.Page {
		if _, err = m.pagePerson(ctx, tx, id, in.UserID, "trigger", 0, 0, nil); errors.Is(err, errUnpageable) {
			err = httpError{422, username + " has no verified contact method, so nobody can page them"}
		}
	}
	return err
}

func (m *Module) addResponder(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "edit")
	if !ok {
		return
	}
	var in ResponderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, p := withPending(r.Context())
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if err := m.responder(ctx, tx, i.ID, in, actorOf(platform.CurrentUser(r))); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.responder.add", i.ID, "success", nil, in)
	})
	m.respond(w, r, p, i.ID, err)
}

func (m *Module) removeResponder(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "edit")
	if !ok {
		return
	}
	ctx, p := withPending(r.Context())
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM incident_responders WHERE incident_id::text=$1 AND user_id::text=$2`, i.ID, r.PathValue("user"))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "That person is not on this incident"}
		}
		if _, err = addEvent(ctx, tx, i.ID, "assign", actorOf(platform.CurrentUser(r)), "", map[string]any{"userId": r.PathValue("user"), "removed": true}); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.responder.remove", i.ID, "success", map[string]any{"userId": r.PathValue("user")}, nil)
	})
	m.respond(w, r, p, i.ID, err)
}

// NoteInput is a Markdown note.
type NoteInput struct {
	Body   string `json:"body"`
	Pinned bool   `json:"pinned"`
}

func (m *Module) addNote(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "note")
	if !ok {
		return
	}
	var in NoteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len(in.Body) > 20000 {
		platform.Error(w, 400, "A note is 1–20,000 characters")
		return
	}
	u := platform.CurrentUser(r)
	a := actorOf(u)
	if m.serviceAccount(r.Context(), u.ID) {
		a.Kind = "service_account"
	}
	var ev Event
	ctx, p := withPending(r.Context())
	err := m.tx(ctx, func(tx pgx.Tx) error {
		id, err := addEvent(ctx, tx, i.ID, "note", a, in.Body, nil)
		if err != nil {
			return err
		}
		if in.Pinned {
			if _, err = tx.Exec(ctx, `UPDATE incident_events SET pinned=true WHERE id=$1`, id); err != nil {
				return err
			}
		}
		if ev, err = scanEvent(tx.QueryRow(ctx, `SELECT `+eventColumns+` FROM incident_events WHERE id=$1`, id)); err != nil {
			return err
		}
		m.afterCommit(ctx, "incident.note_added", i.ID)
		return platform.AuditTx(ctx, tx, r, "incident.note", i.ID, "success", nil, map[string]any{"event": id})
	})
	if err != nil {
		p.reset()
		m.writeErr(w, err)
		return
	}
	m.fire(context.WithoutCancel(ctx), p)
	platform.JSON(w, 201, ev)
}

func (m *Module) serviceAccount(ctx context.Context, userID string) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind='service')`, userID).Scan(&yes)
	return yes
}

// note loads a note on an incident the viewer may annotate.
func (m *Module) note(w http.ResponseWriter, r *http.Request) (*Incident, Event, bool) {
	i, _, ok := m.loadFor(w, r, "note")
	if !ok {
		return nil, Event{}, false
	}
	id, _ := strconv.ParseInt(r.PathValue("event"), 10, 64)
	ev, err := scanEvent(m.DB.QueryRow(r.Context(), `SELECT `+eventColumns+` FROM incident_events WHERE id=$1 AND incident_id::text=$2`, id, i.ID))
	if err != nil {
		platform.Error(w, 404, "Timeline entry not found")
		return nil, ev, false
	}
	return i, ev, true
}

func (m *Module) editNote(w http.ResponseWriter, r *http.Request) {
	i, ev, ok := m.note(w, r)
	if !ok {
		return
	}
	u := platform.CurrentUser(r)
	if ev.Kind != "note" || ev.Deleted || ev.ActorID != u.ID {
		platform.Error(w, 403, "Only the author edits a note")
		return
	}
	if m.now().Sub(ev.At) > 24*time.Hour {
		platform.Error(w, 409, "Notes can be edited for 24 hours")
		return
	}
	var in NoteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len(in.Body) > 20000 {
		platform.Error(w, 400, "A note is 1–20,000 characters")
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE incident_events SET body=$2,edited_at=now() WHERE id=$1`, ev.ID, in.Body); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.note.edit", i.ID, "success", nil, map[string]any{"event": ev.ID})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	ev.Body, ev.EditedAt = in.Body, ptr(m.now())
	platform.JSON(w, 200, ev)
}

func (m *Module) deleteNote(w http.ResponseWriter, r *http.Request) {
	i, ev, ok := m.note(w, r)
	if !ok {
		return
	}
	v := m.viewerOf(r)
	if ev.Kind != "note" || (ev.ActorID != v.user.ID && !v.manager) {
		platform.Error(w, 403, "Only the author or Incident management deletes a note")
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE incident_events SET deleted=true,body='',edited_at=now() WHERE id=$1`, ev.ID); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.note.delete", i.ID, "success", map[string]any{"event": ev.ID}, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// PinInput pins or unpins a timeline entry.
type PinInput struct {
	Pinned bool `json:"pinned"`
}

func (m *Module) pin(w http.ResponseWriter, r *http.Request) {
	i, ev, ok := m.note(w, r)
	if !ok {
		return
	}
	var in PinInput
	if !platform.Decode(w, r, &in) {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE incident_events SET pinned=$2 WHERE id=$1`, ev.ID, in.Pinned); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.pin", i.ID, "success", nil, map[string]any{"event": ev.ID, "pinned": in.Pinned})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// MergeInput names the incident that remains.
type MergeInput struct {
	Into string `json:"into"`
}

func (m *Module) mergeHandler(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.loadFor(w, r, "merge")
	if !ok {
		return
	}
	var in MergeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	into, err := m.byRef(r.Context(), m.DB, in.Into)
	if err != nil || len(m.filter(r, v, []*Incident{&into})) == 0 {
		platform.Error(w, 404, "The incident to merge into was not found")
		return
	}
	ctx, p := withPending(r.Context())
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if err := m.merge(ctx, tx, i.ID, into.ID, actorOf(v.user)); err != nil {
			if errors.Is(err, errMerge) {
				return httpError{409, err.Error()}
			}
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.merge", i.ID, "success", nil, map[string]any{"into": into.ID})
	})
	m.respond(w, r, p, into.ID, err)
}

// SignalInput attaches an alert by hand.
type SignalInput struct {
	AlertID int64 `json:"alertId"`
}

func (m *Module) attachSignal(w http.ResponseWriter, r *http.Request) {
	i, v, ok := m.loadFor(w, r, "merge")
	if !ok {
		return
	}
	var in SignalInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, p := withPending(r.Context())
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var other string
		if tx.QueryRow(ctx, `SELECT incident_id::text FROM incident_signals WHERE alert_id=$1`, in.AlertID).Scan(&other) == nil {
			return httpError{409, "That alert belongs to another incident"}
		}
		s, _, err := m.alertSignal(ctx, tx, in.AlertID)
		if err != nil {
			return httpError{404, "Alert not found"}
		}
		probe := Incident{Resources: s.Resources}
		if !v.admin() && !v.readable(&probe) {
			return httpError{404, "Alert not found"}
		}
		if err = m.join(ctx, tx, i.ID, s, "manual"); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.signal.attach", i.ID, "success", nil, in)
	})
	m.respond(w, r, p, i.ID, err)
}

func (m *Module) detachSignal(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "merge")
	if !ok {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM incident_signals WHERE id::text=$1 AND incident_id::text=$2`, r.PathValue("signal"), i.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "Signal not found"}
		}
		if _, err = tx.Exec(r.Context(), `UPDATE incidents SET signal_count=GREATEST(signal_count-1,0),updated_at=now() WHERE id::text=$1`, i.ID); err != nil {
			return err
		}
		if _, err = addEvent(r.Context(), tx, i.ID, "signal", actorOf(platform.CurrentUser(r)), "", map[string]any{"how": "detached", "signal": r.PathValue("signal")}); err != nil {
			return err
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.signal.detach", i.ID, "success", map[string]any{"signal": r.PathValue("signal")}, nil)
	})
	m.respond(w, r, nil, i.ID, err)
}

func ptr[T any](v T) *T { return &v }
