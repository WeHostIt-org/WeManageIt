package work

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// Report is one of a board's charts: line series over time, bars by
// category, or a sprint report. Values are in Unit (the board's
// estimation) unless the report says otherwise.
type Report struct {
	Kind       string         `json:"kind"`
	Unit       string         `json:"unit"`
	Series     []ReportSeries `json:"series"`
	Categories []string       `json:"categories"`
	Bars       []ReportBars   `json:"bars"`
	Sprint     *SprintReport  `json:"sprint,omitempty"`
	// SprintID is the sprint a sprint chart shows.
	SprintID string `json:"sprintId,omitempty"`
	// Forecast is an epic or version report's.
	Forecast *Forecast `json:"forecast,omitempty"`
	// Note explains an empty or partial report.
	Note string `json:"note,omitempty"`
}

// ReportSeries is a line of a chart.
type ReportSeries struct {
	Label  string        `json:"label"`
	Points []ReportPoint `json:"points"`
}

// ReportPoint is a value at a time.
type ReportPoint struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// ReportBars is one set of bars, a value per category.
type ReportBars struct {
	Label  string    `json:"label"`
	Values []float64 `json:"values"`
}

// ReportKinds are the reports a board offers.
var ReportKinds = []string{"burndown", "burnup", "velocity", "sprint", "cumulative-flow", "control", "created-resolved", "age", "time-in-status", "workload", "release-burndown", "epic", "version"}

// Limits of what a report reads (variables for tests).
var (
	reportIssues = 50000
	reportLog    = 200000
)

// report answers a board's report. Query: sprint (sprint charts; the
// active or last closed sprint by default), version (release burndown),
// days (7 to 180, 30 by default).
func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	b, p, _, err := m.board(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Board")
		return
	}
	kind := r.PathValue("kind")
	if !slices.Contains(ReportKinds, kind) {
		platform.Error(w, 404, "Report not found")
		return
	}
	if err := m.allow(ctx, v.UserID, "report", reportsPerMinute); err != nil {
		fail(w, err, "Report")
		return
	}
	q := r.URL.Query()
	days, _ := strconv.Atoi(q.Get("days"))
	if days < 7 || days > 180 {
		days = 30
	}
	out := Report{Kind: kind, Unit: b.Config.Estimation, Series: []ReportSeries{}, Categories: []string{}, Bars: []ReportBars{}}
	switch kind {
	case "burndown", "burnup", "sprint":
		err = m.sprintChart(ctx, v, b, q.Get("sprint"), &out)
	case "velocity":
		err = m.velocity(ctx, v, b, &out)
	case "release-burndown":
		err = m.releaseBurndown(ctx, v, b, p, q.Get("version"), days, &out)
	case "epic", "version":
		err = m.progressReport(ctx, v, b, p, q.Get("epic"), q.Get("version"), &out)
	case "workload":
		err = m.workload(ctx, v, b, p, &out)
	case "created-resolved":
		err = m.createdResolved(ctx, v, b, p, days, &out)
	default:
		err = m.flowReport(ctx, v, b, p, kind, days, &out)
	}
	if err != nil {
		fail(w, err, "Report")
		return
	}
	platform.JSON(w, 200, out)
}

// scope is the SQL that keeps a board's issues (over i), with its args
// from $2 on ($1 is the tenant).
func boardScope(v Viewer, b Board, p projectRow) (string, []any) {
	where := "i.tenant_id=$1 AND i.project_id::text=$2 AND i.deleted_at IS NULL AND " + v.sees("i")
	args := []any{p.ID}
	if len(b.Config.TypeIDs) > 0 {
		args = append(args, b.Config.TypeIDs)
		where += " AND i.type_id::text=ANY($3)"
	} else {
		// Epics span the work and would count it twice.
		where += " AND i.type_id IN (SELECT id FROM work_issue_types WHERE tenant_id=$1 AND level<=0)"
	}
	return where, args
}

func dayOf(t time.Time) time.Time {
	y, mo, d := t.UTC().Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
}

// days are the ends of the days from start to end, at most 180.
func dayEnds(start, end time.Time) []time.Time {
	out := []time.Time{}
	for d := dayOf(start); !d.After(end) && len(out) < 180; d = d.AddDate(0, 0, 1) {
		e := d.AddDate(0, 0, 1).Add(-time.Nanosecond)
		if e.After(end) {
			e = end
		}
		out = append(out, e)
	}
	return out
}

