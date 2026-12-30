package work

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestCut cuts on character boundaries and drops invalid bytes.
func TestCut(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"ééé", 2, "éé"}, {"ab", 5, "ab"}, {"a\xffb", 5, "ab"}, {"日本語", 1, "日"}} {
		if got := Cut(c.in, c.n); got != c.want || !utf8.ValidString(got) {
			t.Errorf("Cut(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
	if got := cleanName(strings.Repeat("é", 300) + ".txt"); !utf8.ValidString(got) || utf8.RuneCountInString(got) != 200 {
		t.Errorf("cleanName keeps %d characters, valid %v", utf8.RuneCountInString(got), utf8.ValidString(got))
	}
}

// TestTransferLimits caps file transfers at once per person and in all.
func TestTransferLimits(t *testing.T) {
	var tr transfers
	var held []func()
	for i := 0; i < transfersPerPerson; i++ {
		r, ok := tr.take("a")
		if !ok {
			t.Fatal("refused under the limit")
		}
		held = append(held, r)
	}
	if _, ok := tr.take("a"); ok {
		t.Fatal("a person passed the limit")
	}
	held[0]()
	if _, ok := tr.take("a"); !ok {
		t.Fatal("a released transfer is not given back")
	}
	for i := 0; tr.all < transfersInAll; i++ {
		if _, ok := tr.take(string(rune('b' + i))); !ok {
			t.Fatal("refused under the overall limit")
		}
	}
	if _, ok := tr.take("z"); ok {
		t.Fatal("the overall limit was passed")
	}
}

// TestReviewFixes covers the findings of the WK1 security review.
func TestReviewFixes(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	creator := h.person("cleo", "operator", "")
	// Core's API as the reader: only ada may read asset a1.
	h.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/inventory/assets/a1" && platform.CurrentUser(r).Username == "ada":
			w.Write([]byte(`{"id":"a1","name":"db1 secret name"}`))
		case r.URL.Path == "/api/actions/restart" && platform.CurrentUser(r).Username == "ada":
			w.Write([]byte(`{"id":"restart","name":"Restart the shop","script":"secret"}`))
		case r.URL.Path == "/api/alerts":
			w.Write([]byte(`[]`))
		default:
			w.WriteHeader(404)
		}
	})
	types := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))
	byName := map[string]string{}
	for _, ty := range types {
		byName[ty.Name] = ty.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	sec := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Security", Template: "tasks"}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "comment"}},
		{PrincipalKind: "user", PrincipalID: creator.id, Permissions: []string{"browse", "create"}},
	}}, 200)
	sev := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Severity", Type: "text", Required: true, TypeIDs: []string{byName["Bug"]}}, 201))["id"]
	h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Audit Ref", Type: "text", ProjectIDs: []string{sec.ID}}, 201)
	h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Cost Centre", Type: "text", ViewAccess: "administer", EditAccess: "administer", Default: json.RawMessage(`"CC-SECRET"`)}, 201)

	// 5. Create Issues alone sets custom fields on create; required ones hold.
	h.call(creator, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Bug"], Summary: "No severity"}, 400)
	bug := decode[Issue](t, h.call(creator, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Bug"], Summary: "With severity",
		Fields: map[string]json.RawMessage{sev: json.RawMessage(`"high"`)}}, 201))
	if string(bug.Fields[sev]) != `"high"` {
		t.Fatalf("severity %s", bug.Fields[sev])
	}

	// 11. A new type brings its required fields and drops the old ones.
	task := decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Task"], Summary: "A task"}, 201))
	h.call(op, "PUT", "/api/work/issues/"+task.Key, map[string]any{"revision": task.Revision, "typeId": byName["Bug"]}, 400)
	asBug := decode[Issue](t, h.call(op, "PUT", "/api/work/issues/"+task.Key, map[string]any{"revision": task.Revision, "typeId": byName["Bug"], "fields": map[string]any{sev: "low"}}, 200))
	back := decode[Issue](t, h.call(op, "PUT", "/api/work/issues/"+task.Key, map[string]any{"revision": asBug.Revision, "typeId": byName["Task"]}, 200))
	if _, ok := back.Fields[sev]; ok {
		t.Fatal("a task keeps the bug's severity")
	}

	// 1. Reference names are read for each reader, never stored.
	h.call(admin, "POST", "/api/work/issues/"+bug.Key+"/refs", RefInput{Kind: "asset", Ref: "a1"}, 201)
	// An Action links the same way (WMI-1829): only who may read it links
	// it and reads its name.
	h.call(op, "POST", "/api/work/issues/"+bug.Key+"/refs", RefInput{Kind: "action", Ref: "restart"}, 404)
	h.call(admin, "POST", "/api/work/issues/"+bug.Key+"/refs", RefInput{Kind: "action", Ref: "restart"}, 201)
	for p, want := range map[person]Ref{admin: {Title: "Restart the shop", Available: true}, op: {}} {
		in := decode[Infrastructure](t, h.call(p, "GET", "/api/work/issues/"+bug.Key+"/infrastructure", nil, 200))
		if len(in.Actions) != 1 || in.Actions[0].Title != want.Title || in.Actions[0].Available != want.Available {
			t.Errorf("Actions %+v", in.Actions)
		}
	}
	h.call(admin, "DELETE", "/api/work/issues/"+bug.Key+"/refs?kind=action&ref=restart", nil, 204)
	for _, c := range []struct {
		p     person
		title string
		ok    bool
	}{{admin, "db1 secret name", true}, {op, "", false}} {
		refs := decode[[]Ref](t, h.call(c.p, "GET", "/api/work/issues/"+bug.Key+"/refs", nil, 200))
		if len(refs) != 1 || refs[0].Title != c.title || refs[0].Available != c.ok {
			t.Fatalf("%s sees refs %+v", c.p.name, refs)
		}
		inf := h.call(c.p, "GET", "/api/work/issues/"+bug.Key+"/infrastructure", nil, 200)
		if !c.ok && bytes.Contains(inf, []byte("secret")) {
			t.Fatalf("otto sees the asset's name: %s", inf)
		}
	}

	// 4. Link history names an issue only to readers who may browse it.
	secIssue := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "SEC", TypeID: byName["Task"], Summary: "Hidden"}, 201))
	links := decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200))
	h.call(admin, "POST", "/api/work/issues/"+bug.Key+"/links", LinkInput{TypeID: links[0].ID, IssueID: secIssue.Key}, 201)
	for _, c := range []struct {
		p    person
		want string
	}{{admin, "SEC-1"}, {op, "a hidden issue"}} {
		found := false
		for _, ch := range decode[[]Change](t, h.call(c.p, "GET", "/api/work/issues/"+bug.Key+"/history", nil, 200)) {
			if ch.Field == "link" {
				found = true
				if ch.To != c.want {
					t.Fatalf("%s reads link history %q", c.p.name, ch.To)
				}
			}
		}
		if !found {
			t.Fatal("no link in the history")
		}
	}

	// 2. Long search text cut inside a character is not an error.
	h.call(op, "GET", "/api/work/issues?q="+strings.Repeat("%C3%A9", 300), nil, 200)

	// 3 and 10. Files stream in chunks; active types are always refused.
	big := bytes.Repeat([]byte("log line\n"), chunkSize/9*2+100)
	a := decode[Attachment](t, h.call(op, "POST", "/api/work/issues/"+bug.Key+"/attachments?name=big.log", big, 201))
	req := httptest.NewRequest("GET", "/api/work/attachments/"+a.ID, nil)
	req.Header.Set("X-Test-User", op.id)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), big) || a.Size != len(big) {
		t.Fatalf("download %d, %d bytes of %d", rec.Code, rec.Body.Len(), len(big))
	}
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	for _, ext := range []string{"mhtml", "php", "docm", "lnk", "dll", "reg"} {
		h.call(admin, "PUT", "/api/work/settings", SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, MaxLevel: s.MaxLevel, Version: s.Version,
			AttachmentTypes: append(s.AttachmentTypes, ext)}, 400)
		h.call(op, "POST", "/api/work/issues/"+bug.Key+"/attachments?name=a."+ext, []byte("x"), 415)
	}

	// 6. Limits hold under races: 99 files held, five uploads at once.
	for i := 0; i < 98; i++ {
		if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_attachments(tenant_id,id,issue_id,name,content_type,size,sha256) VALUES($1,$2,$3,'f.txt','text/plain',1,'')`,
			int64(tenant.Platform), platform.ID(), bug.ID); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest("POST", "/api/work/issues/"+bug.Key+"/attachments?name=r.txt", strings.NewReader("race"))
			req.Header.Set("X-Test-User", admin.id)
			req.Header.Set("X-Test-Name", admin.name)
			req.Header.Set("X-Test-Role", "admin")
			rec := httptest.NewRecorder()
			h.h.ServeHTTP(rec, req)
			if rec.Code == 201 {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("%d uploads passed the limit of 100 files", created)
	}

	// 7. A child is not restored while its parent is in the trash.
	parent := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Task"], Summary: "Parent"}, 201))
	child := decode[Issue](t, h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: byName["Sub-task"], Summary: "Child", ParentID: parent.Key}, 201))
	h.call(admin, "DELETE", "/api/work/issues/"+child.Key, nil, 200)
	h.call(admin, "DELETE", "/api/work/issues/"+parent.Key, nil, 200)
	h.call(admin, "POST", "/api/work/issues/"+child.Key+"/restore", nil, 409)
	if c := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/"+child.Key, nil, 200)); c.Parent != nil {
		t.Fatal("a trashed parent is shown")
	}
	h.call(admin, "POST", "/api/work/issues/"+parent.Key+"/restore", nil, 200)
	h.call(admin, "POST", "/api/work/issues/"+child.Key+"/restore", nil, 200)

	// 8. Keys of hidden projects get the same refusal as visible ones, and
	// the field list names only what the reader may see.
	hidden := h.resp(op, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Mine", Template: "tasks"})
	seen := h.resp(op, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Mine", Template: "tasks"})
	if hidden.Code != 409 || hidden.Body.String() != seen.Body.String() {
		t.Fatalf("key refusals differ: %d %s / %d %s", hidden.Code, hidden.Body, seen.Code, seen.Body)
	}
	fields := h.call(op, "GET", "/api/work/fields", nil, 200)
	if bytes.Contains(fields, []byte("Audit Ref")) || bytes.Contains(fields, []byte("CC-SECRET")) || bytes.Contains(fields, []byte(sec.ID)) {
		t.Fatalf("otto's field list: %s", fields)
	}
}
