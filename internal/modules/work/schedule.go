package work

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// This file schedules a plan's issues by itself: after what blocks them,
// within the hours of the people they are assigned to. It writes a new
// scenario and never the issues.

// maxScheduleDays is how far ahead work is scheduled.
const maxScheduleDays = 3 * 366

// AutoScheduleInput asks for a schedule from a day on (empty is today); the
// scenario it makes takes the name.
type AutoScheduleInput struct {
	Name  string `json:"name"`
	Start string `json:"start"`
}

// AutoSchedule is the scenario made, how many issues it moves, and the keys
// of those that did not fit.
type AutoSchedule struct {
	Scenario Scenario `json:"scenario"`
	Placed   int      `json:"placed"`
	Unplaced []string `json:"unplaced"`
}

// workload is what people can do in a day, in minutes: hours by person,
// where a person on no team of the plan has the usual day, and the days
// each is away.
type workload struct {
	day   int
	hours map[string]int
	away  map[string]map[string]bool
}

// autoSchedule places items from start on. Each open item without children
// on the plan starts after the items that block it (its own and its
// parents'), on working days, using what its assignee has left; one nobody
// has takes the usual day and competes with nobody. An item without an
// estimate keeps its length, or takes a day. Parents span their children.
// Items are placed in the order given among those that may start.
func autoSchedule(items []TimelineItem, start time.Time, load workload) (map[string][2]string, []string) {
	byID, children := map[string]TimelineItem{}, map[string][]string{}
	for _, x := range items {
		byID[x.ID] = x
	}
	for _, x := range items {
		if _, ok := byID[x.ParentID]; ok && x.ParentID != "" {
			children[x.ParentID] = append(children[x.ParentID], x.ID)
		}
	}
	// leaves are the items a blocker stands for: itself, or its children.
	var leaves func(id string, depth int) []string
	leaves = func(id string, depth int) []string {
		if len(children[id]) == 0 || depth > 8 {
			return []string{id}
		}
		var out []string
		for _, c := range children[id] {
			out = append(out, leaves(c, depth+1)...)
		}
		return out
	}
	blockers := func(x TimelineItem) []string {
		var out []string
		for depth := 0; depth < 8; depth++ {
			for _, b := range x.BlockedBy {
				out = append(out, leaves(b, 0)...)
			}
			parent, ok := byID[x.ParentID]
			if !ok || x.ParentID == "" {
				break
			}
			x = parent
		}
		return out
	}
	var todo []TimelineItem
	open := map[string]bool{}
	for _, x := range items {
		if len(children[x.ID]) == 0 && x.StatusCategory != "done" {
			todo = append(todo, x)
			open[x.ID] = true
		}
	}
	out := map[string][2]string{}
	unplaced := []string{}
	used := map[string]map[string]int{}
	limit := start.AddDate(0, 0, maxScheduleDays)
	place := func(x TimelineItem, from time.Time) bool {
		who := x.assigneeID
		full := load.day
		if h, ok := load.hours[who]; ok && who != "" && h > 0 {
			full = h
		}
		need, whole := x.EstimateMinutes, false
		if need <= 0 {
			// Without an estimate it takes whole days: as many working days
			// as it spans now.
			need, whole = full, true
			if a, ok := parseDay(x.StartDate); ok {
				if b, ok := parseDay(x.DueDate); ok && b.After(a) && b.Sub(a) < 366*24*time.Hour {
					need = full * max(1, len(workingDays(a, b)))
				}
			}
		}
		mine := used[who]
		if who == "" || mine == nil {
			mine = map[string]int{}
			if who != "" {
				used[who] = mine
			}
		}
		took := map[string]int{}
		first, last := "", ""
		for d := from; need > 0; d = d.AddDate(0, 0, 1) {
			if d.After(limit) {
				return false
			}
			day := d.Format(dateLayout)
			if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday || load.away[who][day] {
				continue
			}
			free := full - mine[day]
			if free <= 0 || (whole && free < full) {
				continue
			}
			n := min(free, need)
			took[day] = n
			need -= n
			if first == "" {
				first = day
			}
			last = day
		}
		for day, n := range took {
			mine[day] += n
		}
		if x.StatusCategory == "in_progress" && x.StartDate != "" && x.StartDate < first {
			first = x.StartDate
		}
		out[x.ID] = [2]string{first, last}
		return true
	}
	for len(todo) > 0 {
		// The first item whose open blockers are placed; in a circle of
		// links, the first of all.
		i := slices.IndexFunc(todo, func(x TimelineItem) bool {
			return !slices.ContainsFunc(blockers(x), func(b string) bool { return open[b] && b != x.ID })
		})
		i = max(i, 0)
		x := todo[i]
		todo = slices.Delete(todo, i, i+1)
		from := start
		for _, b := range blockers(x) {
			if end, ok := parseDay(out[b][1]); ok && b != x.ID && !end.Before(from) {
				from = end.AddDate(0, 0, 1)
			}
		}
		if !place(x, from) {
			unplaced = append(unplaced, x.Key)
		}
		delete(open, x.ID)
	}
	// Parents span what their children became.
	var span func(id string, depth int) (string, string)
	span = func(id string, depth int) (string, string) {
		if len(children[id]) == 0 || depth > 8 {
			if d, ok := out[id]; ok {
				return d[0], d[1]
			}
			return byID[id].StartDate, byID[id].DueDate
		}
		first, last := "", ""
		for _, c := range children[id] {
			a, b := span(c, depth+1)
			if a != "" && (first == "" || a < first) {
				first = a
			}
			if b > last {
				last = b
			}
		}
		if first != "" && last != "" && byID[id].StatusCategory != "done" {
			out[id] = [2]string{first, last}
		}
		return first, last
	}
	for _, x := range items {
		if len(children[x.ID]) > 0 {
			span(x.ID, 0)
		}
	}
	return out, unplaced
}

