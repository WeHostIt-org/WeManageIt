package docs

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// DW6 review: regression tests, one or more per finding.

// Finding 1: inside a tenant nobody is told as an instance administrator;
// a tenant member with users.role admin is told only what their rights in
// the tenant let them read.
func TestReviewTenantAdminMention(t *testing.T) {
	h := newHarness(t)
	out := &sent{}
	h.m.Inbox = out.inbox
	t2 := h.person("t2owner", "admin", "2")
	staff := h.person("staff", "admin", "2")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1),(2,$2) ON CONFLICT DO NOTHING`, staff.id, t2.id); err != nil {
		t.Fatal(err)
	}
	s := decode[Space](t, h.call(t2, "POST", "/api/docs/spaces", map[string]any{"name": "Board", "visibility": "restricted"}, 201))
	p := newPage(h, t2, s.ID, "", "Layoff Plan", "x")
	asGate := staff
	asGate.role = "operator"
	h.call(asGate, "GET", "/api/docs/pages/"+p.ID, nil, 404)
	h.call(t2, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "@staff confidential numbers here"}, 201)
	h.drain()
	if got := out.to(staff.id); len(got) > 0 {
		t.Fatalf("staff told of a page they cannot open in the tenant: %v", got)
	}
}

// Finding 2: in the platform tenant, people who are only members of other
// tenants are not told. Finding 7: no answers to deleted comments.
func TestReviewPlatformForeignMention(t *testing.T) {
	h := newHarness(t)
	out := &sent{}
	h.m.Inbox = out.inbox
	root := h.person("root", "admin", "")
	outsider := h.person("outsider", "viewer", "2")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO tenant_members(tenant_id,user_id) VALUES(2,$1) ON CONFLICT DO NOTHING`, outsider.id); err != nil {
		t.Fatal(err)
	}
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Platform Secrets", "x")
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "@outsider hello"}, 201)
	h.drain()
	if got := out.to(outsider.id); len(got) > 0 {
		t.Fatalf("a tenant-2-only person was told of a platform page: %v", got)
	}
	c := decode[Comment](t, h.call(root, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "top"}, 201))
	h.call(root, "DELETE", "/api/docs/comments/"+c.ID, nil, 204)
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "reply", "parentId": c.ID}, 400)
}

// Finding 3: nothing is sent while the comment's transaction runs; every
// watcher past any former cap is told, filtered by access; comments that
// arrive together reach a watcher as one notification (finding 10).
func TestReviewWatchersAllTold(t *testing.T) {
	h := newHarness(t)
	out := &sent{}
	h.m.Inbox = out.inbox
	root := h.person("root", "admin", "")
	ann := h.person("ann", "operator", "")
	denied := h.person("denied", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Crowd", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Popular", "x")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO users(id,username,role,password_hash) SELECT gen_random_uuid(),'crowd'||g,'viewer','' FROM generate_series(1,600) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO docs_watches(page_id,tenant_id,user_id) SELECT $1,1,id::text FROM users WHERE username LIKE 'crowd%'`, p.ID); err != nil {
		t.Fatal(err)
	}
	h.call(denied, "PUT", "/api/docs/pages/"+p.ID+"/watch", nil, 204)
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+p.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": denied.id, "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "one"}, 201)
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "two"}, 201)
	if len(out.list) != 0 {
		t.Fatalf("sent with the comment: %v", out.list[:1])
	}
	h.drain()
	if len(out.list) != 600 {
		t.Fatalf("told %d watchers, want 600", len(out.list))
	}
	if !strings.Contains(out.list[0], "2 new comments on Popular") {
		t.Fatalf("not one notification for both: %s", out.list[0])
	}
	if len(out.to(denied.id)) != 0 || len(out.to(ann.id)) != 0 {
		t.Fatal("a denied watcher or the author was told")
	}
	var pending int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_notices WHERE sent_at IS NULL`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("pending notices %d %v", pending, err)
	}
}

