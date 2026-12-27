package work

import (
	"slices"
	"testing"
)

// TestFirstBoard: every template's project starts with a board whose
// columns are its workflow's statuses, scrum ones with a backlog.
func TestFirstBoard(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	n := 0
	for _, b := range builtinTemplates {
		template, kind := b.id, b.board
		key := "FB" + string(rune('A'+n/26)) + string(rune('A'+n%26))
		n++
		p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: key, Name: b.name, Template: template}, 201))
		if len(p.IssueTypeIDs) != len(b.types) || p.View != b.view || p.Desk != b.desk {
			t.Errorf("%s: %d issue types, want %d; opens on %s", template, len(p.IssueTypeIDs), len(b.types), p.View)
		}
		wf, ok := builtinOf(b.workflow)
		if !ok {
			t.Fatalf("%s: no workflow %s", template, b.workflow)
		}
		list := decode[[]Board](t, h.call(admin, "GET", "/api/work/boards?project="+key, nil, 200))
		if len(list) != 1 || list[0].Kind != kind {
			t.Fatalf("%s: boards %+v", template, list)
		}
		view := decode[BoardView](t, h.call(admin, "GET", "/api/work/boards/"+list[0].ID+"/cards", nil, 200))
		if len(view.Columns) != len(wf.statuses) || view.Columns[0].Name != wf.statuses[0][0] {
			t.Errorf("%s: columns %+v, want %v", template, view.Columns, wf.statuses)
		}
		// The workflow passes what the editor asks of one.
		pw := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/"+key+"/workflows", nil, 200))
		def, err := definition(h.ctx, h.m.DB, pw.Default)
		if err == nil {
			_, err = h.m.checkDefinition(h.ctx, def, "", true)
		}
		if err != nil {
			t.Errorf("%s: workflow: %v", template, err)
		}
		if template == "bugs" && view.Columns[0].Name != "New" {
			t.Errorf("bugs start in %s", view.Columns[0].Name)
		}
		if kind == "scrum" {
			h.call(admin, "POST", "/api/work/boards/"+list[0].ID+"/sprints", SprintInput{Name: "Sprint 1"}, 201)
		}
	}
}

// TestCreatePlanned: an issue is created with its planned dates, points
// and sprint, and names them back.
func TestCreatePlanned(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "scrum"}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "TWO", Name: "Two", Template: "scrum"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	allow := func(rights ...string) {
		rules = decode[Rules](t, h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
			{PrincipalKind: "user", PrincipalID: op.id, Permissions: rights}}}, 200))
	}
	allow("browse", "create")
	task := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" {
			task = x.ID
		}
	}
	sprint := func(project, name string) Sprint {
		b := decode[[]Board](t, h.call(admin, "GET", "/api/work/boards?project="+project, nil, 200))[0]
		return decode[Sprint](t, h.call(admin, "POST", "/api/work/boards/"+b.ID+"/sprints", SprintInput{Name: name}, 201))
	}
	mine, other := sprint("ONE", "Sprint 1"), sprint("TWO", "Elsewhere")
	start, due, pts, tooMany := "2026-03-02", "2026-03-06", 3.0, 10001.0
	in := IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Planned", StartDate: &start, DueDate: &due, StoryPoints: &pts, SprintID: mine.ID}
	is := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", in, 201))
	if is.StartDate != start || is.StoryPoints == nil || *is.StoryPoints != 3 || is.SprintID != mine.ID || is.SprintName != "Sprint 1" {
		t.Fatalf("created %+v", is)
	}
	history := decode[[]Change](t, h.call(admin, "GET", "/api/work/issues/"+is.Key+"/history", nil, 200))
	if !slices.ContainsFunc(history, func(c Change) bool { return c.Field == "sprint" && c.To == "Sprint 1" }) {
		t.Errorf("history %+v", history)
	}

	bad := in
	bad.StartDate, bad.DueDate = &due, &start
	h.call(admin, "POST", "/api/work/issues", bad, 400)
	bad = in
	bad.StoryPoints = &tooMany
	h.call(admin, "POST", "/api/work/issues", bad, 400)
	bad = in
	bad.SprintID = other.ID
	h.call(admin, "POST", "/api/work/issues", bad, 400)

	// A sprint needs Edit Issues; a started one also Manage Sprints.
	h.call(op, "POST", "/api/work/issues", in, 403)
	allow("browse", "create", "edit")
	h.call(op, "POST", "/api/work/issues", in, 201)
	h.call(admin, "POST", "/api/work/sprints/"+mine.ID+"/start", map[string]any{"version": decode[Sprint](t, h.call(admin, "GET", "/api/work/sprints/"+mine.ID, nil, 200)).Version}, 200)
	h.call(op, "POST", "/api/work/issues", in, 403)
	allow("browse", "create", "edit", "sprints")
	late := decode[Issue](t, h.call(op, "POST", "/api/work/issues", in, 201))
	var added int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_sprint_events WHERE issue_id::text=$1 AND kind='added' AND points=3`, late.ID).Scan(&added); err != nil || added != 1 {
		t.Errorf("scope change of the started sprint: %d, %v", added, err)
	}
	// Refused creations left nothing behind.
	if list := decode[IssuePage](t, h.call(admin, "GET", "/api/work/issues?project=ONE", nil, 200)); list.Total != 3 {
		t.Errorf("%d issues, want 3", list.Total)
	}
}

// The history names components, versions and parents, not their ids.
func TestHistoryNames(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "scrum"}, 201)
	types := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		types[x.Name] = x.ID
	}
	api := decode[Component](t, h.call(admin, "POST", "/api/work/projects/ONE/components", map[string]any{"name": "API"}, 201))
	one := decode[Version](t, h.call(admin, "POST", "/api/work/projects/ONE/versions", map[string]any{"name": "1.0"}, 201))
	epic := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: types["Epic"], Summary: "Pay"}, 201))
	is := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: types["Task"], Summary: "Charge"}, 201))
	h.call(admin, "PUT", "/api/work/issues/"+is.Key, map[string]any{"revision": is.Revision, "typeId": types["Bug"], "parentId": epic.Key,
		"componentIds": []string{api.ID}, "fixVersionIds": []string{one.ID}, "affectedVersionIds": []string{one.ID}}, 200)
	got := map[string]string{}
	for _, c := range decode[[]Change](t, h.call(admin, "GET", "/api/work/issues/"+is.Key+"/history", nil, 200)) {
		got[c.Field] = c.From + ">" + c.To
	}
	for field, want := range map[string]string{"type": "Task>Bug", "parent": ">" + epic.Key, "components": ">API", "fixVersions": ">1.0", "affectedVersions": ">1.0"} {
		if got[field] != want {
			t.Errorf("%s: %q, want %q", field, got[field], want)
		}
	}
}
