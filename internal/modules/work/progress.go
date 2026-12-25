package work

import (
	"context"
	"math"
	"slices"
	"strconv"
	"time"
)

// This file holds what planning adds to boards: a kanban backlog, parallel
// sprints and card colours, the lead as a component's default assignee, and
// the epic and version reports with their forecast.

// schemaV29 lets a board run several sprints (checked when one starts) and
// a component assign its new issues to its lead.
const schemaV29 = `
DROP INDEX IF EXISTS work_sprints_active;
CREATE INDEX IF NOT EXISTS work_sprints_running ON work_sprints(board_id) WHERE state='active';
ALTER TABLE work_components ADD COLUMN IF NOT EXISTS assign_lead boolean NOT NULL DEFAULT false;
INSERT INTO module_migrations VALUES('work',29) ON CONFLICT DO NOTHING;`

// maxActiveSprints is the most sprints a board with parallel sprints runs.
const maxActiveSprints = 5

// CardColour colours the cards a WQL query matches. The card also shows
// the rule's name, so the colour is never the only sign.
type CardColour struct {
	Name   string `json:"name"`
	WQL    string `json:"wql"`
	Colour string `json:"colour"`
}

var cardColours = []string{"red", "amber", "green", "blue", "violet", "grey"}

// checkPlanning checks the parts of a board's configuration above.
func checkPlanning(c *BoardConfig, kind string, statuses []Status) error {
	c.Backlog = unique(c.Backlog)
	if len(c.Backlog) > 20 {
		return refuse(400, "A backlog holds at most 20 statuses")
	}
	if len(c.Backlog) > 0 && kind != "kanban" {
		return refuse(400, "A scrum board's backlog is what no sprint holds; only kanban boards choose statuses for it")
	}
	for _, id := range c.Backlog {
		if !slices.ContainsFunc(statuses, func(s Status) bool { return s.ID == id }) {
			return refuse(400, "The backlog names a status that does not exist")
		}
		if slices.ContainsFunc(c.Columns, func(col BoardColumn) bool { return slices.Contains(col.StatusIDs, id) }) {
			return refuse(400, "A status is in the backlog or in a column, not in both")
		}
	}
	if c.ParallelSprints && kind != "scrum" {
		return refuse(400, "Only scrum boards have sprints")
	}
	if len(c.Colours) > 10 {
		return refuse(400, "A board has at most 10 card colours")
	}
	for i := range c.Colours {
		x := &c.Colours[i]
		var err error
		if x.Name, err = line(x.Name, 40, "Card colour name"); err != nil || x.Name == "" {
			return refuse(400, "Every card colour has a name of at most 40 characters")
		}
		if !slices.Contains(cardColours, x.Colour) {
			return refuse(400, "A card colour is red, amber, green, blue, violet or grey")
		}
		if q, err := ParseWQL(x.WQL); err != nil || q.where == nil {
			return refuse(400, "Card colour "+x.Name+"'s query does not parse")
		}
	}
	return nil
}

// BacklogVersion is an unreleased version in a backlog's Versions panel.
type BacklogVersion struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ReleaseDate *string `json:"releaseDate"`
	Open        int     `json:"open"`
	Done        int     `json:"done"`
	Estimate    float64 `json:"estimate"`
}

