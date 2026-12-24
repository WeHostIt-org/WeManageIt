package work

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

type planner struct {
	*harness
	t                              *testing.T
	admin, op, viewer, out, tenant person
	p                              Project
	task, epic                     string
	todo, doing, done              string
}

// newPlanner is a project everyone signed in may browse and otto may work
// in, that oscar may not see.
func newPlanner(t *testing.T, key string) planner {
	h := newHarness(t)
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	x := planner{harness: h, t: t, admin: h.person("ada", "admin", ""), op: h.person("otto", "operator", ""), viewer: h.person("vera", "viewer", ""), out: h.person("oscar", "operator", ""), tenant: h.person("tina", "admin", "2")}
	x.p = x.project(key)
	for _, ty := range decode[[]IssueType](t, h.call(x.admin, "GET", "/api/work/issue-types", nil, 200)) {
		switch ty.Name {
		case "Task":
			x.task = ty.ID
		case "Epic":
			x.epic = ty.ID
		}
	}
	for _, s := range decode[[]Status](t, h.call(x.admin, "GET", "/api/work/statuses", nil, 200)) {
		switch s.Name {
		case "To Do":
			x.todo = s.ID
		case "In Progress":
			x.doing = s.ID
		case "Done":
			x.done = s.ID
		}
	}
	return x
}

func (x planner) project(key string) Project {
	x.t.Helper()
	p := decode[Project](x.t, x.call(x.admin, "POST", "/api/work/projects", map[string]any{"key": key, "name": "Project " + key, "template": "software"}, 201))
	rules := decode[RulesInput](x.t, x.call(x.admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
	x.call(x.admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: x.op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment", "sprints"}},
		{PrincipalKind: "user", PrincipalID: x.viewer.id, Permissions: []string{"browse"}},
	}}, 200)
	return p
}

func (x planner) issue(in map[string]any) Issue {
	x.t.Helper()
	body := map[string]any{"projectId": x.p.ID, "typeId": x.task, "summary": "Issue"}
	for k, v := range in {
		body[k] = v
	}
	return decode[Issue](x.t, x.call(x.admin, "POST", "/api/work/issues", body, 201))
}

func (x planner) version(key, name string) string {
	x.t.Helper()
	return decode[Version](x.t, x.call(x.admin, "POST", "/api/work/projects/"+key+"/versions", map[string]any{"name": name}, 201)).ID
}

