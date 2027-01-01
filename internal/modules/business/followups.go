package business

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// FollowUpKinds are what someone promised.
var FollowUpKinds = []string{"call", "meeting", "task"}

// FollowUpTime is when a follow-up is, in the person's own day.
type FollowUpTime struct {
	At time.Time `json:"at"`
	// Day is the day that At falls on where the person is, as 2027-01-31:
	// the task's due date in Work.
	Day string `json:"day"`
	// RemindAt is when to send a reminder, or null.
	RemindAt *time.Time `json:"remindAt"`
}

// FollowUpInput is a new follow-up.
type FollowUpInput struct {
	FollowUpTime
	// Kind is call, meeting or task.
	Kind      string `json:"kind"`
	CompanyID string `json:"companyId"`
	About     string `json:"about"`
	// Account is who does it, by account; empty for yourself.
	Account string `json:"account"`
}

// FollowUp is a task in Work about a customer. Work keeps it: who does it,
// its state and its due date. Business keeps the time, the reminder and
// whose it is.
type FollowUp struct {
	// Issue is its ID in Work, Key its key.
	Issue     string     `json:"issue"`
	Key       string     `json:"key"`
	Kind      string     `json:"kind"`
	CompanyID string     `json:"companyId"`
	Company   string     `json:"company"`
	About     string     `json:"about"`
	Account   string     `json:"account"`
	Assignee  string     `json:"assignee"`
	At        time.Time  `json:"at"`
	RemindAt  *time.Time `json:"remindAt"`
	// Day is the due date in Work, when someone moved it there.
	Day string `json:"day"`
	// DoneAt is when it was finished; the list has none of those.
	DoneAt *time.Time `json:"doneAt"`
}

// FollowUpList is the follow-ups that are not done, soonest first.
type FollowUpList struct {
	FollowUps []FollowUp `json:"followUps"`
	// Project is where new ones go, or empty when nobody chose one.
	Project string `json:"project"`
}

type recorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (c *recorder) Header() http.Header         { return c.header }
func (c *recorder) WriteHeader(code int)        { c.code = code }
func (c *recorder) Write(b []byte) (int, error) { return c.body.Write(b) }

// call asks Work's API as the person who asked.
func (m *Module) call(r *http.Request, method, path string, in, out any) error {
	if m.API == nil || !m.work {
		return &refusal{404, "Work is not part of this edition"}
	}
	return m.request(r, "Work", method, path, in, out)
}

