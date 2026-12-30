package work

// SLAs (WK6) time a desk's requests: time to first response (an agent's
// public comment) and time to resolution. A goal applies to the requests
// its match names (request types and priorities; empty is all), counts
// business time on a calendar (working hours, holidays and a time zone)
// or wall-clock time without one, and pauses while the request is in one
// of its pause statuses. A timer warns at its threshold and breaches at
// its target: the assignee (or lead) hears of it, and work.issue.sla_breached
// starts escalation Flows.

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// SLACalendar is when SLA time counts.
type SLACalendar struct {
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	TimeZone string      `json:"timeZone"`
	Hours    []WorkHours `json:"hours"`
	// Holidays are dates (YYYY-MM-DD) that do not count.
	Holidays []string `json:"holidays"`
}

// WorkHours is one working window on a weekday (0 is Sunday), in the
// calendar's time zone (HH:MM, end after start).
type WorkHours struct {
	Day   int    `json:"day"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// SLAMatch says which requests a goal applies to; empty lists match all.
type SLAMatch struct {
	RequestTypeIDs []string `json:"requestTypeIds"`
	Priorities     []string `json:"priorities"`
}

// SLA is a goal of a desk.
type SLA struct {
	ID             string   `json:"id"`
	ProjectID      string   `json:"projectId"`
	Name           string   `json:"name"`
	Metric         string   `json:"metric"`
	Match          SLAMatch `json:"match"`
	TargetMinutes  int      `json:"targetMinutes"`
	WarnPercent    int      `json:"warnPercent"`
	CalendarID     string   `json:"calendarId"`
	PauseStatusIDs []string `json:"pauseStatusIds"`
	Position       int      `json:"position"`
}

// SLAState is where a request stands against a goal.
type SLAState struct {
	SLAID         string `json:"slaId"`
	Name          string `json:"name"`
	Metric        string `json:"metric"`
	TargetMinutes int    `json:"targetMinutes"`
	// ElapsedMinutes and RemainingMinutes count the goal's time (business
	// time with a calendar); remaining is negative once breached.
	ElapsedMinutes   int `json:"elapsedMinutes"`
	RemainingMinutes int `json:"remainingMinutes"`
	// State is running, paused, met or breached.
	State      string     `json:"state"`
	BreachedAt *time.Time `json:"breachedAt"`
}

// SLAReport sums a desk's goals over a period, with satisfaction.
type SLAReport struct {
	Days  int             `json:"days"`
	Goals []SLAReportGoal `json:"goals"`
	CSAT  CSATSummary     `json:"csat"`
}

// SLAReportGoal is one goal's results for requests raised in the period.
type SLAReportGoal struct {
	SLAID      string `json:"slaId"`
	Name       string `json:"name"`
	Metric     string `json:"metric"`
	Total      int    `json:"total"`
	Met        int    `json:"met"`
	Breached   int    `json:"breached"`
	Open       int    `json:"open"`
	MetPercent int    `json:"metPercent"`
}

// CSATSummary is the satisfaction ratings of a period.
type CSATSummary struct {
	Count   int     `json:"count"`
	Average float64 `json:"average"`
}

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func minutesOf(s string) int {
	h, _ := strconv.Atoi(s[:2])
	m, _ := strconv.Atoi(s[3:])
	return h*60 + m
}

// calendar is an SLACalendar ready to count with.
type calendar struct {
	loc      *time.Location
	hours    map[time.Weekday][][2]int
	holidays map[string]bool
}

func (c SLACalendar) compile() *calendar {
	loc, err := time.LoadLocation(c.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	out := &calendar{loc: loc, hours: map[time.Weekday][][2]int{}, holidays: map[string]bool{}}
	for _, h := range c.Hours {
		if hhmm.MatchString(h.Start) && hhmm.MatchString(h.End) && h.Day >= 0 && h.Day <= 6 {
			out.hours[time.Weekday(h.Day)] = append(out.hours[time.Weekday(h.Day)], [2]int{minutesOf(h.Start), minutesOf(h.End)})
		}
	}
	for _, d := range c.Holidays {
		out.holidays[d] = true
	}
	return out
}

// seconds counts the time between from and to that the calendar counts:
// all of it without a calendar. Days are walked in the calendar's zone, so
// daylight saving changes keep working hours at their local times.
func (c *calendar) seconds(from, to time.Time) int64 {
	if !to.After(from) {
		return 0
	}
	if c == nil {
		return int64(to.Sub(from) / time.Second)
	}
	var total time.Duration
	f := from.In(c.loc)
	y, mo, d := f.Date()
	for i := 0; i < 1500; i++ {
		day := time.Date(y, mo, d+i, 0, 0, 0, 0, c.loc)
		if !day.Before(to) {
			break
		}
		if c.holidays[day.Format("2006-01-02")] {
			continue
		}
		for _, w := range c.hours[day.Weekday()] {
			s := time.Date(y, mo, d+i, w[0]/60, w[0]%60, 0, 0, c.loc)
			e := time.Date(y, mo, d+i, w[1]/60, w[1]%60, 0, 0, c.loc)
			if s.Before(from) {
				s = from
			}
			if e.After(to) {
				e = to
			}
			if e.After(s) {
				total += e.Sub(s)
			}
		}
	}
	return int64(total / time.Second)
}

func (m *Module) calendarOf(ctx context.Context, id string) *calendar {
	if id == "" {
		return nil
	}
	c, err := scanCalendar(m.DB.QueryRow(ctx, `SELECT `+calendarColumns+` FROM work_sla_calendars WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id))
	if err != nil {
		return nil
	}
	return c.compile()
}

