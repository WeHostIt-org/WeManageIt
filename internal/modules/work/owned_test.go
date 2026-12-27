package work

import (
	"slices"
	"testing"
)

// TestOwnedSetup: a project's administrators run statuses, fields and
// workflows of its own, which no other project sees or uses, and a template
// gives a new project copies of them.
func TestOwnedSetup(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lee", "operator", "")
	other := h.person("omar", "operator", "")
	one := decode[Project](t, h.call(lead, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "kanban"}, 201))
	two := decode[Project](t, h.call(other, "POST", "/api/work/projects", ProjectInput{Key: "TWO", Name: "Two", Template: "kanban"}, 201))
	id := func(raw []byte) string { return decode[map[string]any](t, raw)["id"].(string) }

	// Statuses: a name may repeat a shared one's, not another of its own.
	h.call(lead, "POST", "/api/work/statuses", StatusInput{Name: "Tasting", Category: "in_progress"}, 403)
	h.call(lead, "POST", "/api/work/statuses", StatusInput{Name: "Tasting", Category: "in_progress", OwnerID: two.ID}, 404)
	tasting := id(h.call(lead, "POST", "/api/work/statuses", StatusInput{Name: "Tasting", Category: "in_progress", OwnerID: one.ID}, 201))
	h.call(lead, "POST", "/api/work/statuses", StatusInput{Name: "tasting", Category: "done", OwnerID: one.ID}, 409)
	h.call(lead, "POST", "/api/work/statuses", StatusInput{Name: "Done", Category: "done", OwnerID: one.ID}, 201)
	h.call(other, "PUT", "/api/work/statuses/"+tasting, StatusInput{Name: "Mine", Category: "done"}, 404)
	h.call(lead, "PUT", "/api/work/statuses/"+tasting, StatusInput{Name: "Taste Test", Category: "in_progress"}, 200)
	statuses := func(who person) []Status {
		return decode[[]Status](t, h.call(who, "GET", "/api/work/statuses", nil, 200))
	}
	has := func(l []Status) bool {
		return slices.ContainsFunc(l, func(s Status) bool { return s.ID == tasting && s.OwnerID == one.ID })
	}
	if !has(statuses(lead)) || has(statuses(other)) || !has(statuses(admin)) {
		t.Error("only those who browse the project see its statuses")
	}
	shared := statuses(other)
	todo := shared[slices.IndexFunc(shared, func(s Status) bool { return s.Category == "todo" })].ID

	// A field of its own is in its project alone.
	h.call(lead, "POST", "/api/work/fields", FieldInput{Name: "Spice", Type: "number"}, 403)
	spice := id(h.call(lead, "POST", "/api/work/fields", FieldInput{Name: "Spice", Type: "number", OwnerID: one.ID, ProjectIDs: []string{two.ID}}, 201))
	fields := decode[[]Field](t, h.call(lead, "GET", "/api/work/fields", nil, 200))
	f := fields[slices.IndexFunc(fields, func(f Field) bool { return f.ID == spice })]
	if !slices.Equal(f.ProjectIDs, []string{one.ID}) || f.OwnerID != one.ID {
		t.Errorf("field: %+v", f)
	}
	h.call(other, "PUT", "/api/work/fields/"+spice, FieldInput{Name: "Mine", Type: "number", Version: f.Version}, 404)
	h.call(lead, "PUT", "/api/work/fields/"+spice, FieldInput{Name: "Heat", Type: "number", Version: f.Version}, 200)

	// A workflow of its own uses its statuses and the shared ones.
	h.call(lead, "POST", "/api/work/workflows", WorkflowInput{Name: "Kitchen"}, 403)
	wf := decode[Workflow](t, h.call(lead, "POST", "/api/work/workflows", WorkflowInput{Name: "Kitchen", OwnerID: one.ID}, 201))
	def := Definition{Statuses: []string{todo, tasting}, Initial: todo, Transitions: []Transition{{ID: "taste", Name: "Taste", Global: true, To: tasting}}}
	hook := def
	hook.Transitions = []Transition{{ID: "taste", Name: "Taste", Global: true, To: tasting, Actions: []Step{{Type: "webhook", URL: "https://example.com/x"}}}}
	h.call(lead, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: hook, Version: wf.Version}, 403)
	wf = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: hook, Version: wf.Version}, 200))
	wf = decode[Workflow](t, h.call(lead, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: hook, Version: wf.Version}, 200))
	wf = decode[Workflow](t, h.call(lead, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 200))
	h.call(other, "GET", "/api/work/workflows/"+wf.ID, nil, 403)
	h.call(lead, "GET", "/api/work/workflows/"+wf.ID, nil, 200)
	h.call(other, "PUT", "/api/work/projects/TWO/workflows", ProjectWorkflows{Default: wf.ID}, 400)
	h.call(lead, "PUT", "/api/work/projects/ONE/workflows", ProjectWorkflows{Default: wf.ID}, 200)
	// A shared workflow takes no project's status.
	common := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Common"}, 201))
	h.call(admin, "PUT", "/api/work/workflows/"+common.ID+"/draft", DraftInput{Definition: def, Version: common.Version}, 400)
	h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Copy", CopyFrom: wf.ID}, 400)
	h.call(admin, "POST", "/api/work/schemes", SchemeInput{Name: "All", FromProject: "ONE", Include: []string{"workflows"}}, 409)

	// Issues use them, and a search finds them by the status's name.
	task := typeNamed(t, h, admin, "Task")
	x := decode[Issue](t, h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Soup"}, 201))
	if x.StatusID != todo {
		t.Errorf("starts in %s", x.StatusName)
	}
	h.call(lead, "PUT", "/api/work/issues/"+x.Key, map[string]any{"revision": x.Revision, "fields": map[string]any{spice: 3}}, 200)

	// A template of the project gives copies, without what reaches outside.
	tpl := decode[ProjectTemplate](t, h.call(lead, "POST", "/api/work/project-templates", ProjectTemplateInput{Name: "Kitchen", Project: "ONE"}, 201))
	three := decode[Project](t, h.call(lead, "POST", "/api/work/projects", ProjectInput{Key: "THREE", Name: "Three", Template: tpl.ID}, 201))
	flows := decode[ProjectWorkflows](t, h.call(lead, "GET", "/api/work/projects/THREE/workflows", nil, 200))
	copied := decode[Workflow](t, h.call(lead, "GET", "/api/work/workflows/"+flows.Default, nil, 200))
	if copied.ID == wf.ID || copied.Name != "Kitchen" || copied.OwnerID != three.ID || len(copied.Definition.Transitions[0].Actions) != 0 || slices.Contains(copied.Definition.Statuses, tasting) {
		t.Errorf("copy: %+v", copied)
	}
	y := decode[Issue](t, h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "THREE", TypeID: task, Summary: "Bread"}, 201))
	if y.StatusID != todo {
		t.Errorf("the copy starts in %s", y.StatusName)
	}
	h.call(lead, "PUT", "/api/work/statuses/"+copied.Definition.Statuses[1], StatusInput{Name: "Proving", Category: "in_progress"}, 200)
}