// workloadOf reads the hours of a plan's teams and the absences the caller
// may see.
func (m *Module) workloadOf(ctx context.Context, v Viewer, p Plan, people []string, start time.Time) (workload, error) {
	load := workload{day: 8 * 60, hours: map[string]int{}, away: map[string]map[string]bool{}}
	if s, err := m.settings(ctx); err == nil && s.HoursPerDay > 0 {
		load.day = s.HoursPerDay * 60
	}
	teams, err := m.teams(ctx, false)
	if err != nil {
		return load, err
	}
	for _, t := range teams {
		if !slices.Contains(p.TeamIDs, t.ID) {
			continue
		}
		for _, x := range t.Members {
			// Someone on two teams of the plan has the hours of both.
			load.hours[x.UserID] += x.HoursPerWeek * 60 / 5
		}
	}
	list, err := m.absences(ctx, v, start, start.AddDate(0, 0, maxScheduleDays), people)
	if err != nil {
		return load, err
	}
	for _, a := range list {
		from, ok1 := parseDay(a.From)
		to, ok2 := parseDay(a.To)
		if !ok1 || !ok2 {
			continue
		}
		if from.Before(start) {
			from = start
		}
		if load.away[a.UserID] == nil {
			load.away[a.UserID] = map[string]bool{}
		}
		for d := from; !d.After(to) && d.Sub(start) <= maxScheduleDays*24*time.Hour; d = d.AddDate(0, 0, 1) {
			load.away[a.UserID][d.Format(dateLayout)] = true
		}
	}
	return load, nil
}

// schedulePlan makes a scenario with dates for the plan's open issues.
func (m *Module) schedulePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, cans, ok := m.editablePlan(w, r)
	if !ok {
		return
	}
	var in AutoScheduleInput
	if !platform.Decode(w, r, &in) {
		return
	}
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		fail(w, err, "Scenario")
		return
	}
	now := m.now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if in.Start != "" {
		if start, ok = parseDay(in.Start); !ok {
			platform.Error(w, 400, "start is a day such as 2026-01-31, between 1970 and 2200")
			return
		}
	}
	if in.Name == "" {
		in.Name = "Schedule From " + start.Format(dateLayout)
	}
	if err := m.allow(ctx, v.UserID, "timeline", timelinesPerMin); err != nil {
		fail(w, err, "Plan")
		return
	}
	_, seen, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	tl, err := m.timeline(ctx, v, cans, pickProjects(seen, p.ProjectIDs), 0, "", "", nil, false)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	if len(p.ProjectIDs) == 0 {
		tl.Items = nil
	}
	people := []string{}
	for _, x := range tl.Items {
		if x.assigneeID != "" && !slices.Contains(people, x.assigneeID) {
			people = append(people, x.assigneeID)
		}
	}
	load, err := m.workloadOf(ctx, v, p, people, start)
	if err != nil {
		fail(w, err, "Plan")
		return
	}
	dates, unplaced := autoSchedule(tl.Items, start, load)
	out := AutoSchedule{Scenario: Scenario{ID: platform.ID(), Name: in.Name, Changes: []ScenarioChange{}}, Unplaced: unplaced}
	for _, x := range tl.Items {
		d, ok := dates[x.ID]
		if !ok || (d[0] == x.StartDate && d[1] == x.DueDate) {
			continue
		}
		out.Scenario.Changes = append(out.Scenario.Changes, ScenarioChange{IssueID: x.ID, StartDate: d[0], DueDate: d[1]})
	}
	out.Placed = len(out.Scenario.Changes)
	if out.Placed == 0 {
		platform.Error(w, 409, "There is nothing to schedule: the plan's open issues already have these dates")
		return
	}
	if out.Placed > maxPlanChanges {
		platform.Error(w, 409, "A scenario moves at most "+strconv.Itoa(maxPlanChanges)+" issues; split the plan")
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		t := tenantOf(ctx)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('work-plan:'||$1::bigint::text||':'||$2,0))`, t, p.ID); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_plan_scenarios WHERE tenant_id=$1 AND plan_id::text=$2 AND NOT archived`, t, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= 20 {
			return refuse(409, "A plan has at most 20 scenarios")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_plan_scenarios(tenant_id,id,plan_id,name) VALUES($1,$2,$3,$4)`, t, out.Scenario.ID, p.ID, in.Name); err != nil {
			return err
		}
		ids, starts, dues := []string{}, []string{}, []string{}
		for _, c := range out.Scenario.Changes {
			ids, starts, dues = append(ids, c.IssueID), append(starts, c.StartDate), append(dues, c.DueDate)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_plan_changes(tenant_id,scenario_id,issue_id,start_date,due_date,base_revision,moves_start,moves_due)
 SELECT $1,$2::uuid,i.id,x.s::date,x.d::date,i.revision,true,true FROM unnest($3::text[],$4::text[],$5::text[]) x(id,s,d) JOIN work_issues i ON i.tenant_id=$1 AND i.id=x.id::uuid AND i.deleted_at IS NULL`,
			t, out.Scenario.ID, ids, starts, dues); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.plan.schedule", out.Scenario.ID, "success", nil, map[string]any{"plan": p.ID, "start": start.Format(dateLayout), "issues": out.Placed})
	})
	if err != nil {
		fail(w, err, "Scenario")
		return
	}
	platform.JSON(w, 201, out)
}