// request asks another part of WeManageIt as the request's person.
func (m *Module) request(r *http.Request, part, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://core"+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := &recorder{header: http.Header{}, code: 200}
	m.API.ServeHTTP(rec, req)
	if rec.code >= 300 {
		var no struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(rec.body.Bytes(), &no) != nil || no.Error == "" || rec.code >= 500 {
			return fmt.Errorf("%s answered %d", part, rec.code)
		}
		return &refusal{rec.code, part + ": " + no.Error}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(rec.body.Bytes(), out)
}

func (t *FollowUpTime) check(now time.Time) error {
	day, err := time.Parse(time.DateOnly, t.Day)
	if err != nil || t.At.IsZero() || t.At.Year() > now.Year()+20 {
		return bad("Choose a day and a time")
	}
	// No place is more than 14 hours from UTC.
	if d := t.At.Sub(day); d < -14*time.Hour || d > 38*time.Hour {
		return bad("day is the day that at falls on")
	}
	return nil
}

// issueRow is what Business reads of a task in Work.
type issueRow struct {
	ID             string  `json:"id"`
	Key            string  `json:"key"`
	Summary        string  `json:"summary"`
	AssigneeID     string  `json:"assigneeId"`
	AssigneeName   string  `json:"assigneeName"`
	StatusCategory string  `json:"statusCategory"`
	DueDate        *string `json:"dueDate"`
	Revision       int     `json:"revision"`
}

// workKey is an issue's key today: moving it to another project changes it.
const workKey = `(SELECT i.key FROM work_issues i WHERE i.id=f.issue_id AND i.tenant_id=f.tenant_id AND i.deleted_at IS NULL)`

const mostFollowUps = 1000

func (m *Module) listFollowUps(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	set, err := settings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := FollowUpList{Project: set.TaskProject}
	out.FollowUps, err = m.followUps(r, r.URL.Query().Get("company"), false)
	return out, err
}

// followUps are those that are open, or all, as far as the person may see
// their tasks in Work.
func (m *Module) followUps(r *http.Request, company string, all bool) ([]FollowUp, error) {
	ctx, out, most := r.Context(), []FollowUp{}, mostFollowUps
	if !m.work {
		return out, nil
	}
	if all {
		most = 100_000
	}
	rows, err := m.DB.Query(ctx, `SELECT f.issue_id::text,COALESCE(`+workKey+`,''),f.kind,f.company_id::text,c.name,f.at,f.remind_at,f.done_at FROM business_followups f JOIN business_companies c ON c.id=f.company_id
 WHERE f.tenant_id=$1 AND ($4 OR f.done_at IS NULL) AND ($2='' OR f.company_id::text=$2) ORDER BY f.at,f.issue_id LIMIT $3`, owner(ctx), company, most, all)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (f FollowUp, err error) {
		return f, row.Scan(&f.Issue, &f.Key, &f.Kind, &f.CompanyID, &f.Company, &f.At, &f.RemindAt, &f.DoneAt)
	})
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(f FollowUp) bool { return f.Key == "" })
	// Work says which of them the person may see, and how they are now.
	seen := map[string]issueRow{}
	for part := range slices.Chunk(list, 100) {
		keys := make([]string, len(part))
		for i, f := range part {
			keys[i] = f.Key
		}
		var page struct {
			Items []issueRow `json:"items"`
		}
		q := url.Values{"wql": {"key IN (" + strings.Join(keys, ", ") + ")"}, "limit": {strconv.Itoa(len(keys))}}
		if err = m.call(r, "GET", "/api/work/search?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		for _, x := range page.Items {
			seen[x.ID] = x
		}
	}
	for _, f := range list {
		x, ok := seen[f.Issue]
		if !ok || !all && x.StatusCategory == "done" {
			continue
		}
		f.About, f.Account, f.Assignee = x.Summary, x.AssigneeID, x.AssigneeName
		if x.DueDate != nil {
			f.Day = *x.DueDate
		}
		out = append(out, f)
	}
	return out, nil
}

func (m *Module) addFollowUp(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[FollowUpInput](w, r)
	if !ok {
		return answered{}, nil
	}
	var err error
	if in.About, err = line("What it is about", in.About, 200); err != nil {
		return nil, err
	}
	switch {
	case in.About == "":
		return nil, bad("Write what it is about")
	case !slices.Contains(FollowUpKinds, in.Kind):
		return nil, bad("kind is call, meeting or task")
	}
	if err = in.check(m.now()); err != nil {
		return nil, err
	}
	ctx := r.Context()
	c, err := companyByID(ctx, m.DB, in.CompanyID)
	if err != nil {
		return nil, err
	}
	set, err := settings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	if set.TaskProject == "" {
		return nil, conflict("Choose the project in Work that keeps follow-ups first")
	}
	if in.Account == "" {
		in.Account = platform.CurrentUser(r).ID
	}
	var types []struct{ ID, Name string }
	if err = m.call(r, "GET", "/api/work/issue-types", nil, &types); err != nil {
		return nil, err
	}
	kind := ""
	for _, t := range types {
		if strings.EqualFold(t.Name, "Task") {
			kind = t.ID
		}
	}
	if kind == "" {
		return nil, conflict("Work has no issue type called Task")
	}
	// The task says on its own what it is about.
	var made issueRow
	if err = m.call(r, "POST", "/api/work/issues", map[string]any{"projectId": set.TaskProject, "typeId": kind, "summary": in.About, "description": "For " + c.Name + ", from Business.",
		"assigneeId": in.Account, "dueDate": in.Day, "labels": []string{"follow-up"}}, &made); err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO business_followups(tenant_id,issue_id,company_id,kind,at,remind_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			owner(ctx), made.ID, c.ID, in.Kind, in.At, in.RemindAt, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.follow_up.create", c.Name+"/"+made.Key, nil, map[string]any{"kind": in.Kind, "at": in.At})
	})
	return FollowUp{Issue: made.ID, Key: made.Key, Kind: in.Kind, CompanyID: c.ID, Company: c.Name, About: in.About, Account: in.Account, Assignee: made.AssigneeName, At: in.At, RemindAt: in.RemindAt, Day: in.Day}, err
}

