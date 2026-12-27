package work

import (
	"slices"
	"strings"
	"testing"
)

func typeNamed(t *testing.T, h *harness, u person, name string) string {
	t.Helper()
	for _, x := range decode[[]IssueType](t, h.call(u, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == name {
			return x.ID
		}
	}
	t.Fatal("no issue type " + name)
	return ""
}

// TestBuiltinTemplates: what a template names exists, and its views are
// tabs of a project.
func TestBuiltinTemplates(t *testing.T) {
	seen := map[string]bool{}
	for _, b := range builtinTemplates {
		if seen[b.id] || seen[b.name] || !slices.Contains([]string{"list", "board", "backlog", "timeline", "calendar", "queues"}, b.view) {
			t.Errorf("%s: used twice, or opens on %q", b.id, b.view)
		}
		seen[b.id], seen[b.name] = true, true
		if b.view == "backlog" && b.board != "scrum" || b.view == "queues" && !b.desk || len(b.requests) > 0 && !b.desk {
			t.Errorf("%s opens on a tab it does not have", b.id)
		}
		if _, ok := builtinOf(b.workflow); !ok {
			t.Errorf("%s: no workflow %s", b.id, b.workflow)
		}
		for _, f := range b.fields {
			if !slices.Contains(FieldTypes, f.kind) || f.kind == "select" && len(f.options) < 2 {
				t.Errorf("%s: field %+v", b.id, f)
			}
		}
		for _, q := range b.requests {
			if !slices.Contains(b.types, q.issueType) {
				t.Errorf("%s: %s makes a %s", b.id, q.name, q.issueType)
			}
		}
	}
	for _, ty := range templateTypes {
		if !iconPattern.MatchString(ty.Icon) || !slices.ContainsFunc(builtinTemplates, func(b builtinTemplate) bool { return slices.Contains(b.types, ty.Name) }) {
			t.Errorf("issue type %s is not used, or has no icon", ty.Name)
		}
	}
	for _, w := range templateWorkflows {
		if !slices.ContainsFunc(builtinTemplates, func(b builtinTemplate) bool { return b.workflow == w.key }) {
			t.Errorf("workflow %s is not used", w.key)
		}
	}
}

// TestTemplateParts: a template brings its types, workflow, fields and
// request types once, and shares them between its projects only.
func TestTemplateParts(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	before := len(decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)))
	one := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "BUY", Name: "Buying", Template: "procurement"}, 201))
	two := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "BUYB", Name: "Buying More", Template: "procurement"}, 201))
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "PLN", Name: "Plain", Template: "tasks"}, 201)
	if n := len(decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))); n != before+1 {
		t.Fatalf("%d issue types, want one more than %d", n, before)
	}
	found := 0
	for _, f := range decode[[]Field](t, h.call(admin, "GET", "/api/work/fields", nil, 200)) {
		if slices.Contains([]string{"Supplier", "Cost", "Delivery Date"}, f.Name) {
			found++
			if len(f.ProjectIDs) != 2 || !slices.Contains(f.ProjectIDs, one.ID) || !slices.Contains(f.ProjectIDs, two.ID) {
				t.Errorf("%s is in %v", f.Name, f.ProjectIDs)
			}
		}
	}
	if found != 3 {
		t.Errorf("%d fields, want 3", found)
	}
	// A purchase cannot skip its approval.
	is := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "BUY", TypeID: typeNamed(t, h, admin, "Purchase"), Summary: "Chairs"}, 201))
	if is.StatusName != "Requested" {
		t.Errorf("a purchase starts as %s", is.StatusName)
	}

	desk := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ITS", Name: "IT", Template: "it-service"}, 201))
	reqs := decode[[]RequestType](t, h.call(admin, "GET", "/api/work/projects/ITS/request-types", nil, 200))
	if !desk.Desk || len(reqs) != 5 || reqs[0].Name != "Report a Problem" || reqs[0].TypeID != typeNamed(t, h, admin, "Incident") {
		t.Errorf("request types %+v", reqs)
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "NOPE", Name: "Nope", Template: "nothing"}, 400)
}

