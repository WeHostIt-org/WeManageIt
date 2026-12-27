package work

import (
	"slices"
	"strings"
	"testing"
)

// TestPermissionParts: a wide permission gives what it always gave, a part
// gives itself alone, and Administer gives all.
func TestPermissionParts(t *testing.T) {
	v := Viewer{UserID: "u1"}
	can := func(perms ...string) Can {
		return Evaluate(v, "", []Rule{{PrincipalKind: "user", PrincipalID: "u1", Permissions: append([]string{"browse"}, perms...)}})
	}
	if c := can("edit", "comment"); !c["attach"] || !c["link"] || !c["log_work"] || !c["schedule"] || !c["edit_fields"] || !c["edit_own_comments"] || c["edit_all_comments"] || c["versions"] {
		t.Errorf("edit and comment: %v", c.List())
	}
	if c := can("attach"); c["edit"] || c["edit_fields"] || c["link"] || !slices.Equal(c.List(), []string{"browse", "attach"}) {
		t.Errorf("attach: %v", c.List())
	}
	if c := can("administer"); len(c.List()) != len(Permissions) {
		t.Errorf("administer: %v", c.List())
	}
	for wide, parts := range permissionParts {
		for _, p := range append(slices.Clone(parts), wide) {
			if !knownPermission(p) {
				t.Errorf("%s names %s, which is no permission", wide, p)
			}
		}
	}
	// The reporter and the assignee hold more on their own issues, once they
	// may browse the project.
	own := []Rule{{PrincipalKind: "reporter", Permissions: []string{"comment", "administer"}}, {PrincipalKind: "assignee", Permissions: []string{"transition"}}}
	base := Evaluate(v, "", append(own, Rule{PrincipalKind: "everyone", Permissions: []string{"browse"}}))
	if len(base.List()) != 1 {
		t.Errorf("in the project: %v", base.List())
	}
	if c := base.OnIssue(v, own, "u1", "u2"); !c["add_comments"] || c["transition"] || c["administer"] || base["comment"] {
		t.Errorf("reported: %v", c.List())
	}
	if c := base.OnIssue(v, own, "u2", "u1"); c["comment"] || !c["transition"] {
		t.Errorf("assigned: %v", c.List())
	}
	if c := (Can{}).OnIssue(v, own, "u1", "u1"); len(c) != 0 {
		t.Errorf("without browse: %v", c.List())
	}
}

