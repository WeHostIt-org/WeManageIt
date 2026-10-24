package uptime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/robfig/cron/v3"

	"wemanageit/internal/platform"
)

// Window is a maintenance window: Uptime Kuma's strategies, evaluated in
// the window's time zone.
type Window struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// Strategy is manual (on while active), single (from starts to ends),
	// recurring-interval (every IntervalDays from starts), recurring-weekday,
	// recurring-day-of-month, or cron (Cron, lasting DurationMinutes).
	Strategy string `json:"strategy"`
	Active   bool   `json:"active"`
	Timezone string `json:"timezone"`
	// Starts and Ends bound the window (single) or the dates a recurring
	// window applies (either may be null).
	Starts *time.Time `json:"starts"`
	Ends   *time.Time `json:"ends"`
	// StartTime and EndTime are HH:MM in the time zone for recurring
	// windows; an end before the start crosses midnight.
	StartTime       string    `json:"startTime"`
	EndTime         string    `json:"endTime"`
	Weekdays        []int     `json:"weekdays"`
	DaysOfMonth     []int     `json:"daysOfMonth"`
	IntervalDays    int       `json:"intervalDays"`
	Cron            string    `json:"cron"`
	DurationMinutes int       `json:"durationMinutes"`
	MonitorIDs      []string  `json:"monitorIds"`
	// Targets are what else the window covers for incidents: servers,
	// stacks, services (inventory assets) and incident rules. Incidents
	// about them still open, but nobody is paged while SuppressPaging (the
	// default); PageAfter pages for those still open when the window ends.
	Targets        []WindowTarget `json:"targets"`
	SuppressPaging *bool          `json:"suppressPaging"`
	PageAfter      *bool          `json:"pageAfter"`
	Version        int            `json:"version"`
	UpdatedAt      time.Time      `json:"updatedAt"`
}

// WindowTarget is one thing a window covers besides monitors.
type WindowTarget struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// schemaIncidentTargets lets windows cover servers, stacks, services and
// incident rules, and silence paging (the incidents module).
const schemaIncidentTargets = `ALTER TABLE uptime_maintenance ADD COLUMN targets jsonb NOT NULL DEFAULT '[]',
 ADD COLUMN suppress_paging boolean NOT NULL DEFAULT true, ADD COLUMN page_after boolean NOT NULL DEFAULT true;`

// ActiveWindows lists the windows on at t, for incidents.
func (m *Module) ActiveWindows(ctx context.Context, t time.Time) ([]Window, error) {
	all, err := m.windows(ctx)
	out := []Window{}
	for _, w := range all {
		if w.On(t) {
			out = append(out, w)
		}
	}
	return out, err
}

// WindowStatus is a window that is on now or comes up soon.
type WindowStatus struct {
	Window
	On   bool       `json:"on"`
	From *time.Time `json:"from"`
	To   *time.Time `json:"to"`
}

var clock = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// span is the occurrence of w that contains t, or the next one after t.
// ok is false when there is none within a year.
func (w Window) span(t time.Time) (from, to time.Time, ok bool) {
	loc, err := time.LoadLocation(w.Timezone)
	if err != nil {
		loc = time.UTC
	}
	switch w.Strategy {
	case "manual":
		if w.Active {
			return t, t.Add(100 * 365 * 24 * time.Hour), true
		}
		return
	case "single":
		if w.Starts == nil || w.Ends == nil || !w.Ends.After(t) {
			return
		}
		return *w.Starts, *w.Ends, true
	case "cron":
		sched, err := cronParser.Parse(w.Cron)
		if err != nil || w.DurationMinutes <= 0 {
			return
		}
		d := time.Duration(w.DurationMinutes) * time.Minute
		local := t.In(loc)
		if n := sched.Next(local.Add(-d)); !n.After(local) {
			return w.bound(n, n.Add(d), t)
		}
		n := sched.Next(local)
		if n.IsZero() {
			return
		}
		return w.bound(n, n.Add(d), t)
	}
	start, err1 := time.Parse("15:04", w.StartTime)
	end, err2 := time.Parse("15:04", w.EndTime)
	if err1 != nil || err2 != nil {
		return
	}
	length := end.Sub(start)
	if length <= 0 {
		length += 24 * time.Hour
	}
	local := t.In(loc)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1)
	for i := 0; i < 400; i++ {
		d := day.AddDate(0, 0, i)
		if w.matches(d, loc) {
			s := time.Date(d.Year(), d.Month(), d.Day(), start.Hour(), start.Minute(), 0, 0, loc)
			e := s.Add(length)
			if e.After(t) {
				if from, to, ok = w.bound(s, e, t); ok {
					return
				}
			}
		}
	}
	return
}