const calendarColumns = `id::text,name,time_zone,hours,COALESCE((SELECT array_agg(to_char(h,'YYYY-MM-DD') ORDER BY h) FROM unnest(holidays) h),'{}')`

func scanCalendar(row pgx.Row) (SLACalendar, error) {
	var c SLACalendar
	var raw []byte
	err := row.Scan(&c.ID, &c.Name, &c.TimeZone, &raw, &c.Holidays)
	_ = json.Unmarshal(raw, &c.Hours)
	if c.Hours == nil {
		c.Hours = []WorkHours{}
	}
	return c, err
}

func (m *Module) listCalendars(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	if v.Limited || v.UserID == "" {
		platform.Error(w, 403, "Calendars are for staff")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+calendarColumns+` FROM work_sla_calendars WHERE tenant_id=$1 ORDER BY name LIMIT 200`, tenantOf(ctx))
	if err != nil {
		fail(w, err, "Calendars")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SLACalendar, error) { return scanCalendar(row) })
	if err != nil {
		fail(w, err, "Calendars")
		return
	}
	platform.JSON(w, 200, list)
}

func checkCalendar(in SLACalendar) (SLACalendar, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name the calendar")
	}
	if in.TimeZone == "" {
		in.TimeZone = "UTC"
	}
	if _, err := time.LoadLocation(in.TimeZone); err != nil || len(in.TimeZone) > 64 {
		return in, refuse(400, "Choose a time zone such as America/Toronto")
	}
	if len(in.Hours) > 50 || len(in.Holidays) > 400 {
		return in, refuse(400, "At most 50 working windows and 400 holidays")
	}
	for _, h := range in.Hours {
		if h.Day < 0 || h.Day > 6 || !hhmm.MatchString(h.Start) || !hhmm.MatchString(h.End) || minutesOf(h.End) <= minutesOf(h.Start) {
			return in, refuse(400, "Working hours are a weekday and HH:MM times, the end after the start")
		}
	}
	for _, d := range in.Holidays {
		if _, ok := parseDay(d); !ok {
			return in, refuse(400, "Holidays are dates such as 2026-12-25")
		}
	}
	if in.Hours == nil {
		in.Hours = []WorkHours{}
	}
	if in.Holidays == nil {
		in.Holidays = []string{}
	}
	return in, nil
}

