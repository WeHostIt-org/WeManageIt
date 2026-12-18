package docs

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// sent records notifications.
type sent struct {
	mu   sync.Mutex
	list []string
}

func (s *sent) inbox(_ context.Context, _ pgx.Tx, userID, title, body, link string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, userID+"|"+title+"|"+body+"|"+link)
	return nil
}

func (s *sent) to(userID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, l := range s.list {
		if strings.HasPrefix(l, userID+"|") {
			out = append(out, l)
		}
	}
	return out
}

func (s *sent) reset() {
	s.mu.Lock()
	s.list = nil
	s.mu.Unlock()
}

// Comments: readers comment, authors edit, authors and administrators
// delete (the row stays); mentions and watchers are told only when they
// may read the page.
func TestCommentsMentionsWatching(t *testing.T) {
	h := newHarness(t)
	out := &sent{}
	h.m.Inbox = out.inbox
	root := h.person("root", "admin", "")
	ann := h.person("ann", "operator", "")
	bob := h.person("bob", "viewer", "")
	eve := h.person("eve", "viewer", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	p := newPage(h, root, s.ID, "", "Runbook Notes", "first")
	secret := newPage(h, root, s.ID, "", "Secret Plans", "hidden")
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+secret.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+secret.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": eve.id, "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)

	// Bob watches; Ann comments and mentions Eve and a name nobody has.
	h.call(bob, "PUT", "/api/docs/pages/"+p.ID+"/watch", nil, 204)
	c := decode[Comment](t, h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "Ask @eve and @nobody-here about this."}, 201))
	if len(out.list) != 0 {
		t.Fatalf("told before the background work: %v", out.list)
	}
	h.drain()
	if len(out.to(eve.id)) != 1 || !strings.Contains(out.to(eve.id)[0], "ann mentioned you on Runbook Notes") || !strings.Contains(out.to(eve.id)[0], "#docs/") {
		t.Fatalf("mention: %v", out.list)
	}
	if len(out.to(bob.id)) != 1 || len(out.to(ann.id)) != 0 {
		t.Fatalf("watchers: %v", out.list)
	}
	// Ann now watches (she commented); a reply notifies her, not Bob twice
	// within the quiet time for edits (comments always notify).
	out.reset()
	h.call(bob, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "Done.", "parentId": c.ID}, 201)
	h.drain()
	if len(out.to(ann.id)) != 1 || len(out.to(bob.id)) != 0 {
		t.Fatalf("reply: %v", out.list)
	}
	// A reply to a reply is refused; a comment on a page someone may not
	// read never tells them.
	h.call(bob, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "x", "parentId": c.ID}, 201)
	list := decode[Comments](t, h.call(bob, "GET", "/api/docs/pages/"+p.ID+"/comments", nil, 200))
	if len(list.Comments) != 3 || !list.Watching {
		t.Fatalf("list %+v", list)
	}
	h.call(bob, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "x", "parentId": list.Comments[1].ID}, 400)
	out.reset()
	h.call(root, "POST", "/api/docs/pages/"+secret.ID+"/comments", map[string]any{"body": "@eve look"}, 201)
	h.drain()
	if len(out.to(eve.id)) != 0 {
		t.Fatalf("a mention told someone who may not read the page: %v", out.list)
	}
	h.call(eve, "GET", "/api/docs/pages/"+secret.ID+"/comments", nil, 404)
	h.call(eve, "POST", "/api/docs/pages/"+secret.ID+"/comments", map[string]any{"body": "hi"}, 404)
	h.call(eve, "PUT", "/api/docs/pages/"+secret.ID+"/watch", nil, 404)
	// A watcher who loses the right to read stops hearing of the page.
	h.call(eve, "PUT", "/api/docs/pages/"+p.ID+"/watch", nil, 204)
	pr = decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+p.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+p.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": eve.id, "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	out.reset()
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "again"}, 201)
	h.drain()
	if len(out.to(eve.id)) != 0 || len(out.to(bob.id)) != 1 {
		t.Fatalf("after a deny: %v", out.list)
	}
	// Editing and deleting.
	h.call(bob, "PUT", "/api/docs/comments/"+c.ID, map[string]any{"body": "mine now"}, 403)
	if e := decode[Comment](t, h.call(ann, "PUT", "/api/docs/comments/"+c.ID, map[string]any{"body": "edited"}, 200)); e.Body != "edited" || e.EditedAt == nil {
		t.Fatalf("edit %+v", e)
	}
	h.call(bob, "DELETE", "/api/docs/comments/"+c.ID, nil, 403)
	h.call(root, "DELETE", "/api/docs/comments/"+c.ID, nil, 204)
	list = decode[Comments](t, h.call(ann, "GET", "/api/docs/pages/"+p.ID+"/comments", nil, 200))
	if !list.Comments[0].Deleted || list.Comments[0].Body != "" {
		t.Fatalf("deleted comment shows: %+v", list.Comments[0])
	}
	var kept string
	if err := h.m.DB.QueryRow(h.ctx, `SELECT body FROM docs_comments WHERE id=$1`, c.ID).Scan(&kept); err != nil || kept != "edited" {
		t.Fatalf("deleted comment's row: %q %v", kept, err)
	}
	h.call(ann, "PUT", "/api/docs/comments/"+c.ID, map[string]any{"body": "back"}, 404)
	// Limits and bad input.
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": "   "}, 400)
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/comments", map[string]any{"body": strings.Repeat("x", maxCommentBytes+1)}, 400)
	// Page edits tell watchers, at most once in the quiet time.
	out.reset()
	cur := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+p.ID, nil, 200))
	cur = decode[Page](t, h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": cur.Title, "slug": cur.Slug, "body": "second", "baseRevision": cur.Revision}, 200))
	h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": cur.Title, "slug": cur.Slug, "body": "third", "baseRevision": cur.Revision}, 200)
	h.drain()
	if len(out.to(bob.id)) != 0 {
		// Bob was told of Ann's last comment moments ago: still quiet.
		t.Fatalf("edit inside the quiet time: %v", out.list)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_watches SET notified_at=now()-interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	cur = decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+p.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": cur.Title, "slug": cur.Slug, "body": "fourth", "baseRevision": cur.Revision}, 200)
	h.drain()
	if got := out.to(bob.id); len(got) != 1 || !strings.Contains(got[0], "root changed Runbook Notes") {
		t.Fatalf("edit notice: %v", out.list)
	}
	// Stopping always works.
	h.call(bob, "DELETE", "/api/docs/pages/"+p.ID+"/watch", nil, 204)
	if l := decode[Comments](t, h.call(bob, "GET", "/api/docs/pages/"+p.ID+"/comments", nil, 200)); l.Watching {
		t.Fatal("still watching")
	}
}

func TestMentionsParse(t *testing.T) {
	got := mentions("hi @Ann, cc @bob.smith. mail me@example.org @ann again `@x`")
	if strings.Join(got, ",") != "ann,bob.smith,x" {
		t.Fatalf("%v", got)
	}
}

// Page health lists, for the caller, overdue and soon-due reviews, pages
// without an owner, orphans, pages naming retired hosts and Runbook blocks
// that lead nowhere; never a page they may not read.
func TestPageHealth(t *testing.T) {
	h := newHarness(t)
	h.m.Now = func() time.Time { return time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC) }
	root := h.person("root", "admin", "")
	bob := h.person("bob", "viewer", "")
	h.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/inventory/assets" && r.URL.Query().Get("state") == "removed":
			platform.JSON(w, 200, map[string]any{"items": []map[string]any{{"name": "old-db-01"}, {"name": "db"}}})
		case r.URL.Path == "/api/inventory/assets":
			platform.JSON(w, 200, map[string]any{"items": []map[string]any{}})
		case r.URL.Path == "/api/runbooks/rb-ok":
			platform.JSON(w, 200, map[string]any{"id": "rb-ok"})
		default:
			platform.Error(w, 404, "Not found")
		}
	})
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	home := newPage(h, root, s.ID, "", "Home", "See [guide](guide).")
	guide := newPage(h, root, s.ID, "", "Guide", "Restart old-db-01.example.org first; the db is fine.")
	newPage(h, root, s.ID, "", "Lonely", liveBody("runbook rb-ok", "runbook rb-gone"))
	hidden := newPage(h, root, s.ID, "", "Hidden", "old-db-01 notes")
	sp := decode[Space](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID, map[string]any{"name": sp.Name, "key": sp.Key, "icon": sp.Icon, "description": sp.Description, "visibility": "internal", "ownerId": sp.OwnerID, "homePageId": home.ID, "version": sp.Version}, 200)
	prop := func(id, owner, review string) {
		h.call(root, "PUT", "/api/docs/pages/"+id+"/properties", map[string]any{"tags": []string{}, "ownerId": owner, "reviewBy": review}, 200)
	}
	prop(home.ID, root.id, "2026-12-01")
	prop(guide.ID, root.id, "2026-12-20")
	prop(hidden.ID, root.id, "2026-11-01")
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+hidden.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+hidden.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": bob.id, "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)

	rep := decode[HealthReport](t, h.call(bob, "GET", "/api/docs/spaces/"+s.ID+"/health", nil, 200))
	names := func(l []HealthPage) string {
		var n []string
		for _, p := range l {
			n = append(n, p.Title)
		}
		return strings.Join(n, ",")
	}
	if rep.Pages != 3 || names(rep.Overdue) != "Home" || names(rep.DueSoon) != "Guide" || names(rep.Ownerless) != "Lonely" {
		t.Fatalf("reviews %+v", rep)
	}
	if names(rep.Orphaned) != "Lonely" || !rep.Inventory || names(rep.Decommissioned) != "Guide" || !strings.Contains(rep.Decommissioned[0].Detail, "old-db-01") || strings.Contains(rep.Decommissioned[0].Detail, "db,") {
		t.Fatalf("orphans and hosts %+v", rep)
	}
	if names(rep.DeadRunbooks) != "Lonely" || !strings.Contains(rep.DeadRunbooks[0].Detail, "rb-gone") {
		t.Fatalf("runbooks %+v", rep.DeadRunbooks)
	}
	if all := decode[HealthReport](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/health", nil, 200)); names(all.Overdue) != "Hidden,Home" {
		t.Fatalf("root overdue %+v", all.Overdue)
	}
	other := h.person("other", "viewer", "2")
	h.call(other, "GET", "/api/docs/spaces/"+s.ID+"/health", nil, 404)
}

