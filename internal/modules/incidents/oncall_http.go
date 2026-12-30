package incidents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func (m *Module) registerOnCall(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/oncall/schedules", m.listSchedules)
	private.HandleFunc("POST /api/oncall/schedules", m.saveSchedule)
	private.HandleFunc("GET /api/oncall/schedules/{id}", m.getSchedule)
	private.HandleFunc("PUT /api/oncall/schedules/{id}", m.saveSchedule)
	private.HandleFunc("DELETE /api/oncall/schedules/{id}", m.deleteSchedule)
	private.HandleFunc("GET /api/oncall/schedules/{id}/shifts", m.shifts)
	private.HandleFunc("GET /api/oncall/schedules/{id}/overrides", m.listOverrides)
	private.HandleFunc("POST /api/oncall/schedules/{id}/overrides", m.addOverride)
	private.HandleFunc("DELETE /api/oncall/schedules/{id}/overrides/{override}", m.removeOverride)
	private.HandleFunc("POST /api/oncall/schedules/{id}/ics", m.icsOn)
	private.HandleFunc("DELETE /api/oncall/schedules/{id}/ics", m.icsOff)
	private.HandleFunc("GET /api/oncall/now", m.onCallNow)
	private.HandleFunc("GET /api/me/oncall", m.myOnCall)
	m.registerOnCallPeople(private)
	public.HandleFunc("GET /hooks/oncall/{file}", m.icsFeed)
}

// loadSchedule reads a schedule with its layers and the roster to compute
// shifts.
func (m *Module) loadSchedule(ctx context.Context, q rowsQuerier, id string) (Schedule, roster, error) {
	var s Schedule
	var digest []byte
	err := q.QueryRow(ctx, `SELECT s.id::text,s.name,s.description,s.timezone,COALESCE(s.team_id::text,''),COALESCE(g.name,''),s.ics_token_digest,s.version,s.updated_at
 FROM oncall_schedules s LEFT JOIN iam_groups g ON g.id=s.team_id WHERE s.id::text=$1`, id).
		Scan(&s.ID, &s.Name, &s.Description, &s.Timezone, &s.TeamID, &s.Team, &digest, &s.Version, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, roster{}, errNotFound
	}
	if err != nil {
		return s, roster{}, err
	}
	s.ICS = len(digest) > 0
	rows, err := q.Query(ctx, `SELECT id::text,position,name,rotation,shift_minutes,handoff,participants::text[],restrictions,starts,ends FROM oncall_layers WHERE schedule_id::text=$1 ORDER BY position`, id)
	if err != nil {
		return s, roster{}, err
	}
	s.Layers = []Layer{}
	for rows.Next() {
		var l Layer
		var raw []byte
		if err = rows.Scan(&l.ID, &l.Position, &l.Name, &l.Rotation, &l.ShiftMinutes, &l.Handoff, &l.Participants, &raw, &l.Starts, &l.Ends); err != nil {
			rows.Close()
			return s, roster{}, err
		}
		_ = json.Unmarshal(raw, &l.Restrictions)
		s.Layers = append(s.Layers, l)
	}
	rows.Close()
	r := roster{layers: s.Layers, active: map[string]bool{}}
	r.loc, err = time.LoadLocation(s.Timezone)
	if err != nil {
		r.loc = time.UTC
	}
	rows, err = q.Query(ctx, `SELECT o.id::text,o.user_id::text,u.username,o.starts,o.ends,COALESCE(o.replaces::text,''),o.reason,COALESCE(c.username,''),o.created_at
 FROM oncall_overrides o JOIN users u ON u.id=o.user_id LEFT JOIN users c ON c.id=o.created_by WHERE o.schedule_id::text=$1 AND o.ends>now()-interval '93 days' ORDER BY o.created_at`, id)
	if err != nil {
		return s, roster{}, err
	}
	for rows.Next() {
		var o Override
		if err = rows.Scan(&o.ID, &o.UserID, &o.Username, &o.Starts, &o.Ends, &o.Replaces, &o.Reason, &o.CreatedBy, &o.CreatedAt); err != nil {
			rows.Close()
			return s, roster{}, err
		}
		r.overrides = append(r.overrides, o)
	}
	rows.Close()
	// Disabled and removed people drop out of the rotation.
	rows, err = q.Query(ctx, `SELECT id::text FROM users WHERE status='active' AND (expires_at IS NULL OR expires_at>now())`+member(ctx, "users.id")+` AND id::text IN (
 SELECT unnest(participants)::text FROM oncall_layers WHERE schedule_id::text=$1 UNION SELECT user_id::text FROM oncall_overrides WHERE schedule_id::text=$1)`, id)
	if err != nil {
		return s, roster{}, err
	}
	for rows.Next() {
		var u string
		if rows.Scan(&u) == nil {
			r.active[u] = true
		}
	}
	rows.Close()
	rows, err = q.Query(ctx, `SELECT a.id::text,a.user_id::text,u.username,a.starts,a.ends FROM oncall_unavailable a JOIN users u ON u.id=a.user_id WHERE a.ends>now()-interval '93 days' AND a.user_id IN (
 SELECT unnest(participants) FROM oncall_layers WHERE schedule_id::text=$1 UNION SELECT user_id FROM oncall_overrides WHERE schedule_id::text=$1) ORDER BY a.starts,a.id`, id)
	if err != nil {
		return s, roster{}, err
	}
	r.away, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Unavailable, error) {
		var a Unavailable
		err := row.Scan(&a.ID, &a.UserID, &a.Username, &a.Starts, &a.Ends)
		return a, err
	})
	return s, r, err
}

