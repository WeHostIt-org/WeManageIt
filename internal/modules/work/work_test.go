package work

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

func TestEvaluate(t *testing.T) {
	alice := Viewer{UserID: "a", Groups: map[string]bool{"ops": true}}
	bob := Viewer{UserID: "b", Groups: map[string]bool{}}
	admin := Viewer{UserID: "z", Admin: true}
	rule := func(kind, id string, deny bool, perms ...string) Rule {
		return Rule{PrincipalKind: kind, PrincipalID: id, Permissions: perms, Deny: deny}
	}
	cases := []struct {
		name  string
		v     Viewer
		lead  string
		rules []Rule
		want  string
	}{
		{"nobody signed in", Viewer{}, "", []Rule{rule("everyone", "", false, "browse")}, ""},
		{"no rule, no access", bob, "x", nil, ""},
		{"lead holds all", bob, "b", []Rule{rule("user", "b", true)}, strings.Join(Permissions, ",")},
		{"instance admin holds all", admin, "x", []Rule{rule("everyone", "", true)}, strings.Join(Permissions, ",")},
		{"everyone browses", bob, "x", []Rule{rule("everyone", "", false, "browse", "comment")}, "browse,comment,add_comments,edit_own_comments,delete_own_comments"},
		{"group grant", alice, "x", []Rule{rule("group", "ops", false, "browse", "edit")}, "browse,edit,edit_fields,schedule,link,attach,log_work"},
		{"union of rules", alice, "x", []Rule{rule("everyone", "", false, "browse"), rule("user", "a", false, "browse", "create")}, "browse,create"},
		{"deny wins", alice, "x", []Rule{rule("everyone", "", false, "browse"), rule("group", "ops", true)}, ""},
		{"nothing without browse", bob, "x", []Rule{rule("user", "b", false, "edit", "delete")}, ""},
		{"administer implies all", bob, "x", []Rule{rule("user", "b", false, "browse", "administer")}, strings.Join(Permissions, ",")},
		{"unknown group", bob, "x", []Rule{rule("group", "ops", false, "browse")}, ""},
	}
	for _, c := range cases {
		if got := strings.Join(Evaluate(c.v, c.lead, c.rules).List(), ","); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFieldNormalize(t *testing.T) {
	min, max := 1.0, 10.0
	f := func(typ string, opts ...Option) Field {
		return Field{Name: "F", Type: typ, Options: opts, Validation: Validation{Min: &min, Max: &max}}
	}
	sel := []Option{{ID: "a", Value: "A"}, {ID: "b", Value: "B", Disabled: true}, {ID: "c", Value: "C", Children: []Option{{ID: "c1", Value: "C1"}}}}
	good := map[string][]string{
		"text":        {`"hello"`},
		"number":      {`5`, `1`, `10`},
		"date":        {`"2026-12-18"`},
		"datetime":    {`"2026-12-18T10:00:00-05:00"`},
		"select":      {`"a"`},
		"multiselect": {`["a","c"]`},
		"cascading":   {`{"parent":"c","child":"c1"}`, `{"parent":"a"}`},
		"label":       {`["infra","db:main"]`},
		"url":         {`"https://example.com/x"`},
		"money":       {`{"amount":5,"currency":"CAD"}`},
		"duration":    {`5`},
		"user":        {`"5b0a5f2e-1111-4111-8111-111111111111"`},
	}
	bad := map[string][]string{
		"text":        {`5`, `"a\u0000b"`, `"two\nlines"`},
		"number":      {`0`, `11`, `"5"`},
		"date":        {`"18/12/2026"`},
		"select":      {`"b"`, `"zzz"`},
		"multiselect": {`["a","b"]`},
		"cascading":   {`{"parent":"a","child":"c1"}`},
		"label":       {`["has space"]`},
		"url":         {`"javascript:alert(1)"`, `"https://user:pw@example.com"`, `"ftp://example.com"`},
		"money":       {`{"amount":5,"currency":"cad"}`},
		"duration":    {`2.5`},
		"user":        {`"<script>"`},
	}
	for typ, list := range good {
		for _, raw := range list {
			if s, err := f(typ, sel...).normalize(json.RawMessage(raw)); err != nil || s == nil {
				t.Errorf("%s %s: %v", typ, raw, err)
			}
		}
	}
	for typ, list := range bad {
		for _, raw := range list {
			if _, err := f(typ, sel...).normalize(json.RawMessage(raw)); err == nil {
				t.Errorf("%s %s: accepted", typ, raw)
			}
		}
	}
	if s, err := f("text").normalize(json.RawMessage(`null`)); s != nil || err != nil {
		t.Error("null is no value")
	}
	for in, want := range map[string]string{"../../etc/passwd": "passwd", "a\"b<c>.png": "abc.png", "C:\\x\\y.log": "y.log", "": "file", "..": "file"} {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// harness serves the module with a person and a tenant taken from test
// headers, as auth and the tenancy gate would set them.
type harness struct {
	t      *testing.T
	ctx    context.Context
	m      *Module
	h      http.Handler
	mu     sync.Mutex
	notice []Notice
}

func newHarness(t *testing.T) *harness {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "work_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for _, sql := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active'`,
		`CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text NOT NULL,tenant_id bigint NOT NULL DEFAULT 1)`,
		`CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid NOT NULL,user_id uuid NOT NULL,tenant_id bigint NOT NULL DEFAULT 1)`,
		`CREATE TABLE IF NOT EXISTS tenant_members(tenant_id bigint NOT NULL,user_id uuid NOT NULL,role text NOT NULL DEFAULT 'operator',removed_at timestamptz)`,
	} {
		if _, err := db.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(ctx, db); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, ctx: ctx, m: m}
	m.Inbox = func(_ context.Context, n Notice) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.notice = append(h.notice, n)
		return nil
	}
	mux := http.NewServeMux()
	m.Register(mux)
	h.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := platform.WithUser(r.Context(), platform.User{ID: r.Header.Get("X-Test-User"), Username: r.Header.Get("X-Test-Name"), Role: r.Header.Get("X-Test-Role")})
		if r.Header.Get("X-Test-Tenant") == "2" {
			c = tenant.With(c, 2)
		} else {
			c = tenant.With(c, tenant.Platform)
		}
		mux.ServeHTTP(w, r.WithContext(c))
	})
	return h
}