func (m *Module) saveCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !m.viewer(r).Admin {
		platform.Error(w, 403, "Only instance administrators change SLA calendars")
		return
	}
	var in SLACalendar
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := checkCalendar(in)
	if err != nil {
		fail(w, err, "Calendar")
		return
	}
	hours, _ := json.Marshal(in.Hours)
	id, code := r.PathValue("id"), 200
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			id, code = platform.ID(), 201
			_, err := tx.Exec(ctx, `INSERT INTO work_sla_calendars(tenant_id,id,name,time_zone,hours,holidays) VALUES($1,$2,$3,$4,$5,$6::date[])`, t, id, in.Name, in.TimeZone, hours, in.Holidays)
			if err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_sla_calendars SET name=$3,time_zone=$4,hours=$5,holidays=$6::date[],updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, t, id, in.Name, in.TimeZone, hours, in.Holidays)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(404, "Calendar not found")
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.sla_calendar.save", in.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Calendar")
		return
	}
	in.ID = id
	platform.JSON(w, code, in)
}

const slaColumns = `id::text,project_id::text,name,metric,match,target_minutes,warn_percent,COALESCE(calendar_id::text,''),
 COALESCE((SELECT array_agg(x::text) FROM unnest(pause_status_ids) x),'{}'),position`

func scanSLA(row pgx.Row) (SLA, error) {
	var s SLA
	var raw []byte
	err := row.Scan(&s.ID, &s.ProjectID, &s.Name, &s.Metric, &raw, &s.TargetMinutes, &s.WarnPercent, &s.CalendarID, &s.PauseStatusIDs, &s.Position)
	_ = json.Unmarshal(raw, &s.Match)
	if s.Match.RequestTypeIDs == nil {
		s.Match.RequestTypeIDs = []string{}
	}
	if s.Match.Priorities == nil {
		s.Match.Priorities = []string{}
	}
	return s, err
}

func (m *Module) slasOf(ctx context.Context, projectID string) ([]SLA, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+slaColumns+` FROM work_slas WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY position,name LIMIT 50`, tenantOf(ctx), projectID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SLA, error) { return scanSLA(row) })
}

