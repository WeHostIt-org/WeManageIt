package work

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// This file holds the dashboard gadgets on sprints, time and people, the
// text and link gadgets, and a dashboard's columns.

// schemaV38 adds how a dashboard lays its gadgets out.
const schemaV38 = `
ALTER TABLE work_dashboards ADD COLUMN IF NOT EXISTS layout text NOT NULL DEFAULT '' CHECK(layout IN('','1','2','3','left','right'));
INSERT INTO module_migrations VALUES('work',38) ON CONFLICT DO NOTHING;`

// DashboardLayouts are a dashboard's columns and how many each has: one,
// two or three alike, a wide left or right one, or as many as fit ("").
var DashboardLayouts = map[string]int{"": 0, "1": 1, "2": 2, "3": 3, "left": 2, "right": 2}

// GadgetLink is one link of a Quick Links gadget.
type GadgetLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

const (
	maxGadgetText  = 5000
	maxGadgetLinks = 20
	// maxTimedIssues bounds the issues whose history a gadget reads.
	maxTimedIssues = 5000
)

// ownWords are the gadgets that show what their owner wrote.
var ownWords = []string{"text", "links"}

// checkWords reads a gadget's column, text and links.
func (g *Gadget) checkWords(layout string) error {
	if n := DashboardLayouts[layout]; g.Column < 0 || n == 0 {
		g.Column = 0
	} else if g.Column >= n {
		g.Column = n - 1
	}
	var err error
	if g.Kind != "text" {
		g.Text = ""
	} else if g.Text, err = clean(g.Text, maxGadgetText, "Text"); err != nil {
		return err
	}
	if g.Kind != "links" {
		g.Links = nil
		return nil
	}
	if len(g.Links) > maxGadgetLinks {
		return refuse(400, fmt.Sprintf("A gadget holds at most %d links", maxGadgetLinks))
	}
	for i := range g.Links {
		l := &g.Links[i]
		if l.Label, err = line(l.Label, 100, "Label"); err != nil {
			return err
		}
		l.URL = strings.TrimSpace(l.URL)
		// A link leads to a web page or to a page of this Core.
		if len(l.URL) > 1000 || !strings.HasPrefix(l.URL, "https://") && !strings.HasPrefix(l.URL, "http://") && !strings.HasPrefix(l.URL, "#") {
			return refuse(400, "A link starts with https://, http:// or #")
		}
		if l.Label == "" {
			l.Label = Cut(l.URL, 100)
		}
	}
	return nil
}

// SprintHealth is how an active sprint stands, in its board's estimation,
// of the issues the viewer may see.
type SprintHealth struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Goal      string  `json:"goal"`
	StartsOn  string  `json:"startsOn"`
	EndsOn    string  `json:"endsOn"`
	Unit      string  `json:"unit"`
	Total     float64 `json:"total"`
	Completed float64 `json:"completed"`
	Added     float64 `json:"added"`
	Removed   float64 `json:"removed"`
	Committed float64 `json:"committed"`
	Flagged   int     `json:"flagged"`
	// DaysLeft counts today; it is below zero after the end. DaysTotal is
	// zero for a sprint without dates.
	DaysLeft  int `json:"daysLeft"`
	DaysTotal int `json:"daysTotal"`
}

func (m *Module) gadgetSprints(ctx context.Context, q querier, v Viewer, g Gadget, out *GadgetData) error {
	if g.BoardID == "" {
		out.Note = "Choose a board for this gadget."
		return nil
	}
	b, _, _, err := m.board(ctx, v, g.BoardID)
	if err != nil {
		out.Note = "This gadget's board is not available to you."
		return nil
	}
	list, err := m.sprints(ctx, v, b, "active")
	if err != nil {
		return err
	}
	today := dayOf(m.now().UTC())
	for _, s := range list {
		rep, err := m.sprintReport(ctx, v, s, b.Config.Estimation)
		if err != nil {
			return err
		}
		x := SprintHealth{ID: s.ID, Name: s.Name, Goal: s.Goal, StartsOn: deref(s.StartsOn), EndsOn: deref(s.EndsOn), Unit: rep.Unit, Total: rep.Completed + rep.NotCompleted,
			Completed: rep.Completed, Added: rep.Added, Removed: rep.Removed, Committed: rep.Committed}
		if end, ok := parseDay(x.EndsOn); ok {
			x.DaysLeft = int(end.Sub(today).Hours()/24) + 1
			if start, ok := parseDay(x.StartsOn); ok {
				x.DaysTotal = int(end.Sub(start).Hours()/24) + 1
			}
			if x.DaysLeft < 1 {
				// The day after the end is one day late, not the last.
				x.DaysLeft--
			}
		}
		if err := q.QueryRow(ctx, `SELECT count(*) FROM work_issues i WHERE i.tenant_id=$1 AND i.sprint_id::text=$2 AND i.deleted_at IS NULL AND i.flagged_at IS NOT NULL AND `+v.sees("i"), tenantOf(ctx), s.ID).Scan(&x.Flagged); err != nil {
			return err
		}
		out.Sprints = append(out.Sprints, x)
	}
	if out.Total = len(out.Sprints); out.Total == 0 {
		out.Note = "The board has no active sprint."
	}
	return nil
}

