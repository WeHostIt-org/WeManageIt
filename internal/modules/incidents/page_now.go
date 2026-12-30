package incidents

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// PolicyTestInput picks the step to test; 0 is the first.
type PolicyTestInput struct {
	Step int `json:"step"`
}

// PolicyTest is how a test page of one escalation step went.
type PolicyTest struct {
	Step     int              `json:"step"`
	Results  []PolicyTestPage `json:"results"`
	Problems []string         `json:"problems"`
}

// PolicyTestPage is one test message: never an address.
type PolicyTestPage struct {
	Username string `json:"username,omitempty"`
	Alerter  string `json:"alerter,omitempty"`
	Kind     string `json:"kind"`
	OK       bool   `json:"ok"`
	Message  string `json:"message"`
}

// testPolicy sends a message marked as a test to whoever a step would page
// now, through the methods it would use at once, and says how each went.
// No incident opens and nothing escalates.
func (m *Module) testPolicy(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := m.loadPolicy(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		m.policyErr(w, err)
		return
	}
	v := m.viewerOf(r)
	if !v.mayManage(p.TeamID) {
		platform.Error(w, 403, "Only the team's managers, Incident management and administrators test this policy")
		return
	}
	var in PolicyTestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Step = max(in.Step, 1)
	if in.Step > len(p.Steps) {
		platform.Error(w, 400, "The policy has no such step")
		return
	}
	// Tests are counted per person and kept in the database, so the limit
	// holds on every Core.
	tag, err := m.DB.Exec(ctx, `INSERT INTO incident_contact_tests(user_id) SELECT $1::uuid WHERE (SELECT count(*) FROM incident_contact_tests WHERE user_id=$1::uuid AND contact_method_id IS NULL AND at>now()-interval '10 minutes')<3`, v.user.ID)
	if err != nil {
		platform.Error(w, 500, "Could not send the test pages")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 429, "At most 3 test pages in 10 minutes")
		return
	}
	s := p.Steps[in.Step-1]
	people, problems := m.resolveTargets(ctx, m.DB, s.Targets)
	n := alerts.Notification{Event: "test", Alert: alerts.Alert{Type: "incident", Title: "Test page: " + p.Name, Level: "info", StartedAt: m.now(), Details: map[string]string{},
		Message: v.user.Username + " is testing this escalation policy. Nothing is wrong, and there is nothing to acknowledge."}}
	type job struct {
		page PolicyTestPage
		send func(ctx context.Context) error
	}
	jobs := []job{}
	for _, person := range people {
		list, err := m.methodsFor(ctx, m.DB, person.ID, "high", s.Methods)
		if err != nil {
			platform.Error(w, 500, "Could not read how to reach "+person.Name)
			return
		}
		if len(list) == 0 {
			problems = append(problems, person.Name+" has no verified contact method")
			continue
		}
		for _, x := range list {
			if x.delay > 0 {
				continue
			}
			var kind, sealed string
			// The destination is the person's, not the tenant's to read.
			if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT kind,destination FROM contact_methods WHERE id::text=$1`, x.contact).Scan(&kind, &sealed); err != nil {
				continue
			}
			jobs = append(jobs, job{PolicyTestPage{Username: person.Name, Kind: kind}, func(ctx context.Context) error {
				f, err := m.openContact(person.ID, sealed)
				if err != nil {
					return errors.New("the stored contact method could not be read")
				}
				return m.sendContact(ctx, person.ID, "", kind, f, n)
			}})
		}
	}
	if m.Alerts != nil && !inTenant(ctx) {
		for _, id := range s.AlerterIDs {
			a, ok := m.Alerts.AlerterByID(ctx, id)
			if !ok {
				problems = append(problems, "An Alerter on this step was removed or disabled")
				continue
			}
			jobs = append(jobs, job{PolicyTestPage{Alerter: a.Name, Kind: a.Kind}, func(ctx context.Context) error { return m.Alerts.SendThrough(ctx, a, n) }})
		}
	}
	out := PolicyTest{Step: in.Step, Results: make([]PolicyTestPage, len(jobs)), Problems: problems}
	sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 5)
	for i, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			err := j.send(sendCtx)
			j.page.OK, j.page.Message = err == nil, "Sent"
			if err != nil {
				j.page.Message = scrub(err.Error())
			}
			out.Results[i] = j.page
		})
	}
	wg.Wait()
	sent := 0
	for _, x := range out.Results {
		if x.OK {
			sent++
		}
	}
	m.audit(r, "incident.policy.test", p.ID, map[bool]string{true: "success", false: "failed"}[sent == len(jobs) && sent > 0])
	platform.JSON(w, 200, out)
}

// PageInput pages someone by hand or from a Flow: exactly one of a
// policy, a schedule (whoever is on call) and a person.
type PageInput struct {
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Severity int    `json:"severity"`
	// EscalationPolicyID follows the policy until someone acknowledges;
	// ScheduleID and UserID page one person once.
	EscalationPolicyID string     `json:"escalationPolicyId"`
	ScheduleID         string     `json:"scheduleId"`
	UserID             string     `json:"userId"`
	Resources          []Resource `json:"resources"`
	// Key names what the page is about: while an incident with the same
	// key is open, another page joins it and pages nobody again.
	Key string `json:"key"`
}

// PageResult is the incident a page opened or joined.
type PageResult struct {
	Incident *Incident `json:"incident"`
	// Joined says an incident with the same key was already open.
	Joined bool `json:"joined"`
}

// maxPages is how many incidents one person or key opens by paging in
// pageWindow; pages that join an open incident do not count.
const (
	maxPages   = 20
	pageWindow = 10 * time.Minute
)

var pageLimit = &limiter{counts: map[string]int{}}

func (m *Module) pageOnCall(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	if !pageLimit.allow(platform.CurrentUser(r).ID, time.Now(), 60) {
		platform.Error(w, 429, "Too many pages; wait a minute")
		return
	}
	var in PageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Title, in.Key = strings.TrimSpace(in.Title), strings.TrimSpace(in.Key)
	if in.Severity == 0 {
		in.Severity = 2
	}
	if in.Title == "" || len(in.Title) > 200 || in.Severity < 1 || in.Severity > 4 || len(in.Key) > 200 || len(in.Summary) > 20000 {
		platform.Error(w, 400, "A page needs a title of up to 200 characters, a severity of 1–4 and a key of up to 200")
		return
	}
	named := slices.DeleteFunc([]string{in.EscalationPolicyID, in.ScheduleID, in.UserID}, func(s string) bool { return s == "" })
	if len(named) != 1 {
		platform.Error(w, 400, "Page exactly one of an escalation policy, a schedule and a person")
		return
	}
	if inTenant(r.Context()) && len(in.Resources) > 0 {
		platform.Error(w, 400, "An incident in a tenant is described in words, without resources")
		return
	}
	reach := platform.Reaching(r, "read")
	for _, res := range in.Resources {
		if res.Kind == "" || res.ID == "" || (res.Kind != "asset" && !reach(res.Kind, res.ID)) {
			platform.Error(w, 403, "You may not name a resource you cannot read")
			return
		}
	}
	u := platform.CurrentUser(r)
	ctx, p := withPending(r.Context())
	id, joined := "", false
	err := m.tx(ctx, func(tx pgx.Tx) error {
		q := Request{Title: in.Title, Summary: in.Summary, Severity: in.Severity, Source: "manual", Resources: in.Resources, EscalationPolicyID: in.EscalationPolicyID, Actor: actorOf(u)}
		if in.Key != "" {
			q.DedupKey = "page:" + in.Key
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents:' || $1))`, q.DedupKey); err != nil {
				return err
			}
			err := tx.QueryRow(ctx, `SELECT id::text FROM incidents WHERE dedup_key=$1 AND state<>'resolved' AND merged_into IS NULL`, q.DedupKey).Scan(&id)
			if err == nil {
				joined = true
				_, err = addEvent(ctx, tx, id, "note", actorOf(u), "Paged again: "+in.Title, map[string]any{"key": in.Key})
				return err
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if in.EscalationPolicyID != "" {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM escalation_policies WHERE id::text=$1)`, in.EscalationPolicyID).Scan(&ok); err != nil || !ok {
				return httpError{404, "Escalation policy not found"}
			}
		}
		// Counted in the database, so the limit holds on every Core.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents.pager:' || $1))`, u.ID); err != nil {
			return err
		}
		var recent int
		count := `SELECT count(*) FROM audit WHERE action='oncall.page' AND outcome='success' AND actor_id=$1 AND created_at>now()-make_interval(secs=>$2)`
		if inTenant(ctx) {
			// The trail cannot be read there; the incidents themselves can.
			count = `SELECT count(*) FROM incidents WHERE created_by::text=$1 AND triggered_at>now()-make_interval(secs=>$2)`
		}
		if err := tx.QueryRow(ctx, count, u.ID, pageWindow.Seconds()).Scan(&recent); err != nil {
			return err
		}
		if recent >= maxPages {
			return httpError{429, "At most 20 new pages in 10 minutes; give repeated pages about the same thing one key"}
		}
		person := in.UserID
		if in.ScheduleID != "" {
			people, problems := m.resolveTargets(ctx, tx, []Target{{Kind: "schedule", ID: in.ScheduleID}})
			if len(people) == 0 {
				return httpError{422, strings.Join(problems, "; ")}
			}
			person = people[0].ID
		}
		var err error
		if id, err = m.insert(ctx, tx, q, Rule{}, "", ""); err != nil {
			return err
		}
		if person != "" {
			if err = m.responder(ctx, tx, id, ResponderInput{UserID: person, Page: true}, actorOf(u)); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "oncall.page", id, "success", nil, in)
	})
	if err != nil {
		p.reset()
		m.writeErr(w, err)
		return
	}
	m.fire(context.WithoutCancel(ctx), p)
	m.signal()
	i, err := m.byRef(r.Context(), m.DB, id)
	out := PageResult{Joined: joined}
	if err == nil {
		// A joined incident may be about something the caller cannot see.
		if list := m.filter(r, m.viewerOf(r), []*Incident{&i}); len(list) == 1 {
			out.Incident = list[0]
		}
	}
	platform.JSON(w, map[bool]int{true: 200, false: 201}[joined], out)
}