func (m *Module) listSLAs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, _, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	list, err := m.slasOf(ctx, p.ID)
	if err != nil {
		fail(w, err, "SLAs")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveSLA(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change SLAs")
		return
	}
	var in SLA
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Name, err = line(in.Name, 80, "Name"); err != nil || in.Name == "" {
		platform.Error(w, 400, "Name the SLA (at most 80 characters)")
		return
	}
	if in.Metric != "first_response" && in.Metric != "resolution" {
		platform.Error(w, 400, "metric is first_response or resolution")
		return
	}
	if in.TargetMinutes < 1 || in.TargetMinutes > 525600 {
		platform.Error(w, 400, "The target is 1 minute to a year")
		return
	}
	if in.WarnPercent == 0 {
		in.WarnPercent = 75
	}
	if in.WarnPercent < 1 || in.WarnPercent > 99 {
		platform.Error(w, 400, "Warn between 1 and 99 percent of the target")
		return
	}
	t := tenantOf(ctx)
	if in.CalendarID != "" {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_sla_calendars WHERE tenant_id=$1 AND id::text=$2)`, t, in.CalendarID).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Calendar not found")
			return
		}
	}
	types, _ := m.requestTypes(ctx, p.ID, true)
	for _, id := range in.Match.RequestTypeIDs {
		if !slices.ContainsFunc(types, func(x RequestType) bool { return x.ID == id }) {
			platform.Error(w, 400, "A request type is not this desk's")
			return
		}
	}
	known, err := m.choices(ctx)
	if err != nil {
		fail(w, err, "SLA")
		return
	}
	for _, pr := range in.Match.Priorities {
		if !slices.Contains(idsOf(known.Priorities, true), pr) {
			platform.Error(w, 400, "A priority is not known")
			return
		}
	}
	for _, id := range in.PauseStatusIDs {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_statuses WHERE tenant_id=$1 AND id::text=$2)`, t, id).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "A pause status was not found")
			return
		}
	}
	if in.Match.RequestTypeIDs == nil {
		in.Match.RequestTypeIDs = []string{}
	}
	if in.Match.Priorities == nil {
		in.Match.Priorities = []string{}
	}
	if in.PauseStatusIDs == nil {
		in.PauseStatusIDs = []string{}
	}
	match, _ := json.Marshal(in.Match)
	var cal *string
	if in.CalendarID != "" {
		cal = &in.CalendarID
	}
	id, code := r.PathValue("id"), 200
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if id == "" {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_slas WHERE tenant_id=$1 AND project_id::text=$2`, t, p.ID).Scan(&n); err != nil {
				return err
			}
			if n >= 50 {
				return refuse(409, "A desk holds at most 50 SLAs")
			}
			id, code = platform.ID(), 201
			if _, err := tx.Exec(ctx, `INSERT INTO work_slas(tenant_id,id,project_id,name,metric,match,target_minutes,warn_percent,calendar_id,pause_status_ids,position)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::uuid[],$11)`, t, id, p.ID, in.Name, in.Metric, match, in.TargetMinutes, in.WarnPercent, cal, in.PauseStatusIDs, in.Position); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE work_slas SET name=$4,metric=$5,match=$6,target_minutes=$7,warn_percent=$8,calendar_id=$9,pause_status_ids=$10::uuid[],position=$11
 WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, t, id, p.ID, in.Name, in.Metric, match, in.TargetMinutes, in.WarnPercent, cal, in.PauseStatusIDs, in.Position)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(404, "SLA not found")
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.sla.save", p.Key+"/"+in.Name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "SLA")
		return
	}
	in.ID, in.ProjectID = id, p.ID
	// Open requests the goal now applies to start counting from now.
	m.syncOpenRequests(ctx, p.ID)
	platform.JSON(w, code, in)
}

// deleteSLA removes a goal and its timers (derived data).
func (m *Module) deleteSLA(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, can, err := m.project(ctx, m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators change SLAs")
		return
	}
	t, id := tenantOf(ctx), r.PathValue("id")
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if tx.QueryRow(ctx, `SELECT name FROM work_slas WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3`, t, id, p.ID).Scan(&name) != nil {
			return refuse(404, "SLA not found")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_sla_timers WHERE tenant_id=$1 AND sla_id::text=$2`, t, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_slas WHERE tenant_id=$1 AND id::text=$2`, t, id); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.sla.delete", p.Key+"/"+name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "SLA")
		return
	}
	w.WriteHeader(204)
}

// slaIssue is what the timers read from an issue.
type slaIssue struct {
	projectID, requestType, priority, statusID string
	created                                    time.Time
	firstResponse, resolved                    *time.Time
}

func (s SLA) matches(x slaIssue) bool {
	return x.requestType != "" &&
		(len(s.Match.RequestTypeIDs) == 0 || slices.Contains(s.Match.RequestTypeIDs, x.requestType)) &&
		(len(s.Match.Priorities) == 0 || slices.Contains(s.Match.Priorities, x.priority))
}

// slaSync brings a request's timers up to date after a change: starts the
// goals that apply, pauses and resumes them with the status, and stops them
// at the first response or resolution (a reopened request runs again). A
// goal that starts to apply (a new SLA, or a change of priority or request
// type) starts counting now, never from when the request was raised, and
// a goal whose moment already passed is not started at all, so no breach
// is ever backdated. Each timer keeps when it is next due (its warning or
// breach), which the sweep reads.
func (m *Module) slaSync(ctx context.Context, issueID string) {
	var x slaIssue
	var rt *string
	t := tenantOf(ctx)
	if m.DB.QueryRow(ctx, `SELECT project_id::text,request_type_id::text,priority,status_id::text,created_at,first_response_at,resolved_at FROM work_issues
 WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, t, issueID).Scan(&x.projectID, &rt, &x.priority, &x.statusID, &x.created, &x.firstResponse, &x.resolved) != nil || rt == nil {
		return
	}
	x.requestType = *rt
	slas, err := m.slasOf(ctx, x.projectID)
	if err != nil {
		return
	}
	now := m.now()
	for _, s := range slas {
		if !s.matches(x) {
			continue
		}
		stopAt := x.firstResponse
		if s.Metric == "resolution" {
			stopAt = x.resolved
		}
		var running, stopped, breached, warned *time.Time
		var elapsed int64
		err := m.DB.QueryRow(ctx, `SELECT running_since,elapsed_seconds,stopped_at,breached_at,warned_at FROM work_sla_timers WHERE tenant_id=$1 AND issue_id::text=$2 AND sla_id::text=$3`,
			t, issueID, s.ID).Scan(&running, &elapsed, &stopped, &breached, &warned)
		if err != nil {
			if stopAt != nil {
				// The moment this goal measures has passed: nothing to time.
				continue
			}
			if _, err := m.DB.Exec(ctx, `INSERT INTO work_sla_timers(tenant_id,issue_id,sla_id,started_at,running_since) VALUES($1,$2,$3,$4,$4) ON CONFLICT DO NOTHING`, t, issueID, s.ID, now); err != nil {
				continue
			}
			if m.DB.QueryRow(ctx, `SELECT running_since,elapsed_seconds,stopped_at,breached_at,warned_at FROM work_sla_timers WHERE tenant_id=$1 AND issue_id::text=$2 AND sla_id::text=$3`,
				t, issueID, s.ID).Scan(&running, &elapsed, &stopped, &breached, &warned) != nil {
				continue
			}
		}
		cal := m.calendarOf(ctx, s.CalendarID)
		if stopped != nil {
			if stopAt != nil || s.Metric != "resolution" {
				continue
			}
			// Reopened: the resolution clock runs again from now.
			_, _ = m.DB.Exec(ctx, `UPDATE work_sla_timers SET stopped_at=NULL,running_since=$4,due_at=$5 WHERE tenant_id=$1 AND issue_id::text=$2 AND sla_id::text=$3`,
				t, issueID, s.ID, now, dueAt(cal, &now, elapsed, s.TargetMinutes, s.WarnPercent, warned != nil, breached != nil))
			continue
		}
		until := now
		if stopAt != nil && stopAt.Before(now) {
			until = *stopAt
		}
		if running != nil {
			elapsed += cal.seconds(*running, until)
		}
		var nextRunning, stop *time.Time
		switch {
		case stopAt != nil:
			stop = &until
		case slices.Contains(s.PauseStatusIDs, x.statusID):
		default:
			nextRunning = &now
		}
		if stop != nil && breached == nil && elapsed >= int64(s.TargetMinutes)*60 {
			breached = stop
		}
		var due *time.Time
		if stop == nil {
			due = dueAt(cal, nextRunning, elapsed, s.TargetMinutes, s.WarnPercent, warned != nil, breached != nil)
		}
		_, _ = m.DB.Exec(ctx, `UPDATE work_sla_timers SET running_since=$4,elapsed_seconds=$5,stopped_at=$6,breached_at=$7,due_at=$8 WHERE tenant_id=$1 AND issue_id::text=$2 AND sla_id::text=$3`,
			t, issueID, s.ID, nextRunning, elapsed, stop, breached, due)
	}
}

