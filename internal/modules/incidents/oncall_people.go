package incidents

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// What people on call do for themselves: say they are unavailable, swap
// shifts with a colleague, and leave notes for whoever comes next.

func (m *Module) registerOnCallPeople(private *http.ServeMux) {
	private.HandleFunc("GET /api/me/oncall/unavailable", m.myUnavailable)
	private.HandleFunc("POST /api/me/oncall/unavailable", m.addUnavailable)
	private.HandleFunc("DELETE /api/me/oncall/unavailable/{id}", m.removeUnavailable)
	private.HandleFunc("GET /api/me/oncall/swaps", m.mySwaps)
	private.HandleFunc("POST /api/oncall/schedules/{id}/swaps", m.requestSwap)
	private.HandleFunc("POST /api/oncall/swaps/{id}/{answer}", m.answerSwap)
	private.HandleFunc("GET /api/oncall/schedules/{id}/notes", m.listNotes)
	private.HandleFunc("POST /api/oncall/schedules/{id}/notes", m.addHandoffNote)
	private.HandleFunc("DELETE /api/oncall/schedules/{id}/notes/{note}", m.removeNote)
	private.HandleFunc("POST /api/oncall/page", m.pageOnCall)
}

func (m *Module) myUnavailable(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT a.id::text,a.user_id::text,u.username,a.starts,a.ends,a.reason FROM oncall_unavailable a JOIN users u ON u.id=a.user_id
 WHERE a.user_id::text=$1 AND a.ends>$2 ORDER BY a.starts,a.id`, platform.CurrentUser(r).ID, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not load when you are unavailable")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Unavailable, error) {
		var a Unavailable
		err := row.Scan(&a.ID, &a.UserID, &a.Username, &a.Starts, &a.Ends, &a.Reason)
		return a, err
	})
	if err != nil {
		platform.Error(w, 500, "Could not load when you are unavailable")
		return
	}
	if out == nil {
		out = []Unavailable{}
	}
	platform.JSON(w, 200, out)
}

// UnavailableInput marks the caller unavailable for a span.
type UnavailableInput struct {
	Starts time.Time `json:"starts"`
	Ends   time.Time `json:"ends"`
	Reason string    `json:"reason"`
}

// UnavailableResult is the new span, and what it leaves uncovered.
type UnavailableResult struct {
	Unavailable
	// Warnings name schedules nobody covers during part of the span.
	Warnings []string `json:"warnings"`
}

func (m *Module) addUnavailable(w http.ResponseWriter, r *http.Request) {
	var in UnavailableInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	now := m.now()
	if in.Starts.IsZero() {
		in.Starts = now
	}
	if !in.Ends.After(in.Starts) || !in.Ends.After(now) || in.Ends.Sub(in.Starts) > 93*24*time.Hour || len(in.Reason) > 500 {
		platform.Error(w, 400, "The time ends after it starts, in the future, at most 93 days later, with a reason of up to 500 characters")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	out := UnavailableResult{Unavailable: Unavailable{ID: newID(), UserID: u.ID, Username: u.Username, Starts: in.Starts, Ends: in.Ends, Reason: in.Reason}, Warnings: []string{}}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM oncall_unavailable WHERE user_id::text=$1 AND ends>$2`, u.ID, now).Scan(&n); err != nil {
			return err
		}
		if n >= 50 {
			return httpError{400, "At most 50 times ahead; remove one first"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO oncall_unavailable(id,user_id,starts,ends,reason) VALUES($1,$2,$3,$4,$5)`, out.ID, u.ID, in.Starts, in.Ends, in.Reason); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.unavailable.add", u.ID, "success", nil, map[string]any{"starts": in.Starts, "ends": in.Ends})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	from := in.Starts
	if from.Before(now) {
		from = now
	}
	for _, id := range m.schedulesOf(ctx, u.ID) {
		s, ro, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			continue
		}
		for _, sh := range ro.final(from, in.Ends) {
			if sh.UserID == "" {
				out.Warnings = append(out.Warnings, s.Name+": nobody is on call from "+sh.Starts.In(ro.loc).Format("Mon 2 Jan 15:04")+" to "+sh.Ends.In(ro.loc).Format("Mon 2 Jan 15:04 MST"))
				break
			}
		}
	}
	platform.JSON(w, 201, out)
}

func (m *Module) removeUnavailable(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM oncall_unavailable WHERE id::text=$1 AND user_id::text=$2`, r.PathValue("id"), u.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "Not found"}
		}
		return platform.AuditTx(ctx, tx, r, "oncall.unavailable.remove", u.ID, "success", nil, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// schedulesOf are the schedules a person takes part in.
func (m *Module) schedulesOf(ctx context.Context, userID string) []string {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text FROM oncall_schedules s WHERE EXISTS(SELECT 1 FROM oncall_layers l WHERE l.schedule_id=s.id AND $1::uuid=ANY(l.participants))
 OR EXISTS(SELECT 1 FROM oncall_overrides o WHERE o.schedule_id=s.id AND o.user_id=$1::uuid) ORDER BY lower(s.name)`, userID)
	if err != nil {
		return nil
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	return ids
}

// Swap is a request to take someone's shift, optionally for one of theirs
// in return.
type Swap struct {
	ID           string     `json:"id"`
	ScheduleID   string     `json:"scheduleId"`
	Schedule     string     `json:"schedule"`
	FromUserID   string     `json:"fromUserId"`
	From         string     `json:"from"`
	ToUserID     string     `json:"toUserId"`
	To           string     `json:"to"`
	Starts       time.Time  `json:"starts"`
	Ends         time.Time  `json:"ends"`
	ReturnStarts *time.Time `json:"returnStarts"`
	ReturnEnds   *time.Time `json:"returnEnds"`
	Note         string     `json:"note"`
	State        string     `json:"state"`
	CreatedAt    time.Time  `json:"createdAt"`
}

const swapSelect = `SELECT x.id::text,x.schedule_id::text,s.name,x.from_user::text,f.username,x.to_user::text,t.username,x.starts,x.ends,x.return_starts,x.return_ends,x.note,x.state,x.created_at
 FROM oncall_swaps x JOIN oncall_schedules s ON s.id=x.schedule_id JOIN users f ON f.id=x.from_user JOIN users t ON t.id=x.to_user`

func scanSwap(row pgx.Row) (Swap, error) {
	var x Swap
	err := row.Scan(&x.ID, &x.ScheduleID, &x.Schedule, &x.FromUserID, &x.From, &x.ToUserID, &x.To, &x.Starts, &x.Ends, &x.ReturnStarts, &x.ReturnEnds, &x.Note, &x.State, &x.CreatedAt)
	return x, err
}

// mySwaps lists requests the caller made or got: those waiting, and those
// answered in the last 30 days.
func (m *Module) mySwaps(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), swapSelect+` WHERE (x.from_user::text=$1 OR x.to_user::text=$1) AND ((x.state='requested' AND x.starts>$2) OR (x.state<>'requested' AND x.decided_at>now()-interval '30 days'))
 ORDER BY x.state='requested' DESC,x.created_at DESC,x.id LIMIT 100`, platform.CurrentUser(r).ID, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not load shift swaps")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Swap, error) { return scanSwap(row) })
	if err != nil {
		platform.Error(w, 500, "Could not load shift swaps")
		return
	}
	if out == nil {
		out = []Swap{}
	}
	platform.JSON(w, 200, out)
}

// SwapInput asks a colleague to take the caller's shift.
type SwapInput struct {
	ToUserID     string     `json:"toUserId"`
	Starts       time.Time  `json:"starts"`
	Ends         time.Time  `json:"ends"`
	ReturnStarts *time.Time `json:"returnStarts"`
	ReturnEnds   *time.Time `json:"returnEnds"`
	Note         string     `json:"note"`
}

// covers reports whether a person is on call for all of a span.
func (r roster) covers(user string, starts, ends time.Time) bool {
	list := r.final(starts, ends)
	return len(list) == 1 && list[0].UserID == user
}

// swappable checks a swap against the schedule as it is now: both people
// still hold the shifts it moves.
func swappable(ro roster, x Swap, now time.Time) error {
	if !x.Starts.After(now) {
		return httpError{409, "The shift has started; ask a manager for an override"}
	}
	if !ro.covers(x.FromUserID, x.Starts, x.Ends) {
		return httpError{409, x.From + " is not on call for all of that time"}
	}
	if x.ReturnStarts != nil && !ro.covers(x.ToUserID, *x.ReturnStarts, *x.ReturnEnds) {
		return httpError{409, x.To + " is not on call for all of the time given in return"}
	}
	return nil
}

func (m *Module) requestSwap(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	s, ro, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	var in SwapInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if !in.Ends.After(in.Starts) || in.Ends.Sub(in.Starts) > 31*24*time.Hour || len(in.Note) > 500 ||
		(in.ReturnStarts == nil) != (in.ReturnEnds == nil) || (in.ReturnStarts != nil && (!in.ReturnEnds.After(*in.ReturnStarts) || in.ReturnEnds.Sub(*in.ReturnStarts) > 31*24*time.Hour || !in.ReturnStarts.After(m.now()))) {
		platform.Error(w, 400, "A swap is a time ahead of at most 31 days, one like it in return if wanted, and a note of up to 500 characters")
		return
	}
	if in.ReturnStarts != nil && in.ReturnStarts.Before(in.Ends) && in.Starts.Before(*in.ReturnEnds) {
		platform.Error(w, 400, "The time given in return overlaps the shift")
		return
	}
	participant := map[string]bool{}
	for _, l := range s.Layers {
		for _, p := range l.Participants {
			participant[p] = true
		}
	}
	if in.ToUserID == u.ID || !participant[in.ToUserID] || !ro.active[in.ToUserID] {
		platform.Error(w, 400, "Swap with another participant of the schedule")
		return
	}
	x := Swap{ID: newID(), ScheduleID: s.ID, Schedule: s.Name, FromUserID: u.ID, From: u.Username, ToUserID: in.ToUserID, To: m.names(ctx, []string{in.ToUserID})[in.ToUserID],
		Starts: in.Starts, Ends: in.Ends, ReturnStarts: in.ReturnStarts, ReturnEnds: in.ReturnEnds, Note: in.Note, State: "requested", CreatedAt: m.now()}
	if err = swappable(ro, x, m.now()); err != nil {
		m.writeErr(w, err)
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM oncall_swaps WHERE from_user::text=$1 AND state='requested' AND starts>$2`, u.ID, m.now()).Scan(&n); err != nil {
			return err
		}
		if n >= 20 {
			return httpError{400, "You have 20 swaps waiting; cancel one first"}
		}
		// Each request and each cancellation is a message to a colleague.
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM oncall_swaps WHERE from_user::text=$1 AND created_at>now()-interval '1 hour'`, u.ID).Scan(&n); err != nil {
			return err
		}
		if n >= 20 {
			return httpError{429, "At most 20 swap requests in an hour"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO oncall_swaps(id,schedule_id,from_user,to_user,starts,ends,return_starts,return_ends,note) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			x.ID, s.ID, u.ID, x.ToUserID, x.Starts, x.Ends, x.ReturnStarts, x.ReturnEnds, x.Note); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.swap.request", s.ID, "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	m.tell(ctx, x.ToUserID, Note{Type: "oncall.swap", Title: "Shift Swap Requested: " + s.Name, Body: u.Username + " asks you to take " + span(ro, x.Starts, x.Ends) + ".", Link: "#My%20on-call"})
	platform.JSON(w, 201, x)
}

func span(ro roster, starts, ends time.Time) string {
	return starts.In(ro.loc).Format("Mon 2 Jan 15:04") + " to " + ends.In(ro.loc).Format("Mon 2 Jan 15:04 MST")
}

func (m *Module) tell(ctx context.Context, userID string, n Note) {
	if m.Tell == nil {
		return
	}
	if err := m.Tell(context.WithoutCancel(ctx), userID, n); err != nil {
		slog.WarnContext(ctx, "Incidents: an on-call note was not sent", "type", n.Type, "error", err)
	}
}

// answerSwap accepts or declines a request (the person asked) or cancels
// it (whoever asked). Accepting makes the overrides.
func (m *Module) answerSwap(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	state, ok := map[string]string{"accept": "accepted", "decline": "declined", "cancel": "cancelled"}[r.PathValue("answer")]
	if !ok {
		platform.Error(w, 404, "Not found")
		return
	}
	var x Swap
	var ro roster
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var err error
		x, err = scanSwap(tx.QueryRow(ctx, swapSelect+` WHERE x.id::text=$1 AND (x.from_user::text=$2 OR x.to_user::text=$2) FOR UPDATE OF x`, r.PathValue("id"), u.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			return httpError{404, "Swap not found"}
		}
		if err != nil {
			return err
		}
		if (state == "cancelled") != (x.FromUserID == u.ID) {
			return httpError{403, "The person asked accepts or declines a swap; whoever asked cancels it"}
		}
		if x.State != "requested" {
			return httpError{409, "This swap is already " + x.State}
		}
		// The schedule's row keeps two swaps of one shift apart.
		if _, err = tx.Exec(ctx, `SELECT 1 FROM oncall_schedules WHERE id::text=$1 FOR UPDATE`, x.ScheduleID); err != nil {
			return err
		}
		if _, ro, err = m.loadSchedule(ctx, tx, x.ScheduleID); err != nil {
			return err
		}
		if state == "accepted" {
			if err = swappable(ro, x, m.now()); err != nil {
				return err
			}
			add := func(user, replaces string, starts, ends time.Time) error {
				_, err := tx.Exec(ctx, `INSERT INTO oncall_overrides(id,schedule_id,user_id,starts,ends,replaces,reason,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
					newID(), x.ScheduleID, user, starts, ends, replaces, "Swap between "+x.From+" and "+x.To, u.ID)
				return err
			}
			if err = add(x.ToUserID, x.FromUserID, x.Starts, x.Ends); err != nil {
				return err
			}
			if x.ReturnStarts != nil {
				if err = add(x.FromUserID, x.ToUserID, *x.ReturnStarts, *x.ReturnEnds); err != nil {
					return err
				}
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE oncall_swaps SET state=$2,decided_at=now() WHERE id::text=$1`, x.ID, state); err != nil {
			return err
		}
		x.State = state
		return platform.AuditTx(ctx, tx, r, "oncall.swap."+r.PathValue("answer"), x.ScheduleID, "success", nil, map[string]any{"swap": x.ID, "from": x.From, "to": x.To, "starts": x.Starts, "ends": x.Ends})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	other := x.FromUserID
	if state == "cancelled" {
		other = x.ToUserID
	}
	m.tell(ctx, other, Note{Type: "oncall.swap", Title: "Shift Swap " + map[string]string{"accepted": "Accepted", "declined": "Declined", "cancelled": "Cancelled"}[state] + ": " + x.Schedule,
		Body: u.Username + " " + state + " the swap of " + span(ro, x.Starts, x.Ends) + ".", Link: "#My%20on-call"})
	platform.JSON(w, 200, x)
}

// HandoffNote is what one shift tells the next.
type HandoffNote struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	By        string    `json:"by"`
	CreatedAt time.Time `json:"createdAt"`
}

func (m *Module) notes(ctx context.Context, q rowsQuerier, schedule string, limit int) ([]HandoffNote, error) {
	rows, err := q.Query(ctx, `SELECT id::text,body,created_by_name,created_at FROM oncall_notes WHERE schedule_id::text=$1 ORDER BY created_at DESC,id LIMIT $2`, schedule, limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (HandoffNote, error) {
		var n HandoffNote
		err := row.Scan(&n.ID, &n.Body, &n.By, &n.CreatedAt)
		return n, err
	})
	if out == nil {
		out = []HandoffNote{}
	}
	return out, err
}

// participant loads a schedule for its participants and managers, or
// answers the request.
func (m *Module) participant(w http.ResponseWriter, r *http.Request) (Schedule, bool) {
	s, ro, err := m.loadSchedule(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return s, false
	}
	v := m.viewerOf(r)
	if !v.mayManage(s.TeamID) && !ro.active[v.user.ID] {
		platform.Error(w, 403, "Handoff notes are for the schedule's participants and managers")
		return s, false
	}
	return s, true
}

func (m *Module) listNotes(w http.ResponseWriter, r *http.Request) {
	s, ok := m.participant(w, r)
	if !ok {
		return
	}
	out, err := m.notes(r.Context(), m.DB, s.ID, 50)
	if err != nil {
		platform.Error(w, 500, "Could not load the handoff notes")
		return
	}
	platform.JSON(w, 200, out)
}

// HandoffNoteInput is a note's text.
type HandoffNoteInput struct {
	Body string `json:"body"`
}

func (m *Module) addHandoffNote(w http.ResponseWriter, r *http.Request) {
	s, ok := m.participant(w, r)
	if !ok {
		return
	}
	var in HandoffNoteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len([]rune(in.Body)) > 4000 {
		platform.Error(w, 400, "A handoff note is 1–4,000 characters")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	n := HandoffNote{ID: newID(), Body: in.Body, By: u.Username, CreatedAt: m.now()}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO oncall_notes(id,schedule_id,body,created_by,created_by_name,created_at) VALUES($1,$2,$3,$4,$5,$6)`, n.ID, s.ID, n.Body, u.ID, n.By, n.CreatedAt); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.note.add", s.ID, "success", nil, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 201, n)
}