// TestSavedTemplates: a project's set-up starts another project, without
// its people, and only those who may see and change it.
func TestSavedTemplates(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	viewer := h.person("vera", "viewer", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SRC", Name: "Source", Template: "general-desk", Icon: "rocket", Category: "Ops"}, 201)
	comp := decode[Component](t, h.call(admin, "POST", "/api/work/projects/SRC/components", ComponentInput{Name: "Front", Description: "The front", LeadID: admin.id}, 201))
	b := decode[[]Board](t, h.call(admin, "GET", "/api/work/boards?project=SRC", nil, 200))[0]
	b.Config.Filter = "project = SRC AND priority = high"
	b.Config.QuickFilters = []QuickFilter{{Name: "Front", Field: "component", Value: comp.ID}}
	h.call(admin, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: "Triage", Config: &b.Config, Version: b.Version}, 200)

	h.call(viewer, "GET", "/api/work/project-templates", nil, 403)
	h.call(op, "POST", "/api/work/project-templates", ProjectTemplateInput{Project: "SRC", Name: "Mine"}, 404)
	h.call(admin, "POST", "/api/work/project-templates", ProjectTemplateInput{Project: "SRC"}, 400)
	saved := decode[ProjectTemplate](t, h.call(admin, "POST", "/api/work/project-templates", ProjectTemplateInput{Project: "SRC", Name: "Our Desk", Description: "How we do it"}, 201))
	if saved.Group != savedGroup || !saved.Desk || !saved.CanRemove || len(saved.IssueTypes) != 3 || len(saved.Requests) != 2 || len(saved.Statuses) == 0 {
		t.Errorf("saved %+v", saved)
	}
	h.call(admin, "POST", "/api/work/project-templates", ProjectTemplateInput{Project: "SRC", Name: "our desk"}, 409)
	list := decode[[]ProjectTemplate](t, h.call(op, "GET", "/api/work/project-templates", nil, 200))
	if len(list) != len(builtinTemplates)+1 || list[0].Name != "Our Desk" || list[0].CanRemove {
		t.Errorf("%d templates, first %+v", len(list), list[0])
	}

	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "CPY", Name: "Copy", Template: saved.ID}, 201))
	if !p.Desk || p.Template != "general-desk" || p.Icon != "rocket" || p.Category != "Ops" || p.View != "queues" || len(p.IssueTypeIDs) != 3 {
		t.Errorf("copy %+v", p)
	}
	comps := decode[[]Component](t, h.call(admin, "GET", "/api/work/projects/CPY/components", nil, 200))
	if len(comps) != 1 || comps[0].Name != "Front" || comps[0].LeadID != "" || comps[0].ID == comp.ID {
		t.Fatalf("components %+v", comps)
	}
	boards := decode[[]Board](t, h.call(admin, "GET", "/api/work/boards?project=CPY", nil, 200))
	if len(boards) != 1 || boards[0].Name != "Triage" || !strings.Contains(boards[0].Config.Filter, "project = CPY") || boards[0].Config.QuickFilters[0].Value != comps[0].ID {
		t.Errorf("boards %+v", boards)
	}
	h.call(admin, "GET", "/api/work/boards/"+boards[0].ID+"/cards", nil, 200)
	if n := len(decode[[]RequestType](t, h.call(admin, "GET", "/api/work/projects/CPY/request-types", nil, 200))); n != 2 {
		t.Errorf("%d request types", n)
	}
	was := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/SRC/workflows", nil, 200))
	if now := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/CPY/workflows", nil, 200)); now.Default != was.Default {
		t.Errorf("workflow %s, want %s", now.Default, was.Default)
	}

	h.call(op, "DELETE", "/api/work/project-templates/"+saved.ID, nil, 403)
	h.call(admin, "DELETE", "/api/work/project-templates/"+saved.ID, nil, 204)
	h.call(admin, "DELETE", "/api/work/project-templates/"+saved.ID, nil, 404)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "GONE", Name: "Gone", Template: saved.ID}, 400)
}