// dueAt is when a running timer next needs the sweep: its warning, or its
// breach once warned. A paused or breached timer is never due.
func dueAt(cal *calendar, running *time.Time, elapsed int64, targetMinutes, warnPercent int, warned, breached bool) *time.Time {
	if running == nil || breached {
		return nil
	}
	target := int64(targetMinutes) * 60
	next := target
	if !warned && warnPercent > 0 && warnPercent < 100 {
		next = target * int64(warnPercent) / 100
	}
	left := next - elapsed
	if left < 0 {
		left = 0
	}
	at := cal.after(*running, left)
	return &at
}

// after is the moment the calendar has counted secs from from: from plus
// secs without a calendar.
func (c *calendar) after(from time.Time, secs int64) time.Time {
	if secs <= 0 {
		return from
	}
	if c == nil {
		return from.Add(time.Duration(secs) * time.Second)
	}
	left := time.Duration(secs) * time.Second
	f := from.In(c.loc)
	y, mo, d := f.Date()
	for i := 0; i < 1500; i++ {
		day := time.Date(y, mo, d+i, 0, 0, 0, 0, c.loc)
		if c.holidays[day.Format("2006-01-02")] {
			continue
		}
		for _, w := range c.hours[day.Weekday()] {
			s := time.Date(y, mo, d+i, w[0]/60, w[0]%60, 0, 0, c.loc)
			e := time.Date(y, mo, d+i, w[1]/60, w[1]%60, 0, 0, c.loc)
			if s.Before(from) {
				s = from
			}
			if !e.After(s) {
				continue
			}
			if span := e.Sub(s); span >= left {
				return s.Add(left)
			} else {
				left -= span
			}
		}
	}
	// A calendar with no working time never reaches the goal.
	return from.AddDate(10, 0, 0)
}