// PolicyExists says whether an escalation policy exists.
func (m *Module) PolicyExists(ctx context.Context, id string) bool {
	return m.policyKnown(own(ctx), m.DB, id)
}

// PagePolicy opens a SEV2 incident that pages a policy, for another part of
// WeManageIt (a service desk). While an incident with the same group and key
// is open it does nothing, and a group opens at most maxPages in pageWindow.
func (m *Module) PagePolicy(ctx context.Context, policyID, group, key, title, summary string) error {
	ctx, p := withPending(own(ctx))
	err := m.tx(ctx, func(tx pgx.Tx) error {
		// One lock for the group, so its limit holds on every Core.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents:' || $1))`, group); err != nil {
			return err
		}
		q := Request{Title: title, Summary: summary, Severity: 2, Source: "event", DedupKey: group + ":" + key, EscalationPolicyID: policyID, Actor: system}
		var open, exists bool
		var recent int
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incidents WHERE dedup_key=$1 AND state<>'resolved' AND merged_into IS NULL),
 EXISTS(SELECT 1 FROM escalation_policies WHERE id::text=$2),
 (SELECT count(*) FROM incidents WHERE starts_with(dedup_key,$3) AND triggered_at>$4)`, q.DedupKey, policyID, group+":", m.now().Add(-pageWindow)).Scan(&open, &exists, &recent); err != nil {
			return err
		}
		switch {
		case open:
			return nil
		case !exists:
			return errors.New("the escalation policy no longer exists")
		case recent >= maxPages:
			return errors.New("at most 20 new pages in 10 minutes")
		}
		_, err := m.insert(ctx, tx, q, Rule{}, "", "")
		return err
	})
	if err != nil {
		p.reset()
		return err
	}
	m.fire(context.WithoutCancel(ctx), p)
	m.signal()
	return nil
}

// checkOffice validates the office hours reports use, filling in what is
// missing.
func (s *Settings) checkOffice() error {
	if s.OfficeStart == "" {
		s.OfficeStart = "08:00"
	}
	if s.OfficeEnd == "" {
		s.OfficeEnd = "20:00"
	}
	if s.OfficeTimezone == "" {
		s.OfficeTimezone = "UTC"
	}
	from, err := clock(s.OfficeStart)
	if err != nil {
		return err
	}
	to, err := clock(s.OfficeEnd)
	if err != nil {
		return err
	}
	if from >= to {
		return errors.New("office hours end after they start")
	}
	if _, err = time.LoadLocation(s.OfficeTimezone); err != nil {
		return errors.New("officeTimezone must be an IANA time zone such as Europe/London")
	}
	return nil
}

// offHours reports whether t is outside the office hours.
func (s Settings) offHours(t time.Time) bool {
	loc, err := time.LoadLocation(s.OfficeTimezone)
	if err != nil {
		loc = time.UTC
	}
	local := t.In(loc)
	if !s.OfficeWeekends && isoDay(local) > 5 {
		return true
	}
	from, _ := clock(s.OfficeStart)
	to, _ := clock(s.OfficeEnd)
	now := local.Hour()*60 + local.Minute()
	return now < from || now >= to
}
