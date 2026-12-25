package work

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestSchemes applies one project's settings to others.
func TestSchemes(t *testing.T) {
	x := newPlanner(t, "SRC")
	x.project("DST")
	for _, who := range []person{x.op, x.viewer} {
		x.call(who, "GET", "/api/work/schemes", nil, 403)
		x.call(who, "POST", "/api/work/schemes", SchemeInput{Name: "x", FromProject: "SRC", Include: schemeParts}, 403)
	}
	x.call(x.admin, "PUT", "/api/work/projects/SRC/notifications", map[string]any{"rules": map[string][]string{"commented": {"lead"}}}, 200)
	x.call(x.admin, "PUT", "/api/work/projects/SRC/notice-texts", NoticeTexts{Texts: map[string]NoticeText{"commented": {Title: "{actor} wrote"}}}, 200)
	x.call(x.admin, "PUT", "/api/work/screens", ScreenInput{ProjectID: x.p.ID, Kind: "create", Fields: []string{"summary", "priority"}}, 200)
	x.call(x.admin, "PUT", "/api/work/screens", ScreenInput{ProjectID: "DST", Kind: "edit", Fields: []string{"summary"}}, 200)
	x.call(x.admin, "POST", "/api/work/schemes", SchemeInput{Name: "Std", FromProject: "SRC", Include: []string{"weather"}}, 400)
	x.call(x.admin, "POST", "/api/work/schemes", SchemeInput{Name: "Std"}, 400)
	s := decode[Scheme](t, x.call(x.admin, "POST", "/api/work/schemes", SchemeInput{Name: "Std", FromProject: "SRC", Include: schemeParts}, 201))
	if len(s.Parts.Included) != 4 || len(s.Parts.Screens) != 1 || s.Parts.Workflows == nil || len(s.Parts.Rights) == 0 {
		t.Fatalf("captured: %+v", s.Parts)
	}
	apply := "/api/work/schemes/" + s.ID + "/apply"
	in := SchemeApplyInput{Projects: []string{"DST", "NONE"}, Confirm: true}
	x.call(x.op, "POST", apply, in, 403)
	x.call(x.tenant, "POST", apply, in, 404)
	if list := decode[[]Scheme](t, x.call(x.tenant, "GET", "/api/work/schemes", nil, 200)); len(list) != 0 {
		t.Fatalf("another tenant's schemes: %+v", list)
	}
	x.call(x.admin, "POST", apply, SchemeApplyInput{Projects: []string{"DST"}}, 400)
	out := decode[[]SchemeApplied](t, x.call(x.admin, "POST", apply, in, 200))
	if len(out) != 2 || !slices.ContainsFunc(out, func(a SchemeApplied) bool { return a.ProjectKey == "DST" && a.Done }) || !slices.ContainsFunc(out, func(a SchemeApplied) bool { return a.ProjectKey == "NONE" && !a.Done }) {
		t.Fatalf("applied: %+v", out)
	}
	rules := decode[ProjectNotifications](t, x.call(x.admin, "GET", "/api/work/projects/DST/notifications", nil, 200))
	texts := decode[NoticeTexts](t, x.call(x.admin, "GET", "/api/work/projects/DST/notice-texts", nil, 200))
	create := decode[Screen](t, x.call(x.admin, "GET", "/api/work/screens?kind=create&project=DST", nil, 200))
	if !slices.Equal(rules.Rules["commented"], []string{"lead"}) || texts.Texts["commented"].Title != "{actor} wrote" || !slices.Equal(create.Fields, []string{"summary", "priority"}) {
		t.Fatalf("the project's settings: %+v, %+v, %+v", rules.Rules, texts, create)
	}
	if edit := decode[Screen](t, x.call(x.admin, "GET", "/api/work/screens?kind=edit&project=DST", nil, 200)); len(edit.Fields) == 1 {
		t.Fatal("a screen the scheme does not have was kept")
	}
	from, to := decode[Rules](t, x.call(x.admin, "GET", "/api/work/projects/SRC/rules", nil, 200)), decode[Rules](t, x.call(x.admin, "GET", "/api/work/projects/DST/rules", nil, 200))
	if from.Fingerprint != to.Fingerprint {
		t.Fatal("the rights differ")
	}

	// New settings leave the projects using it behind; a new name does not.
	x.call(x.admin, "PUT", "/api/work/schemes/"+s.ID, SchemeInput{Name: "Std", Revision: 9}, 409)
	s = decode[Scheme](t, x.call(x.admin, "PUT", "/api/work/schemes/"+s.ID, SchemeInput{Name: "Standard", Revision: s.Revision}, 200))
	if len(s.Uses) != 1 || s.Uses[0].Behind || len(s.Parts.Included) != 4 {
		t.Fatalf("renamed: %+v", s)
	}
	s = decode[Scheme](t, x.call(x.admin, "PUT", "/api/work/schemes/"+s.ID, SchemeInput{Name: "Standard", FromProject: "SRC", Include: []string{"notifications"}, Revision: s.Revision}, 200))
	if !s.Uses[0].Behind || len(s.Parts.Included) != 1 {
		t.Fatalf("taken again: %+v", s)
	}
	s = decode[Scheme](t, x.call(x.admin, "PUT", "/api/work/schemes/"+s.ID, SchemeInput{Name: "Standard", Archived: true, Revision: s.Revision}, 200))
	x.call(x.admin, "POST", apply, in, 409)
}

