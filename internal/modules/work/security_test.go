package work

import (
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestSecurityLevels: an issue with a level does not exist for people the
// level does not let in, wherever Work reads issues.
func TestSecurityLevels(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	inside := h.person("ines", "operator", "")
	outside := h.person("omar", "operator", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	types := map[string]string{}
	for _, ty := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		types[ty.Name] = ty.ID
	}
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Security", Template: "software"}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/SEC/rules", nil, 200))
	work := []string{"browse", "create", "edit", "assign", "transition", "comment", "delete", "sprints"}
	h.call(admin, "PUT", "/api/work/projects/SEC/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: inside.id, Permissions: work}, {PrincipalKind: "user", PrincipalID: outside.id, Permissions: work}}}, 200)

	path := "/api/work/projects/SEC/security-levels"
	h.call(inside, "POST", path, SecurityLevelInput{Name: "Mine"}, 403)
	h.call(admin, "POST", path, SecurityLevelInput{Name: "Bad", Members: []SecurityMember{{Kind: "user", ID: platform.ID()}}}, 400)
	level := decode[SecurityLevel](t, h.call(admin, "POST", path, SecurityLevelInput{Name: "Responders", Members: []SecurityMember{{Kind: "user", ID: inside.id}}}, 201))
	h.call(admin, "POST", path, SecurityLevelInput{Name: "responders"}, 409)
	if got := decode[[]SecurityLevel](t, h.call(inside, "GET", path, nil, 200)); len(got) != 1 || !got[0].Usable || len(got[0].Members) != 0 {
		t.Fatalf("a member's levels %+v", got)
	}
	if got := decode[[]SecurityLevel](t, h.call(outside, "GET", path, nil, 200)); len(got) != 0 {
		t.Fatalf("an outsider's levels %+v", got)
	}
	for _, who := range []person{stranger, other} {
		h.call(who, "GET", path, nil, 404)
		h.call(who, "POST", path, SecurityLevelInput{Name: "X"}, 404)
		h.call(who, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "X", Version: 1}, 404)
	}
	h.call(outside, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "X", Version: 1}, 403)

	soon := time.Now().UTC().AddDate(0, 0, 2).Format("2006-01-02")
	epic := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Epic"], Summary: "Open epic"}, 201))
	secret := decode[Issue](t, h.call(inside, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Task"], Summary: "Leaked zebra credential", ParentID: epic.Key, SecurityID: level.ID, Labels: []string{"zebra"}, DueDate: &soon}, 201))
	plain := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Task"], Summary: "Plain zebra task", ParentID: epic.Key, DueDate: &soon}, 201))
	if secret.SecurityName != "Responders" || plain.SecurityID != "" {
		t.Fatalf("levels %q %q", secret.SecurityName, plain.SecurityID)
	}
	// Nobody chooses a level that does not let them in.
	h.call(outside, "PUT", "/api/work/issues/"+plain.Key, map[string]any{"revision": plain.Revision, "securityId": level.ID}, 400)
	h.call(outside, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Task"], Summary: "x", SecurityID: level.ID}, 400)
	// A child takes its parent's level.
	sub := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Sub-task"], Summary: "Rotate zebra", ParentID: secret.Key}, 201))
	if sub.SecurityID != level.ID {
		t.Fatalf("a sub-task's level %q", sub.SecurityID)
	}
	h.call(admin, "POST", "/api/work/issues/"+plain.Key+"/links", map[string]any{"typeId": decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200))[0].ID, "issueId": secret.Key}, 201)

	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "SEC", Name: "Flow", Kind: "kanban"}, 201))
	scrum := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "SEC", Name: "Plan", Kind: "scrum"}, 201))
	from, to := time.Now().UTC().Format("2006-01-02"), time.Now().UTC().AddDate(0, 0, 20).Format("2006-01-02")
	reads := []string{
		"/api/work/issues?q=zebra", "/api/work/issues?project=SEC", "/api/work/issues/" + epic.Key, "/api/work/issues/" + plain.Key + "/links",
		"/api/work/search?wql=" + "summary%20~%20zebra", "/api/work/quick?q=zebra", "/api/work/search/export?format=json&wql=project%20%3D%20SEC",
		"/api/work/boards/" + board.ID + "/cards", "/api/work/boards/" + scrum.ID + "/backlog", "/api/work/projects/SEC/summary",
		"/api/work/timeline?level=-1&from=" + from + "&to=" + to, "/api/work/calendar?from=" + from + "&to=" + to,
		"/api/work/issues/" + plain.Key + "/duplicates", "/api/work/issues/" + plain.Key + "/history",
	}
	for _, path := range reads {
		if got := string(h.call(outside, "GET", path, nil, 200)); strings.Contains(got, secret.Key+`"`) || strings.Contains(got, "Leaked") {
			t.Errorf("%s shows a restricted issue: %s", path, Cut(got, 400))
		}
		if strings.HasSuffix(path, "/history") || strings.HasSuffix(path, "/links") || strings.HasSuffix(path, "/duplicates") {
			continue
		}
		if got := string(h.call(inside, "GET", path, nil, 200)); !strings.Contains(got, "Leaked") && !strings.Contains(got, "Plain") && !strings.Contains(got, secret.Key) {
			t.Errorf("%s hides the issue from someone its level lets in: %s", path, Cut(got, 400))
		}
	}
	for _, sub := range []string{"", "/history", "/comments", "/worklogs", "/attachments", "/links", "/transitions"} {
		h.call(outside, "GET", "/api/work/issues/"+secret.Key+sub, nil, 404)
		h.call(outside, "GET", "/api/work/issues/"+secret.ID+sub, nil, 404)
		h.call(other, "GET", "/api/work/issues/"+secret.Key+sub, nil, 404)
		h.call(inside, "GET", "/api/work/issues/"+secret.Key+sub, nil, 200)
	}
	h.call(outside, "PUT", "/api/work/issues/"+secret.Key, map[string]any{"revision": secret.Revision, "summary": "x"}, 404)
	h.call(outside, "POST", "/api/work/issues/"+secret.Key+"/comments", map[string]any{"body": "x"}, 404)
	h.call(outside, "DELETE", "/api/work/issues/"+secret.Key, nil, 404)
	if got := decode[Project](t, h.call(outside, "GET", "/api/work/projects/SEC", nil, 200)); got.Total != 2 {
		t.Fatalf("the project counts %d issues to someone outside the level", got.Total)
	}
	var n int
	if v := h.m.viewerOf(h.ctx, platform.User{ID: outside.id, Username: "omar", Role: "operator"}); h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_issues i WHERE `+v.sees("i")).Scan(&n) != nil || n != 2 {
		t.Fatalf("the condition lets in %d issues", n)
	}

	// The assignee sees the issue; unassigned, they lose it again.
	secret = decode[Issue](t, h.call(inside, "GET", "/api/work/issues/"+secret.Key, nil, 200))
	secret = decode[Issue](t, h.call(inside, "PUT", "/api/work/issues/"+secret.Key, map[string]any{"revision": secret.Revision, "assigneeId": outside.id}, 200))
	h.call(outside, "GET", "/api/work/issues/"+secret.Key, nil, 200)
	if gone := decode[Issue](t, h.call(outside, "PUT", "/api/work/issues/"+secret.Key, map[string]any{"revision": secret.Revision, "assigneeId": ""}, 200)); !gone.Hidden || gone.Key != "" || gone.Summary != "" {
		t.Fatalf("after giving the issue away %+v", gone)
	}
	h.call(outside, "GET", "/api/work/issues/"+secret.Key, nil, 404)

	// The default level goes to new issues, and none leaves it off. An
	// archived level keeps its issues but is not chosen again.
	level = decode[SecurityLevel](t, h.call(admin, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "Responders", Members: level.Members, Default: true, Version: level.Version}, 200))
	if is := decode[Issue](t, h.call(outside, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Task"], Summary: "Reported by omar"}, 201)); is.SecurityID != level.ID {
		t.Fatalf("a new issue's level %q", is.SecurityID)
	}
	if is := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Task"], Summary: "Open to all", SecurityID: "none"}, 201)); is.SecurityID != "" {
		t.Fatalf("asked for no level, got %q", is.SecurityID)
	}
	h.call(admin, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "Responders", Members: level.Members, Archived: true, Version: 1}, 409)
	h.call(admin, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "Responders", Members: level.Members, Archived: true, Version: level.Version}, 200)
	h.call(inside, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: types["Task"], Summary: "x", SecurityID: level.ID}, 400)
	h.call(outside, "GET", "/api/work/issues/"+secret.Key, nil, 404)
	_ = p
}
