package work

import (
	"slices"
	"testing"
)

// TestCustomProject: Create Project's custom choice makes just what was
// asked for, as the project's own, and cards move freely in it.
func TestCustomProject(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lee", "operator", "")
	shared := len(decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200)))
	setup := func(edit func(*CustomProject)) ProjectInput {
		c := CustomProject{IssueTypes: []TemplateType{{Name: "Task"}, {Name: "idea"}}, View: "list",
			Statuses: []TemplateStatus{{"Ideas", "todo"}, {"Doing", "in_progress"}, {"Done", "done"}},
			Fields:   []CustomProjectField{{Name: "Room", Type: "select", Options: []string{"Kitchen", "厨房", "浴室"}}, {Name: "Cost", Type: "money"}}}
		if edit != nil {
			edit(&c)
		}
		return ProjectInput{Key: "HOME", Name: "Home", Template: "custom", Custom: &c}
	}
	for name, edit := range map[string]func(*CustomProject){
		"no types":         func(c *CustomProject) { c.IssueTypes = nil },
		"sub-tasks alone":  func(c *CustomProject) { c.IssueTypes = []TemplateType{{Name: "Sub-task"}} },
		"a type twice":     func(c *CustomProject) { c.IssueTypes = append(c.IssueTypes, TemplateType{Name: "TASK"}) },
		"no statuses":      func(c *CustomProject) { c.Statuses = nil },
		"a status twice":   func(c *CustomProject) { c.Statuses = append(c.Statuses, TemplateStatus{"doing", "done"}) },
		"a status unnamed": func(c *CustomProject) { c.Statuses[0].Name = " " },
		"a wrong category": func(c *CustomProject) { c.Statuses[0].Category = "later" },
		"no choices":       func(c *CustomProject) { c.Fields[0].Options = nil },
		"a field twice":    func(c *CustomProject) { c.Fields[1].Name = "room" },
		"a formula":        func(c *CustomProject) { c.Fields[1].Type = "calculated" },
		"no backlog":       func(c *CustomProject) { c.View = "backlog" },
		"no queues":        func(c *CustomProject) { c.View = "queues" },
	} {
		t.Log(name)
		h.call(lead, "POST", "/api/work/projects", setup(edit), 400)
	}
	h.call(lead, "POST", "/api/work/projects", ProjectInput{Key: "HOME", Name: "Home", Template: "custom"}, 400)
	wrong := setup(nil)
	wrong.Template = "kanban"
	h.call(lead, "POST", "/api/work/projects", wrong, 400)
	own := func(c *CustomProject) {
		c.IssueTypes = append(c.IssueTypes, TemplateType{Name: "Room Plan", Icon: "package"})
	}
	h.call(lead, "POST", "/api/work/projects", setup(own), 403)

	p := decode[Project](t, h.call(lead, "POST", "/api/work/projects", setup(nil), 201))
	if p.Template != "custom" || p.TemplateName != "Custom" || p.View != "list" || !p.FreeMoves || p.Desk || len(p.IssueTypeIDs) != 2 || p.IssueTypeIDs[1] != typeNamed(t, h, admin, "Idea") {
		t.Errorf("project %+v", p)
	}
	statuses := decode[[]Status](t, h.call(lead, "GET", "/api/work/statuses", nil, 200))
	mine := slices.DeleteFunc(slices.Clone(statuses), func(s Status) bool { return s.OwnerID != p.ID })
	if len(statuses) != shared+3 || len(mine) != 3 {
		t.Fatalf("%d statuses, %d of them its own", len(statuses), len(mine))
	}
	fields := decode[[]Field](t, h.call(lead, "GET", "/api/work/fields", nil, 200))
	if n := len(slices.DeleteFunc(fields, func(f Field) bool { return f.OwnerID != p.ID || f.Type == "select" && len(f.Options) != 3 })); n != 2 {
		t.Errorf("%d fields of its own", n)
	}
	boards := decode[[]Board](t, h.call(lead, "GET", "/api/work/boards?project=HOME", nil, 200))
	if len(boards) != 1 || boards[0].Kind != "kanban" || len(boards[0].Config.Columns) != 3 || boards[0].Config.Columns[0].Name != "Ideas" {
		t.Errorf("boards %+v", boards)
	}
	x := decode[Issue](t, h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "HOME", TypeID: typeNamed(t, h, admin, "Idea"), Summary: "Skylight"}, 201))
	if x.StatusName != "Ideas" {
		t.Errorf("starts in %s", x.StatusName)
	}

	// Administrators bring new types; sprints and the portal can be on.
	full := setup(own)
	off := false
	full.Key, full.Custom.Board, full.Custom.View, full.Custom.Desk, full.Custom.FreeMoves = "FULL", "scrum", "backlog", true, &off
	q := decode[Project](t, h.call(admin, "POST", "/api/work/projects", full, 201))
	if q.View != "backlog" || !q.Desk || q.FreeMoves || len(q.IssueTypeIDs) != 3 || q.IssueTypeIDs[2] != typeNamed(t, h, admin, "Room Plan") {
		t.Errorf("project %+v", q)
	}

	// Saved as a template, it gives the next project the same.
	tpl := decode[ProjectTemplate](t, h.call(lead, "POST", "/api/work/project-templates", ProjectTemplateInput{Name: "Homes", Project: "HOME"}, 201))
	if tpl.View != "list" || len(tpl.Statuses) != 3 {
		t.Errorf("template %+v", tpl)
	}
	again := decode[Project](t, h.call(lead, "POST", "/api/work/projects", ProjectInput{Key: "HOMEB", Name: "Home B", Template: tpl.ID}, 201))
	if again.View != "list" || !again.FreeMoves || again.TemplateName != "Custom" {
		t.Errorf("copy %+v", again)
	}
}