// The weekly digest goes once a week to owners, listing only pages they
// may read.
func TestOwnerDigest(t *testing.T) {
	h := newHarness(t)
	out := &sent{}
	h.m.Inbox = out.inbox
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	h.m.Now = func() time.Time { return now }
	root := h.person("root", "admin", "")
	ann := h.person("ann", "operator", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Ops", "visibility": "internal"}, 201))
	a := newPage(h, root, s.ID, "", "Backups", "x")
	b := newPage(h, root, s.ID, "", "Network", "x")
	c := newPage(h, root, s.ID, "", "Far Away", "x")
	for id, by := range map[string]string{a.ID: "2026-12-01", b.ID: "2026-12-18", c.ID: "2027-03-01"} {
		h.call(root, "PUT", "/api/docs/pages/"+id+"/properties", map[string]any{"tags": []string{}, "ownerId": ann.id, "reviewBy": by}, 200)
	}
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+b.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+b.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "user", "principalId": ann.id, "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	h.drain()
	got := out.to(ann.id)
	if len(got) != 1 || !strings.Contains(got[0], "1 page you own needs review (1 overdue)") || !strings.Contains(got[0], "Backups (Ops), overdue since 2026-12-01") || strings.Contains(got[0], "Network") || strings.Contains(got[0], "Far Away") {
		t.Fatalf("digest %v", out.list)
	}
	h.drain()
	if len(out.to(ann.id)) != 1 {
		t.Fatal("digest sent twice in a week")
	}
	now = now.AddDate(0, 0, 7)
	h.drain()
	if len(out.to(ann.id)) != 2 {
		t.Fatalf("next week's digest: %v", out.list)
	}
}