// names maps user IDs to user names.
func (m *Module) names(ctx context.Context, ids []string) map[string]string {
	out := map[string]string{}
	if len(ids) == 0 {
		return out
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,username FROM users WHERE id::text=ANY($1)`, ids)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out[id] = name
		}
	}
	return out
}

// describe fills in who is on call now, the next handoff and warnings.
func (m *Module) describe(ctx context.Context, s *Schedule, r roster) {
	now := m.now()
	span := r.final(now, now.Add(14*24*time.Hour))
	ids := []string{}
	for _, sh := range span {
		ids = append(ids, sh.UserID)
	}
	for _, l := range s.Layers {
		ids = append(ids, l.Participants...)
	}
	names := m.names(ctx, ids)
	if len(span) > 0 && span[0].UserID != "" {
		until := span[0].Ends
		s.OnCall = &Person{ID: span[0].UserID, Name: names[span[0].UserID], Schedule: s.Name, Until: &until}
	}
	if len(span) > 1 {
		next := span[1]
		next.Name = names[next.UserID]
		s.Next = &next
	}
	s.Warnings = []string{}
	for _, sh := range span {
		if sh.UserID == "" {
			s.Warnings = append(s.Warnings, fmt.Sprintf("Nobody is on call from %s to %s", sh.Starts.In(r.loc).Format("Mon 2 Jan 15:04"), sh.Ends.In(r.loc).Format("Mon 2 Jan 15:04 MST")))
			if len(s.Warnings) >= 5 {
				break
			}
		}
	}
	for _, l := range s.Layers {
		for _, p := range l.Participants {
			if !r.active[p] {
				s.Warnings = append(s.Warnings, "A participant of "+layerName(l)+" is no longer active and is skipped")
				break
			}
		}
	}
	s.Overrides = r.overrides
	if s.Overrides == nil {
		s.Overrides = []Override{}
	}
	s.Unavailable = []Unavailable{}
	for _, a := range r.away {
		if a.Ends.After(now) {
			s.Unavailable = append(s.Unavailable, a)
		}
	}
}

func layerName(l Layer) string {
	if l.Name != "" {
		return l.Name
	}
	return fmt.Sprintf("layer %d", l.Position)
}

// mayManage reports whether the viewer may change something owned by a
// team: administrators, Incident management, and the team's managers.
func (v viewer) mayManage(team string) bool {
	return v.admin() || v.manager || (team != "" && v.manages[team])
}

func (m *Module) listSchedules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM oncall_schedules ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load schedules")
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
	out := []Schedule{}
	for _, id := range ids {
		s, ro, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			continue
		}
		m.describe(ctx, &s, ro)
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getSchedule(w http.ResponseWriter, r *http.Request) {
	s, ro, err := m.loadSchedule(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	m.describe(r.Context(), &s, ro)
	platform.JSON(w, 200, s)
}

func (m *Module) scheduleErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotFound) {
		platform.Error(w, 404, "Schedule not found")
		return
	}
	m.writeErr(w, err)
}

func (m *Module) saveSchedule(w http.ResponseWriter, r *http.Request) {
	var in Schedule
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	v := m.viewerOf(r)
	id := r.PathValue("id")
	ctx := r.Context()
	var before *Schedule
	if id != "" {
		old, _, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			m.scheduleErr(w, err)
			return
		}
		if !v.mayManage(old.TeamID) {
			platform.Error(w, 403, "Only the team's managers, Incident management and administrators change this schedule")
			return
		}
		before = &old
	}
	if inTenant(ctx) && in.TeamID != "" {
		platform.Error(w, 400, "A tenant's schedules belong to the tenant, not to a team")
		return
	}
	if !v.mayManage(in.TeamID) {
		platform.Error(w, 403, "You may only give schedules to teams you manage")
		return
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var participants []string
		for _, l := range in.Layers {
			participants = append(participants, l.Participants...)
		}
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT id) FROM users WHERE id::text=ANY($1)`+member(ctx, "users.id"), participants).Scan(&known); err != nil {
			return err
		}
		if known != len(uniq(participants)) {
			return httpError{400, "Every participant must be an existing person"}
		}
		var err error
		if before == nil {
			id = newID()
			_, err = tx.Exec(ctx, `INSERT INTO oncall_schedules(id,name,description,timezone,team_id,created_by) VALUES($1,$2,$3,$4,$5,$6)`,
				id, in.Name, in.Description, in.Timezone, nullID(in.TeamID), v.user.ID)
		} else {
			var tag pgconn.CommandTag
			tag, err = tx.Exec(ctx, `UPDATE oncall_schedules SET name=$2,description=$3,timezone=$4,team_id=$5,version=version+1,updated_at=now() WHERE id::text=$1 AND version=$6`,
				id, in.Name, in.Description, in.Timezone, nullID(in.TeamID), in.Version)
			if err == nil && tag.RowsAffected() == 0 {
				return httpError{409, "The schedule changed since you loaded it"}
			}
			if err == nil {
				_, err = tx.Exec(ctx, `DELETE FROM oncall_layers WHERE schedule_id::text=$1`, id)
			}
		}
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return httpError{409, "A schedule with that name exists"}
			}
			return err
		}
		for _, l := range in.Layers {
			raw, _ := json.Marshal(l.Restrictions)
			if _, err = tx.Exec(ctx, `INSERT INTO oncall_layers(id,schedule_id,position,name,rotation,shift_minutes,handoff,participants,restrictions,starts,ends) VALUES($1,$2,$3,$4,$5,$6,$7,$8::uuid[],$9,$10,$11)`,
				newID(), id, l.Position, l.Name, l.Rotation, l.ShiftMinutes, l.Handoff, l.Participants, raw, l.Starts, l.Ends); err != nil {
				return err
			}
		}
		action := "oncall.schedule.update"
		if before == nil {
			action = "oncall.schedule.create"
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", before, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	s, ro, err := m.loadSchedule(ctx, m.DB, id)
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	m.describe(ctx, &s, ro)
	status := 200
	if before == nil {
		status = 201
	}
	platform.JSON(w, status, s)
}