type person struct{ id, name, role, tenant string }

func (h *harness) person(name, role, tn string) person {
	p := person{id: platform.ID(), name: name, role: role, tenant: tn}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO users(id,username,role,password_hash) VALUES($1,$2,$3,'')`, p.id, name, role); err != nil {
		h.t.Fatal(err)
	}
	if tn == "2" {
		if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1)`, p.id); err != nil {
			h.t.Fatal(err)
		}
	}
	return p
}

func (h *harness) call(p person, method, path string, body any, want int) []byte {
	h.t.Helper()
	var reader io.Reader
	if b, ok := body.([]byte); ok {
		reader = bytes.NewReader(b)
	} else if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("X-Test-User", p.id)
	req.Header.Set("X-Test-Name", p.name)
	req.Header.Set("X-Test-Role", p.role)
	req.Header.Set("X-Test-Tenant", p.tenant)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if rec.Code != want {
		h.t.Fatalf("%s %s as %s: %d, want %d: %s", method, path, p.name, rec.Code, want, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func (h *harness) resp(p person, method, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Header.Set("X-Test-User", p.id)
	req.Header.Set("X-Test-Name", p.name)
	req.Header.Set("X-Test-Role", p.role)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return v
}

func TestIssueCore(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	viewer := h.person("vera", "viewer", "")
	outsider := h.person("oscar", "operator", "")
	other := h.person("tina", "admin", "2")

	// Defaults exist on first use.
	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	byName := map[string]IssueType{}
	for _, ty := range types {
		byName[ty.Name] = ty
	}
	if byName["Epic"].Level != 1 || byName["Sub-task"].Level != -1 || byName["Initiative"].Level != 2 {
		t.Fatalf("issue types %+v", types)
	}
	statuses := decode[[]Status](t, h.call(admin, "GET", "/api/work/statuses", nil, 200))
	var done Status
	for _, s := range statuses {
		if s.Name == "Done" {
			done = s
		}
	}
	if done.Category != "done" {
		t.Fatalf("statuses %+v", statuses)
	}

	// Viewers may not create projects by default; bad keys are refused.
	h.call(viewer, "POST", "/api/work/projects", ProjectInput{Key: "VIEW", Name: "V", Template: "tasks"}, 403)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "x", Name: "X", Template: "tasks"}, 400)
	proj := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201))
	if len(proj.IssueTypeIDs) != 6 || proj.LeadID != admin.id {
		t.Fatalf("project %+v", proj)
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Again", Template: "tasks"}, 409)

	// A project nobody shares does not exist for others, nor do its issues.
	h.call(op, "GET", "/api/work/projects/OPS", nil, 404)
	if l := decode[[]Project](t, h.call(op, "GET", "/api/work/projects", nil, 200)); len(l) != 0 {
		t.Fatalf("operator sees %d projects", len(l))
	}

	// A required custom field for bugs.
	sev := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Severity", Type: "select", Required: true,
		Options: []Option{{Value: "Minor"}, {Value: "Major"}}, TypeIDs: []string{byName["Bug"].ID}}, 201))["id"]
	secret := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Cost Centre", Type: "text", ViewAccess: "administer", EditAccess: "administer"}, 201))["id"]

	// Rules: everyone browses and comments, otto works.
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "everyone", Permissions: []string{"browse", "comment"}},
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "assign", "transition", "comment"}},
		{PrincipalKind: "user", PrincipalID: outsider.id, Deny: true},
	}}, 200)
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint}, 409)
	h.call(outsider, "GET", "/api/work/projects/OPS", nil, 404)
	h.call(viewer, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Task"].ID, Summary: "No"}, 403)

	// Creating: required fields, numbering, hierarchy.
	h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Bug"].ID, Summary: "Disk full"}, 400)
	bug := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Bug"].ID, Summary: "Disk full on db1",
		Description: "Please look @vera and @oscar", Labels: []string{"storage"}, Fields: map[string]json.RawMessage{sev: json.RawMessage(`"major"`)}}, 201))
	if bug.Key != "OPS-1" || string(bug.Fields[sev]) != `"major"` || bug.StatusCategory != "todo" || !bug.Watching {
		t.Fatalf("bug %+v", bug)
	}
	h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Task"].ID, Summary: "x", Fields: map[string]json.RawMessage{secret: json.RawMessage(`"CC1"`)}}, 400)
	h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Sub-task"].ID, Summary: "orphan"}, 400)
	epic := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Epic"].ID, Summary: "Storage"}, 201))
	h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Sub-task"].ID, Summary: "bad parent", ParentID: epic.Key}, 400)
	sub := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Sub-task"].ID, Summary: "Clean logs", ParentID: bug.Key}, 201))
	if sub.Key != "OPS-3" || sub.Parent == nil || sub.Parent.Key != "OPS-1" {
		t.Fatalf("sub-task %+v", sub)
	}

	// Mentions reach only people who may browse the project.
	h.mu.Lock()
	var to []string
	for _, n := range h.notice {
		to = append(to, n.UserID)
	}
	h.mu.Unlock()
	if len(to) != 1 || to[0] != viewer.id {
		t.Fatalf("notices went to %v, want vera only", to)
	}

	// Editing: stale revisions, history, assign, parent.
	up := decode[Issue](t, h.call(op, "PUT", "/api/work/issues/OPS-1", map[string]any{"revision": bug.Revision, "summary": "Disk full on db1 and db2", "parentId": epic.Key, "assigneeId": op.id}, 200))
	if up.Revision != bug.Revision+1 || up.ParentID != epic.ID || up.AssigneeName != "otto" {
		t.Fatalf("update %+v", up)
	}
	h.call(op, "PUT", "/api/work/issues/OPS-1", map[string]any{"revision": bug.Revision, "summary": "stale"}, 409)
	h.call(viewer, "PUT", "/api/work/issues/OPS-1", map[string]any{"revision": up.Revision, "summary": "no"}, 403)
	h.call(op, "PUT", "/api/work/issues/OPS-1", map[string]any{"revision": up.Revision, "assigneeId": outsider.id}, 400)
	// The administrator-only field is invisible to otto and settable by ada.
	h.call(admin, "PUT", "/api/work/issues/OPS-1", map[string]any{"revision": up.Revision, "fields": map[string]any{secret: "CC1"}}, 200)
	seen := decode[Issue](t, h.call(op, "GET", "/api/work/issues/OPS-1", nil, 200))
	if _, ok := seen.Fields[secret]; ok {
		t.Fatal("otto sees an administrator-only field")
	}
	for _, c := range decode[[]Change](t, h.call(op, "GET", "/api/work/issues/OPS-1/history", nil, 200)) {
		if strings.HasPrefix(c.Field, "cf:"+secret) {
			t.Fatal("otto sees the history of an administrator-only field")
		}
	}

	// Transitions set and clear the resolution.
	tr := decode[Issue](t, h.call(op, "POST", "/api/work/issues/OPS-1/transition", TransitionInput{StatusID: done.ID, Revision: seen.Revision}, 200))
	if tr.Resolution != "done" || tr.StatusCategory != "done" {
		t.Fatalf("transition %+v", tr)
	}

	// Comments, reactions and mentions.
	h.call(viewer, "POST", "/api/work/issues/OPS-1/comments", CommentInput{Body: "Seen it, thanks @otto"}, 201)
	c := decode[Comment](t, h.call(op, "POST", "/api/work/issues/OPS-1/comments", CommentInput{Body: "Fixed", Visibility: "public"}, 201))
	h.call(viewer, "PUT", "/api/work/comments/"+c.ID, CommentInput{Body: "hijack"}, 403)
	if r := decode[Comment](t, h.call(viewer, "POST", "/api/work/comments/"+c.ID+"/reactions", ReactionInput{Emoji: "heart"}, 200)); len(r.Reactions) != 1 || !r.Reactions[0].Mine {
		t.Fatalf("reaction %+v", r)
	}
	if list := decode[[]Comment](t, h.call(op, "GET", "/api/work/issues/OPS-1/comments", nil, 200)); len(list) != 2 {
		t.Fatalf("comments %d", len(list))
	}

	// Work logs reduce the remaining estimate.
	h.call(op, "PUT", "/api/work/issues/OPS-2", map[string]any{"revision": epic.Revision, "originalEstimate": 120, "remainingEstimate": 120}, 200)
	h.call(op, "POST", "/api/work/issues/OPS-2/worklogs", WorklogInput{Minutes: 30, Note: "Looked"}, 201)
	if e := decode[Issue](t, h.call(op, "GET", "/api/work/issues/OPS-2", nil, 200)); e.TimeSpent != 30 || e.RemainingEstimate == nil || *e.RemainingEstimate != 90 {
		t.Fatalf("estimates %+v", e)
	}

	// Attachments: types from the settings, sniffed content, downloads
	// that never render.
	h.call(op, "POST", "/api/work/issues/OPS-1/attachments?name=page.html", []byte("<script>alert(1)</script>"), 415)
	a := decode[Attachment](t, h.call(op, "POST", "/api/work/issues/OPS-1/attachments?name=..%2Fnotes.txt", []byte("<html><script>alert(1)</script>"), 201))
	if a.Name != "notes.txt" || a.ContentType == "text/html" {
		t.Fatalf("attachment %+v", a)
	}
	req := httptest.NewRequest("GET", "/api/work/attachments/"+a.ID, nil)
	req.Header.Set("X-Test-User", viewer.id)
	req.Header.Set("X-Test-Role", "viewer")
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download %d %v", rec.Code, rec.Header())
	}
	h.call(outsider, "GET", "/api/work/attachments/"+a.ID, nil, 404)

	// Links never show issues of projects the reader may not browse.
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Security", Template: "tasks"}, 201)
	secIssue := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: byName["Task"].ID, Summary: "Rotate keys"}, 201))
	links := decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200))
	h.call(admin, "POST", "/api/work/issues/OPS-1/links", LinkInput{TypeID: links[0].ID, IssueID: secIssue.Key}, 201)
	h.call(op, "POST", "/api/work/issues/OPS-1/links", LinkInput{TypeID: links[0].ID, IssueID: secIssue.Key}, 404)
	if l := decode[[]Link](t, h.call(op, "GET", "/api/work/issues/OPS-1/links", nil, 200)); len(l) != 0 {
		t.Fatalf("otto sees %d links into SEC", len(l))
	}
	if l := decode[[]Link](t, h.call(admin, "GET", "/api/work/issues/OPS-1/links", nil, 200)); len(l) != 1 || l[0].Issue.Key != "SEC-1" {
		t.Fatalf("admin links %+v", l)
	}

	// Lists and search name only browsable projects.
	if p := decode[IssuePage](t, h.call(op, "GET", "/api/work/issues?q=SEC-1", nil, 200)); p.Total != 0 {
		t.Fatal("search finds an issue of a project otto may not browse")
	}
	if p := decode[IssuePage](t, h.call(op, "GET", "/api/work/issues?q=disk", nil, 200)); p.Total != 1 {
		t.Fatalf("text search %d", p.Total)
	}
	if p := decode[IssuePage](t, h.call(admin, "GET", "/api/work/issues?project=OPS&parent=OPS-1", nil, 200)); p.Total != 1 {
		t.Fatalf("children %d", p.Total)
	}

	// Trash: kept, restorable, invisible to those who may not delete.
	h.call(op, "DELETE", "/api/work/issues/OPS-3", nil, 403)
	h.call(admin, "DELETE", "/api/work/issues/OPS-1", nil, 409) // it has a sub-task
	h.call(admin, "DELETE", "/api/work/issues/OPS-3", nil, 200)
	h.call(op, "GET", "/api/work/issues/OPS-3", nil, 404)
	h.call(admin, "POST", "/api/work/issues/OPS-3/restore", nil, 200)
	h.call(op, "GET", "/api/work/issues/OPS-3", nil, 200)

	// Your work.
	mine := decode[MyWork](t, h.call(op, "GET", "/api/work/my-work", nil, 200))
	if len(mine.Recent) == 0 {
		t.Fatalf("my work %+v", mine)
	}

	// Archived projects are read-only.
	h.call(admin, "POST", "/api/work/projects/OPS/archive", nil, 200)
	h.call(op, "POST", "/api/work/issues/OPS-2/comments", CommentInput{Body: "late"}, 409)
	h.call(admin, "POST", "/api/work/projects/OPS/restore", nil, 200)

	// Another tenant sees nothing of this one.
	h.call(other, "GET", "/api/work/projects/OPS", nil, 404)
	h.call(other, "GET", "/api/work/issues/OPS-1", nil, 404)
	if p := decode[IssuePage](t, h.call(other, "GET", "/api/work/issues", nil, 200)); p.Total != 0 {
		t.Fatal("tenant 2 lists tenant 1 issues")
	}
	if l := decode[[]IssueType](t, h.call(other, "GET", "/api/work/issue-types", nil, 200)); len(l) != 9 || l[0].ID == types[0].ID {
		t.Fatal("tenant 2 shares issue types with the platform")
	}
}

func TestIssueNumbersUnderLoad(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	task := ""
	for _, ty := range types {
		if ty.Name == "Task" {
			task = ty.ID
		}
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "LOAD", Name: "Load", Template: "tasks"}, 201)
	var wg sync.WaitGroup
	keys := make(chan string, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := h.resp(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "LOAD", TypeID: task, Summary: "Parallel"})
			var is Issue
			_ = json.Unmarshal(rec.Body.Bytes(), &is)
			keys <- is.Key
		}()
	}
	wg.Wait()
	close(keys)
	seen := map[string]bool{}
	for k := range keys {
		if k == "" || seen[k] {
			t.Fatalf("duplicate or missing key %q", k)
		}
		seen[k] = true
	}
	if !seen["LOAD-1"] || !seen["LOAD-20"] {
		t.Fatalf("keys %v", seen)
	}
}