// bound keeps an occurrence inside the window's date range.
func (w Window) bound(from, to, t time.Time) (time.Time, time.Time, bool) {
	if w.Ends != nil && !from.Before(*w.Ends) {
		return from, to, false
	}
	if w.Starts != nil && to.Before(*w.Starts) {
		return from, to, false
	}
	return from, to, to.After(t)
}

func (w Window) matches(d time.Time, loc *time.Location) bool {
	switch w.Strategy {
	case "recurring-weekday":
		return slices.Contains(w.Weekdays, int(d.Weekday()))
	case "recurring-day-of-month":
		last := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, loc).Day()
		return slices.Contains(w.DaysOfMonth, d.Day()) || (slices.Contains(w.DaysOfMonth, -1) && d.Day() == last)
	case "recurring-interval":
		if w.Starts == nil || w.IntervalDays <= 0 {
			return false
		}
		s := w.Starts.In(loc)
		first := time.Date(s.Year(), s.Month(), s.Day(), 0, 0, 0, 0, loc)
		days := int(d.Sub(first).Hours()/24 + 0.5)
		return days >= 0 && days%w.IntervalDays == 0
	}
	return false
}

// On reports whether the window covers t.
func (w Window) On(t time.Time) bool {
	if w.Strategy != "manual" && !w.Active {
		return false
	}
	from, to, ok := w.span(t)
	return ok && !from.After(t) && to.After(t)
}

func (w *Window) validate() error {
	w.Title = strings.TrimSpace(w.Title)
	if w.Title == "" || utf8.RuneCountInString(w.Title) > 150 {
		return errors.New("Give the window a title of up to 150 characters")
	}
	if utf8.RuneCountInString(w.Description) > 2000 {
		return errors.New("Keep the description under 2000 characters")
	}
	if w.Timezone == "" {
		w.Timezone = "UTC"
	}
	if _, err := time.LoadLocation(w.Timezone); err != nil {
		return errors.New("Unknown time zone")
	}
	if w.Weekdays == nil {
		w.Weekdays = []int{}
	}
	if w.DaysOfMonth == nil {
		w.DaysOfMonth = []int{}
	}
	if w.MonitorIDs == nil {
		w.MonitorIDs = []string{}
	}
	for _, id := range w.MonitorIDs {
		if !uuidPattern.MatchString(id) {
			return errors.New("Monitors are named by their IDs")
		}
	}
	recurring := func() error {
		if !clock.MatchString(w.StartTime) || !clock.MatchString(w.EndTime) {
			return errors.New("Give start and end times as HH:MM")
		}
		if w.StartTime == w.EndTime {
			return errors.New("The window must last longer than zero minutes")
		}
		if w.Starts != nil && w.Ends != nil && !w.Ends.After(*w.Starts) {
			return errors.New("The date range must end after it starts")
		}
		return nil
	}
	switch w.Strategy {
	case "manual":
	case "single":
		if w.Starts == nil || w.Ends == nil || !w.Ends.After(*w.Starts) {
			return errors.New("A single window needs a start and a later end")
		}
	case "recurring-interval":
		if w.IntervalDays < 1 || w.IntervalDays > 3650 || w.Starts == nil {
			return errors.New("Repeat every 1 to 3650 days from a start date")
		}
		return recurring()
	case "recurring-weekday":
		if len(w.Weekdays) == 0 {
			return errors.New("Choose at least one weekday")
		}
		for _, d := range w.Weekdays {
			if d < 0 || d > 6 {
				return errors.New("Weekdays are 0 (Sunday) to 6")
			}
		}
		return recurring()
	case "recurring-day-of-month":
		if len(w.DaysOfMonth) == 0 {
			return errors.New("Choose at least one day of the month")
		}
		for _, d := range w.DaysOfMonth {
			if d != -1 && (d < 1 || d > 31) {
				return errors.New("Days of the month are 1 to 31, or -1 for the last day")
			}
		}
		return recurring()
	case "cron":
		if _, err := cronParser.Parse(w.Cron); err != nil {
			return fmt.Errorf("Invalid cron expression: %v", err)
		}
		if w.DurationMinutes < 1 || w.DurationMinutes > 30*24*60 {
			return errors.New("A cron window lasts 1 minute to 30 days")
		}
	default:
		return errors.New("Choose a strategy: manual, single, recurring-interval, recurring-weekday, recurring-day-of-month or cron")
	}
	return nil
}

