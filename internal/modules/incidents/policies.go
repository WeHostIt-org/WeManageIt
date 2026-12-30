package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Policy is an escalation policy: steps that page their targets and wait
// for an acknowledgement before the next.
type Policy struct {
	ID                string       `json:"id"`
	Name              string       `json:"name"`
	Description       string       `json:"description"`
	TeamID            string       `json:"teamId,omitempty"`
	Team              string       `json:"team,omitempty"`
	Repeats           int          `json:"repeats"`
	AckTimeoutMinutes int          `json:"ackTimeoutMinutes"`
	AlerterIDs        []string     `json:"alerterIds"`
	Fallback          string       `json:"fallback"`
	Steps             []Step       `json:"steps"`
	Version           int          `json:"version"`
	UpdatedAt         time.Time    `json:"updatedAt"`
	Now               []OnCallStep `json:"now,omitempty"`
	Warnings          []string     `json:"warnings,omitempty"`
}

// Step pages its targets, then waits DelayMinutes.
type Step struct {
	Position     int      `json:"position"`
	DelayMinutes int      `json:"delayMinutes"`
	Targets      []Target `json:"targets"`
	// Methods are the channels to page people through at this step (push,
	// sms, email, chat); empty follows each person's own rules, as does
	// someone who has none of them.
	Methods []string `json:"methods"`
	// AlerterIDs are Alerters to post to at this step, such as a voice
	// call service; administrators choose them.
	AlerterIDs []string `json:"alerterIds"`
}

// targetKinds are what a step pages: a person, whoever a schedule has on
// call, who comes after them, a group, or a group's managers.
var targetKinds = map[string]string{"user": "users", "schedule": "oncall_schedules", "next": "oncall_schedules", "group": "iam_groups", "managers": "iam_groups"}

func (m *Module) registerPolicies(private *http.ServeMux) {
	private.HandleFunc("POST /api/escalation-policies/{id}/test", m.testPolicy)
	private.HandleFunc("GET /api/escalation-policies", m.listPolicies)
	private.HandleFunc("POST /api/escalation-policies", m.savePolicy)
	private.HandleFunc("GET /api/escalation-policies/{id}", m.getPolicy)
	private.HandleFunc("PUT /api/escalation-policies/{id}", m.savePolicy)
	private.HandleFunc("DELETE /api/escalation-policies/{id}", m.deletePolicy)
}

func (m *Module) loadPolicy(ctx context.Context, q rowsQuerier, id string) (Policy, error) {
	var p Policy
	err := q.QueryRow(ctx, `SELECT p.id::text,p.name,p.description,COALESCE(p.team_id::text,''),COALESCE(g.name,''),p.repeats,p.ack_timeout_minutes,p.alerter_ids::text[],p.fallback,p.version,p.updated_at
 FROM escalation_policies p LEFT JOIN iam_groups g ON g.id=p.team_id WHERE p.id::text=$1`, id).
		Scan(&p.ID, &p.Name, &p.Description, &p.TeamID, &p.Team, &p.Repeats, &p.AckTimeoutMinutes, &p.AlerterIDs, &p.Fallback, &p.Version, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errNotFound
	}
	if err != nil {
		return p, err
	}
	rows, err := q.Query(ctx, `SELECT position,delay_minutes,targets,methods,alerter_ids::text[] FROM escalation_steps WHERE policy_id::text=$1 ORDER BY position`, id)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Steps = []Step{}
	for rows.Next() {
		var s Step
		var raw []byte
		if err = rows.Scan(&s.Position, &s.DelayMinutes, &raw, &s.Methods, &s.AlerterIDs); err != nil {
			return p, err
		}
		_ = json.Unmarshal(raw, &s.Targets)
		s.tidy()
		p.Steps = append(p.Steps, s)
	}
	if p.AlerterIDs == nil {
		p.AlerterIDs = []string{}
	}
	return p, rows.Err()
}

// tidy makes empty lists of missing ones.
func (s *Step) tidy() {
	if s.Targets == nil {
		s.Targets = []Target{}
	}
	if s.Methods == nil {
		s.Methods = []string{}
	}
	if s.AlerterIDs == nil {
		s.AlerterIDs = []string{}
	}
}