// backlogVersions counts the issues of the project's unreleased versions
// that the person may see.
func (m *Module) backlogVersions(ctx context.Context, v Viewer, b Board) ([]BacklogVersion, error) {
	rows, err := m.DB.Query(ctx, `SELECT v.id::text,v.name,to_char(v.release_date,'YYYY-MM-DD'),count(i.id) FILTER (WHERE s.category<>'done'),count(i.id) FILTER (WHERE s.category='done'),
 COALESCE(sum(`+estimateSQL(b.Config.Estimation)+`) FILTER (WHERE i.id IS NOT NULL),0)::float8
 FROM work_versions v LEFT JOIN work_issues i ON i.tenant_id=v.tenant_id AND i.project_id=v.project_id AND v.id=ANY(i.fix_version_ids) AND i.deleted_at IS NULL AND `+v.sees("i")+`
 LEFT JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id
 WHERE v.tenant_id=$1 AND v.project_id::text=$2 AND NOT v.released AND NOT v.archived GROUP BY v.id,v.name,v.release_date ORDER BY v.release_date NULLS LAST,lower(v.name) LIMIT 100`, tenantOf(ctx), b.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BacklogVersion{}
	for rows.Next() {
		var x BacklogVersion
		if err := rows.Scan(&x.ID, &x.Name, &x.ReleaseDate, &x.Open, &x.Done, &x.Estimate); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// componentLead is who a new issue goes to when nobody chose: the lead of
// the first of its components that assigns its lead, if they may work on
// the project's issues.
func (m *Module) componentLead(ctx context.Context, p projectRow, components []string) (string, string) {
	for _, id := range components {
		var lead string
		if m.DB.QueryRow(ctx, `SELECT lead_id FROM work_components WHERE tenant_id=$1 AND id::text=$2 AND project_id::text=$3 AND assign_lead AND NOT archived AND lead_id<>''`, tenantOf(ctx), id, p.ID).Scan(&lead) != nil {
			continue
		}
		if name, err := m.assignable(ctx, p, lead); err == nil {
			return lead, name
		}
	}
	return "", ""
}

// Forecast says when an epic or version finishes at the pace of the last
// weeks. The dates are empty when nothing was finished lately, or nothing
// is left.
type Forecast struct {
	Total     float64 `json:"total"`
	Done      float64 `json:"done"`
	Remaining float64 `json:"remaining"`
	PerWeek   float64 `json:"perWeek"`
	// Unestimated counts the open issues without an estimate.
	Unestimated int `json:"unestimated"`
	// Date is the likely day; Early and Late are at the best and the worst
	// pace of the last weeks.
	Date  string `json:"date"`
	Early string `json:"early"`
	Late  string `json:"late"`
	// Target is the version's release date or the epic's due date.
	Target string `json:"target"`
}

// progressItem is one issue of an epic or version.
type progressItem struct {
	created  time.Time
	resolved *time.Time
	e        float64
}

// forecastWeeks is how far back the pace is read.
const forecastWeeks = 6

// forecastOf works out the forecast from the items at now. The pace is the
// mean of the last six weeks, or of the weeks there are; the best and worst
// are halfway from it to the busiest and the quietest week.
func forecastOf(items []progressItem, now time.Time) Forecast {
	var f Forecast
	first := now
	for _, x := range items {
		f.Total += x.e
		if x.created.Before(first) {
			first = x.created
		}
		if x.resolved != nil {
			f.Done += x.e
		} else if x.e == 0 {
			f.Unestimated++
		}
	}
	f.Remaining = f.Total - f.Done
	weeks := int(math.Ceil(now.Sub(first).Hours() / (24 * 7)))
	weeks = min(max(weeks, 1), forecastWeeks)
	per := make([]float64, weeks)
	for _, x := range items {
		if x.resolved == nil {
			continue
		}
		if i := int(now.Sub(*x.resolved).Hours() / (24 * 7)); i >= 0 && i < weeks {
			per[i] += x.e
		}
	}
	sum := 0.0
	for _, n := range per {
		sum += n
	}
	f.PerWeek = sum / float64(weeks)
	if f.Remaining <= 0 || f.PerWeek == 0 {
		return f
	}
	day := func(pace float64) string {
		days := math.Ceil(f.Remaining / pace * 7)
		if days > 3650 {
			return ""
		}
		return now.UTC().AddDate(0, 0, int(days)).Format("2006-01-02")
	}
	f.Date = day(f.PerWeek)
	f.Early = day((f.PerWeek + slices.Max(per)) / 2)
	f.Late = day((f.PerWeek + slices.Min(per)) / 2)
	return f
}

// progressReport charts an epic's or a version's work, done against all of
// it, with a forecast.
func (m *Module) progressReport(ctx context.Context, v Viewer, b Board, p projectRow, epic, version string, out *Report) error {
	t := tenantOf(ctx)
	where, args := boardScope(v, b, p)
	args = append([]any{t}, args...)
	target := ""
	if out.Kind == "epic" {
		var id string
		if epic == "" || m.DB.QueryRow(ctx, `SELECT i.id::text,COALESCE(to_char(i.due_date,'YYYY-MM-DD'),'') FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id
 WHERE i.tenant_id=$1 AND i.project_id::text=$2 AND (i.key=upper($3) OR i.id::text=$3) AND t.level=1 AND i.deleted_at IS NULL AND `+v.sees("i"), t, p.ID, epic).Scan(&id, &target) != nil {
			out.Note = "Choose an epic."
			return nil
		}
		args = append(args, id)
		where += " AND i.parent_id::text=$" + strconv.Itoa(len(args))
	} else {
		id, date := m.versionOr(ctx, p, version)
		if id == "" {
			out.Note = "Choose a version."
			return nil
		}
		target = date
		args = append(args, id)
		where += " AND $" + strconv.Itoa(len(args)) + "::uuid=ANY(i.fix_version_ids)"
	}
	rows, err := m.DB.Query(ctx, `SELECT i.created_at,i.resolved_at,`+estimateSQL(out.Unit)+` FROM work_issues i WHERE `+where+` LIMIT `+strconv.Itoa(reportIssues), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var items []progressItem
	for rows.Next() {
		var x progressItem
		if err := rows.Scan(&x.created, &x.resolved, &x.e); err != nil {
			return err
		}
		items = append(items, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(items) == 0 {
		out.Note = "It has no issues of this board yet."
		return nil
	}
	now := m.Now()
	start := now
	for _, x := range items {
		if x.created.Before(start) {
			start = x.created
		}
	}
	if least := dayOf(now).AddDate(0, 0, -179); start.Before(least) {
		start = least
	}
	total, done := ReportSeries{Label: "Total", Points: []ReportPoint{}}, ReportSeries{Label: "Done", Points: []ReportPoint{}}
	for _, at := range dayEnds(start, now) {
		var all, d float64
		for _, x := range items {
			if x.created.After(at) {
				continue
			}
			all += x.e
			if x.resolved != nil && !x.resolved.After(at) {
				d += x.e
			}
		}
		total.Points = append(total.Points, ReportPoint{at, all})
		done.Points = append(done.Points, ReportPoint{at, d})
	}
	out.Series = []ReportSeries{total, done}
	f := forecastOf(items, now)
	f.Target = target
	out.Forecast = &f
	return nil
}

// versionOr is the version asked for, or the project's next unreleased one,
// with its release date.
func (m *Module) versionOr(ctx context.Context, p projectRow, version string) (string, string) {
	var id, date string
	if version != "" && !uuidPattern.MatchString(version) {
		return "", ""
	}
	_ = m.DB.QueryRow(ctx, `SELECT id::text,COALESCE(to_char(release_date,'YYYY-MM-DD'),'') FROM work_versions WHERE tenant_id=$1 AND project_id::text=$2 AND (id::text=$3 OR ($3='' AND NOT released AND NOT archived))
 ORDER BY release_date NULLS LAST,lower(name) LIMIT 1`, tenantOf(ctx), p.ID, version).Scan(&id, &date)
	return id, date
}