// gadgetTimes averages how long issues stayed in each status that is not
// done, over every stay that ended, or still lasts, in the last days.
func (m *Module) gadgetTimes(ctx context.Context, q querier, c compiled, g Gadget, out *GadgetData) error {
	now := m.now().UTC()
	args := append(append([]any{}, c.args...), now, now.AddDate(0, 0, -g.period()))
	n := len(args)
	if err := q.QueryRow(ctx, `SELECT count(*)`+fromIssues(c, false), c.args...).Scan(&out.Total); err != nil {
		return err
	}
	rows, err := q.Query(ctx, fmt.Sprintf(`WITH mine AS (SELECT i.id%[1]s ORDER BY i.updated_at DESC LIMIT %[4]d),
 stays AS (SELECT l.to_status,l.at,COALESCE(lead(l.at) OVER (PARTITION BY l.issue_id ORDER BY l.at,l.id),$%[2]d) AS until FROM work_status_log l JOIN mine ON mine.id=l.issue_id WHERE l.tenant_id=$1)
 SELECT w.name,round((avg(extract(epoch FROM y.until-y.at))/86400)::numeric,1)::float8 FROM stays y JOIN work_statuses w ON w.id=y.to_status AND w.tenant_id=$1
 WHERE w.category<>'done' AND y.until>=$%[3]d GROUP BY w.name,w.category,w.position ORDER BY w.category='in_progress',w.position,w.name LIMIT 50`, fromIssues(c, false), n-1, n, maxTimedIssues), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	bars := ReportBars{Label: "Average Days", Values: []float64{}}
	for rows.Next() {
		var name string
		var days float64
		if err := rows.Scan(&name, &days); err != nil {
			return err
		}
		out.Categories, bars.Values = append(out.Categories, name), append(bars.Values, days)
	}
	out.Bars = []ReportBars{bars}
	if out.Total > maxTimedIssues {
		out.Caveat = fmt.Sprintf("Worked out from the %d issues changed last.", maxTimedIssues)
	}
	return rows.Err()
}

// gadgetResolution averages the days from creating an issue to resolving
// it, by the week it was resolved in.
func (m *Module) gadgetResolution(ctx context.Context, q querier, c compiled, g Gadget, out *GadgetData) error {
	from := dayOf(m.now().UTC()).AddDate(0, 0, 1-g.period())
	// Whole weeks, from Monday.
	from = from.AddDate(0, 0, -((int(from.Weekday()) + 6) % 7))
	args := append(append([]any{}, c.args...), from)
	rows, err := q.Query(ctx, fmt.Sprintf(`SELECT date_trunc('week',i.resolved_at AT TIME ZONE 'UTC'),count(*),round((avg(extract(epoch FROM i.resolved_at-i.created_at))/86400)::numeric,1)::float8%s AND i.resolved_at>=$%d GROUP BY 1 ORDER BY 1`,
		fromIssues(c, false), len(args)), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	weeks := map[string]float64{}
	for rows.Next() {
		var week time.Time
		var n int
		var days float64
		if err := rows.Scan(&week, &n, &days); err != nil {
			return err
		}
		weeks[week.Format(dateLayout)] = days
		out.Total += n
	}
	bars := ReportBars{Label: "Average Days", Values: []float64{}}
	for w := from; !w.After(m.now().UTC()); w = w.AddDate(0, 0, 7) {
		out.Categories = append(out.Categories, w.Format("Jan 2"))
		bars.Values = append(bars.Values, weeks[w.Format(dateLayout)])
	}
	out.Bars = []ReportBars{bars}
	out.Caveat = "Each bar is a week, by its Monday (UTC). A week in which nothing was resolved shows zero."
	return rows.Err()
}

// gadgetWorkload lists who the open issues are assigned to, with their
// points and remaining time.
func (m *Module) gadgetWorkload(ctx context.Context, q querier, c compiled, out *GadgetData) error {
	if err := q.QueryRow(ctx, `SELECT count(*)`+fromIssues(c, false)+` AND s.category<>'done'`, c.args...).Scan(&out.Total); err != nil {
		return err
	}
	rows, err := q.Query(ctx, `SELECT COALESCE(NULLIF(max(i.assignee_name),''),'Unassigned'),count(*)::float8,COALESCE(sum(i.story_points),0)::float8,round((COALESCE(sum(i.remaining_estimate),0)/60.0)::numeric,1)::float8`+
		fromIssues(c, false)+` AND s.category<>'done' GROUP BY i.assignee_id ORDER BY 2 DESC,1 LIMIT 50`, c.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	out.Categories = []string{"Open Issues", "Story Points", "Remaining Hours"}
	for rows.Next() {
		var name string
		cells := make([]float64, 3)
		if err := rows.Scan(&name, &cells[0], &cells[1], &cells[2]); err != nil {
			return err
		}
		out.Rows, out.Cells = append(out.Rows, name), append(out.Cells, cells)
	}
	return rows.Err()
}

// isWords says whether a gadget shows only what its owner wrote.
func (g Gadget) isWords() bool { return slices.Contains(ownWords, g.Kind) }

// period is the days a gadget looks back over: 30 unless it says.
func (g Gadget) period() int {
	if g.Days < 7 {
		return 30
	}
	return g.Days
}
