package work

import (
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestCommentLimits checks that a limited comment exists only for the
// people it lets in, on every route that reads or changes it.
func TestCommentLimits(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	ines := h.person("ines", "operator", "")
	omar := h.person("omar", "operator", "")
	vic := h.person("vic", "operator", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	var task string
	for _, ty := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if ty.Name == "Task" {
			task = ty.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "LIM", Name: "Limits", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/LIM/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/LIM/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: ines.id, Permissions: []string{"browse", "edit", "comment"}},
		{PrincipalKind: "user", PrincipalID: omar.id, Permissions: []string{"browse", "edit", "comment"}},
		{PrincipalKind: "user", PrincipalID: vic.id, Permissions: []string{"browse", "comment"}}}}, 200)
	issue := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "LIM", TypeID: task, Summary: "Quiet"}, 201))
	group := platform.ID()
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_groups(tenant_id,id,name) VALUES($1,$2,'Responders')`, tenantOf(h.ctx), group); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_group_members(tenant_id,group_id,user_id) VALUES($1,$2,$3)`, tenantOf(h.ctx), group, ines.id); err != nil {
		t.Fatal(err)
	}
	path := "/api/work/issues/" + issue.Key + "/comments"

	limits := decode[[]CommentLimit](t, h.call(ines, "GET", "/api/work/projects/LIM/comment-limits", nil, 200))
	if len(limits) != 2 || limits[0].ID != "edit" || limits[1].ID != group {
		t.Fatalf("limits offered %+v", limits)
	}
	for _, who := range []person{stranger, other} {
		h.call(who, "GET", "/api/work/projects/LIM/comment-limits", nil, 404)
		h.call(who, "GET", "/api/work/projects/LIM/templates", nil, 404)
		h.call(who, "POST", "/api/work/projects/LIM/templates", IssueTemplateInput{Name: "x"}, 404)
	}
	mine := &CommentLimit{Kind: "group", ID: group}
	h.call(omar, "POST", path, CommentInput{Body: "x", Limit: mine}, 400)
	h.call(ines, "POST", path, CommentInput{Body: "x", Limit: &CommentLimit{Kind: "permission", ID: "administer"}}, 400)
	h.call(ines, "POST", path, CommentInput{Body: "x", Visibility: "public", Limit: mine}, 400)

	h.mu.Lock()
	h.notice = nil
	h.mu.Unlock()
	c := decode[Comment](t, h.call(ines, "POST", path, CommentInput{Body: "Hush @omar", Limit: mine}, 201))
	if c.Limit.Name != "Responders" {
		t.Fatalf("limit %+v", c.Limit)
	}
	h.mu.Lock()
	for _, n := range h.notice {
		t.Errorf("a limited comment told %+v", n)
	}
	h.mu.Unlock()
	if got := string(h.call(omar, "GET", path, nil, 200)); strings.Contains(got, "Hush") {
		t.Fatal("someone outside the group reads the comment")
	}
	for _, who := range []person{omar, vic, stranger, other} {
		h.call(who, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "mine now"}, 404)
		h.call(who, "DELETE", "/api/work/comments/"+c.ID, nil, 404)
		h.call(who, "POST", "/api/work/comments/"+c.ID+"/reactions", ReactionInput{Emoji: "eyes"}, 404)
	}
	for _, who := range []person{ines, admin} {
		if got := string(h.call(who, "GET", path, nil, 200)); !strings.Contains(got, "Hush") {
			t.Fatal("someone the limit lets in does not read the comment")
		}
	}
	// An edit that names no limit keeps it; a limited comment is not public.
	if c = decode[Comment](t, h.call(ines, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "Hush now"}, 200)); c.Limit.ID != group {
		t.Fatalf("an edit dropped the limit: %+v", c)
	}
	h.call(ines, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "Hush", Visibility: "public"}, 400)
	h.call(ines, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "Hush now", Limit: &CommentLimit{Kind: "permission", ID: "edit"}}, 200)
	if got := string(h.call(omar, "GET", path, nil, 200)); !strings.Contains(got, "Hush") {
		t.Fatal("a person with the right does not read the comment")
	}
	if got := string(h.call(vic, "GET", path, nil, 200)); strings.Contains(got, "Hush") {
		t.Fatal("a person without the right reads the comment")
	}
	h.call(ines, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "Open now", Limit: &CommentLimit{}}, 200)
	if got := string(h.call(vic, "GET", path, nil, 200)); !strings.Contains(got, "Open now") {
		t.Fatal("a comment without a limit is hidden")
	}
}

// TestIssueTemplates checks who manages templates and what they may hold.
func TestIssueTemplates(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	otto := h.person("otto", "operator", "")
	other := h.person("tina", "admin", "2")
	var bug string
	for _, ty := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if ty.Name == "Bug" {
			bug = ty.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "TPL", Name: "Templates", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/TPL/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/TPL/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: otto.id, Permissions: []string{"browse", "create"}}}}, 200)
	path := "/api/work/projects/TPL/templates"
	in := IssueTemplateInput{Name: "Bug Report", TypeID: bug, Content: TemplateContent{Description: "## Steps\n\n1. ", Priority: "high", Labels: []string{"triage"}}}
	h.call(otto, "POST", path, in, 403)
	x := decode[IssueTemplate](t, h.call(admin, "POST", path, in, 201))
	in.Name = "bug report"
	h.call(admin, "POST", path, in, 409)
	h.call(admin, "POST", path, IssueTemplateInput{Name: "Bad", TypeID: platform.ID()}, 400)
	h.call(admin, "POST", path, IssueTemplateInput{Name: "Bad", Content: TemplateContent{Priority: "urgent"}}, 400)
	h.call(admin, "POST", path, IssueTemplateInput{Name: "Bad", Content: TemplateContent{Fields: map[string]any{platform.ID(): 1}}}, 400)
	if got := decode[[]IssueTemplate](t, h.call(otto, "GET", path, nil, 200)); len(got) != 1 || got[0].Content.Priority != "high" || got[0].Content.Labels[0] != "triage" {
		t.Fatalf("templates %+v", got)
	}
	h.call(otto, "PUT", "/api/work/templates/"+x.ID, IssueTemplateInput{Name: "Mine", Version: 1}, 403)
	h.call(other, "PUT", "/api/work/templates/"+x.ID, IssueTemplateInput{Name: "Mine", Version: 1}, 404)
	if x = decode[IssueTemplate](t, h.call(admin, "PUT", "/api/work/templates/"+x.ID, IssueTemplateInput{Name: "Bug", Archived: true, Version: 1}, 200)); !x.Archived || x.TypeID != "" || x.Version != 2 {
		t.Fatalf("changed template %+v", x)
	}
	h.call(admin, "PUT", "/api/work/templates/"+x.ID, IssueTemplateInput{Name: "Stale", Version: 1}, 409)
}