// Sweep limits: timers handled each sweep, and at most per tenant, so one
// busy tenant never holds back the others.
const (
	slaSweepBatch     = 1000
	slaSweepPerTenant = 200
)

// syncOpenRequests brings the timers of a project's open requests up to
// date after its goals changed, a bounded number at a time.
func (m *Module) syncOpenRequests(ctx context.Context, projectID string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_issues WHERE tenant_id=$1 AND project_id::text=$2 AND request_type_id IS NOT NULL AND resolved_at IS NULL AND deleted_at IS NULL
 ORDER BY created_at DESC LIMIT 5000`, tenantOf(ctx), projectID)
	if err != nil {
		return
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ids {
		m.slaSync(ctx, id)
	}
}

// SweepSLA warns and breaches the timers that are due, oldest first and
// fairly across tenants: the assignee (or the lead) hears of it, and a
// breach emits work.issue.sla_breached. Calendars are read once a sweep.
func (m *Module) SweepSLA(ctx context.Context) {
	now := m.now()
	rows, err := m.DB.Query(ctx, `SELECT tenant_id,id,issue_id,running_since,elapsed_seconds,warned,name,target_minutes,warn_percent,cal,project_id FROM (
 SELECT x.tenant_id,x.id,x.issue_id::text AS issue_id,x.running_since,x.elapsed_seconds,x.warned_at IS NOT NULL AS warned,s.name,s.target_minutes,s.warn_percent,
  COALESCE(s.calendar_id::text,'') AS cal,i.project_id::text AS project_id,x.due_at,
  row_number() OVER (PARTITION BY x.tenant_id ORDER BY x.due_at,x.id) AS n
 FROM work_sla_timers x JOIN work_slas s ON s.id=x.sla_id AND s.tenant_id=x.tenant_id JOIN work_issues i ON i.id=x.issue_id AND i.tenant_id=x.tenant_id
 WHERE x.due_at<=$1 AND x.stopped_at IS NULL AND x.breached_at IS NULL AND x.running_since IS NOT NULL AND i.deleted_at IS NULL) d
 WHERE n<=$2 ORDER BY due_at,id LIMIT $3`, now, slaSweepPerTenant, slaSweepBatch)
	if err != nil {
		return
	}
	type due struct {
		t                     int64
		id                    int64
		issue, name, cal, pid string
		running               time.Time
		elapsed               int64
		warned                bool
		target, warn          int
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.t, &d.id, &d.issue, &d.running, &d.elapsed, &d.warned, &d.name, &d.target, &d.warn, &d.cal, &d.pid) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	cals := map[string]*calendar{}
	for _, d := range list {
		c := tenant.With(ctx, tenant.ID(d.t))
		ck := strconv.FormatInt(d.t, 10) + "/" + d.cal
		cal, ok := cals[ck]
		if !ok {
			cal = m.calendarOf(c, d.cal)
			cals[ck] = cal
		}
		spent := d.elapsed + cal.seconds(d.running, now)
		target := int64(d.target) * 60
		running := d.running
		switch {
		case spent >= target:
			tag, err := m.DB.Exec(c, `UPDATE work_sla_timers SET breached_at=$3,due_at=NULL WHERE tenant_id=$1 AND id=$2 AND breached_at IS NULL`, d.t, d.id, now)
			if err == nil && tag.RowsAffected() == 1 {
				m.slaNotice(c, d.pid, d.issue, "SLA Breached", d.name)
				m.emitIssue(c, d.issue, "sla_breached", "")
				if desk := m.deskOf(c, m.DB, d.pid); desk.PageOnBreach {
					var key string
					if m.DB.QueryRow(c, `SELECT key FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, d.t, d.issue).Scan(&key) == nil {
						m.pageDesk(c, d.pid, desk, key, "SLA breached on "+key+": "+d.name)
					}
				}
			}
		case !d.warned && spent*100 >= target*int64(d.warn):
			next := dueAt(cal, &running, d.elapsed, d.target, d.warn, true, false)
			tag, err := m.DB.Exec(c, `UPDATE work_sla_timers SET warned_at=$3,due_at=$4 WHERE tenant_id=$1 AND id=$2 AND warned_at IS NULL`, d.t, d.id, now, next)
			if err == nil && tag.RowsAffected() == 1 {
				m.slaNotice(c, d.pid, d.issue, "SLA at Risk", d.name)
			}
		default:
			// Not due yet after all (a timer from before due_at existed):
			// keep it for its real moment.
			next := dueAt(cal, &running, d.elapsed, d.target, d.warn, d.warned, false)
			_, _ = m.DB.Exec(c, `UPDATE work_sla_timers SET due_at=$3 WHERE tenant_id=$1 AND id=$2`, d.t, d.id, next)
		}
	}
}
func (m *Module) slaNotice(ctx context.Context, projectID, issueID, what, name string) {
	var key, summary, assignee, lead string
	if m.DB.QueryRow(ctx, `SELECT i.key,i.summary,i.assignee_id,p.lead_id FROM work_issues i JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$2`,
		tenantOf(ctx), issueID).Scan(&key, &summary, &assignee, &lead) != nil {
		return
	}
	var notices []Notice
	for _, id := range []string{assignee, lead} {
		if id != "" {
			notices = append(notices, Notice{UserID: id, Kind: "notified", Title: Cut(what+": "+key+" ("+name+")", 200), Body: Cut(summary, 500), Link: "#work/" + key})
		}
	}
	m.send(ctx, projectRow{Project: Project{ID: projectID}}, notices)
}