// TestRelatedIssues changes parents, children and linked issues from a
// transition, within the person's rights and one step deep.
func TestRelatedIssues(t *testing.T) {
	x := newPlanner(t, "REL")
	var blocks string
	for _, l := range decode[[]LinkType](t, x.call(x.admin, "GET", "/api/work/link-types", nil, 200)) {
		if strings.EqualFold(l.Outward, "blocks") {
			blocks = l.ID
		}
	}
	ctx := tenant.With(x.ctx, tenant.Platform)
	parent := x.issue(map[string]any{"typeId": x.epic, "summary": "Parent"})
	child := x.issue(map[string]any{"summary": "Child", "parentId": parent.Key})
	other := x.issue(map[string]any{"summary": "Other"})
	x.call(x.admin, "POST", "/api/work/issues/"+child.Key+"/links", LinkInput{TypeID: blocks, IssueID: other.Key, Direction: "outward"}, 201)
	read := func(key string) Issue {
		return decode[Issue](t, x.call(x.admin, "GET", "/api/work/issues/"+key, nil, 200))
	}
	statuses, err := x.m.statuses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Status{}
	for _, s := range statuses {
		byID[s.ID] = s
	}
	for _, bad := range []Step{{Relation: "cousins", Field: "priority", Value: "high"}, {Relation: "parent"}, {Relation: "parent", Field: "priority", Value: "high", StatusID: x.done}, {Relation: "links", StatusID: x.done}, {Relation: "children", StatusID: platform.ID()}} {
		bad.Type = "update_related"
		if x.m.checkStep(ctx, &bad, actionTypes, byID) == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
	run := func(who person, id string, s Step) string {
		t.Helper()
		s.Type = "update_related"
		if err := x.m.checkStep(ctx, &s, actionTypes, byID); err != nil {
			t.Fatal(err)
		}
		state, _ := x.m.updateRelated(ctx, who.id, id, s)
		return state
	}
	if s := run(x.op, child.ID, Step{Relation: "parent", StatusID: x.doing}); s != "done" || read(parent.Key).StatusID != x.doing {
		t.Fatalf("the parent: %s", s)
	}
	if s := run(x.op, child.ID, Step{Relation: "links", LinkTypeID: blocks, Direction: "outward", Field: "priority", Value: "high"}); s != "done" || read(other.Key).Priority != "high" {
		t.Fatalf("linked: %s", s)
	}
	if s := run(x.op, child.ID, Step{Relation: "links", LinkTypeID: blocks, Direction: "inward", Field: "priority", Value: "low"}); s != "done" || read(other.Key).Priority != "high" {
		t.Fatalf("the other direction: %s", s)
	}
	if s := run(x.op, parent.ID, Step{Relation: "children", Field: "labels", Value: "seen"}); s != "done" || !slices.Contains(read(child.Key).Labels, "seen") {
		t.Fatalf("children: %s", s)
	}
	// A viewer's rights do not reach, and an outsider sees nothing to change.
	if s := run(x.viewer, parent.ID, Step{Relation: "children", Field: "priority", Value: "low"}); s != "failed" {
		t.Fatalf("a viewer: %s", s)
	}
	if s := run(x.out, parent.ID, Step{Relation: "children", Field: "priority", Value: "low"}); s != "done" || read(child.Key).Priority == "low" {
		t.Fatalf("an outsider: %s", s)
	}
}

func day(s string) time.Time { d, _ := parseDay(s); return d }

// TestAutoSchedule places work after its blockers and within hours.
func TestAutoSchedule(t *testing.T) {
	load := workload{day: 480, hours: map[string]int{"ann": 240}, away: map[string]map[string]bool{"ann": {"2027-03-02": true}}}
	items := []TimelineItem{
		{ID: "e", Key: "E", Level: 1, StatusCategory: "todo"},
		{ID: "b", Key: "B", ParentID: "e", assigneeID: "ann", EstimateMinutes: 240, StatusCategory: "todo", BlockedBy: []string{"a"}},
		{ID: "a", Key: "A", ParentID: "e", assigneeID: "ann", EstimateMinutes: 480, StatusCategory: "todo"},
		{ID: "c", Key: "C", EstimateMinutes: 960, StatusCategory: "todo", BlockedBy: []string{"e"}},
		{ID: "d", Key: "D", StatusCategory: "done", DueDate: "2030-01-01"},
		{ID: "f", Key: "F", StatusCategory: "todo", StartDate: "2027-01-04", DueDate: "2027-01-06", BlockedBy: []string{"d"}},
		{ID: "x", Key: "X", StatusCategory: "todo", EstimateMinutes: 1, BlockedBy: []string{"y"}},
		{ID: "y", Key: "Y", StatusCategory: "todo", EstimateMinutes: 1, BlockedBy: []string{"x"}},
		{ID: "z", Key: "Z", StatusCategory: "todo", EstimateMinutes: 1 << 30},
	}
	// 1 March 2027 is a Monday.
	got, left := autoSchedule(items, day("2027-03-01"), load)
	want := map[string][2]string{
		"a": {"2027-03-01", "2027-03-03"}, // half days, around an absence
		"b": {"2027-03-04", "2027-03-04"},
		"e": {"2027-03-01", "2027-03-04"},
		"c": {"2027-03-05", "2027-03-08"}, // over the weekend
		"f": {"2027-03-01", "2027-03-03"}, // keeps its three days
		"x": {"2027-03-01", "2027-03-01"}, "y": {"2027-03-02", "2027-03-02"},
	}
	if len(got) != len(want) || !slices.Equal(left, []string{"Z"}) {
		t.Fatalf("scheduled %v, left %v", got, left)
	}
	for id, d := range want {
		if got[id] != d {
			t.Errorf("%s: %v, want %v", id, got[id], d)
		}
	}
}

// TestSchedulePlan writes a scenario, and only for the plan's owner.
func TestSchedulePlan(t *testing.T) {
	x := newPlanner(t, "AUTO")
	x.issue(map[string]any{"summary": "One", "originalEstimate": 480})
	x.issue(map[string]any{"summary": "Two", "originalEstimate": 480})
	p := decode[Plan](t, x.call(x.op, "POST", "/api/work/plans", PlanInput{Name: "Plan", ProjectIDs: []string{x.p.ID}, TeamIDs: []string{}, Shared: true}, 201))
	path := "/api/work/plans/" + p.ID + "/schedule"
	in := AutoScheduleInput{Start: "2027-03-01"}
	x.call(x.viewer, "POST", path, in, 403)
	x.call(x.tenant, "POST", path, in, 404)
	x.call(x.op, "POST", path, AutoScheduleInput{Start: "soon"}, 400)
	out := decode[AutoSchedule](t, x.call(x.op, "POST", path, in, 201))
	if out.Placed != 2 || len(out.Scenario.Changes) != 2 || out.Scenario.Changes[0].StartDate != "2027-03-01" {
		t.Fatalf("scheduled: %+v", out)
	}
	view := decode[PlanView](t, x.call(x.op, "GET", "/api/work/plans/"+p.ID+"?scenario="+out.Scenario.ID, nil, 200))
	plain := decode[PlanView](t, x.call(x.op, "GET", "/api/work/plans/"+p.ID, nil, 200))
	if view.Rollup.Unscheduled != 0 || plain.Rollup.Unscheduled != 2 {
		t.Fatalf("unscheduled: %d in the scenario, %d issues", view.Rollup.Unscheduled, plain.Rollup.Unscheduled)
	}
}

// TestSiteImport reads a site through its API, with files, comments past
// the first page and field names.
func TestSiteImport(t *testing.T) {
	for _, c := range []struct {
		base, key, email, token string
		private, ok             bool
	}{
		{"https://jira.example.com", "ops", "a@example.com", "tok", false, true},
		{"http://jira.example.com", "OPS", "", "tok", false, false},
		{"http://10.0.0.5:8080/jira", "OPS", "", "tok", true, true},
		{"https://u:p@jira.example.com", "OPS", "", "tok", false, false},
		{"https://jira.example.com", `A" OR 1=1`, "", "tok", false, false},
		{"https://jira.example.com", "OPS", "a:b", "tok", false, false},
		{"https://jira.example.com", "OPS", "", "", false, false},
	} {
		if _, err := newJiraSource(c.base, c.key, c.email, c.token, c.private); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	x := newPlanner(t, "SITE")
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	x.m.Vault = vault
	importDialLoopback = true
	defer func() { importDialLoopback = false }()
	for _, cloud := range []bool{true, false} {
		var srv *httptest.Server
		slowed, elsewhere := false, false
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if u, p, ok := r.BasicAuth(); cloud && (!ok || u != "a@example.com" || p != "test-token") || !cloud && r.Header.Get("Authorization") != "Bearer test-token" {
				w.WriteHeader(401)
				return
			}
			file := srv.URL + "/secure/attachment/7/note.txt"
			if cloud {
				file = srv.URL + "/rest/api/3/attachment/content/7"
			}
			item := func(n int) map[string]any {
				f := map[string]any{"summary": fmt.Sprint("Item ", n), "issuetype": map[string]any{"name": "Task"}, "status": map[string]any{"name": "To Do"}, "customfield_10": "Blue"}
				if n == 1 {
					f["attachment"] = []any{map[string]any{"filename": "note.txt", "content": file, "size": 5},
						map[string]any{"filename": "away.txt", "content": "https://other.example.com/rest/api/3/attachment/content/8", "size": 5}}
					f["comment"] = map[string]any{"total": 3, "comments": []any{map[string]any{"body": "one"}}}
				}
				return map[string]any{"key": fmt.Sprint("OPS-", n), "fields": f}
			}
			var out any
			switch p := r.URL.Path; {
			case p == "/rest/api/2/serverInfo":
				out = map[string]any{"deploymentType": map[bool]string{true: "Cloud", false: "Server"}[cloud]}
			case p == "/rest/api/2/project/OPS/versions":
				out = []any{map[string]any{"name": "1.0", "releaseDate": "2026-05-01", "released": true}}
			case p == "/rest/api/2/field":
				out = []any{map[string]any{"id": "customfield_10", "name": "Colour"}}
			case p == "/rest/api/3/search/jql" && cloud && !slowed:
				slowed = true
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(429)
				return
			case p == "/rest/api/3/search/jql" && cloud && r.URL.Query().Get("nextPageToken") == "":
				out = map[string]any{"issues": []any{item(1)}, "nextPageToken": "n2"}
			case p == "/rest/api/3/search/jql" && cloud:
				out = map[string]any{"issues": []any{item(2)}}
			case p == "/rest/api/2/search" && !cloud:
				out = map[string]any{"total": 2, "issues": []any{item(1 + map[string]int{"0": 0, "1": 1}[r.URL.Query().Get("startAt")])}}
			case strings.HasSuffix(p, "/issue/OPS-1/comment"):
				out = map[string]any{"total": 3, "comments": []any{map[string]any{"body": "one"}, map[string]any{"body": "two"}, map[string]any{"body": "three"}}}
			case cloud && p == "/rest/api/3/attachment/content/7" && r.URL.Query().Get("redirect") == "false", !cloud && p == "/secure/attachment/7/note.txt":
				_, _ = w.Write([]byte("hello"))
				return
			default:
				elsewhere = true
				w.WriteHeader(404)
				return
			}
			_ = json.NewEncoder(w).Encode(out)
		}))
		key := map[bool]string{true: "SITE", false: "HOST"}[cloud]
		if !cloud {
			x.project("HOST")
		}
		in := ImportJiraInput{ProjectID: key, BaseURL: srv.URL, Key: "OPS", Token: "test-token", AllowPrivate: true}
		if cloud {
			in.Email = "a@example.com"
			x.call(x.op, "POST", "/api/work/imports/jira", in, 403)
			x.call(x.tenant, "POST", "/api/work/imports/jira", in, 404)
		}
		raw := x.call(x.admin, "POST", "/api/work/imports/jira", in, 202)
		if strings.Contains(string(raw), "test-token") {
			t.Fatal("the token is answered")
		}
		job := decode[ImportJob](t, raw)
		for job.State == "fetching" {
			time.Sleep(50 * time.Millisecond)
			job = decode[ImportJob](t, x.call(x.admin, "GET", "/api/work/imports/"+job.ID, nil, 200))
		}
		if job.State != "ready" || job.Total != 2 {
			t.Fatalf("read: %+v", job)
		}
		job = x.ranImport(x.admin, job, ImportMapping{Attachments: true})
		if job.State != "done" || job.Report.Created != 2 || job.Report.Copied != 1 || elsewhere {
			t.Fatalf("cloud %v, ran: %+v, elsewhere %v", cloud, job.Report, elsewhere)
		}
		var secret string
		var comments int
		_ = x.m.DB.QueryRow(x.ctx, `SELECT secret FROM work_import_jobs WHERE id::text=$1`, job.ID).Scan(&secret)
		_ = x.m.DB.QueryRow(x.ctx, `SELECT count(*) FROM work_comments c JOIN work_issues i ON i.id=c.issue_id WHERE i.key=$1`, key+"-1").Scan(&comments)
		if secret != "" || comments != 3 {
			t.Fatalf("token kept %v, comments %d", secret != "", comments)
		}
		srv.Close()
	}
}