func (m *Module) removeNote(w http.ResponseWriter, r *http.Request) {
	s, ok := m.participant(w, r)
	if !ok {
		return
	}
	ctx, v := r.Context(), m.viewerOf(r)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM oncall_notes WHERE id::text=$1 AND schedule_id::text=$2 AND ($3 OR created_by::text=$4)`, r.PathValue("note"), s.ID, v.mayManage(s.TeamID), v.user.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "No note of yours with that ID"}
		}
		return platform.AuditTx(ctx, tx, r, "oncall.note.remove", s.ID, "success", nil, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// startShifts tells each person whose shift just started, with the last
// handoff note. The schedule's row remembers who was on call, so only one
// Core tells them, once.
func (m *Module) startShifts(ctx context.Context) {
	now := m.now()
	if d := now.Sub(m.shiftsAt); d >= 0 && d < time.Minute {
		return
	}
	m.shiftsAt = now
	m.shiftsStarted(ctx, now)
}

func (m *Module) shiftsStarted(ctx context.Context, now time.Time) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM oncall_schedules ORDER BY id`)
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return
	}
	for _, id := range ids {
		s, ro, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			continue
		}
		user, _ := ro.at(now)
		var before *string
		var since *time.Time
		err = m.DB.QueryRow(ctx, `UPDATE oncall_schedules s SET on_call_user=$2,on_call_since=$3 FROM (SELECT id,on_call_user,on_call_since FROM oncall_schedules WHERE id::text=$1 FOR UPDATE) old
 WHERE s.id=old.id AND (old.on_call_user IS DISTINCT FROM $2::uuid OR old.on_call_since IS NULL) RETURNING old.on_call_user::text,old.on_call_since`, id, nullID(user), now).Scan(&before, &since)
		// The first look only learns who is on call.
		if err != nil || user == "" || since == nil {
			continue
		}
		until := ""
		if list := ro.final(now, now.Add(14*24*time.Hour)); len(list) > 1 {
			until = " until " + list[0].Ends.In(ro.loc).Format("Mon 2 Jan 15:04 MST")
		}
		body := "You are on call for " + s.Name + until + "."
		if list, err := m.notes(ctx, m.DB, id, 1); err == nil && len(list) == 1 && list[0].CreatedAt.After(*since) {
			body += "\n\nHandoff note from " + list[0].By + ": " + list[0].Body
		}
		m.tell(ctx, user, Note{Type: "oncall.shift.started", Title: "Your On-Call Shift Started: " + s.Name, Body: body, Link: "#My%20on-call"})
	}
}
