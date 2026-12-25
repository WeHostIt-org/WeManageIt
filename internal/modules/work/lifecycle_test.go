package work

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// TestIssueLifecycle: cloning, moving to another project, flagging,
// archiving and bulk changes, with the rights each needs.
func TestIssueLifecycle(t *testing.T) {
	h := newHarness(t)
	// Core's API as the caller, for bulk changes.
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	admin := h.person("ada", "admin", "")
	worker := h.person("wes", "operator", "")
	reader := h.person("rita", "viewer", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	types := map[string]string{}
	for _, ty := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		types[ty.Name] = ty.ID
	}
	for _, key := range []string{"ONE", "TWO"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: key, Name: "Project " + key, Template: "software"}, 201)
		rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
		h.call(admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
			{PrincipalKind: "user", PrincipalID: worker.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment", "delete"}},
			{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}}}}, 200)
	}
	// TWO has a security level and a component of the same name as ONE's.
	comp := decode[Component](t, h.call(admin, "POST", "/api/work/projects/ONE/components", ComponentInput{Name: "Web"}, 201))
	lone := decode[Component](t, h.call(admin, "POST", "/api/work/projects/ONE/components", ComponentInput{Name: "Lone"}, 201))
	twin := decode[Component](t, h.call(admin, "POST", "/api/work/projects/TWO/components", ComponentInput{Name: "web"}, 201))
	level := decode[SecurityLevel](t, h.call(admin, "POST", "/api/work/projects/ONE/security-levels", SecurityLevelInput{Name: "Closed", Members: []SecurityMember{{Kind: "user", ID: worker.id}}}, 201))
	issue := func(who person, in IssueInput) Issue {
		t.Helper()
		if in.TypeID == "" {
			in.TypeID = types["Task"]
		}
		return decode[Issue](t, h.call(who, "POST", "/api/work/issues", in, 201))
	}
	get := func(who person, key string) Issue {
		t.Helper()
		return decode[Issue](t, h.call(who, "GET", "/api/work/issues/"+key, nil, 200))
	}
	points := 5.0
	first := issue(worker, IssueInput{ProjectID: "ONE", Summary: "Renew the certificate", Labels: []string{"tls"}, ComponentIDs: []string{comp.ID, lone.ID}, AssigneeID: worker.id})
	first = decode[Issue](t, h.call(worker, "PUT", "/api/work/issues/"+first.Key, IssueUpdate{Revision: first.Revision, StoryPoints: &points}, 200))
	sub := issue(worker, IssueInput{ProjectID: "ONE", TypeID: types["Sub-task"], Summary: "Order it", ParentID: first.Key})
	secret := issue(admin, IssueInput{ProjectID: "ONE", Summary: "Hidden thing", SecurityID: level.ID})
	link := decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200))[0].ID
	h.call(admin, "POST", "/api/work/issues/"+first.Key+"/links", map[string]any{"typeId": link, "issueId": secret.Key}, 201)

	// Rights: a reader changes nothing, others do not learn it exists.
	base := "/api/work/issues/" + first.Key
	for _, x := range []struct {
		method, path string
		body         any
	}{{"POST", "/clone", CloneInput{}}, {"POST", "/move", MoveIssueInput{ProjectID: "TWO", Revision: first.Revision}}, {"PUT", "/flag", FlagInput{Flagged: true}}, {"POST", "/archive", nil}, {"DELETE", "/archive", nil}} {
		h.call(reader, x.method, base+x.path, x.body, 403)
		h.call(stranger, x.method, base+x.path, x.body, 404)
		h.call(other, x.method, base+x.path, x.body, 404)
	}
	h.call(reader, "GET", base+"/move?project=TWO", nil, 403)
	h.call(stranger, "GET", base+"/move?project=TWO", nil, 404)

	// Clone.
	copied := decode[Issue](t, h.call(worker, "POST", base+"/clone", CloneInput{Links: true, Children: true}, 201))
	if copied.Key == first.Key || copied.Summary != first.Summary || copied.StoryPoints == nil || *copied.StoryPoints != 5 || len(copied.Children) != 1 || len(copied.ComponentIDs) != 2 || copied.ReporterID != worker.id {
		t.Fatalf("the clone %+v", copied)
	}
	links := string(h.call(worker, "GET", "/api/work/issues/"+copied.Key+"/links", nil, 200))
	if !strings.Contains(links, `"clones"`) || !strings.Contains(links, secret.Key) {
		t.Fatalf("the clone's links %s", links)
	}
	// A person outside the level copies no link to the hidden issue.
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	rules.Rules = append(rules.Rules, Rule{PrincipalKind: "user", PrincipalID: stranger.id, Permissions: []string{"browse", "create"}})
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: rules.Rules}, 200)
	theirs := decode[Issue](t, h.call(stranger, "POST", base+"/clone", CloneInput{Summary: "Theirs", Links: true}, 201))
	if got := string(h.call(admin, "GET", "/api/work/issues/"+theirs.Key+"/links", nil, 200)); strings.Contains(got, secret.Key) || theirs.Summary != "Theirs" || theirs.AssigneeID != "" {
		t.Fatalf("a clone copied a hidden link: %s", got)
	}
	h.call(stranger, "POST", "/api/work/issues/"+secret.Key+"/clone", CloneInput{}, 404)

	// Move: planned first, then with its sub-task, under a new key.
	plan := decode[MovePlan](t, h.call(worker, "GET", base+"/move?project=TWO", nil, 200))
	if plan.SubTasks != 1 || plan.SecurityNeeded || !slices.Contains(plan.Lost, "Component Lone") || slices.Contains(plan.Lost, "Component Web") || plan.StatusID != first.StatusID {
		t.Fatalf("the plan %+v", plan)
	}
	h.call(stranger, "POST", base+"/move", MoveIssueInput{ProjectID: "TWO", Revision: first.Revision}, 403)
	h.call(worker, "POST", base+"/move", MoveIssueInput{ProjectID: "ONE", Revision: first.Revision}, 400)
	h.call(worker, "POST", base+"/move", MoveIssueInput{ProjectID: "TWO", Revision: 999}, 409)
	h.call(worker, "POST", "/api/work/issues/"+sub.Key+"/move", MoveIssueInput{ProjectID: "TWO", Revision: sub.Revision}, 409)
	first = get(worker, first.Key)
	moved := decode[Issue](t, h.call(worker, "POST", base+"/move", MoveIssueInput{ProjectID: "TWO", Revision: first.Revision}, 200))
	if moved.ID != first.ID || !strings.HasPrefix(moved.Key, "TWO-") || len(moved.ComponentIDs) != 1 || moved.ComponentIDs[0] != twin.ID || len(moved.Children) != 1 || !strings.HasPrefix(moved.Children[0].Key, "TWO-") {
		t.Fatalf("the moved issue %+v", moved)
	}
	// The old key opens it, and only for those who may see it there.
	if got := get(worker, first.Key); got.Key != moved.Key {
		t.Fatalf("the old key opens %s", got.Key)
	}
	h.call(stranger, "GET", "/api/work/issues/"+first.Key, nil, 404)
	h.call(other, "GET", "/api/work/issues/"+first.Key, nil, 404)
	if page := decode[IssuePage](t, h.call(worker, "GET", "/api/work/search?wql="+url.QueryEscape("key = "+first.Key), nil, 200)); page.Total != 1 {
		t.Fatalf("a search by the old key finds %d", page.Total)
	}
	if next := issue(worker, IssueInput{ProjectID: "ONE", Summary: "Next"}); next.Key == first.Key {
		t.Fatal("a moved issue's number was given again")
	}
	// A level never opens unasked.
	secret = get(worker, secret.Key)
	h.call(worker, "POST", "/api/work/issues/"+secret.Key+"/move", MoveIssueInput{ProjectID: "TWO", Revision: secret.Revision}, 400)
	h.call(worker, "POST", "/api/work/issues/"+secret.Key+"/move", MoveIssueInput{ProjectID: "TWO", Revision: secret.Revision, SecurityID: level.ID}, 400)

	// The audit log keeps the old and the new level, of its sub-tasks too.
	opened := decode[SecurityLevel](t, h.call(admin, "POST", "/api/work/projects/TWO/security-levels", SecurityLevelInput{Name: "Inner", Members: []SecurityMember{{Kind: "user", ID: worker.id}}}, 201))
	quiet := issue(worker, IssueInput{ProjectID: "ONE", TypeID: types["Sub-task"], Summary: "Quiet", ParentID: secret.Key, SecurityID: level.ID})
	secret = get(worker, secret.Key)
	inner := decode[Issue](t, h.call(worker, "POST", "/api/work/issues/"+secret.Key+"/move", MoveIssueInput{ProjectID: "TWO", Revision: secret.Revision, SecurityID: opened.ID}, 200))
	if a := h.audited("work.issue.move"); !strings.Contains(a, `"before": {"security": "Closed", "subTaskSecurity": {"`+quiet.Key+`": "Closed"}}`) || !strings.Contains(a, `"security": "Inner"`) {
		t.Fatalf("the move's audit %s", a)
	}
	h.call(worker, "POST", "/api/work/issues/"+inner.Key+"/move", MoveIssueInput{ProjectID: "ONE", Revision: inner.Revision, SecurityID: "none"}, 200)
	if a := h.audited("work.issue.move"); !strings.Contains(a, `"security": "Inner"`) || !strings.Contains(a, `"security": ""`) {
		t.Fatalf("the move's audit %s", a)
	}

	// Flag.
	flagged := decode[Issue](t, h.call(worker, "PUT", "/api/work/issues/"+moved.Key+"/flag", FlagInput{Flagged: true, Note: "Waiting for a supplier"}, 200))
	if !flagged.Flagged || flagged.FlagNote != "Waiting for a supplier" || flagged.StatusID != moved.StatusID {
		t.Fatalf("the flag %+v", flagged)
	}
	if page := decode[IssuePage](t, h.call(worker, "GET", "/api/work/search?wql="+url.QueryEscape("flagged = true"), nil, 200)); page.Total != 1 {
		t.Fatalf("flagged finds %d", page.Total)
	}

	// Archive: only done issues, read-only, out of lists until asked for.
	h.call(worker, "POST", "/api/work/issues/"+copied.Key+"/archive", nil, 409)
	lonely := issue(worker, IssueInput{ProjectID: "ONE", Summary: "Finished zebra"})
	var done string
	for _, s := range decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200)) {
		if s.Name == "Done" {
			done = s.ID
		}
	}
	h.call(worker, "POST", "/api/work/issues/"+lonely.Key+"/transition", TransitionInput{StatusID: done, Resolution: "done", Revision: lonely.Revision}, 200)
	arch := decode[Issue](t, h.call(worker, "POST", "/api/work/issues/"+lonely.Key+"/archive", nil, 200))
	if arch.ArchivedAt == nil || !arch.Archived {
		t.Fatalf("the archived issue %+v", arch)
	}
	h.call(worker, "PUT", "/api/work/issues/"+lonely.Key, map[string]any{"revision": arch.Revision, "summary": "x"}, 409)
	h.call(worker, "POST", "/api/work/issues/"+lonely.Key+"/comments", map[string]any{"body": "x"}, 409)
	for path, want := range map[string]int{"/api/work/issues?q=zebra": 0, "/api/work/issues?q=zebra&archived=true": 1, "/api/work/search?wql=" + url.QueryEscape("summary ~ zebra"): 0, "/api/work/search?wql=" + url.QueryEscape("archived = true"): 1} {
		if page := decode[IssuePage](t, h.call(worker, "GET", path, nil, 200)); page.Total != want {
			t.Errorf("%s finds %d, want %d", path, page.Total, want)
		}
	}
	h.call(worker, "DELETE", "/api/work/issues/"+lonely.Key+"/archive", nil, 200)

	// Bulk: status, dates, flag, watching and moving, issue by issue; what
	// the caller may not do is listed.
	a, b := issue(admin, IssueInput{ProjectID: "ONE", Summary: "Bulk one"}), issue(admin, IssueInput{ProjectID: "ONE", Summary: "Bulk two"})
	due, yes := "2027-01-31", true
	h.call(worker, "POST", "/api/work/bulk", BulkInput{Keys: []string{a.Key}}, 400)
	h.call(worker, "POST", "/api/work/bulk", BulkInput{Keys: []string{a.Key}, End: "delete"}, 400)
	res := decode[BulkResult](t, h.call(worker, "POST", "/api/work/bulk", BulkInput{Keys: []string{a.Key, b.Key, "NONE-1"}, DueDate: &due, StatusID: done, Resolution: "done", Flagged: &yes, Watch: "watch", MoveTo: "TWO"}, 200))
	if len(res.Changed) != 2 || len(res.Failed) != 1 {
		t.Fatalf("bulk %+v", res)
	}
	if got := get(worker, a.Key); !strings.HasPrefix(got.Key, "TWO-") || got.DueDate == nil || *got.DueDate != due || got.StatusID != done || !got.Flagged || !got.Watching {
		t.Fatalf("after bulk %+v", got)
	}
	res = decode[BulkResult](t, h.call(reader, "POST", "/api/work/bulk", BulkInput{Keys: []string{b.Key}, End: "trash"}, 200))
	if len(res.Changed) != 0 || len(res.Failed) != 1 {
		t.Fatalf("a reader's bulk %+v", res)
	}
	res = decode[BulkResult](t, h.call(worker, "POST", "/api/work/bulk", BulkInput{Keys: []string{b.Key}, End: "trash"}, 200))
	if len(res.Changed) != 1 || get(worker, b.Key).DeletedAt == nil {
		t.Fatalf("bulk trash %+v", res)
	}
}