func (p *Policy) validate() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" || len(p.Name) > 120 {
		return errors.New("a policy needs a name of up to 120 characters")
	}
	if len(p.Steps) == 0 || len(p.Steps) > 20 {
		return errors.New("a policy has 1–20 steps")
	}
	if p.Repeats < 0 || p.Repeats > 9 || p.AckTimeoutMinutes < 0 || p.AckTimeoutMinutes > 1440 {
		return errors.New("repeats are 0–9 and ackTimeoutMinutes 0–1440")
	}
	if p.Fallback == "" {
		p.Fallback = "admins"
	}
	if p.Fallback != "admins" && p.Fallback != "none" {
		return errors.New("fallback must be admins or none")
	}
	if len(p.AlerterIDs) > 10 {
		return errors.New("at most 10 channel Alerters")
	}
	if p.AlerterIDs == nil {
		p.AlerterIDs = []string{}
	}
	for i := range p.Steps {
		s := &p.Steps[i]
		s.Position = i + 1
		if s.DelayMinutes < 1 || s.DelayMinutes > 1440 {
			return errors.New("each step waits 1–1440 minutes")
		}
		s.tidy()
		if len(s.Targets)+len(s.AlerterIDs) == 0 || len(s.Targets) > 10 || len(s.AlerterIDs) > 5 {
			return errors.New("each step pages 1–10 targets or up to 5 Alerters")
		}
		for _, t := range s.Targets {
			if targetKinds[t.Kind] == "" || t.ID == "" {
				return errors.New("targets are users, schedules, who is next on a schedule, groups or a group's managers")
			}
		}
		for _, x := range s.Methods {
			if !slices.Contains(StepMethods, x) {
				return errors.New("methods are " + strings.Join(StepMethods, ", "))
			}
		}
		s.Methods = uniq(s.Methods)
	}
	return nil
}