// sprintChart draws a sprint's burndown and burnup, or its report, from
// its events.
func (m *Module) sprintChart(ctx context.Context, v Viewer, b Board, id string, out *Report) error {
	var s Sprint
	var err error
	if id != "" {
		if s, _, _, _, err = m.sprint(ctx, Viewer{Admin: true}, id); err != nil || s.BoardID != b.ID {
			return errNotFound
		}
	} else {
		list, err := m.sprints(ctx, v, b, "")
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(x Sprint) bool { return x.State != "future" })
		if i < 0 {
			out.Note = "No sprint has started yet."
			return nil
		}
		s = list[i]
	}
	out.SprintID = s.ID
	if s.StartedAt == nil {
		out.Note = "This sprint has not started yet."
		return nil
	}
	unit := b.Config.Estimation
	if err := m.hideReport(ctx, v, &s); err != nil {
		return err
	}
	if out.Kind == "sprint" {
		rep := s.Report
		if rep == nil || s.State == "active" {
			r, err := m.sprintReport(ctx, v, s, unit)
			if err != nil {
				return err
			}
			rep = &r
		}
		out.Sprint = rep
		return nil
	}
	events, err := m.sprintEvents(ctx, v, s.ID)
	if err != nil {
		return err
	}
	end := m.Now()
	if s.CompletedAt != nil {
		end = *s.CompletedAt
	}
	type state struct {
		in, done bool
		e        measures
	}
	issues := map[string]*state{}
	total := func(doneOnly, remaining bool) float64 {
		v := 0.0
		for _, st := range issues {
			if !st.in {
				continue
			}
			if (doneOnly && st.done) || (remaining && !st.done) || (!doneOnly && !remaining) {
				v += st.e.in(unit)
			}
		}
		return v
	}
	remaining := ReportSeries{Label: "Remaining", Points: []ReportPoint{}}
	scopeLine := ReportSeries{Label: "Scope", Points: []ReportPoint{}}
	doneLine := ReportSeries{Label: "Done", Points: []ReportPoint{}}
	i := 0
	for _, at := range dayEnds(*s.StartedAt, end) {
		for ; i < len(events) && !events[i].at.After(at); i++ {
			ev := events[i]
			st := issues[ev.issue]
			if st == nil {
				st = &state{}
				issues[ev.issue] = st
			}
			switch ev.kind {
			case "commit", "added":
				st.in, st.e = true, ev.e
			case "removed":
				st.in = false
			case "done":
				st.done = true
			case "reopened":
				st.done = false
			case "estimate":
				st.e = measures{st.e.points + ev.e.points, st.e.minutes + ev.e.minutes, st.e.tshirt + ev.e.tshirt}
			}
		}
		remaining.Points = append(remaining.Points, ReportPoint{at, total(false, true)})
		scopeLine.Points = append(scopeLine.Points, ReportPoint{at, total(false, false)})
		doneLine.Points = append(doneLine.Points, ReportPoint{at, total(true, false)})
	}
	if out.Kind == "burnup" {
		out.Series = []ReportSeries{scopeLine, doneLine}
		return nil
	}
	out.Series = []ReportSeries{remaining}
	// The guideline runs from what was committed to nothing at the end.
	if s.EndsOn != nil && len(remaining.Points) > 0 {
		if ends, err := time.Parse("2006-01-02", *s.EndsOn); err == nil {
			ends = ends.AddDate(0, 0, 1).Add(-time.Nanosecond)
			first := remaining.Points[0].Value
			if s.Report != nil {
				first = s.Report.Committed
			}
			out.Series = append(out.Series, ReportSeries{Label: "Guideline", Points: []ReportPoint{{*s.StartedAt, first}, {ends, 0}}})
		}
	}
	return nil
}

// velocity is what the last seven closed sprints committed to and did.
func (m *Module) velocity(ctx context.Context, v Viewer, b Board, out *Report) error {
	list, err := m.sprints(ctx, v, b, "closed")
	if err != nil {
		return err
	}
	if len(list) > 7 {
		list = list[:7]
	}
	if err := m.hideReports(ctx, v, list); err != nil {
		return err
	}
	slices.Reverse(list)
	committed := ReportBars{Label: "Committed", Values: []float64{}}
	completed := ReportBars{Label: "Completed", Values: []float64{}}
	for _, s := range list {
		out.Categories = append(out.Categories, s.Name)
		var c, d float64
		if s.Report != nil {
			c, d = s.Report.Committed+s.Report.Added-s.Report.Removed, s.Report.Completed
		}
		committed.Values = append(committed.Values, c)
		completed.Values = append(completed.Values, d)
	}
	out.Bars = []ReportBars{committed, completed}
	if len(list) == 0 {
		out.Note = "No sprint of this board has closed yet."
	}
	return nil
}