// slaStates reads the goals' states of some issues of a project.
func (m *Module) slaStates(ctx context.Context, issueIDs []string) (map[string][]SLAState, error) {
	out := map[string][]SLAState{}
	if len(issueIDs) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT x.issue_id::text,s.id::text,s.name,s.metric,s.target_minutes,COALESCE(s.calendar_id::text,''),x.running_since,x.elapsed_seconds,x.stopped_at,x.breached_at
 FROM work_sla_timers x JOIN work_slas s ON s.id=x.sla_id AND s.tenant_id=x.tenant_id WHERE x.tenant_id=$1 AND x.issue_id::text=ANY($2) ORDER BY s.position,s.name`, tenantOf(ctx), issueIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := m.now()
	cals := map[string]*calendar{}
	for rows.Next() {
		var issue, cal string
		var st SLAState
		var running, stopped *time.Time
		var elapsed int64
		if err := rows.Scan(&issue, &st.SLAID, &st.Name, &st.Metric, &st.TargetMinutes, &cal, &running, &elapsed, &stopped, &st.BreachedAt); err != nil {
			return nil, err
		}
		if _, ok := cals[cal]; !ok {
			cals[cal] = m.calendarOf(ctx, cal)
		}
		if running != nil && stopped == nil {
			elapsed += cals[cal].seconds(*running, now)
		}
		st.ElapsedMinutes = int(elapsed / 60)
		st.RemainingMinutes = st.TargetMinutes - st.ElapsedMinutes
		switch {
		case st.BreachedAt != nil || (stopped == nil && st.RemainingMinutes <= 0):
			st.State = "breached"
		case stopped != nil:
			st.State = "met"
		case running == nil:
			st.State = "paused"
		default:
			st.State = "running"
		}
		out[issue] = append(out[issue], st)
	}
	return out, rows.Err()
}

func (m *Module) issueSLA(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	x, _, _, err := m.issue(ctx, m.viewer(r), r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	states, err := m.slaStates(ctx, []string{x.id})
	if err != nil {
		fail(w, err, "SLA")
		return
	}
	list := states[x.id]
	if list == nil {
		list = []SLAState{}
	}
	platform.JSON(w, 200, list)
}

// projectSLAStates answers the goals of up to 200 of a project's issues,
// by key, for queue columns.
func (m *Module) projectSLAStates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	var keys []string
	for _, k := range strings.Split(r.URL.Query().Get("issues"), ",") {
		if k = strings.TrimSpace(k); k != "" && len(keys) < 200 {
			keys = append(keys, k)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.key FROM work_issues i WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND i.key=ANY($3) AND i.deleted_at IS NULL AND `+v.sees("i"), tenantOf(ctx), p.ID, keys)
	if err != nil {
		fail(w, err, "SLA")
		return
	}
	byID := map[string]string{}
	var ids []string
	for rows.Next() {
		var id, key string
		if rows.Scan(&id, &key) == nil {
			byID[id] = key
			ids = append(ids, id)
		}
	}
	rows.Close()
	states, err := m.slaStates(ctx, ids)
	if err != nil {
		fail(w, err, "SLA")
		return
	}
	out := map[string][]SLAState{}
	for id, list := range states {
		out[byID[id]] = list
	}
	platform.JSON(w, 200, out)
}