func uniq(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func (m *Module) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, _, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	if !m.viewerOf(r).mayManage(s.TeamID) {
		platform.Error(w, 403, "Only the team's managers, Incident management and administrators delete this schedule")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		var users []string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(DISTINCT p.name),'{}') FROM escalation_steps x JOIN escalation_policies p ON p.id=x.policy_id
 WHERE x.targets @> jsonb_build_array(jsonb_build_object('kind','schedule','id',$1::text)) OR x.targets @> jsonb_build_array(jsonb_build_object('kind','next','id',$1::text))`, s.ID).Scan(&users); err != nil {
			return err
		}
		if len(users) > 0 {
			return httpError{409, "Escalation policies use this schedule: " + strings.Join(users, ", ")}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM oncall_schedules WHERE id::text=$1`, s.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.schedule.delete", s.ID, "success", s, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ShiftList is a schedule's shifts over a span: each layer's and the
// final one with overrides applied.
type ShiftList struct {
	From   time.Time          `json:"from"`
	To     time.Time          `json:"to"`
	Layers map[string][]Shift `json:"layers"`
	Final  []Shift            `json:"final"`
}

func (m *Module) shifts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, ro, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	from, to := m.now().Truncate(time.Hour), m.now().Add(14*24*time.Hour)
	if v := r.URL.Query().Get("from"); v != "" {
		if from, err = time.Parse(time.RFC3339, v); err != nil {
			platform.Error(w, 400, "from must be an RFC 3339 time")
			return
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		if to, err = time.Parse(time.RFC3339, v); err != nil {
			platform.Error(w, 400, "to must be an RFC 3339 time")
			return
		}
	}
	if !to.After(from) || to.Sub(from) > 93*24*time.Hour {
		platform.Error(w, 400, "to must be after from, at most 93 days later")
		return
	}
	out := ShiftList{From: from, To: to, Layers: map[string][]Shift{}, Final: ro.final(from, to)}
	ids := []string{}
	for _, l := range s.Layers {
		out.Layers[l.ID] = ro.layerShifts(l, from, to)
		ids = append(ids, l.Participants...)
	}
	for _, o := range ro.overrides {
		ids = append(ids, o.UserID)
	}
	names := m.names(ctx, ids)
	for k := range out.Layers {
		for i := range out.Layers[k] {
			out.Layers[k][i].Name = names[out.Layers[k][i].UserID]
		}
	}
	for i := range out.Final {
		out.Final[i].Name = names[out.Final[i].UserID]
	}
	platform.JSON(w, 200, out)
}

func (m *Module) listOverrides(w http.ResponseWriter, r *http.Request) {
	_, ro, err := m.loadSchedule(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	out := ro.overrides
	if out == nil {
		out = []Override{}
	}
	platform.JSON(w, 200, out)
}

// OverrideInput puts someone on call for a span.
type OverrideInput struct {
	UserID string    `json:"userId"`
	Starts time.Time `json:"starts"`
	Ends   time.Time `json:"ends"`
	Reason string    `json:"reason"`
}

func (m *Module) addOverride(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, ro, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	var in OverrideInput
	if !platform.Decode(w, r, &in) {
		return
	}
	v := m.viewerOf(r)
	if in.UserID == "" {
		in.UserID = v.user.ID
	}
	participant := false
	for _, l := range s.Layers {
		for _, p := range l.Participants {
			participant = participant || p == v.user.ID
		}
	}
	if !v.mayManage(s.TeamID) && !(participant && in.UserID == v.user.ID) {
		platform.Error(w, 403, "Participants may cover shifts themselves; managers and Incident management may add overrides for anyone")
		return
	}
	if !in.Ends.After(in.Starts) || in.Ends.Sub(in.Starts) > 93*24*time.Hour || in.Ends.Before(m.now()) || len(in.Reason) > 500 {
		platform.Error(w, 400, "An override ends after it starts, in the future, at most 93 days later, with a reason of up to 500 characters")
		return
	}
	replaces, _ := ro.at(in.Starts)
	id := newID()
	err = m.tx(ctx, func(tx pgx.Tx) error {
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND status='active'`+member(ctx, "users.id")+`)`, in.UserID).Scan(&active); err != nil || !active {
			return httpError{400, "No active person with that ID"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO oncall_overrides(id,schedule_id,user_id,starts,ends,replaces,reason,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, s.ID, in.UserID, in.Starts, in.Ends, nullID(replaces), in.Reason, v.user.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.override.add", s.ID, "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	_, ro, _ = m.loadSchedule(ctx, m.DB, s.ID)
	for _, o := range ro.overrides {
		if o.ID == id {
			platform.JSON(w, 201, o)
			return
		}
	}
	platform.JSON(w, 201, map[string]string{"id": id})
}

func (m *Module) removeOverride(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, ro, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	v := m.viewerOf(r)
	var o *Override
	for i := range ro.overrides {
		if ro.overrides[i].ID == r.PathValue("override") {
			o = &ro.overrides[i]
		}
	}
	if o == nil {
		platform.Error(w, 404, "Override not found")
		return
	}
	var creator string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(created_by::text,'') FROM oncall_overrides WHERE id::text=$1`, o.ID).Scan(&creator)
	if !v.mayManage(s.TeamID) && creator != v.user.ID && o.UserID != v.user.ID && o.Replaces != v.user.ID {
		platform.Error(w, 403, "Its creator, the people it concerns, managers and Incident management remove an override")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM oncall_overrides WHERE id::text=$1`, o.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.override.remove", s.ID, "success", o, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ICSFeed is a schedule's private calendar address, shown once.
type ICSFeed struct {
	URL string `json:"url"`
}

func (m *Module) icsOn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, _, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	if !m.viewerOf(r).mayManage(s.TeamID) {
		platform.Error(w, 403, "Only the team's managers, Incident management and administrators publish this schedule")
		return
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE oncall_schedules SET ics_token_digest=$2 WHERE id::text=$1`, s.ID, sum[:]); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.schedule.ics", s.ID, "success", nil, map[string]bool{"on": true})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, ICSFeed{URL: fmt.Sprintf("%s/hooks/oncall/%s.ics?token=%s", m.base(ctx), s.ID, token)})
}

func (m *Module) icsOff(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, _, err := m.loadSchedule(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.scheduleErr(w, err)
		return
	}
	if !m.viewerOf(r).mayManage(s.TeamID) {
		platform.Error(w, 403, "Only the team's managers, Incident management and administrators change this schedule")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE oncall_schedules SET ics_token_digest=NULL WHERE id::text=$1`, s.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "oncall.schedule.ics", s.ID, "success", nil, map[string]bool{"on": false})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// icsFeed serves a schedule's final shifts for 90 days as iCalendar:
// shift times and display names only.
func (m *Module) icsFeed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := strings.TrimSuffix(r.PathValue("file"), ".ics")
	ctx := r.Context()
	var digest []byte
	var of int64
	if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT ics_token_digest,tenant_id FROM oncall_schedules WHERE id::text=$1`, id).Scan(&digest, &of); err != nil || len(digest) == 0 {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256([]byte(r.URL.Query().Get("token")))
	if subtle.ConstantTimeCompare(sum[:], digest) != 1 {
		http.NotFound(w, r)
		return
	}
	ctx, live := m.ofHook(ctx, of)
	if !live {
		http.NotFound(w, r)
		return
	}
	s, ro, err := m.loadSchedule(ctx, m.DB, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	now := m.now()
	final := ro.final(now.Add(-24*time.Hour), now.Add(90*24*time.Hour))
	ids := []string{}
	for _, sh := range final {
		ids = append(ids, sh.UserID)
	}
	names := m.names(ctx, ids)
	var b strings.Builder
	esc := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`)
	stamp := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//WeManageIt//On-call//EN\r\nCALSCALE:GREGORIAN\r\nX-WR-CALNAME:" + esc.Replace(s.Name) + "\r\n")
	for _, sh := range final {
		if sh.UserID == "" {
			continue
		}
		b.WriteString("BEGIN:VEVENT\r\nUID:" + s.ID + "-" + stamp(sh.Starts) + "@wemanageit\r\nDTSTAMP:" + stamp(now) + "\r\nDTSTART:" + stamp(sh.Starts) + "\r\nDTEND:" + stamp(sh.Ends) +
			"\r\nSUMMARY:" + esc.Replace("On call: "+names[sh.UserID]) + "\r\nEND:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// OnCallNow is who is on call for a schedule, policy or asset.
type OnCallNow struct {
	Steps []OnCallStep `json:"steps"`
}

// OnCallStep is one escalation step (or one schedule) with its people.
type OnCallStep struct {
	Position     int      `json:"position"`
	DelayMinutes int      `json:"delayMinutes"`
	People       []Person `json:"people"`
	Problems     []string `json:"problems"`
	// Alerters is how many Alerters the step posts to.
	Alerters int `json:"alerters"`
}

func (m *Module) onCallNow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	if id := q.Get("schedule"); id != "" {
		s, ro, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			m.scheduleErr(w, err)
			return
		}
		m.describe(ctx, &s, ro)
		step := OnCallStep{Position: 1, People: []Person{}, Problems: []string{}}
		if s.OnCall != nil {
			step.People = append(step.People, *s.OnCall)
		} else {
			step.Problems = append(step.Problems, "Nobody is on call")
		}
		platform.JSON(w, 200, OnCallNow{Steps: []OnCallStep{step}})
		return
	}
	policy := q.Get("policy")
	if asset := q.Get("asset"); asset != "" && policy == "" {
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(escalation_policy_id::text,'') FROM incident_asset_settings WHERE asset_id::text=$1`, asset).Scan(&policy)
	}
	if policy == "" {
		platform.Error(w, 400, "Name a schedule, policy or asset")
		return
	}
	steps, err := m.whoNow(ctx, policy)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, OnCallNow{Steps: steps})
}

// OnCall is who is on call now on the schedules owned by an IAM group,
// for the service map's impact analysis.
func (m *Module) OnCall(ctx context.Context, groupID string) ([]Person, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM oncall_schedules WHERE team_id::text=$1 ORDER BY lower(name)`, groupID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []Person{}
	for _, id := range ids {
		s, ro, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			continue
		}
		m.describe(ctx, &s, ro)
		if s.OnCall != nil {
			out = append(out, *s.OnCall)
		}
	}
	return out, nil
}

// MyOnCall is the signed-in person's shifts, pages and action items.
type MyOnCall struct {
	Shifts      []Shift      `json:"shifts"`
	Incidents   []*Incident  `json:"incidents"`
	ActionItems []ActionItem `json:"actionItems"`
	OnCallNow   bool         `json:"onCallNow"`
	// UnavailableNow says the person marked themselves unavailable now.
	UnavailableNow bool `json:"unavailableNow"`
}

func (m *Module) myOnCall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	out := MyOnCall{Shifts: []Shift{}, Incidents: []*Incident{}, ActionItems: []ActionItem{}}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT s.id::text FROM oncall_schedules s LEFT JOIN oncall_layers l ON l.schedule_id=s.id LEFT JOIN oncall_overrides o ON o.schedule_id=s.id
 WHERE $1::uuid=ANY(l.participants) OR o.user_id=$1::uuid`, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load your shifts")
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
	now := m.now()
	for _, id := range ids {
		s, ro, err := m.loadSchedule(ctx, m.DB, id)
		if err != nil {
			continue
		}
		for _, sh := range ro.final(now, now.Add(30*24*time.Hour)) {
			if sh.UserID == u.ID {
				sh.Name = s.Name
				sh.Layer = s.ID
				out.Shifts = append(out.Shifts, sh)
				if !sh.Starts.After(now) {
					out.OnCallNow = true
				}
			}
		}
	}
	irows, err := m.DB.Query(ctx, `SELECT `+incidentColumns+` FROM incidents i JOIN incident_responders x ON x.incident_id=i.id
 WHERE x.user_id::text=$1 AND i.state<>'resolved' ORDER BY i.number DESC LIMIT 50`, u.ID)
	if err == nil {
		list := []*Incident{}
		for irows.Next() {
			i, err := scanIncident(irows)
			if err == nil {
				list = append(list, &i)
			}
		}
		irows.Close()
		_ = m.attach(ctx, m.DB, list)
		out.Incidents = m.filter(r, m.viewerOf(r), list)
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM oncall_unavailable WHERE user_id::text=$1 AND starts<=$2 AND ends>$2)`, u.ID, now).Scan(&out.UnavailableNow)
	out.ActionItems = m.actionItemsFor(ctx, r, u.ID)
	platform.JSON(w, 200, out)
}