// workload is each assignee's open issues and their estimate.
func (m *Module) workload(ctx context.Context, v Viewer, b Board, p projectRow, out *Report) error {
	where, args := boardScope(v, b, p)
	rows, err := m.DB.Query(ctx, `SELECT CASE WHEN i.assignee_id='' THEN 'Unassigned' ELSE i.assignee_name END,count(*),COALESCE(sum(`+estimateSQL(b.Config.Estimation)+`),0)
 FROM work_issues i JOIN work_statuses st ON st.id=i.status_id AND st.tenant_id=i.tenant_id WHERE `+where+` AND st.category<>'done'
 GROUP BY 1 ORDER BY 2 DESC,1 LIMIT 50`, append([]any{tenantOf(ctx)}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := ReportBars{Label: "Open Issues", Values: []float64{}}
	estimate := ReportBars{Label: "Estimate", Values: []float64{}}
	for rows.Next() {
		var name string
		var n int
		var e float64
		if err := rows.Scan(&name, &n, &e); err != nil {
			return err
		}
		out.Categories = append(out.Categories, name)
		count.Values = append(count.Values, float64(n))
		estimate.Values = append(estimate.Values, e)
	}
	out.Bars = []ReportBars{count, estimate}
	return rows.Err()
}

// createdResolved counts issues created and resolved each day.
func (m *Module) createdResolved(ctx context.Context, v Viewer, b Board, p projectRow, days int, out *Report) error {
	where, args := boardScope(v, b, p)
	end := m.Now()
	start := dayOf(end).AddDate(0, 0, 1-days)
	rows, err := m.DB.Query(ctx, `SELECT i.created_at,i.resolved_at FROM work_issues i WHERE `+where+
		` AND (i.created_at>=$`+strconv.Itoa(len(args)+2)+` OR i.resolved_at>=$`+strconv.Itoa(len(args)+2)+`) LIMIT `+strconv.Itoa(reportIssues),
		append(append([]any{tenantOf(ctx)}, args...), start)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	created, resolved := map[time.Time]float64{}, map[time.Time]float64{}
	for rows.Next() {
		var c time.Time
		var res *time.Time
		if err := rows.Scan(&c, &res); err != nil {
			return err
		}
		if !c.Before(start) {
			created[dayOf(c)]++
		}
		if res != nil && !res.Before(start) {
			resolved[dayOf(*res)]++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cs := ReportSeries{Label: "Created", Points: []ReportPoint{}}
	rs := ReportSeries{Label: "Resolved", Points: []ReportPoint{}}
	for _, at := range dayEnds(start, end) {
		cs.Points = append(cs.Points, ReportPoint{at, created[dayOf(at)]})
		rs.Points = append(rs.Points, ReportPoint{at, resolved[dayOf(at)]})
	}
	out.Unit = "count"
	out.Series = []ReportSeries{cs, rs}
	return nil
}

// releaseBurndown is what remains of a version's issues each day.
func (m *Module) releaseBurndown(ctx context.Context, v Viewer, b Board, p projectRow, version string, days int, out *Report) error {
	if version, _ = m.versionOr(ctx, p, version); version == "" {
		out.Note = "Choose a version."
		return nil
	}
	where, args := boardScope(v, b, p)
	unit := b.Config.Estimation
	n := strconv.Itoa(len(args) + 2)
	rows, err := m.DB.Query(ctx, `SELECT i.created_at,i.resolved_at,`+estimateSQL(unit)+` FROM work_issues i WHERE `+where+` AND $`+n+`::uuid=ANY(i.fix_version_ids) LIMIT `+strconv.Itoa(reportIssues),
		append(append([]any{tenantOf(ctx)}, args...), version)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct {
		created  time.Time
		resolved *time.Time
		e        float64
	}
	var items []item
	for rows.Next() {
		var x item
		if err := rows.Scan(&x.created, &x.resolved, &x.e); err != nil {
			return err
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	end := m.Now()
	remaining := ReportSeries{Label: "Remaining", Points: []ReportPoint{}}
	done := ReportSeries{Label: "Done", Points: []ReportPoint{}}
	for _, at := range dayEnds(dayOf(end).AddDate(0, 0, 1-days), end) {
		var rem, d float64
		for _, x := range items {
			if x.created.After(at) {
				continue
			}
			if x.resolved != nil && !x.resolved.After(at) {
				d += x.e
			} else {
				rem += x.e
			}
		}
		remaining.Points = append(remaining.Points, ReportPoint{at, rem})
		done.Points = append(done.Points, ReportPoint{at, d})
	}
	out.Series = []ReportSeries{remaining, done}
	if len(items) == 0 {
		out.Note = "No issue of this board is in that version."
	}
	return nil
}

// flowIssue is an issue with the statuses it entered, for flow reports.
type flowIssue struct {
	created  time.Time
	resolved *time.Time
	current  string
	log      []flowStep
}

type flowStep struct {
	at       time.Time
	from, to string
}

// statusAt is the issue's status at a time, "" before it existed.
func (f flowIssue) statusAt(at time.Time) string {
	if f.created.After(at) {
		return ""
	}
	if len(f.log) == 0 {
		return f.current
	}
	i := sort.Search(len(f.log), func(i int) bool { return f.log[i].at.After(at) })
	if i == 0 {
		if f.log[0].from != "" {
			return f.log[0].from
		}
		return f.log[0].to
	}
	return f.log[i-1].to
}

// flowIssues reads the board's issues open at some time in the period
// from start (newest first, at most reportIssues) and, for each, the last
// status it entered before start and those it entered since (at most
// reportLog rows in all). truncated says a limit was reached.
func (m *Module) flowIssues(ctx context.Context, v Viewer, b Board, p projectRow, start time.Time) (map[string]*flowIssue, bool, error) {
	where, args := boardScope(v, b, p)
	if len(b.Config.TypeIDs) == 0 {
		// The flow is that of the board's cards, which sub-tasks are not.
		where += " AND i.type_id IN (SELECT id FROM work_issue_types WHERE tenant_id=$1 AND level=0)"
	}
	all := append([]any{tenantOf(ctx)}, args...)
	all = append(all, start)
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.created_at,i.resolved_at,i.status_id::text FROM work_issues i WHERE `+where+
		fmt.Sprintf(` AND (i.resolved_at IS NULL OR i.resolved_at>=$%d) ORDER BY i.created_at DESC LIMIT %d`, len(all), reportIssues+1), all...)
	if err != nil {
		return nil, false, err
	}
	out := map[string]*flowIssue{}
	var ids []string
	truncated := false
	for rows.Next() {
		var id string
		x := &flowIssue{}
		if err := rows.Scan(&id, &x.created, &x.resolved, &x.current); err != nil {
			rows.Close()
			return nil, false, err
		}
		if len(ids) == reportIssues {
			truncated = true
			continue
		}
		out[id] = x
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	lrows, err := m.DB.Query(ctx, `SELECT issue_id,at,from_status,to_status FROM (
 (SELECT DISTINCT ON (l.issue_id) l.issue_id::text issue_id,l.at,COALESCE(l.from_status::text,'') from_status,l.to_status::text to_status,l.id FROM work_status_log l
  WHERE l.tenant_id=$1 AND l.project_id::text=$2 AND l.issue_id::text=ANY($3) AND l.at<$4 ORDER BY l.issue_id,l.at DESC,l.id DESC)
 UNION ALL
 (SELECT l.issue_id::text,l.at,COALESCE(l.from_status::text,''),l.to_status::text,l.id FROM work_status_log l
  WHERE l.tenant_id=$1 AND l.project_id::text=$2 AND l.issue_id::text=ANY($3) AND l.at>=$4 ORDER BY l.at,l.id LIMIT `+strconv.Itoa(reportLog+1)+`)) x ORDER BY at,id`,
		tenantOf(ctx), p.ID, ids, start)
	if err != nil {
		return nil, false, err
	}
	defer lrows.Close()
	n := 0
	for lrows.Next() {
		var id string
		var s flowStep
		if err := lrows.Scan(&id, &s.at, &s.from, &s.to); err != nil {
			return nil, false, err
		}
		if !s.at.Before(start) {
			if n++; n > reportLog {
				truncated = true
				break
			}
		}
		if x := out[id]; x != nil {
			x.log = append(x.log, s)
		}
	}
	return out, truncated, lrows.Err()
}

// flowReport draws cumulative flow, the control chart, average age and
// time in status from the status log.
func (m *Module) flowReport(ctx context.Context, v Viewer, b Board, p projectRow, kind string, days int, out *Report) error {
	end := m.Now()
	ends := dayEnds(dayOf(end).AddDate(0, 0, 1-days), end)
	issues, truncated, err := m.flowIssues(ctx, v, b, p, ends[0].Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if truncated {
		defer func() {
			out.Note = "This report counts the newest " + strconv.Itoa(reportIssues) + " issues and " + strconv.Itoa(reportLog) + " status changes; narrow the board or the period for all of them."
		}()
	}
	statuses, err := m.statuses(ctx)
	if err != nil {
		return err
	}
	category, name := map[string]string{}, map[string]string{}
	for _, s := range statuses {
		category[s.ID], name[s.ID] = s.Category, s.Name
	}
	out.Unit = "count"

	switch kind {
	case "cumulative-flow":
		// One band per column, done last at the bottom of the stack.
		cols := b.Config.Columns
		column := map[string]int{}
		for i, c := range cols {
			for _, s := range c.StatusIDs {
				column[s] = i
			}
		}
		series := make([]ReportSeries, len(cols))
		for i, c := range cols {
			series[i] = ReportSeries{Label: c.Name, Points: []ReportPoint{}}
		}
		for _, at := range ends {
			counts := make([]float64, len(cols))
			for _, x := range issues {
				if s := x.statusAt(at); s != "" {
					if i, ok := column[s]; ok {
						counts[i]++
					}
				}
			}
			for i := range cols {
				series[i].Points = append(series[i].Points, ReportPoint{at, counts[i]})
			}
		}
		out.Series = series
	case "control":
		// Days from first starting work to being resolved, for issues
		// resolved in the period, and their running average.
		type point struct {
			at   time.Time
			days float64
		}
		var pts []point
		start := ends[0].Add(-24 * time.Hour)
		for _, x := range issues {
			if x.resolved == nil || x.resolved.Before(start) {
				continue
			}
			began := x.created
			for _, s := range x.log {
				if category[s.to] == "in_progress" {
					began = s.at
					break
				}
			}
			pts = append(pts, point{*x.resolved, x.resolved.Sub(began).Hours() / 24})
		}
		sort.Slice(pts, func(i, j int) bool { return pts[i].at.Before(pts[j].at) })
		cycle := ReportSeries{Label: "Cycle Time (Days)", Points: []ReportPoint{}}
		avg := ReportSeries{Label: "Rolling Average", Points: []ReportPoint{}}
		sum := 0.0
		for i, pt := range pts {
			cycle.Points = append(cycle.Points, ReportPoint{pt.at, round(pt.days)})
			sum += pt.days
			if i >= 10 {
				sum -= pts[i-10].days
			}
			avg.Points = append(avg.Points, ReportPoint{pt.at, round(sum / float64(min(i+1, 10)))})
		}
		out.Series = []ReportSeries{cycle, avg}
		out.Unit = "days"
		if len(pts) == 0 {
			out.Note = "No issue was resolved in this period."
		}
	case "age":
		age := ReportSeries{Label: "Average Age (Days)", Points: []ReportPoint{}}
		for _, at := range ends {
			n, total := 0, 0.0
			for _, x := range issues {
				if x.created.After(at) || (x.resolved != nil && !x.resolved.After(at)) {
					continue
				}
				n++
				total += at.Sub(x.created).Hours() / 24
			}
			v := 0.0
			if n > 0 {
				v = round(total / float64(n))
			}
			age.Points = append(age.Points, ReportPoint{at, v})
		}
		out.Series = []ReportSeries{age}
		out.Unit = "days"
	case "time-in-status":
		// Average days an issue spent in each status, over stays that
		// ended or go on in the period.
		start := ends[0].Add(-24 * time.Hour)
		spent, stays := map[string]float64{}, map[string]float64{}
		for _, x := range issues {
			for i, s := range x.log {
				until := end
				if i+1 < len(x.log) {
					until = x.log[i+1].at
				}
				if until.Before(start) {
					continue
				}
				spent[s.to] += until.Sub(s.at).Hours() / 24
				stays[s.to]++
			}
		}
		bars := ReportBars{Label: "Average Days", Values: []float64{}}
		for _, s := range statuses {
			if stays[s.ID] == 0 {
				continue
			}
			out.Categories = append(out.Categories, s.Name)
			bars.Values = append(bars.Values, round(spent[s.ID]/stays[s.ID]))
		}
		out.Bars = []ReportBars{bars}
		out.Unit = "days"
		if len(out.Categories) == 0 {
			out.Note = "No status changes were recorded in this period."
		}
	}
	return nil
}

func round(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }
