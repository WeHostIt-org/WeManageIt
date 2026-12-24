package work

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// audited is the newest audit entry's details for an action.
func (h *harness) audited(action string) string {
	h.t.Helper()
	var s string
	if err := h.m.DB.QueryRow(h.ctx, `SELECT details::text FROM audit WHERE action=$1 ORDER BY id DESC LIMIT 1`, action).Scan(&s); err != nil {
		h.t.Fatalf("no audit entry %s: %v", action, err)
	}
	return s
}

// TestRestrictedNumbers: an issue with a security level is not moved,
// named, ranked by or counted by someone the level does not let in, even a
// project administrator.
func TestRestrictedNumbers(t *testing.T) {
	x := newPlanner(t, "HUSH")
	rules := decode[RulesInput](t, x.call(x.admin, "GET", "/api/work/projects/HUSH/rules", nil, 200))
	x.call(x.admin, "PUT", "/api/work/projects/HUSH/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: x.op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment", "sprints", "administer"}},
		{PrincipalKind: "user", PrincipalID: x.viewer.id, Permissions: []string{"browse"}},
	}}, 200)
	levels := "/api/work/projects/HUSH/security-levels"
	level := decode[SecurityLevel](t, x.call(x.admin, "POST", levels, SecurityLevelInput{Name: "Few", Members: []SecurityMember{{Kind: "user", ID: x.admin.id}}}, 201))
	v := x.version("HUSH", "1.0")
	next := x.version("HUSH", "2.0")
	open := x.issue(map[string]any{"fixVersionIds": []string{v}})
	secret := x.issue(map[string]any{"fixVersionIds": []string{v}, "securityId": level.ID, "summary": "Zebra"})
	if secret.SecurityID != level.ID {
		t.Fatalf("the level %q", secret.SecurityID)
	}

	for key, points := range map[string]int{open.Key: 3, secret.Key: 5} {
		if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_issues SET story_points=$2::int WHERE key=$1`, key, points); err != nil {
			t.Fatal(err)
		}
	}

	board := decode[Board](t, x.call(x.admin, "POST", "/api/work/boards", BoardInput{ProjectID: "HUSH", Name: "Plan", Kind: "scrum"}, 201))
	base := "/api/work/boards/" + board.ID
	sp := decode[Sprint](t, x.call(x.admin, "POST", base+"/sprints", SprintInput{Name: "One"}, 201))
	path := "/api/work/sprints/" + sp.ID

	// Hidden and missing issues get one answer.
	hidden := string(x.call(x.op, "POST", path+"/issues", SprintIssues{Add: []string{secret.Key}}, 409))
	if gone := string(x.call(x.op, "POST", path+"/issues", SprintIssues{Add: []string{"HUSH-999"}}, 409)); gone != hidden {
		t.Fatalf("the refusals differ: %s %s", hidden, gone)
	}
	x.call(x.op, "POST", path+"/issues", SprintIssues{Add: []string{secret.ID}}, 409)
	x.call(x.admin, "POST", path+"/issues", SprintIssues{Add: []string{open.Key, secret.Key}}, 200)
	x.call(x.op, "POST", path+"/issues", SprintIssues{Remove: []string{secret.Key}}, 409)
	hidden = string(x.call(x.op, "POST", "/api/work/issues/"+open.Key+"/rank", RankInput{Before: secret.Key}, 409))
	if gone := string(x.call(x.op, "POST", "/api/work/issues/"+open.Key+"/rank", RankInput{Before: "HUSH-999"}, 409)); gone != hidden {
		t.Fatalf("the refusals differ: %s %s", hidden, gone)
	}
	x.call(x.admin, "POST", "/api/work/issues/"+open.Key+"/rank", RankInput{After: secret.Key}, 204)

	sprint := func(who person) Sprint { return decode[Sprint](t, x.call(who, "GET", path, nil, 200)) }
	if s := sprint(x.op); s.Issues != 1 || s.Estimate != 3 {
		t.Fatalf("the sprint counts %d issues, %v points", s.Issues, s.Estimate)
	}
	if s := sprint(x.admin); s.Issues != 2 || s.Estimate != 8 {
		t.Fatalf("the whole sprint: %d issues, %v points", s.Issues, s.Estimate)
	}
	if l := decode[[]Sprint](t, x.call(x.op, "GET", base+"/sprints", nil, 200)); l[0].Issues != 1 || l[0].Estimate != 3 {
		t.Fatalf("the list counts %+v", l[0])
	}
	s := decode[Sprint](t, x.call(x.op, "POST", path+"/start", SprintInput{Version: sprint(x.op).Version}, 200))
	if s.Issues != 1 {
		t.Fatalf("the started sprint counts %d", s.Issues)
	}
	if r := sprint(x.op).Report; r == nil || r.Committed != 3 || len(r.Issues) != 1 {
		t.Fatalf("the running report %+v", r)
	}
	chart := func(who person, kind string) Report {
		t.Helper()
		return decode[Report](t, x.call(who, "GET", base+"/reports/"+kind, nil, 200))
	}
	if p := chart(x.op, "burndown").Series[0].Points; p[0].Value != 3 {
		t.Fatalf("the burndown starts at %v", p[0].Value)
	}
	if p := chart(x.admin, "burndown").Series[0].Points; p[0].Value != 8 {
		t.Fatalf("the whole burndown starts at %v", p[0].Value)
	}
	// Who completes the sprint does not decide what is kept.
	s = decode[Sprint](t, x.call(x.op, "POST", path+"/complete", CompleteInput{Version: s.Version}, 200))
	if s.Report == nil || s.Report.Committed != 3 || s.Report.NotCompleted != 3 || len(s.Report.Issues) != 1 {
		t.Fatalf("the report %+v", s.Report)
	}
	if r := sprint(x.admin).Report; r.Committed != 8 || len(r.Issues) != 2 {
		t.Fatalf("the whole report %+v", r)
	}
	if b := chart(x.op, "velocity").Bars[0].Values; b[0] != 3 {
		t.Fatalf("velocity %v", b)
	}
	if b := chart(x.admin, "velocity").Bars[0].Values; b[0] != 8 {
		t.Fatalf("the whole velocity %v", b)
	}
	if r := chart(x.op, "sprint").Sprint; r.Committed != 3 || len(r.Issues) != 1 {
		t.Fatalf("the sprint report %+v", r)
	}
	if l := decode[[]Sprint](t, x.call(x.op, "GET", base+"/sprints", nil, 200)); l[0].Report.Committed != 3 {
		t.Fatalf("the closed list %+v", l[0].Report)
	}

	// Level counts, the release check and version changes.
	if l := decode[[]SecurityLevel](t, x.call(x.op, "GET", levels, nil, 200)); len(l) != 1 || l[0].Issues != 0 {
		t.Fatalf("level counts %+v", l)
	}
	if l := decode[[]SecurityLevel](t, x.call(x.admin, "GET", levels, nil, 200)); l[0].Issues != 1 {
		t.Fatalf("level counts %+v", l)
	}
	if c := decode[ReleaseCheck](t, x.call(x.op, "GET", "/api/work/versions/"+v+"/release", nil, 200)); c.Open != 1 {
		t.Fatalf("the release check counts %d", c.Open)
	}
	if n := decode[VersionMoved](t, x.call(x.op, "POST", "/api/work/versions/"+v+"/merge", MergeVersionInput{Into: next}, 200)); n.Issues != 1 {
		t.Fatalf("the merge says %d", n.Issues)
	}
	if is := decode[Issue](t, x.call(x.admin, "GET", "/api/work/issues/"+secret.Key, nil, 200)); !slices.Equal(is.FixVersionIDs, []string{next}) {
		t.Fatalf("the hidden issue kept a merged version: %v", is.FixVersionIDs)
	}
	if a := x.audited("work.version.merge"); !strings.Contains(a, `"hiddenIssues": 1`) {
		t.Fatalf("the merge's audit %s", a)
	}
	last := x.version("HUSH", "3.0")
	if n := decode[VersionMoved](t, x.call(x.op, "POST", "/api/work/versions/"+next+"/release", ReleaseInput{MoveTo: last}, 200)); n.Issues != 1 {
		t.Fatalf("the release says %d", n.Issues)
	}
	if a := x.audited("work.version.release"); !strings.Contains(a, `"hiddenIssues": 1`) {
		t.Fatalf("the release's audit %s", a)
	}

	// Lead time and assigned work.
	if _, err := x.m.DB.Exec(x.ctx, `INSERT INTO work_refs(tenant_id,issue_id,kind,ref,title,created_at) SELECT 1,id,'commit','c0ffee','x',now()-interval '2 days' FROM work_issues WHERE key=$1`, secret.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := x.m.DB.Exec(x.ctx, `INSERT INTO work_deployments(tenant_id,project_id,ref,environment,succeeded,finished_at,issue_keys) SELECT 1,project_id,'1','production',true,now(),ARRAY[key] FROM work_issues WHERE key=$1`, secret.Key); err != nil {
		t.Fatal(err)
	}
	lead := func(who person) *float64 {
		return decode[DeliveryReport](t, x.call(who, "GET", "/api/work/projects/HUSH/delivery?days=30", nil, 200)).LeadHours
	}
	if lead(x.op) != nil || lead(x.admin) == nil {
		t.Fatal("the lead time comes from a hidden issue")
	}
	day := time.Now().UTC().Format("2006-01-02")
	if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_issues SET assignee_id=$1,assignee_name='vera',due_date=$2::date WHERE key=ANY($3)`, x.viewer.id, day, []string{open.Key, secret.Key}); err != nil {
		t.Fatal(err)
	}
	team := decode[Team](t, x.call(x.admin, "POST", "/api/work/teams", TeamInput{Name: "Crew", Members: []TeamMember{{UserID: x.viewer.id, HoursPerWeek: 40}}}, 201))
	load := func(who person) int {
		t.Helper()
		return decode[TeamCapacity](t, x.call(who, "GET", "/api/work/teams/"+team.ID+"/capacity?from="+day+"&to="+day, nil, 200)).Members[0].AssignedIssues
	}
	if a, b := load(x.op), load(x.admin); a != 1 || b != 2 {
		t.Fatalf("assigned issues %d and %d", a, b)
	}

	// People may let themselves into a level they administer; the audit log
	// says so, and names who was in it before.
	after := decode[SecurityLevel](t, x.call(x.op, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "Few", Members: append(level.Members, SecurityMember{Kind: "user", ID: x.op.id}), Version: level.Version}, 200))
	if a := x.audited("work.security.update"); !strings.Contains(a, `"addedSelf": true`) || !strings.Contains(a, `"before": {`) || strings.Count(a, x.admin.id) != 2 {
		t.Fatalf("the level's audit %s", a)
	}
	x.call(x.op, "PUT", "/api/work/security-levels/"+level.ID, SecurityLevelInput{Name: "Few", Members: after.Members, Version: after.Version}, 200)
	if a := x.audited("work.security.update"); !strings.Contains(a, `"addedSelf": false`) {
		t.Fatalf("the level's audit %s", a)
	}
	is := decode[Issue](t, x.call(x.admin, "GET", "/api/work/issues/"+secret.Key, nil, 200))
	x.call(x.admin, "PUT", "/api/work/issues/"+secret.Key, map[string]any{"revision": is.Revision, "securityId": ""}, 200)
	if a := x.audited("work.issue.update"); !strings.Contains(a, `"before": {"security": "Few"}`) || !strings.Contains(a, `"security": ""`) {
		t.Fatalf("the issue's audit %s", a)
	}
}

// TestCommentFiles: a file pasted into a comment is read by the people who
// may read the comment, and by nobody else before the comment is posted.
func TestCommentFiles(t *testing.T) {
	x := newPlanner(t, "FILE")
	is := x.issue(nil)
	path := "/api/work/issues/" + is.Key
	limit := &CommentLimit{Kind: "permission", ID: "edit"}
	add := func(name string, draft bool) Attachment {
		t.Helper()
		q := "?name=" + name
		if draft {
			q += "&draft=true"
		}
		return decode[Attachment](t, x.call(x.op, "POST", path+"/attachments"+q, []byte("words"), 201))
	}
	shows := func(a Attachment) string { return "![x](/api/work/attachments/" + a.ID + "?inline=true)" }
	names := func(who person) (out []string) {
		t.Helper()
		for _, a := range decode[[]Attachment](t, x.call(who, "GET", path+"/attachments", nil, 200)) {
			out = append(out, a.Name)
		}
		return
	}
	reads := func(a Attachment, want map[person]int) {
		t.Helper()
		for who, status := range want {
			x.call(who, "GET", "/api/work/attachments/"+a.ID, nil, status)
			if slices.Contains(names(x.viewer), a.Name) != (want[x.viewer] == 200) {
				t.Fatalf("the viewer's list %v", names(x.viewer))
			}
		}
	}
	plain, quiet := add("plain.txt", false), add("quiet.txt", true)
	reads(plain, map[person]int{x.op: 200, x.viewer: 200, x.admin: 200, x.out: 404, x.tenant: 404})
	reads(quiet, map[person]int{x.op: 200, x.viewer: 404, x.admin: 404, x.out: 404, x.tenant: 404})
	// Nobody takes another person's draft.
	x.call(x.admin, "POST", path+"/comments", CommentInput{Body: shows(quiet)}, 201)
	reads(quiet, map[person]int{x.op: 200, x.viewer: 404, x.admin: 404})

	c := decode[Comment](t, x.call(x.op, "POST", path+"/comments", CommentInput{Body: shows(quiet), Limit: limit}, 201))
	reads(quiet, map[person]int{x.op: 200, x.viewer: 404, x.admin: 200, x.out: 404, x.tenant: 404})
	if strings.Contains(string(x.call(x.viewer, "GET", path+"/history", nil, 200)), "quiet.txt") {
		t.Fatal("the history names a file of a limited comment")
	}
	x.call(x.viewer, "DELETE", "/api/work/attachments/"+quiet.ID, nil, 404)
	x.call(x.op, "PUT", "/api/work/attachments/"+quiet.ID+"/portal", map[string]any{"portal": true}, 409)
	copied := decode[Issue](t, x.call(x.op, "POST", path+"/clone", map[string]any{"summary": "Copy", "attachments": true}, 201))
	if raw := string(x.call(x.op, "GET", "/api/work/issues/"+copied.Key+"/attachments", nil, 200)); !strings.Contains(raw, "plain.txt") || strings.Contains(raw, "quiet.txt") {
		t.Fatalf("the copy's files %s", raw)
	}

	// The file follows the comment's limit, and the audit log both ends.
	x.call(x.op, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: shows(quiet), Limit: &CommentLimit{}}, 200)
	reads(quiet, map[person]int{x.viewer: 200, x.out: 404, x.tenant: 404})
	if a := x.audited("work.comment.update"); !strings.Contains(a, `"before": {"limit": {"id": "edit", "kind": "permission", "name": "People Who May Edit Issues"}, "visibility": "internal"}`) || !strings.Contains(a, `"after"`) {
		t.Fatalf("the comment's audit %s", a)
	}
	later := add("later.txt", true)
	x.call(x.op, "PUT", "/api/work/attachments/"+quiet.ID+"/portal", map[string]any{"portal": true}, 200)
	x.call(x.op, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: shows(quiet) + shows(later), Limit: limit}, 200)
	reads(later, map[person]int{x.op: 200, x.viewer: 404, x.admin: 200})
	var portal bool
	if err := x.m.DB.QueryRow(x.ctx, `SELECT portal FROM work_attachments WHERE id::text=$1`, quiet.ID).Scan(&portal); err != nil || portal {
		t.Fatalf("a file of a limited comment is on the portal: %v %v", portal, err)
	}
	if a := x.audited("work.comment.update"); !strings.Contains(a, `"limit": {"id": "", "kind": "", "name": ""}`) || !strings.Contains(a, `"kind": "permission"`) {
		t.Fatalf("the comment's audit %s", a)
	}
}

// TestDraftFiles: files of comments not posted take no room on the issue,
// count once posted, are few for one person and last a day.
func TestDraftFiles(t *testing.T) {
	x := newPlanner(t, "WAIT")
	is := x.issue(nil)
	path := "/api/work/issues/" + is.Key
	add := func(who person, query string, status int) (a Attachment) {
		t.Helper()
		raw := x.call(who, "POST", path+"/attachments?name=a.txt"+query, []byte("words"), status)
		if status == 201 {
			a = decode[Attachment](t, raw)
		}
		return
	}
	fill := func(n int, draft bool, who person) {
		t.Helper()
		if _, err := x.m.DB.Exec(x.ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256,created_by,created_by_name,draft)
 SELECT 1,gen_random_uuid(),$1::uuid,'f.txt','text/plain',1,'',$2,'x',$3 FROM generate_series(1,$4::int)`, is.ID, who.id, draft, n); err != nil {
			t.Fatal(err)
		}
	}
	body := func(a Attachment) CommentInput {
		return CommentInput{Body: "![x](/api/work/attachments/" + a.ID + "?inline=true)"}
	}
	age := func(a Attachment) {
		t.Helper()
		if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_attachments SET created_at=now()-interval '25 hours' WHERE id::text=$1`, a.ID); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(a Attachment) (yes bool) {
		t.Helper()
		if err := x.m.DB.QueryRow(x.ctx, `SELECT deleted_at IS NOT NULL FROM work_attachments WHERE id::text=$1`, a.ID).Scan(&yes); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, c := range []struct {
		who    person
		status int
	}{{x.viewer, 403}, {x.out, 404}, {x.tenant, 404}} {
		add(c.who, "&draft=true", c.status)
	}

	// 98 files and 48 drafts leave room for two files.
	fill(98, false, x.admin)
	fill(48, true, x.op)
	first, second := add(x.op, "&draft=true", 201), add(x.op, "&draft=true", 201)
	add(x.op, "&draft=true", 409)
	third := add(x.admin, "&draft=true", 201)
	add(x.admin, "", 201)
	c := decode[Comment](t, x.call(x.op, "POST", path+"/comments", body(first), 201))
	add(x.admin, "", 409)
	add(x.admin, "&draft=true", 409)
	x.call(x.op, "POST", path+"/comments", body(second), 409)
	x.call(x.op, "PUT", "/api/work/comments/"+c.ID, body(second), 409)
	// A comment that shows no draft is posted on a full issue.
	x.call(x.op, "PUT", "/api/work/comments/"+c.ID, body(first), 200)

	// A day later the draft is gone, also before the sweep.
	if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_attachments SET deleted_at=now() WHERE name='f.txt'`); err != nil {
		t.Fatal(err)
	}
	age(first)
	age(second)
	x.call(x.op, "GET", "/api/work/attachments/"+second.ID, nil, 404)
	if raw := string(x.call(x.op, "GET", path+"/attachments", nil, 200)); strings.Contains(raw, second.ID) || !strings.Contains(raw, first.ID) {
		t.Fatalf("the files %s", raw)
	}
	x.call(x.op, "POST", path+"/comments", body(second), 409)
	x.m.SweepDrafts(context.Background())
	if gone(first) || !gone(second) || gone(third) {
		t.Fatal("the sweep removes drafts older than a day, and nothing else")
	}
	x.call(x.op, "POST", path+"/comments", body(second), 409)
	x.call(x.admin, "POST", path+"/comments", body(third), 201)
}

// TestSuggestedPeople: suggestions name nobody who works only on issues the
// person may not see.
func TestSuggestedPeople(t *testing.T) {
	x := newPlanner(t, "PICK")
	level := decode[SecurityLevel](t, x.call(x.admin, "POST", "/api/work/projects/PICK/security-levels", SecurityLevelInput{Name: "Few", Members: []SecurityMember{{Kind: "user", ID: x.admin.id}}}, 201))
	open, secret := x.issue(nil), x.issue(map[string]any{"securityId": level.ID})
	for key, who := range map[string]person{open.Key: x.op, secret.Key: x.viewer} {
		if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_issues SET assignee_id=$2,assignee_name=$2 WHERE key=$1`, key, who.id); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		who  person
		role string
		want []string
	}{{x.op, "operator", []string{x.op.id}}, {x.admin, "admin", []string{x.op.id, x.viewer.id}}} {
		v := x.m.viewerOf(x.ctx, platform.User{ID: c.who.id, Role: c.role})
		p, _, err := x.m.project(x.ctx, v, "PICK")
		if err != nil {
			t.Fatal(err)
		}
		people, _, err := x.m.suggestChoices(x.ctx, v, p)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, one := range people {
			got = append(got, one.id)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Fatalf("%s is offered %v, want %v", c.role, got, c.want)
		}
	}
}

// TestSprintStartRace: sprints started at once never pass the board's limit.
func TestSprintStartRace(t *testing.T) {
	x := newPlanner(t, "RACE")
	for _, c := range []struct {
		parallel bool
		sprints  int
		want     int
	}{{false, 6, 1}, {true, 9, maxActiveSprints}} {
		b := decode[Board](t, x.call(x.admin, "POST", "/api/work/boards", BoardInput{ProjectID: "RACE", Name: fmt.Sprintf("Plan %v", c.parallel), Kind: "scrum"}, 201))
		if c.parallel {
			cfg := b.Config
			cfg.ParallelSprints = true
			b = decode[Board](t, x.call(x.admin, "PUT", "/api/work/boards/"+b.ID, BoardInput{Name: b.Name, Config: &cfg, Version: b.Version}, 200))
		}
		var list []Sprint
		for range c.sprints {
			list = append(list, decode[Sprint](t, x.call(x.admin, "POST", "/api/work/boards/"+b.ID+"/sprints", SprintInput{}, 201)))
		}
		codes := make([]int, len(list))
		var wg sync.WaitGroup
		for i, s := range list {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = x.resp(x.admin, "POST", "/api/work/sprints/"+s.ID+"/start", SprintInput{Version: s.Version}).Code
			}()
		}
		wg.Wait()
		started := 0
		for _, code := range codes {
			if code == 200 {
				started++
			} else if code != 409 {
				t.Fatalf("answers %v", codes)
			}
		}
		var active int
		if err := x.m.DB.QueryRow(x.ctx, `SELECT count(*) FROM work_sprints WHERE board_id::text=$1 AND state='active'`, b.ID).Scan(&active); err != nil || active != c.want || started != c.want {
			t.Fatalf("parallel %v: %d active, %d started, want %d: %v", c.parallel, active, started, c.want, err)
		}
	}
}

// TestPersonalPerTenant: a person's preferences and marks are theirs in each
// tenant, also after an upgrade.
func TestPersonalPerTenant(t *testing.T) {
	x := newPlanner(t, "OWN")
	for range 2 {
		for _, table := range []string{"work_preferences", "work_marks"} {
			var first string
			if err := x.m.DB.QueryRow(x.ctx, `SELECT a.attname FROM pg_index i JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=i.indkey[0] WHERE i.indrelid=to_regclass($1) AND i.indisprimary`, table).Scan(&first); err != nil || first != "tenant_id" {
				t.Fatalf("%s is keyed on %q first: %v", table, first, err)
			}
		}
		// The change runs again on tables that have it.
		if _, err := x.m.DB.Exec(x.ctx, `DELETE FROM module_migrations WHERE module='work' AND version=33`); err != nil {
			t.Fatal(err)
		}
		if _, err := New(x.ctx, x.m.DB); err != nil {
			t.Fatal(err)
		}
	}
	there := x.op
	there.tenant = "2"
	if _, err := x.m.DB.Exec(x.ctx, `INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1)`, x.op.id); err != nil {
		t.Fatal(err)
	}
	x.call(x.op, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{"status"}, View: "split"}, 200)
	x.call(there, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{"priority", "labels"}, View: "list", Shortcuts: true}, 200)
	x.call(there, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{"priority"}, View: "list", Shortcuts: true}, 200)
	if p := decode[WorkPreferences](t, x.call(x.op, "GET", "/api/work/preferences", nil, 200)); p.View != "split" || !slices.Equal(p.Columns, []string{"status"}) || p.Shortcuts {
		t.Fatalf("the first tenant's preferences %+v", p)
	}
	if p := decode[WorkPreferences](t, x.call(there, "GET", "/api/work/preferences", nil, 200)); p.View != "list" || !slices.Equal(p.Columns, []string{"priority"}) || !p.Shortcuts {
		t.Fatalf("the second tenant's preferences %+v", p)
	}
}

// TestRestrictedMail: mail joins a request with a security level only while
// its sender sees the request; participants and members of the organisation
// it is shared with reply to one without a level.
func TestRestrictedMail(t *testing.T) {
	x := newPlanner(t, "MAIL")
	for _, sql := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person'`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT ''`,
	} {
		if _, err := x.m.DB.Exec(x.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/work/projects/MAIL"
	desk := decode[Desk](t, x.call(x.admin, "GET", base+"/desk", nil, 200))
	desk.Enabled, desk.AllCustomers = true, true
	x.call(x.admin, "PUT", base+"/desk", desk, 200)
	rt := decode[RequestType](t, x.call(x.admin, "POST", base+"/request-types", RequestType{Name: "Help", TypeID: x.task}, 201))
	x.call(x.admin, "POST", base+"/slas", SLA{Name: "Respond", Metric: "first_response", TargetMinutes: 60, WarnPercent: 50}, 201)
	org := decode[Org](t, x.call(x.admin, "POST", "/api/work/orgs", Org{Name: "Example Org"}, 201))
	who := map[string]person{}
	for _, name := range []string{"cora", "carl", "cleo"} {
		p := x.person(name, "viewer", "")
		if _, err := x.m.DB.Exec(x.ctx, `UPDATE users SET kind='customer',email=$2 WHERE id=$1`, p.id, name+"@example.com"); err != nil {
			t.Fatal(err)
		}
		if name != "cleo" {
			x.call(x.admin, "PUT", "/api/work/orgs/"+org.ID+"/members/"+p.id, nil, 204)
		}
		who[name] = p
	}
	req := decode[PortalRequest](t, x.portalCall(who["cora"], "POST", "/desks/MAIL/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "Printer", OrgID: org.ID}, 201))
	x.call(x.admin, "POST", "/api/work/issues/"+req.Key+"/participants", ParticipantInput{Person: "cleo"}, 200)
	x.call(x.admin, "PUT", base+"/email-in", EmailIn{Enabled: true, Senders: []string{"@example.com"}, AuthServIDs: []string{"mx.example.com"}, TypeID: x.task}, 200)
	mail := func(name string) EmailResult {
		t.Helper()
		return decode[EmailResult](t, x.call(x.admin, "POST", base+"/email", EmailMessage{From: name + "@example.com", Subject: "Re: [" + req.Key + "] Printer", Text: "Still broken, says " + name,
			Headers: map[string]string{"Authentication-Results": "mx.example.com; dkim=pass header.d=example.com"}}, 200))
	}
	public := func(name string) bool {
		var ok bool
		_ = x.m.DB.QueryRow(x.ctx, `SELECT EXISTS(SELECT 1 FROM work_comments WHERE author_id=$1 AND visibility='public')`, who[name].id).Scan(&ok)
		return ok
	}
	for _, name := range []string{"cora", "carl", "cleo"} {
		if r := mail(name); r.Result != "commented" || r.Issue != req.Key || !public(name) {
			t.Fatalf("mail from %s: %+v", name, r)
		}
	}
	level := decode[SecurityLevel](t, x.call(x.admin, "POST", base+"/security-levels", SecurityLevelInput{Name: "Few"}, 201))
	if _, err := x.m.DB.Exec(x.ctx, `UPDATE work_issues SET security_id=$2::uuid WHERE key=$1`, req.Key, level.ID); err != nil {
		t.Fatal(err)
	}
	goals := func(who person) int {
		return decode[SLAReport](t, x.call(who, "GET", base+"/sla-report?days=7", nil, 200)).Goals[0].Total
	}
	if a, b := goals(x.op), goals(x.admin); a != 0 || b != 1 {
		t.Fatalf("the SLA report counts %d and %d", a, b)
	}
	count := func() (n int) {
		_ = x.m.DB.QueryRow(x.ctx, `SELECT count(*) FROM work_comments c JOIN work_issues i ON i.id=c.issue_id WHERE i.key=$1`, req.Key).Scan(&n)
		return
	}
	before := count()
	for _, name := range []string{"carl", "cleo"} {
		if r := mail(name); r.Result != "created" || r.Issue == req.Key {
			t.Fatalf("mail from %s, who no longer sees the request: %+v", name, r)
		}
	}
	if count() != before {
		t.Fatal("mail joined a request its sender does not see")
	}
	if r := mail("cora"); r.Result != "commented" || count() != before+1 {
		t.Fatalf("the reporter's mail: %+v", r)
	}

	// Chat rooms hear of major incidents without a level only.
	posts := make(chan ChatPost, 4)
	x.m.ChatName = func(context.Context, string) string { return "Ops" }
	x.m.Chat = func(_ context.Context, _ string, p ChatPost) error { posts <- p; return nil }
	x.call(x.admin, "PUT", base+"/chat", ChatSettings{AlerterID: "chat-1", Events: []string{"major"}}, 200)
	open := x.issue(nil)
	var id string
	if err := x.m.DB.QueryRow(x.ctx, `SELECT id::text FROM work_issues WHERE key=$1`, req.Key).Scan(&id); err != nil {
		t.Fatal(err)
	}
	x.m.postMajor(x.ctx, x.p.ID, issueRef{id: id, key: req.Key}, "Hidden words")
	x.m.postMajor(x.ctx, x.p.ID, issueRef{id: open.ID, key: open.Key}, "Open words")
	select {
	case p := <-posts:
		if !strings.Contains(p.Title, open.Key) {
			t.Fatalf("posted %+v", p)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nothing was posted")
	}
	select {
	case p := <-posts:
		t.Fatalf("also posted %+v", p)
	case <-time.After(500 * time.Millisecond):
	}
}

// TestImportedMarkup: what an import brings stays text, and its links are
// web addresses or nothing.
func TestImportedMarkup(t *testing.T) {
	x := newPlanner(t, "IMP")
	const evil = "<img src=x onerror=alert(1)> [go](javascript:alert(2)) ![p](https://example.com/p.png)"
	job := x.ranImport(x.admin, x.readyImport(x.admin, "IMP", "jira_json", ImportData{Issues: []ImportIssue{{
		Ref: "1", Summary: "<script>x</script>", Description: evil, Type: "Task", Status: "To Do", URL: "javascript:alert(3)",
		Comments: []ImportComment{{Body: evil}}, Attachments: []ImportAttachment{{Name: "a.html", URL: "javascript:alert(4)"}},
		Links: []ImportLink{{Kind: "merge_request", Ref: "7", Title: "x", URL: "javascript:alert(5)"}},
	}}}), ImportMapping{})
	if job.State != "done" {
		t.Fatalf("the import %+v", job)
	}
	is := decode[IssuePage](t, x.call(x.admin, "GET", "/api/work/issues?project=IMP", nil, 200)).Items[0]
	full := decode[Issue](t, x.call(x.admin, "GET", "/api/work/issues/"+is.Key, nil, 200))
	if full.Summary != "<script>x</script>" || !strings.HasPrefix(full.Description, evil) {
		t.Fatalf("the text changed: %q %q", full.Summary, full.Description)
	}
	// Addresses in the text are words there; only a link's own address opens.
	if refs := string(x.call(x.admin, "GET", "/api/work/issues/"+is.Key+"/refs", nil, 200)); !strings.Contains(refs, `"ref":"7"`) || strings.Contains(refs, "javascript") {
		t.Fatalf("a script address was kept: %s", refs)
	}
}