// resolveTargets is who a step's targets put on call now.
func (m *Module) resolveTargets(ctx context.Context, q rowsQuerier, targets []Target) ([]Person, []string) {
	people := []Person{}
	problems := []string{}
	seen := map[string]bool{}
	now := m.now()
	// People who said they are unavailable are passed over; schedules
	// already leave them out.
	add := func(p Person) {
		if seen[p.ID] {
			return
		}
		seen[p.ID] = true
		var away bool
		_ = q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM oncall_unavailable WHERE user_id::text=$1 AND starts<=$2 AND ends>$2)`, p.ID, now).Scan(&away)
		if away {
			problems = append(problems, p.Name+" is unavailable")
			return
		}
		people = append(people, p)
	}
	for _, t := range targets {
		switch t.Kind {
		case "user":
			var p Person
			if err := q.QueryRow(ctx, `SELECT id::text,username FROM users WHERE id::text=$1 AND status='active'`+member(ctx, "users.id"), t.ID).Scan(&p.ID, &p.Name); err == nil {
				add(p)
			} else {
				problems = append(problems, "A person on this step is no longer active")
			}
		case "schedule", "next":
			s, ro, err := m.loadSchedule(ctx, q, t.ID)
			if err != nil {
				problems = append(problems, "A schedule on this step no longer exists")
				continue
			}
			user, _ := ro.at(now)
			if t.Kind == "next" {
				user = ro.after(now, user)
			}
			if user == "" {
				problems = append(problems, s.Name+map[string]string{"schedule": " has no one on call", "next": " has nobody else coming on call"}[t.Kind])
				continue
			}
			p := Person{ID: user, Schedule: s.Name}
			_ = q.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, user).Scan(&p.Name)
			add(p)
		case "group", "managers":
			sql := `SELECT u.id::text,u.username FROM iam_group_members g JOIN users u ON u.id=g.user_id WHERE g.group_id::text=$1 AND u.status='active' ORDER BY lower(u.username) LIMIT 20`
			if inTenant(ctx) {
				sql = `SELECT u.id::text,u.username FROM tenant_group_members g JOIN tenant_groups x ON x.id=g.group_id AND x.tenant_id=` + tenant.Of(ctx).String() + ` JOIN users u ON u.id=g.user_id
 WHERE g.group_id::text=$1 AND u.status='active'` + member(ctx, "u.id") + ` ORDER BY lower(u.username) LIMIT 20`
			}
			if t.Kind == "managers" {
				sql = `SELECT u.id::text,u.username FROM iam_groups g JOIN users u ON u.id=ANY(g.managers) WHERE g.id::text=$1 AND u.status='active' ORDER BY lower(u.username) LIMIT 20`
			}
			rows, err := q.Query(ctx, sql, t.ID)
			if err != nil {
				continue
			}
			found := []Person{}
			for rows.Next() {
				var p Person
				if rows.Scan(&p.ID, &p.Name) == nil {
					found = append(found, p)
				}
			}
			rows.Close()
			if len(found) == 0 {
				problems = append(problems, "A group on this step has no active "+map[string]string{"group": "members", "managers": "managers"}[t.Kind])
			}
			for _, p := range found {
				add(p)
			}
		}
	}
	return people, problems
}

// whoNow is who each step of a policy would page now.
func (m *Module) whoNow(ctx context.Context, policy string) ([]OnCallStep, error) {
	p, err := m.loadPolicy(ctx, m.DB, policy)
	if err != nil {
		return nil, err
	}
	out := []OnCallStep{}
	for _, s := range p.Steps {
		people, problems := m.resolveTargets(ctx, m.DB, s.Targets)
		for _, person := range people {
			if !m.pageable(ctx, m.DB, person.ID) {
				problems = append(problems, person.Name+" has no verified contact method")
			}
		}
		out = append(out, OnCallStep{Position: s.Position, DelayMinutes: s.DelayMinutes, People: people, Problems: problems, Alerters: len(s.AlerterIDs)})
	}
	return out, nil
}

func (m *Module) listPolicies(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT id::text FROM escalation_policies ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load escalation policies")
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
	out := []Policy{}
	for _, id := range ids {
		if p, err := m.loadPolicy(r.Context(), m.DB, id); err == nil {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getPolicy(w http.ResponseWriter, r *http.Request) {
	p, err := m.loadPolicy(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		m.policyErr(w, err)
		return
	}
	p.Now, _ = m.whoNow(r.Context(), p.ID)
	p.Warnings = []string{}
	for _, s := range p.Now {
		if len(s.People) == 0 && s.Alerters == 0 {
			p.Warnings = append(p.Warnings, "Nobody would be paged at step "+itoa(int64(s.Position)))
		}
		p.Warnings = append(p.Warnings, s.Problems...)
	}
	platform.JSON(w, 200, p)
}

func (m *Module) policyErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotFound) {
		platform.Error(w, 404, "Escalation policy not found")
		return
	}
	m.writeErr(w, err)
}

// alerters are every Alerter a policy posts to, at the start or a step.
func (p Policy) alerters() []string {
	out := slices.Clone(p.AlerterIDs)
	for _, s := range p.Steps {
		out = append(out, s.AlerterIDs...)
	}
	return out
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	var in Policy
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	if why := in.refused(); why != "" && inTenant(ctx) {
		platform.Error(w, 400, why)
		return
	}
	v := m.viewerOf(r)
	id := r.PathValue("id")
	var before *Policy
	if id != "" {
		old, err := m.loadPolicy(ctx, m.DB, id)
		if err != nil {
			m.policyErr(w, err)
			return
		}
		if !v.mayManage(old.TeamID) {
			platform.Error(w, 403, "Only the team's managers, Incident management and administrators change this policy")
			return
		}
		before = &old
	}
	if !v.mayManage(in.TeamID) {
		platform.Error(w, 403, "You may only give policies to teams you manage")
		return
	}
	// Channel posts go through Alerters, which administrators configure;
	// others may only keep the ones already chosen.
	if !v.admin() {
		var keep []string
		if before != nil {
			keep = before.alerters()
		}
		for _, a := range in.alerters() {
			if !slices.Contains(keep, a) {
				platform.Error(w, 403, "Only administrators choose channel Alerters")
				return
			}
		}
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		for _, s := range in.Steps {
			for _, t := range s.Targets {
				var ok bool
				from, also := targetKinds[t.Kind], ""
				switch {
				case t.Kind == "user":
					also = member(ctx, "users.id")
				case t.Kind == "group" && inTenant(ctx):
					from, also = "tenant_groups", ` AND tenant_id=`+tenant.Of(ctx).String()
				}
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+from+` WHERE id::text=$1`+also+`)`, t.ID).Scan(&ok); err != nil || !ok {
					return httpError{400, "Unknown " + t.Kind + " " + t.ID}
				}
			}
			var known int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM alerters WHERE id::text=ANY($1)`, s.AlerterIDs).Scan(&known); err != nil || known != len(uniq(s.AlerterIDs)) {
				return httpError{400, "Unknown Alerter on step " + itoa(int64(s.Position))}
			}
		}
		var err error
		if before == nil {
			id = newID()
			_, err = tx.Exec(ctx, `INSERT INTO escalation_policies(id,name,description,team_id,repeats,ack_timeout_minutes,alerter_ids,fallback,created_by) VALUES($1,$2,$3,$4,$5,$6,$7::uuid[],$8,$9)`,
				id, in.Name, in.Description, nullID(in.TeamID), in.Repeats, in.AckTimeoutMinutes, in.AlerterIDs, in.Fallback, v.user.ID)
		} else {
			var tag pgconn.CommandTag
			tag, err = tx.Exec(ctx, `UPDATE escalation_policies SET name=$2,description=$3,team_id=$4,repeats=$5,ack_timeout_minutes=$6,alerter_ids=$7::uuid[],fallback=$8,version=version+1,updated_at=now()
 WHERE id::text=$1 AND version=$9`, id, in.Name, in.Description, nullID(in.TeamID), in.Repeats, in.AckTimeoutMinutes, in.AlerterIDs, in.Fallback, in.Version)
			if err == nil && tag.RowsAffected() == 0 {
				return httpError{409, "The policy changed since you loaded it"}
			}
			if err == nil {
				_, err = tx.Exec(ctx, `DELETE FROM escalation_steps WHERE policy_id::text=$1`, id)
			}
		}
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return httpError{409, "A policy with that name exists"}
			}
			if errors.As(err, &pg) && pg.Code == "23503" {
				return httpError{400, "Unknown team or Alerter"}
			}
			return err
		}
		for _, s := range in.Steps {
			raw, _ := json.Marshal(s.Targets)
			if _, err = tx.Exec(ctx, `INSERT INTO escalation_steps(policy_id,position,delay_minutes,targets,methods,alerter_ids) VALUES($1,$2,$3,$4,$5,$6::uuid[])`, id, s.Position, s.DelayMinutes, raw, s.Methods, uniq(s.AlerterIDs)); err != nil {
				return err
			}
		}
		action := "incident.policy.update"
		if before == nil {
			action = "incident.policy.create"
		}
		return platform.AuditTx(ctx, tx, r, action, id, "success", before, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	p, _ := m.loadPolicy(ctx, m.DB, id)
	status := 200
	if before == nil {
		status = 201
	}
	platform.JSON(w, status, p)
}

func (m *Module) deletePolicy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := m.loadPolicy(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.policyErr(w, err)
		return
	}
	if !m.viewerOf(r).mayManage(p.TeamID) {
		platform.Error(w, 403, "Only the team's managers, Incident management and administrators delete this policy")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		var users []string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(n),'{}') FROM (
 SELECT 'rule '||name n FROM incident_rules WHERE escalation_policy_id::text=$1
 UNION ALL SELECT 'integration '||name FROM incident_integrations WHERE escalation_policy_id::text=$1
 UNION ALL SELECT 'asset '||asset_id::text FROM incident_asset_settings WHERE escalation_policy_id::text=$1) x`, p.ID).Scan(&users); err != nil {
			return err
		}
		if len(users) > 0 {
			return httpError{409, "In use by " + strings.Join(users, ", ")}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM escalation_policies WHERE id::text=$1`, p.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.policy.delete", p.ID, "success", p, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