// TestRoles: roles are shared names with their own people in each project,
// rules give them rights, and a person holds more on their own issues.
func TestRoles(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	dev := h.person("dana", "operator", "")
	guest := h.person("gus", "operator", "")
	for _, k := range []string{"ONE", "TWO"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: k, Name: k, Template: "kanban"}, 201)
	}
	h.call(dev, "POST", "/api/work/roles", RoleInput{Name: "Developer"}, 403)
	role := decode[map[string]string](t, h.call(admin, "POST", "/api/work/roles", RoleInput{Name: "Developer"}, 201))["id"]
	h.call(admin, "POST", "/api/work/roles", RoleInput{Name: "developer"}, 409)

	put := func(key string, want int, rules ...Rule) []byte {
		t.Helper()
		now := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
		return h.call(admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: now.Fingerprint, Rules: rules}, want)
	}
	put("ONE", 400, Rule{PrincipalKind: "reporter", Permissions: []string{"create"}})
	put("ONE", 400, Rule{PrincipalKind: "role", PrincipalID: admin.id, Permissions: []string{"browse"}})
	rules := []Rule{
		{PrincipalKind: "role", PrincipalID: role, Permissions: []string{"browse", "create", "attach", "add_comments", "schedule", "components"}},
		{PrincipalKind: "user", PrincipalID: guest.id, Permissions: []string{"browse"}},
		{PrincipalKind: "reporter", Permissions: []string{"edit_fields", "edit_own_comments"}},
		{PrincipalKind: "assignee", Permissions: []string{"transition", "add_comments"}}}
	for _, k := range []string{"ONE", "TWO"} {
		put(k, 200, rules...)
	}
	h.call(dev, "GET", "/api/work/projects/ONE", nil, 404)
	held := []RoleMember{{Kind: "user", ID: dev.id}}
	h.call(admin, "PUT", "/api/work/projects/ONE/roles/"+role, RoleMembersInput{Members: held}, 200)
	h.call(admin, "PUT", "/api/work/projects/ONE/roles/"+role, RoleMembersInput{Members: nil}, 409)
	h.call(dev, "GET", "/api/work/projects/ONE", nil, 200)
	h.call(dev, "GET", "/api/work/projects/TWO", nil, 404)
	h.call(dev, "GET", "/api/work/projects/ONE/roles", nil, 403)
	h.call(dev, "POST", "/api/work/projects/ONE/components", ComponentInput{Name: "Web"}, 201)
	h.call(dev, "POST", "/api/work/projects/ONE/versions", VersionInput{Name: "1"}, 403)

	// Their own issue's fields, no one else's; dates and comments on all.
	task := typeNamed(t, h, admin, "Task")
	mine := decode[Issue](t, h.call(dev, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Mine"}, 201))
	theirs := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "ONE", TypeID: task, Summary: "Theirs"}, 201))
	if !slices.Contains(mine.Can, "edit_fields") || slices.Contains(mine.Can, "transition") {
		t.Errorf("mine: %v", mine.Can)
	}
	h.call(dev, "PUT", "/api/work/issues/"+mine.Key, map[string]any{"revision": mine.Revision, "summary": "Mine, renamed"}, 200)
	h.call(dev, "PUT", "/api/work/issues/"+theirs.Key, map[string]any{"revision": theirs.Revision, "summary": "No"}, 403)
	h.call(dev, "PUT", "/api/work/issues/"+theirs.Key, map[string]any{"revision": theirs.Revision, "dueDate": "2031-01-02", "summary": "No"}, 403)
	h.call(dev, "PUT", "/api/work/issues/"+theirs.Key, map[string]any{"revision": theirs.Revision, "dueDate": "2031-01-02"}, 200)
	h.call(dev, "PUT", "/api/work/issues/"+mine.Key, map[string]any{"revision": mine.Revision + 1, "reporterId": admin.id}, 403)
	c := decode[Comment](t, h.call(dev, "POST", "/api/work/issues/"+mine.Key+"/comments", CommentInput{Body: "Hi", Visibility: "public"}, 201))
	if !c.CanEdit || c.CanDelete {
		t.Errorf("own comment: %+v", c)
	}
	h.call(dev, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "Hello", Visibility: "public"}, 200)
	h.call(dev, "DELETE", "/api/work/comments/"+c.ID, nil, 403)
	h.call(guest, "POST", "/api/work/issues/"+theirs.Key+"/comments", CommentInput{Body: "Hi", Visibility: "public"}, 403)
	now := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+theirs.Key, nil, 200))
	h.call(admin, "PUT", "/api/work/issues/"+theirs.Key, map[string]any{"revision": now.Revision, "assigneeId": guest.id}, 200)
	h.call(guest, "POST", "/api/work/issues/"+theirs.Key+"/comments", CommentInput{Body: "Hi", Visibility: "public"}, 201)

	// The preview says why.
	why := map[string]string{}
	for _, x := range decode[RulesPreview](t, h.call(admin, "POST", "/api/work/projects/ONE/rules/preview", RulesPreviewInput{UserID: dev.id, Rules: append(rules, Rule{PrincipalKind: "everyone", Permissions: []string{"browse", "edit"}})}, 200)).Rights {
		why[x.Permission] = x.Why
	}
	if !strings.Contains(why["create"], "the role ") || !strings.Contains(why["link"], "Included in Edit Issues") || why["edit_own_comments"] != "Only on issues they reported" {
		t.Errorf("why: %v", why)
	}

	h.call(admin, "DELETE", "/api/work/roles/"+role, nil, 409)
	h.call(admin, "PUT", "/api/work/roles/"+role, RoleInput{Name: "Engineer"}, 200)
	if got := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200)).Rules; !slices.ContainsFunc(got, func(r Rule) bool { return r.PrincipalName == "Engineer" }) {
		t.Errorf("renamed: %+v", got)
	}
	put("ONE", 200)
	put("TWO", 200)
	h.call(admin, "DELETE", "/api/work/roles/"+role, nil, 204)
}