// followUp finds an open one, with its task as the person may see it.
func (m *Module) followUp(r *http.Request) (FollowUp, issueRow, error) {
	ctx := r.Context()
	var f FollowUp
	var x issueRow
	err := m.DB.QueryRow(ctx, `SELECT f.issue_id::text,f.kind,f.company_id::text,c.name,f.at FROM business_followups f JOIN business_companies c ON c.id=f.company_id WHERE f.tenant_id=$1 AND f.issue_id::text=$2 AND f.done_at IS NULL`,
		owner(ctx), r.PathValue("issue")).Scan(&f.Issue, &f.Kind, &f.CompanyID, &f.Company, &f.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, x, &refusal{404, "Follow-up not found"}
	}
	if err != nil {
		return f, x, err
	}
	return f, x, m.call(r, "GET", "/api/work/issues/"+f.Issue, nil, &x)
}

func (m *Module) moveFollowUp(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[FollowUpTime](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(m.now()); err != nil {
		return nil, err
	}
	f, x, err := m.followUp(r)
	if err != nil {
		return nil, err
	}
	if x.DueDate == nil || *x.DueDate != in.Day {
		if err = m.call(r, "PUT", "/api/work/issues/"+f.Issue, map[string]any{"revision": x.Revision, "dueDate": in.Day}, nil); err != nil {
			return nil, err
		}
	}
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE business_followups SET at=$3,remind_at=$4,reminded_at=NULL WHERE tenant_id=$1 AND issue_id=$2`, owner(ctx), f.Issue, in.At, in.RemindAt); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.follow_up.move", f.Company+"/"+x.Key, map[string]any{"at": f.At}, map[string]any{"at": in.At})
	})
}

// finishFollowUp moves the task to a finished status in Work, and puts it
// on the customer's timeline.
func (m *Module) finishFollowUp(_ http.ResponseWriter, r *http.Request) (any, error) {
	f, x, err := m.followUp(r)
	if err != nil {
		return nil, err
	}
	if x.StatusCategory != "done" {
		var may struct {
			Transitions []struct {
				ID         string   `json:"id"`
				ToCategory string   `json:"toCategory"`
				Approval   bool     `json:"approval"`
				Missing    []string `json:"missing"`
			} `json:"transitions"`
		}
		if err = m.call(r, "GET", "/api/work/issues/"+f.Issue+"/transitions", nil, &may); err != nil {
			return nil, err
		}
		step := ""
		for _, t := range may.Transitions {
			if t.ToCategory == "done" && !t.Approval && len(t.Missing) == 0 {
				step = t.ID
				break
			}
		}
		if step == "" {
			return nil, conflict("%s can't be finished from here: its workflow asks for more, or you may not change it. Open it to finish it", x.Key)
		}
		if err = m.call(r, "POST", "/api/work/issues/"+f.Issue+"/transition", map[string]any{"transition": step}, nil); err != nil {
			return nil, err
		}
	}
	ctx, kind := r.Context(), f.Kind
	if kind == "task" {
		kind = "note"
	}
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE business_followups SET done_at=now() WHERE tenant_id=$1 AND issue_id=$2`, owner(ctx), f.Issue); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_activities(tenant_id,id,company_id,kind,body,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$6)`,
			owner(ctx), platform.ID(), f.CompanyID, kind, x.Summary, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.follow_up.finish", f.Company+"/"+x.Key, nil, nil)
	})
}

// remind sends the reminders that are due, once each.
func (m *Module) remind(ctx context.Context) error {
	if !m.work || m.Tell == nil {
		return nil
	}
	// One that came due while WeManageIt was off for a day says nothing new.
	rows, err := m.DB.Query(ctx, `WITH due AS (UPDATE business_followups f SET reminded_at=$2 WHERE f.tenant_id=$1 AND f.remind_at<=$2 AND f.reminded_at IS NULL AND f.done_at IS NULL RETURNING f.issue_id,f.company_id,f.at)
 SELECT i.assignee_id,i.summary,c.name FROM due JOIN work_issues i ON i.id=due.issue_id AND i.tenant_id=$1 AND i.deleted_at IS NULL AND i.resolved_at IS NULL AND i.assignee_id<>''
 JOIN business_companies c ON c.id=due.company_id WHERE due.at>$2::timestamptz-interval '1 day'`, owner(ctx), m.now())
	if err != nil {
		return err
	}
	type note struct{ Account, About, Company string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[note])
	if err != nil {
		return err
	}
	for _, n := range list {
		if err := m.Tell(ctx, n.Account, Note{Type: "business.follow_up", Title: n.About, Body: "Follow up with " + n.Company, Link: "#Business%20follow-ups"}); err != nil {
			slog.WarnContext(ctx, "Business: a reminder was not sent", "error", err)
		}
	}
	return nil
}

// --- The private calendar -----------------------------------------------

// Calendar makes and reads people's private calendar addresses. They have
// one key for all of WeManageIt's calendars.
type Calendar struct {
	// Active says whether someone has a key, and Make gives the request's
	// person a new one, which ends the old one.
	Active func(ctx context.Context, account string) (bool, error)
	Make   func(ctx context.Context, r *http.Request) (string, error)
	// Owner is whose a key is, while they may still read path.
	Owner func(ctx context.Context, token, path string) (string, error)
	// Text escapes a value, and Line ends and folds a line.
	Text, Line func(string) string
}

// CalendarStatus says whether you have a private calendar address. URL is
// set only when it was just made, and never shown again; LeaveURL is that
// of your own leave, with the same key.
type CalendarStatus struct {
	Active   bool   `json:"active"`
	URL      string `json:"url"`
	LeaveURL string `json:"leaveUrl"`
}

func (m *Module) calendarStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	if m.Calendar == nil {
		return nil, &refusal{404, "Calendars are not part of this edition"}
	}
	ok, err := m.Calendar.Active(r.Context(), platform.CurrentUser(r).ID)
	return CalendarStatus{Active: ok}, err
}

func (m *Module) makeCalendar(_ http.ResponseWriter, r *http.Request) (any, error) {
	if m.Calendar == nil {
		return nil, &refusal{404, "Calendars are not part of this edition"}
	}
	token, err := m.Calendar.Make(r.Context(), r)
	return CalendarStatus{Active: true, URL: m.address(r, feedAddress(token, "follow-ups.ics")), LeaveURL: m.address(r, feedAddress(token, "leave.ics"))}, err
}

func (m *Module) icsFeed(w http.ResponseWriter, r *http.Request) {
	ctx, h := r.Context(), w.Header()
	if !m.work {
		platform.Error(w, 404, "Not found")
		return
	}
	account, ok := m.feedOwner(w, r, "/api/business/follow-ups")
	if !ok {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT f.issue_id::text,f.kind,i.summary,c.name,f.at,i.updated_at FROM business_followups f JOIN work_issues i ON i.id=f.issue_id AND i.tenant_id=f.tenant_id AND i.deleted_at IS NULL AND i.resolved_at IS NULL AND i.assignee_id=$2
 JOIN business_companies c ON c.id=f.company_id WHERE f.tenant_id=$1 AND f.done_at IS NULL ORDER BY f.at LIMIT 1000`, owner(ctx), account)
	if err != nil {
		platform.Error(w, 500, "Could not build the calendar")
		return
	}
	var b strings.Builder
	line := func(s string) { b.WriteString(m.Calendar.Line(s)) }
	for _, s := range []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//WeManageIt//Follow-Ups//EN", "X-WR-CALNAME:Follow-Ups"} {
		line(s)
	}
	const stamp = "20060102T150405Z"
	var id, kind, about, company string
	var at, updated time.Time
	_, err = pgx.ForEachRow(rows, []any{&id, &kind, &about, &company, &at, &updated}, func() error {
		length := 15 * time.Minute
		if kind == "meeting" {
			length = time.Hour
		}
		for _, s := range []string{"BEGIN:VEVENT", "UID:" + id + "@wemanageit-follow-up", "DTSTAMP:" + updated.UTC().Format(stamp), "DTSTART:" + at.UTC().Format(stamp), "DTEND:" + at.Add(length).UTC().Format(stamp),
			"SUMMARY:" + m.Calendar.Text(about+" ("+company+")"), "URL:" + m.address(r, "/#Business%20follow-ups"), "END:VEVENT"} {
			line(s)
		}
		return nil
	})
	if err != nil {
		platform.Error(w, 500, "Could not build the calendar")
		return
	}
	line("END:VCALENDAR")
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	h.Set("Content-Disposition", `inline; filename="follow-ups.ics"`)
	_, _ = w.Write([]byte(b.String()))
}