// Finding 10: limits are kept in the database (so they hold across Core
// nodes): comments per person, and mentions per recipient.
func TestReviewLimitsShared(t *testing.T) {
	h := newHarness(t)
	out := &sent{}
	h.m.Inbox = out.inbox
	root := h.person("root", "admin", "")
	ann := h.person("ann", "operator", "")
	eve := h.person("eve", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Noisy", "x")
	for i := range commentRate {
		h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": fmt.Sprintf("@eve ping %d", i)}, 201)
		// Sent one run at a time (mentions found in one run are told once).
		h.drain()
	}
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "one more"}, 429)
	var hits int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT hits FROM docs_limits WHERE key=$1`, "comment:"+ann.id).Scan(&hits); err != nil || hits <= commentRate {
		t.Fatalf("comment limit not stored: %d %v", hits, err)
	}
	h.drain()
	if got := len(out.to(eve.id)); got != mentionRate {
		t.Fatalf("eve was mentioned %d times, want the limit %d", got, mentionRate)
	}
}

// Finding 6: the comment cap holds under concurrent comments.
func TestReviewCommentCapRace(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Busy", "x")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO docs_comments(id,tenant_id,page_id,author_id,author_name,body) SELECT gen_random_uuid(),1,$1,'x','x','filler' FROM generate_series(1,$2::int)`, p.ID, maxPageComments-5); err != nil {
		t.Fatal(err)
	}
	var people []person
	for i := range 20 {
		people = append(people, h.person(fmt.Sprintf("u%d", i), "viewer", ""))
	}
	var wg sync.WaitGroup
	for _, pp := range people {
		wg.Add(1)
		go func(pp person) {
			defer wg.Done()
			req := httptest.NewRequest("POST", "/api/docs/pages/"+p.ID+"/comments", strings.NewReader(`{"body":"race"}`))
			req.Header.Set("X-Test-User", pp.id)
			req.Header.Set("X-Test-Name", pp.name)
			req.Header.Set("X-Test-Role", pp.role)
			req.Header.Set("Content-Type", "application/json")
			serve(h, req)
		}(pp)
	}
	wg.Wait()
	var n int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_comments WHERE page_id=$1`, p.ID).Scan(&n); err != nil || n != maxPageComments {
		t.Fatalf("comments %d, want the cap %d (%v)", n, maxPageComments, err)
	}
}

// Finding 9: audit entries name the comment; an edit keeps the earlier
// text, shown to the page's administrators only; who deleted is shown.
func TestReviewCommentAuditHistory(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	ann := h.person("ann", "operator", "")
	bob := h.person("bob", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Notes", "x")
	c := decode[Comment](t, h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "first words"}, 201))
	h.call(ann, "PUT", "/api/docs/comments/"+c.ID, map[string]any{"body": "second words"}, 200)
	admin := decode[Comments](t, h.call(root, "GET", "/api/docs/pages/"+p.ID+"/comments", nil, 200))
	if len(admin.Comments[0].Earlier) != 1 || admin.Comments[0].Earlier[0].Body != "first words" || admin.Comments[0].Earlier[0].EditedBy != "ann" {
		t.Fatalf("earlier text for administrators: %+v", admin.Comments[0])
	}
	if reader := decode[Comments](t, h.call(bob, "GET", "/api/docs/pages/"+p.ID+"/comments", nil, 200)); len(reader.Comments[0].Earlier) != 0 {
		t.Fatal("a reader sees the earlier text")
	}
	h.call(root, "DELETE", "/api/docs/comments/"+c.ID, nil, 204)
	gone := decode[Comments](t, h.call(bob, "GET", "/api/docs/pages/"+p.ID+"/comments", nil, 200)).Comments[0]
	if !gone.Deleted || gone.DeletedBy != "root" || gone.DeletedAt == nil || gone.Body != "" || len(gone.Earlier) != 0 {
		t.Fatalf("deleted comment %+v", gone)
	}
	want := commentResource(p.ID, c.ID)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var n int
		if err := h.m.DB.QueryRow(h.ctx, `SELECT count(DISTINCT action) FROM audit WHERE resource=$1 AND action IN ('docs.comment.create','docs.comment.update','docs.comment.delete')`, want).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("audit entries naming %s: %d of 3", want, n)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Findings 4, 5 and 8: Page Health passes over a page made after the tree
// was read, is limited per person, pages through Inventory, and says what
// it could not check.
func TestReviewPageHealth(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	far := make([]map[string]any, healthHostPage)
	for i := range far {
		far[i] = map[string]any{"name": fmt.Sprintf("filler-host-%03d", i)}
	}
	h.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/api/inventory/assets" && q.Get("state") == "removed" && q.Get("offset") == "0":
			platform.JSON(w, 200, map[string]any{"items": far})
		case r.URL.Path == "/api/inventory/assets" && q.Get("state") == "removed":
			platform.JSON(w, 200, map[string]any{"items": []map[string]any{{"name": "late-host-9"}}})
		case r.URL.Path == "/api/inventory/assets" && q.Get("lifecycle") == "disposed":
			platform.Error(w, 500, "down")
		case r.URL.Path == "/api/inventory/assets":
			platform.JSON(w, 200, map[string]any{"items": []map[string]any{}})
		default:
			platform.Error(w, 404, "Not found")
		}
	})
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	newPage(h, root, s.ID, "", "Old Hosts", "We still run late-host-9 here.")
	afterHealthWorld = func() {
		_, _ = h.m.DB.Exec(h.ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,slug,title,body) VALUES(gen_random_uuid(),1,$1,'sneaky','Sneaky','late-host-9')`, s.ID)
	}
	defer func() { afterHealthWorld = func() {} }()
	rep := decode[HealthReport](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/health", nil, 200))
	afterHealthWorld = func() {}
	if rep.Pages != 1 || len(rep.Decommissioned) != 1 || rep.Decommissioned[0].Title != "Old Hosts" {
		t.Fatalf("report %+v", rep)
	}
	if rep.Inventory || len(rep.Unchecked) != 1 || !strings.Contains(rep.Unchecked[0], "disposed assets") {
		t.Fatalf("unchecked %v %v", rep.Inventory, rep.Unchecked)
	}
	for range healthRate - 1 {
		h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/health", nil, 200)
	}
	h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/health", nil, 429)
}
