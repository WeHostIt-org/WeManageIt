package work

// Time: changing logged work, the working day estimates count in, and the
// time report (timesheets).

import (
	"cmp"
	"context"
	"encoding/csv"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// schemaV25 adds the working day and week.
const schemaV25 = `
ALTER TABLE work_settings ADD COLUMN IF NOT EXISTS hours_per_day integer NOT NULL DEFAULT 8 CHECK(hours_per_day BETWEEN 1 AND 24),
 ADD COLUMN IF NOT EXISTS days_per_week integer NOT NULL DEFAULT 5 CHECK(days_per_week BETWEEN 1 AND 7);
CREATE INDEX IF NOT EXISTS work_worklogs_started ON work_worklogs(started_at) WHERE deleted_at IS NULL;
INSERT INTO module_migrations VALUES('work',25) ON CONFLICT DO NOTHING;`

// Workday is how long a day (1d) and a week (1w) of an estimate are.
type Workday struct {
	Hours int `json:"hours"`
	Days  int `json:"days"`
}

func (m *Module) workday(ctx context.Context) (Workday, error) {
	s, err := m.settings(ctx)
	return Workday{Hours: s.HoursPerDay, Days: s.DaysPerWeek}, err
}

// updateWorklog changes a log's time, start or note; the issue's logged time
// follows. The person who logged it, or a project administrator.
func (m *Module) updateWorklog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	id := r.PathValue("id")
	var was Worklog
	if !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT id::text,issue_id::text,user_id,user_name,minutes,started_at,note,created_at FROM work_worklogs WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, tenantOf(ctx), id).
		Scan(&was.ID, &was.IssueID, &was.UserID, &was.UserName, &was.Minutes, &was.StartedAt, &was.Note, &was.CreatedAt) != nil {
		fail(w, errNotFound, "Work log")
		return
	}
	x, p, can, err := m.issue(ctx, v, was.IssueID)
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	if !((was.UserID == v.UserID && can["edit"]) || can["administer"]) {
		platform.Error(w, 403, "Only the person who logged it or a project administrator changes a work log")
		return
	}
	var in WorklogInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Minutes < 1 || in.Minutes > 100000 {
		platform.Error(w, 400, "minutes must be between 1 and 100000")
		return
	}
	if in.Note, err = clean(in.Note, 2000, "Note"); err != nil {
		fail(w, err, "Work log")
		return
	}
	now := was
	now.Minutes, now.Note = in.Minutes, in.Note
	if in.StartedAt != nil {
		now.StartedAt = *in.StartedAt
	}
	if now.StartedAt.After(m.now().Add(24 * time.Hour)) {
		platform.Error(w, 400, "Work cannot start in the future")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockIssue(ctx, tx, x.id); err != nil {
			return err
		}
		// Read again under the lock: two changes at once both count.
		if err := tx.QueryRow(ctx, `SELECT minutes FROM work_worklogs WHERE tenant_id=$1 AND id::text=$2 AND deleted_at IS NULL`, tenantOf(ctx), id).Scan(&was.Minutes); err != nil {
			return errNotFound
		}
		if _, err := tx.Exec(ctx, `UPDATE work_worklogs SET minutes=$3,started_at=$4,note=$5 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id, now.Minutes, now.StartedAt, now.Note); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE work_issues SET time_spent=greatest(time_spent+$3,0),updated_at=now() WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id, now.Minutes-was.Minutes); err != nil {
			return err
		}
		if now.Minutes != was.Minutes {
			if err := historyTx(ctx, tx, x.id, v, "worklog", strconv.Itoa(was.Minutes), strconv.Itoa(now.Minutes)); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.worklog.update", x.key, "success", map[string]any{"minutes": was.Minutes}, map[string]any{"worklog": id, "minutes": now.Minutes})
	})
	if err != nil {
		fail(w, err, "Work log")
		return
	}
	platform.JSON(w, 200, now)
}

// TimeReport is the time logged in a period on issues the caller may see.
type TimeReport struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Minutes int    `json:"minutes"`
	// People, each with their minutes by day; the most time first.
	People   []TimePerson `json:"people"`
	Projects []TimePart   `json:"projects"`
	Issues   []TimeIssue  `json:"issues"`
	// Cut says the period holds more entries than a report reads.
	Cut bool `json:"cut"`
}

// TimePerson is a person's timesheet.
type TimePerson struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Minutes int            `json:"minutes"`
	Days    map[string]int `json:"days"`
}

// TimePart is the time logged in one project.
type TimePart struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Minutes int    `json:"minutes"`
}

// TimeIssue is an issue's time in the period against its estimate.
type TimeIssue struct {
	Key       string `json:"key"`
	Summary   string `json:"summary"`
	Minutes   int    `json:"minutes"`
	Estimate  *int   `json:"estimate"`
	Spent     int    `json:"spent"`
	Remaining *int   `json:"remaining"`
}

const (
	maxTimeEntries = 50000
	maxTimeDays    = 366
)

// mostFirst lists a map's values, the largest first and then by name.
func mostFirst[T any](from map[string]*T, by func(T) (int, string)) []T {
	out := make([]T, 0, len(from))
	for _, x := range from {
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b T) int {
		an, as := by(a)
		bn, bs := by(b)
		return cmp.Or(bn-an, strings.Compare(as, bs))
	})
	return out
}

// timeReport answers GET /api/work/time: who logged how much, on what.
// Entries on issues the caller may not see are left out. Days are in UTC.
func (m *Module) timeReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, q := m.viewer(r), r.URL.Query()
	if err := m.allow(ctx, v.UserID, "report", 30); err != nil {
		fail(w, err, "Report")
		return
	}
	day := func(s string, or time.Time) (time.Time, error) {
		if s == "" {
			return or, nil
		}
		return time.Parse("2006-01-02", s)
	}
	start := monday(m.now())
	from, err := day(q.Get("from"), start)
	to, err2 := day(q.Get("to"), start.AddDate(0, 0, 6))
	if err != nil || err2 != nil || to.Before(from) || to.Sub(from) >= maxTimeDays*24*time.Hour {
		platform.Error(w, 400, "from and to are dates such as 2026-12-01, at most a year apart")
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Report")
		return
	}
	ids := browseIDs(cans)
	if key := q.Get("project"); key != "" {
		p, _, err := m.project(ctx, v, key)
		if err != nil {
			fail(w, err, "Project")
			return
		}
		ids = []string{p.ID}
	}
	person := q.Get("person")
	if person == "me" {
		person = v.UserID
	}
	rows, err := m.DB.Query(ctx, `SELECT l.user_id,l.user_name,to_char(l.started_at AT TIME ZONE 'UTC','YYYY-MM-DD'),l.minutes,l.note,p.key,p.name,i.key,i.summary,i.original_estimate,i.time_spent,i.remaining_estimate
 FROM work_worklogs l JOIN work_issues i ON i.id=l.issue_id AND i.tenant_id=l.tenant_id JOIN work_projects p ON p.id=i.project_id AND p.tenant_id=i.tenant_id
 WHERE l.tenant_id=$1 AND l.deleted_at IS NULL AND i.deleted_at IS NULL AND l.started_at>=$2 AND l.started_at<$3 AND i.project_id=ANY($4::uuid[]) AND ($5='' OR l.user_id=$5) AND `+v.sees("i")+`
 ORDER BY l.started_at,l.id LIMIT $6`, tenantOf(ctx), from, to.AddDate(0, 0, 1), ids, person, maxTimeEntries+1)
	if err != nil {
		fail(w, err, "Report")
		return
	}
	type entry struct {
		UserID, UserName, Day string
		Minutes               int
		Note, Project, Name   string
		Key, Summary          string
		Estimate              *int
		Spent                 int
		Remaining             *int
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
	if err != nil {
		fail(w, err, "Report")
		return
	}
	out := TimeReport{From: from.Format("2006-01-02"), To: to.Format("2006-01-02"), People: []TimePerson{}, Projects: []TimePart{}, Issues: []TimeIssue{}, Cut: len(list) > maxTimeEntries}
	if out.Cut {
		list = list[:maxTimeEntries]
	}
	if q.Get("format") == "csv" {
		platform.Audit(m.DB, r, "work.time.export", out.From+" to "+out.To, "success")
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="time-`+out.From+`-to-`+out.To+`.csv"`)
		c := csv.NewWriter(w)
		_ = c.Write([]string{"Date", "Person", "Project", "Issue", "Summary", "Minutes", "Note"})
		for _, e := range list {
			_ = c.Write([]string{e.Day, csvCell(e.UserName), e.Project, e.Key, csvCell(e.Summary), strconv.Itoa(e.Minutes), csvCell(e.Note)})
		}
		c.Flush()
		return
	}
	people, projects, issues := map[string]*TimePerson{}, map[string]*TimePart{}, map[string]*TimeIssue{}
	for _, e := range list {
		out.Minutes += e.Minutes
		if people[e.UserID] == nil {
			people[e.UserID] = &TimePerson{ID: e.UserID, Days: map[string]int{}}
		}
		who := people[e.UserID]
		who.Name = e.UserName
		who.Minutes += e.Minutes
		who.Days[e.Day] += e.Minutes
		if projects[e.Project] == nil {
			projects[e.Project] = &TimePart{Key: e.Project, Name: e.Name}
		}
		projects[e.Project].Minutes += e.Minutes
		if issues[e.Key] == nil {
			issues[e.Key] = &TimeIssue{Key: e.Key, Summary: e.Summary, Estimate: e.Estimate, Spent: e.Spent, Remaining: e.Remaining}
		}
		issues[e.Key].Minutes += e.Minutes
	}
	out.People = mostFirst(people, func(x TimePerson) (int, string) { return x.Minutes, x.Name })
	out.Projects = mostFirst(projects, func(x TimePart) (int, string) { return x.Minutes, x.Key })
	out.Issues = mostFirst(issues, func(x TimeIssue) (int, string) { return x.Minutes, x.Key })
	if len(out.Issues) > 500 {
		out.Issues = out.Issues[:500]
	}
	platform.JSON(w, 200, out)
}