// slaReport sums a desk's goals for requests raised in the last days.
func (m *Module) slaReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 1 || days > 366 {
		days = 30
	}
	slas, err := m.slasOf(ctx, p.ID)
	if err != nil {
		fail(w, err, "SLA report")
		return
	}
	since := m.now().AddDate(0, 0, -days)
	out := SLAReport{Days: days, Goals: []SLAReportGoal{}}
	t := tenantOf(ctx)
	for _, s := range slas {
		g := SLAReportGoal{SLAID: s.ID, Name: s.Name, Metric: s.Metric}
		_ = m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE x.stopped_at IS NOT NULL AND x.breached_at IS NULL),count(*) FILTER (WHERE x.breached_at IS NOT NULL),
 count(*) FILTER (WHERE x.stopped_at IS NULL AND x.breached_at IS NULL)
 FROM work_sla_timers x JOIN work_issues i ON i.id=x.issue_id AND i.tenant_id=x.tenant_id WHERE x.tenant_id=$1 AND x.sla_id::text=$2 AND i.created_at>=$3 AND i.deleted_at IS NULL AND `+v.sees("i"),
			t, s.ID, since).Scan(&g.Total, &g.Met, &g.Breached, &g.Open)
		if done := g.Met + g.Breached; done > 0 {
			g.MetPercent = g.Met * 100 / done
		}
		out.Goals = append(out.Goals, g)
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*),COALESCE(avg(c.rating),0)::float8 FROM work_csat c JOIN work_issues i ON i.id=c.issue_id AND i.tenant_id=c.tenant_id
 WHERE c.tenant_id=$1 AND i.project_id::text=$2 AND c.created_at>=$3 AND `+v.sees("i"), t, p.ID, since).Scan(&out.CSAT.Count, &out.CSAT.Average)
	platform.JSON(w, 200, out)
}