const windowColumns = `id::text,title,description,strategy,active,timezone,starts,ends,start_time,end_time,weekdays,days_of_month,interval_days,cron,duration_minutes,monitor_ids::text[],version,updated_at,targets,suppress_paging,page_after`

func scanWindow(row pgx.Row) (Window, error) {
	var w Window
	var weekdays, days []int32
	var suppress, after bool
	err := row.Scan(&w.ID, &w.Title, &w.Description, &w.Strategy, &w.Active, &w.Timezone, &w.Starts, &w.Ends, &w.StartTime, &w.EndTime,
		&weekdays, &days, &w.IntervalDays, &w.Cron, &w.DurationMinutes, &w.MonitorIDs, &w.Version, &w.UpdatedAt, &w.Targets, &suppress, &after)
	w.Weekdays, w.DaysOfMonth = ints(weekdays), ints(days)
	w.SuppressPaging, w.PageAfter = &suppress, &after
	if w.MonitorIDs == nil {
		w.MonitorIDs = []string{}
	}
	if w.Targets == nil {
		w.Targets = []WindowTarget{}
	}
	return w, err
}

func ints(in []int32) []int {
	out := make([]int, len(in))
	for i, v := range in {
		out[i] = int(v)
	}
	return out
}

func (m *Module) windows(ctx context.Context) ([]Window, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+windowColumns+` FROM uptime_maintenance ORDER BY title`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Window{}
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// windowStatus lists windows on now or starting within horizon.
func (m *Module) windowStatus(ctx context.Context, horizon time.Duration) ([]WindowStatus, error) {
	all, err := m.windows(ctx)
	out := []WindowStatus{}
	now := m.now()
	for _, w := range all {
		if w.Strategy != "manual" && !w.Active {
			continue
		}
		from, to, ok := w.span(now)
		if !ok || from.After(now.Add(horizon)) {
			continue
		}
		s := WindowStatus{Window: w, On: !from.After(now)}
		if w.Strategy != "manual" {
			s.From, s.To = &from, &to
		}
		out = append(out, s)
	}
	return out, err
}

// inMaintenance reports whether a window covers the monitor, or its group,
// at t. Windows are cached for a minute and reloaded after changes.
func (s *scheduler) inMaintenance(ctx context.Context, id string, t time.Time) bool {
	s.mu.Lock()
	stale := t.Sub(s.windowsAt) > time.Minute || s.windowsAt.After(t)
	s.mu.Unlock()
	if stale {
		if ws, err := s.m.windows(ctx); err == nil {
			s.mu.Lock()
			s.windows, s.windowsAt = ws, t
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := []string{id}
	for cur := s.mons[id]; cur != nil && cur.parent != "" && len(ids) < 20; cur = s.mons[cur.parent] {
		ids = append(ids, cur.parent)
	}
	for _, w := range s.windows {
		for _, mid := range ids {
			if slices.Contains(w.MonitorIDs, mid) && w.On(t) {
				return true
			}
		}
	}
	return false
}

func (s *scheduler) windowsChanged() {
	s.mu.Lock()
	s.windowsAt = time.Time{}
	s.mu.Unlock()
}

func (m *Module) maintenance(w http.ResponseWriter, r *http.Request) {
	list, err := m.windows(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load maintenance windows")
		return
	}
	now := m.now()
	out := make([]WindowStatus, 0, len(list))
	for _, win := range list {
		st := WindowStatus{Window: win, On: win.On(now)}
		if from, to, ok := win.span(now); ok && win.Strategy != "manual" && (win.Active) {
			st.From, st.To = &from, &to
		}
		out = append(out, st)
	}
	platform.JSON(w, 200, scopedWindows(out, platform.Reaching(r, "read")))
}

// scopedWindows keeps the windows that silence a monitor reach allows,
// showing only those monitors.
func scopedWindows(list []WindowStatus, reach platform.Reach) []WindowStatus {
	if platform.Everything(reach) {
		return list
	}
	out := []WindowStatus{}
	for _, w := range list {
		ids := []string{}
		for _, id := range w.MonitorIDs {
			if reach("uptime-monitor", id) {
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			w.MonitorIDs = ids
			out = append(out, w)
		}
	}
	return out
}

// unreached refuses, with a 403, a change that touches monitors the person
// may not run (pausing, silencing) or status pages they may not change. It
// applies in resource mode to non-administrators (see platform.Reaching).
func unreached(w http.ResponseWriter, r *http.Request, monitors, pages []string) bool {
	run := platform.Reaching(r, "execute")
	for _, id := range monitors {
		if !run("uptime-monitor", id) {
			platform.Error(w, 403, "You do not have execute access to every monitor this names")
			return true
		}
	}
	change := platform.Reaching(r, "write")
	for _, id := range pages {
		if !change("status-page", id) {
			platform.Error(w, 403, "You do not have write access to every status page this names")
			return true
		}
	}
	return false
}

func (m *Module) saveMaintenance(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in Window
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	// The window's monitors, before and after, must all be the person's to
	// silence.
	touched := slices.Clone(in.MonitorIDs)
	if id != "" {
		var before []string
		if err := m.DB.QueryRow(ctx, `SELECT monitor_ids::text[] FROM uptime_maintenance WHERE id::text=$1`, id).Scan(&before); err == nil {
			touched = append(touched, before...)
		}
	}
	if unreached(w, r, touched, nil) {
		return
	}
	// Servers and stacks a window silences paging for must be the person's
	// to run.
	run := platform.Reaching(r, "execute")
	if in.Targets == nil {
		in.Targets = []WindowTarget{}
	}
	if len(in.Targets) > 100 {
		platform.Error(w, 400, "A window covers at most 100 targets")
		return
	}
	for _, t := range in.Targets {
		switch t.Kind {
		case "server", "stack":
			if !run(t.Kind, t.ID) {
				platform.Error(w, 403, "You do not have execute access to every server and stack this names")
				return
			}
		case "service", "incident_rule":
		default:
			platform.Error(w, 400, "Targets are servers, stacks, services or incident rules")
			return
		}
		if t.ID == "" || len(t.ID) > 100 {
			platform.Error(w, 400, "Each target needs an ID")
			return
		}
	}
	suppress, after := true, true
	if in.SuppressPaging != nil {
		suppress = *in.SuppressPaging
	}
	if in.PageAfter != nil {
		after = *in.PageAfter
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the window")
		return
	}
	defer tx.Rollback(ctx)
	args := []any{in.Title, in.Description, in.Strategy, in.Active, in.Timezone, in.Starts, in.Ends, in.StartTime, in.EndTime,
		in.Weekdays, in.DaysOfMonth, in.IntervalDays, in.Cron, in.DurationMinutes, in.MonitorIDs}
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO uptime_maintenance(id,title,description,strategy,active,timezone,starts,ends,start_time,end_time,weekdays,days_of_month,
 interval_days,cron,duration_minutes,monitor_ids,created_by) VALUES($16,$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid[],NULLIF($17,'')::uuid)`,
			append(args, id, platform.CurrentUser(r).ID)...)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE uptime_maintenance SET title=$1,description=$2,strategy=$3,active=$4,timezone=$5,starts=$6,ends=$7,start_time=$8,end_time=$9,
 weekdays=$10,days_of_month=$11,interval_days=$12,cron=$13,duration_minutes=$14,monitor_ids=$15::uuid[],version=version+1,updated_at=now()
 WHERE id::text=$16 AND version=$17`, append(args, id, in.Version)...)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "This window changed or was deleted since you opened it; reload and try again")
			return
		}
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE uptime_maintenance SET targets=$2,suppress_paging=$3,page_after=$4 WHERE id::text=$1`, id, in.Targets, suppress, after)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "uptime.maintenance.save", "uptime-maintenance:"+id, "success", nil, in)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the window")
		return
	}
	m.sched.windowsChanged()
	out, err := scanWindow(m.DB.QueryRow(ctx, `SELECT `+windowColumns+` FROM uptime_maintenance WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the window")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) removeMaintenance(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	id := r.PathValue("id")
	var before []string
	if err := m.DB.QueryRow(r.Context(), `SELECT monitor_ids::text[] FROM uptime_maintenance WHERE id::text=$1`, id).Scan(&before); err != nil {
		platform.Error(w, 404, "Window not found")
		return
	}
	if unreached(w, r, before, nil) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_maintenance WHERE id::text=$1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Window not found")
		return
	}
	platform.Audit(m.DB, r, "uptime.maintenance.delete", "uptime-maintenance:"+id, "success")
	m.sched.windowsChanged()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