// finish resolves an issue at a time, without its workflow.
func (x planner) finish(key string, at time.Time) {
	x.t.Helper()
	if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_issues SET status_id=$2,resolved_at=$3::timestamptz,resolution='done',created_at=LEAST(created_at,$3::timestamptz-interval '1 day') WHERE key=$1`, key, x.done, at); err != nil {
		x.t.Fatal(err)
	}
}

// TestBoardPlanning covers a kanban backlog, card colours, parallel
// sprints, and the versions beside a backlog.
func TestBoardPlanning(t *testing.T) {
	x := newPlanner(t, "PLAN")
	v := x.version("PLAN", "1.0")
	a, b := x.issue(map[string]any{"priority": "highest"}), x.issue(map[string]any{"fixVersionIds": []string{v}})
	board := decode[Board](t, x.call(x.admin, "POST", "/api/work/boards", map[string]any{"projectId": "PLAN", "name": "Flow", "kind": "kanban"}, 201))
	put := func(who person, b Board, c BoardConfig, status int) []byte {
		t.Helper()
		return x.call(who, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: b.Name, Kind: b.Kind, Config: &c, Version: b.Version}, status)
	}
	cfg := board.Config
	cfg.Backlog = []string{x.todo}
	put(x.admin, board, cfg, 400) // still in a column
	cfg.Columns = []BoardColumn{{Name: "Doing", StatusIDs: []string{x.doing}}, {Name: "Done", StatusIDs: []string{x.done}}}
	cfg.Colours = []CardColour{{Name: "Urgent", WQL: "priority = highest", Colour: "red"}, {Name: "All", WQL: "project = PLAN", Colour: "blue"}}
	put(x.op, board, cfg, 403)
	bad := cfg
	bad.Colours = []CardColour{{Name: "Odd", WQL: "priority = highest", Colour: "beige"}}
	put(x.admin, board, bad, 400)
	bad = cfg
	bad.ParallelSprints = true
	put(x.admin, board, bad, 400)
	board = decode[Board](t, put(x.admin, board, cfg, 200))

	if view := decode[BoardView](t, x.call(x.viewer, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200)); len(view.Cards) != 0 {
		t.Fatalf("backlog issues are on the board: %+v", view.Cards)
	}
	back := decode[Backlog](t, x.call(x.viewer, "GET", "/api/work/boards/"+board.ID+"/backlog", nil, 200))
	if back.Backlog.Total != 2 || len(back.Versions) != 1 || back.Versions[0].Open != 1 {
		t.Fatalf("the backlog: %+v", back)
	}
	if back = decode[Backlog](t, x.call(x.viewer, "GET", "/api/work/boards/"+board.ID+"/backlog?version="+v, nil, 200)); back.Backlog.Total != 1 || back.Backlog.Items[0].Key != b.Key {
		t.Fatalf("a version's backlog: %+v", back.Backlog)
	}
	for _, who := range []person{x.out, x.tenant} {
		x.call(who, "GET", "/api/work/boards/"+board.ID+"/backlog", nil, 404)
	}
	x.call(x.op, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: a.Key, Column: 0, Revision: a.Revision}, 204)
	x.call(x.op, "POST", "/api/work/boards/"+board.ID+"/move", MoveInput{Issue: b.Key, Column: 0, Revision: b.Revision}, 204)
	view := decode[BoardView](t, x.call(x.viewer, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200))
	colours := map[string]int{}
	for _, c := range view.Cards {
		colours[c.Key] = c.Colour
	}
	if len(view.Cards) != 2 || colours[a.Key] != 0 || colours[b.Key] != 1 {
		t.Fatalf("card colours: %v", colours)
	}

	// Sprints: one at a time, until the board allows more.
	scrum := decode[Board](t, x.call(x.admin, "POST", "/api/work/boards", map[string]any{"projectId": "PLAN", "name": "Sprints", "kind": "scrum"}, 201))
	var sprints []Sprint
	for _, n := range []string{"One", "Two"} {
		sprints = append(sprints, decode[Sprint](t, x.call(x.op, "POST", "/api/work/boards/"+scrum.ID+"/sprints", map[string]any{"name": n}, 201)))
	}
	start := func(s Sprint, status int) {
		t.Helper()
		x.call(x.op, "POST", "/api/work/sprints/"+s.ID+"/start", map[string]any{"version": s.Version}, status)
	}
	start(sprints[0], 200)
	start(sprints[1], 409)
	cfg = scrum.Config
	cfg.ParallelSprints = true
	scrum = decode[Board](t, put(x.admin, scrum, cfg, 200))
	start(sprints[1], 200)
	c := x.issue(nil)
	x.call(x.op, "POST", "/api/work/sprints/"+sprints[1].ID+"/issues", map[string]any{"add": []string{c.Key}}, 200)
	for id, n := range map[string]int{sprints[0].ID: 0, sprints[1].ID: 1} {
		view = decode[BoardView](t, x.call(x.viewer, "GET", "/api/work/boards/"+scrum.ID+"/cards?sprint="+id, nil, 200))
		if len(view.Sprints) != 2 || view.Sprint.ID != id || len(view.Cards) != n {
			t.Fatalf("sprint %s: %d sprints, %d cards", id, len(view.Sprints), len(view.Cards))
		}
	}
}

// TestComponentLead assigns a component's new issues to its lead.
func TestComponentLead(t *testing.T) {
	x := newPlanner(t, "LEAD")
	path := "/api/work/projects/LEAD/components"
	x.call(x.op, "POST", path, map[string]any{"name": "Network", "leadId": x.op.id, "assignLead": true}, 403)
	c := decode[Component](t, x.call(x.admin, "POST", path, map[string]any{"name": "Network", "leadId": x.op.id, "assignLead": true}, 201))
	if !c.AssignLead {
		t.Fatalf("the component: %+v", c)
	}
	if is := x.issue(map[string]any{"componentIds": []string{c.ID}}); is.AssigneeID != x.op.id {
		t.Fatalf("assigned to %q", is.AssigneeName)
	}
	if is := x.issue(map[string]any{"componentIds": []string{c.ID}, "assigneeId": x.admin.id}); is.AssigneeID != x.admin.id {
		t.Fatal("the chosen assignee gave way to the lead")
	}
	// Left out, the setting stays; a lead who may not see the project gets
	// nothing.
	x.call(x.admin, "PUT", "/api/work/components/"+c.ID, map[string]any{"name": "Network", "leadId": x.out.id}, 200)
	if list := decode[[]Component](t, x.call(x.viewer, "GET", path, nil, 200)); !list[0].AssignLead {
		t.Fatal("the setting was lost")
	}
	if is := x.issue(map[string]any{"componentIds": []string{c.ID}}); is.AssigneeID != "" {
		t.Fatalf("assigned to an outsider: %q", is.AssigneeName)
	}
}

func TestForecast(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	at := func(days int) *time.Time { d := now.AddDate(0, 0, -days); return &d }
	old := now.AddDate(0, 0, -60)
	items := []progressItem{{old, at(2), 6}, {old, at(9), 6}, {old, nil, 4}, {old, nil, 0}}
	f := forecastOf(items, now)
	if f.Total != 16 || f.Done != 12 || f.PerWeek != 2 || f.Unestimated != 1 || f.Date != "2027-03-15" || f.Early != "2027-03-08" || f.Late != "2027-03-29" {
		t.Fatalf("%+v", f)
	}
	if f = forecastOf(items[2:], now); f.Date != "" || f.PerWeek != 0 {
		t.Fatalf("no pace: %+v", f)
	}
}

// TestProgressReports charts an epic and a version for those who may see
// the board.
func TestProgressReports(t *testing.T) {
	x := newPlanner(t, "PROG")
	v := x.version("PROG", "2.0")
	epic := x.issue(map[string]any{"typeId": x.epic, "summary": "Epic", "dueDate": "2030-01-01"})
	a := x.issue(map[string]any{"parentId": epic.ID, "fixVersionIds": []string{v}})
	x.issue(map[string]any{"parentId": epic.ID, "fixVersionIds": []string{v}})
	x.finish(a.Key, x.m.Now().AddDate(0, 0, -3))
	board := decode[Board](t, x.call(x.admin, "POST", "/api/work/boards", map[string]any{"projectId": "PROG", "name": "Flow", "kind": "kanban"}, 201))
	path := "/api/work/boards/" + board.ID + "/reports/"
	for _, q := range []string{"epic?epic=" + epic.Key, "version?version=" + v, "version"} {
		rep := decode[Report](t, x.call(x.viewer, "GET", path+q, nil, 200))
		if rep.Forecast == nil || rep.Forecast.Total != 2 || rep.Forecast.Done != 1 || rep.Forecast.Date == "" || len(rep.Series) != 2 {
			t.Fatalf("%s: %+v", q, rep.Forecast)
		}
		for _, who := range []person{x.out, x.tenant} {
			x.call(who, "GET", path+q, nil, 404)
		}
	}
	if rep := decode[Report](t, x.call(x.viewer, "GET", path+"epic?epic="+a.Key, nil, 200)); rep.Forecast != nil || rep.Note == "" {
		t.Fatalf("a task as an epic: %+v", rep)
	}
}

// TestRelease releases, merges and shares versions.
func TestRelease(t *testing.T) {
	x := newPlanner(t, "REL")
	one, two, three := x.version("REL", "1.0"), x.version("REL", "2.0"), x.version("REL", "3.0")
	a, b := x.issue(map[string]any{"fixVersionIds": []string{one}}), x.issue(map[string]any{"fixVersionIds": []string{one}, "affectedVersionIds": []string{three}})
	x.finish(a.Key, x.m.Now().Add(-time.Hour))
	ref := func(kind, name, state string, status int) {
		t.Helper()
		x.call(x.op, "POST", "/api/work/issues/"+b.Key+"/refs", RefInput{Kind: kind, Ref: name, Title: kind + " " + name, State: state}, status)
	}
	ref("merge_request", "7", "open", 201)
	ref("merge_request", "7", "", 201) // keeps what is known
	ref("merge_request", "8", "merged", 201)
	ref("pipeline", "9", "failed", 201)
	ref("pipeline", "9", "perhaps", 400)

	path := "/api/work/versions/" + one
	for who, status := range map[person]int{x.op: 403, x.viewer: 403, x.out: 404, x.tenant: 404} {
		x.call(who, "GET", path+"/release", nil, status)
		x.call(who, "POST", path+"/release", ReleaseInput{}, status)
		x.call(who, "POST", path+"/merge", MergeVersionInput{Into: two}, status)
	}
	check := decode[ReleaseCheck](t, x.call(x.admin, "GET", path+"/release", nil, 200))
	if check.Open != 1 || len(check.Issues) != 1 || check.Issues[0].Key != b.Key || len(check.MergeRequests) != 1 || len(check.Pipelines) != 1 {
		t.Fatalf("the check: %+v", check)
	}
	foreign := x.project("ELSE")
	far := x.version("ELSE", "9.0")
	x.call(x.admin, "POST", path+"/release", ReleaseInput{MoveTo: far}, 400)
	if n := decode[VersionMoved](t, x.call(x.admin, "POST", path+"/release", ReleaseInput{MoveTo: two}, 200)); n.Issues != 1 {
		t.Fatalf("moved %d", n.Issues)
	}
	x.call(x.admin, "POST", path+"/release", ReleaseInput{}, 409)
	read := func(key string) Issue {
		return decode[Issue](t, x.call(x.admin, "GET", "/api/work/issues/"+key, nil, 200))
	}
	if is := read(b.Key); !slices.Equal(is.FixVersionIDs, []string{two}) || is.Revision <= b.Revision {
		t.Fatalf("the open issue: %v", is.FixVersionIDs)
	}
	if is := read(a.Key); !slices.Equal(is.FixVersionIDs, []string{one}) {
		t.Fatalf("the done issue: %v", is.FixVersionIDs)
	}

	// Merging takes both lists along, and shared releases.
	shared := decode[SharedRelease](t, x.call(x.admin, "POST", "/api/work/releases", SharedReleaseInput{Name: "Spring", VersionIDs: []string{three, far}}, 201))
	x.call(x.op, "POST", "/api/work/releases", SharedReleaseInput{Name: "Mine", VersionIDs: []string{three}}, 403)
	x.call(x.out, "POST", "/api/work/releases", SharedReleaseInput{Name: "Mine", VersionIDs: []string{three}}, 404)
	x.call(x.admin, "POST", "/api/work/versions/"+three+"/merge", MergeVersionInput{Into: two}, 200)
	if is := read(b.Key); !slices.Equal(is.AffectedVersionIDs, []string{two}) {
		t.Fatalf("after the merge: %v", is.AffectedVersionIDs)
	}

	// Each person sees the versions of the projects they may browse.
	rules := decode[RulesInput](t, x.call(x.admin, "GET", "/api/work/projects/ELSE/rules", nil, 200))
	x.call(x.admin, "PUT", "/api/work/projects/"+foreign.Key+"/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{}}, 200)
	list := func(who person) []SharedRelease {
		return decode[[]SharedRelease](t, x.call(who, "GET", "/api/work/releases", nil, 200))
	}
	if l := list(x.viewer); len(l) != 1 || len(l[0].Versions) != 1 || l[0].Versions[0].ID != two || l[0].CanEdit {
		t.Fatalf("the viewer's releases: %+v", l)
	}
	for _, who := range []person{x.out, x.tenant} {
		if l := list(who); len(l) != 0 {
			t.Fatalf("%s sees %+v", who.name, l)
		}
		x.call(who, "PUT", "/api/work/releases/"+shared.ID, SharedReleaseInput{Name: "x", VersionIDs: []string{two}}, 404)
	}
	x.call(x.viewer, "PUT", "/api/work/releases/"+shared.ID, SharedReleaseInput{Name: "x", VersionIDs: []string{two}, Version: 1}, 403)
	done := decode[SharedRelease](t, x.call(x.admin, "PUT", "/api/work/releases/"+shared.ID, SharedReleaseInput{Name: "Spring", VersionIDs: []string{two, far}, Release: true, Version: shared.Version}, 200))
	if done.ReleasedAt == nil || len(done.Versions) != 2 || !done.Versions[0].Released || !done.Versions[1].Released {
		t.Fatalf("released: %+v", done)
	}
	x.call(x.admin, "PUT", "/api/work/releases/"+shared.ID, SharedReleaseInput{Name: "Spring", VersionIDs: []string{two}, Version: shared.Version}, 409)
}

// TestSpreadsheet writes a workbook whose parts are well formed and whose
// text is never a formula.
func TestSpreadsheet(t *testing.T) {
	n := 2.5
	var b bytes.Buffer
	if err := writeXLSX(&b, "Issues", []string{"Key", "Points"}, [][]xlsxCell{{cellText("=1+1 <&\x01"), {num: &n}}, {cellText("two"), {}}}); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(r)
		d := xml.NewDecoder(bytes.NewReader(raw))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", f.Name, err)
			}
		}
		if f.Name == "xl/worksheets/sheet1.xml" && (!strings.Contains(string(raw), "=1+1 &lt;&amp;</t>") || !strings.Contains(string(raw), `<c r="B2"><v>2.5</v></c>`) || strings.Contains(string(raw), "<f>")) {
			t.Fatalf("the sheet: %s", raw)
		}
	}
	if xlsxColumn(0) != "A" || xlsxColumn(25) != "Z" || xlsxColumn(26) != "AA" || xlsxColumn(701) != "ZZ" {
		t.Fatal("column names")
	}
	x := newPlanner(t, "XLS")
	x.issue(nil)
	if raw := x.call(x.viewer, "GET", "/api/work/search/export?format=xlsx&wql=project%3DXLS", nil, 200); !bytes.HasPrefix(raw, []byte("PK")) {
		t.Fatal("the export is not a workbook")
	}
	x.call(x.viewer, "GET", "/api/work/search/export?format=pdf", nil, 400)
}
