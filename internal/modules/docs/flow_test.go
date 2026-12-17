package docs

import (
	"strings"
	"testing"
)

// TestRightsOnEveryReadPath: a page a person may not read is not found on
// any path that could show it: the page, its tree entry, its path and old
// paths, history, a version, search, export, images, rights and trash.
func TestRightsOnEveryReadPath(t *testing.T) {
	h := newHarness(t)
	owner := h.person("owner", "operator", "1")
	reader := h.person("reader", "viewer", "1")
	outsider := h.person("outsider", "viewer", "1")
	group := "6a1b0c9e-0000-4000-8000-000000000001"
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_groups(id,name) VALUES($1,'Readers')`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_group_members(group_id,user_id) VALUES($1,$2)`, group, reader.id); err != nil {
		t.Fatal(err)
	}
	// Viewers may not create spaces by default.
	h.call(reader, "POST", "/api/docs/spaces", map[string]any{"name": "Mine"}, 403)
	s := decode[Space](t, h.call(owner, "POST", "/api/docs/spaces", map[string]any{"name": "Operations"}, 201))
	if s.Visibility != "restricted" || s.Access != "admin" {
		t.Fatalf("new space %+v", s)
	}
	top := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Servers", "body": "shared needle"}, 201))
	secret := decode[Page](t, h.call(owner, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "parentId": top.ID, "title": "Root Passwords", "body": "hidden needle"}, 201))
	if secret.Path != "servers/root-passwords" {
		t.Fatalf("path %q", secret.Path)
	}
	// Restricted: nobody else sees anything.
	h.call(reader, "GET", "/api/docs/spaces/"+s.Key, nil, 404)
	h.call(reader, "GET", "/api/docs/pages/"+top.ID, nil, 404)
	// The group may read the space; the secret subtree denies it.
	rules := decode[Rules](t, h.call(owner, "GET", "/api/docs/spaces/"+s.ID+"/permissions", nil, 200))
	h.call(owner, "PUT", "/api/docs/spaces/"+s.ID+"/permissions", map[string]any{"fingerprint": rules.Fingerprint, "rules": []map[string]string{{"principalKind": "group", "principalId": group, "access": "view"}}}, 200)
	// A change from an old copy of the rights is refused.
	h.call(owner, "PUT", "/api/docs/spaces/"+s.ID+"/permissions", map[string]any{"fingerprint": rules.Fingerprint, "rules": []map[string]string{}}, 409)
	pr := decode[Rules](t, h.call(owner, "GET", "/api/docs/pages/"+secret.ID+"/permissions", nil, 200))
	if len(pr.Inherited) != 1 {
		t.Fatalf("inherited %+v", pr.Inherited)
	}
	h.call(owner, "PUT", "/api/docs/pages/"+secret.ID+"/permissions", map[string]any{"fingerprint": pr.Fingerprint, "rules": []map[string]string{{"principalKind": "user", "principalId": reader.id, "access": "deny"}}}, 200)
	h.call(reader, "GET", "/api/docs/pages/"+top.ID, nil, 200)
	for _, path := range []string{
		"/api/docs/pages/" + secret.ID,
		"/api/docs/pages/" + secret.ID + "/versions",
		"/api/docs/pages/" + secret.ID + "/versions/1",
		"/api/docs/pages/" + secret.ID + "/export",
		"/api/docs/pages/" + secret.ID + "/permissions",
		"/api/docs/spaces/" + s.Key + "/resolve?path=servers/root-passwords",
	} {
		h.call(reader, "GET", path, nil, 404)
	}
	tree := decode[[]TreeNode](t, h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200))
	if len(tree) != 1 || tree[0].ID != top.ID {
		t.Fatalf("reader tree %+v", tree)
	}
	found := decode[[]SearchResult](t, h.call(reader, "GET", "/api/docs/search?q=needle", nil, 200))
	if len(found) != 1 || found[0].PageID != top.ID {
		t.Fatalf("reader search %+v", found)
	}
	if got := decode[[]SearchResult](t, h.call(owner, "GET", "/api/docs/search?q=needle&space="+s.Key, nil, 200)); len(got) != 2 {
		t.Fatalf("owner search %+v", got)
	}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	img := decode[Attachment](t, h.call(owner, "POST", "/api/docs/pages/"+secret.ID+"/attachments?name=x.png", png, 201))
	h.call(reader, "GET", img.URL, nil, 404)
	// Readers write nothing; viewers of the space cannot see its rights.
	h.call(reader, "PUT", "/api/docs/pages/"+top.ID, map[string]any{"title": "x", "body": "", "baseRevision": 1}, 403)
	h.call(reader, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "parentId": top.ID, "title": "Mine"}, 403)
	h.call(reader, "GET", "/api/docs/spaces/"+s.ID+"/permissions", nil, 403)
	h.call(reader, "GET", "/api/docs/principals", nil, 403)
	h.call(reader, "POST", "/api/docs/pages/"+top.ID+"/attachments?name=x.png", png, 403)
	h.call(outsider, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 404)
	if got := decode[[]SearchResult](t, h.call(outsider, "GET", "/api/docs/search?q=needle", nil, 200)); len(got) != 0 {
		t.Fatalf("outsider search %+v", got)
	}
	// A page grant alone lets the outsider reach that page, hung at the top.
	pr = decode[Rules](t, h.call(owner, "GET", "/api/docs/pages/"+secret.ID+"/permissions", nil, 200))
	h.call(owner, "PUT", "/api/docs/pages/"+secret.ID+"/permissions", map[string]any{"fingerprint": pr.Fingerprint, "rules": []map[string]string{
		{"principalKind": "user", "principalId": reader.id, "access": "deny"}, {"principalKind": "user", "principalId": outsider.id, "access": "edit"}}}, 200)
	tree = decode[[]TreeNode](t, h.call(outsider, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200))
	if len(tree) != 1 || tree[0].ID != secret.ID || tree[0].ParentID != "" {
		t.Fatalf("outsider tree %+v", tree)
	}
	sp := decode[Space](t, h.call(outsider, "GET", "/api/docs/spaces/"+s.ID, nil, 200))
	if sp.Access != "pages" {
		t.Fatalf("outsider space %+v", sp)
	}
	got := decode[Page](t, h.call(outsider, "GET", "/api/docs/pages/"+secret.ID, nil, 200))
	if len(got.Breadcrumbs) != 0 || got.Access != "edit" {
		t.Fatalf("breadcrumbs leak the page above: %+v", got.Breadcrumbs)
	}
	// Bad rules are refused.
	pr = decode[Rules](t, h.call(owner, "GET", "/api/docs/pages/"+top.ID+"/permissions", nil, 200))
	for _, bad := range []map[string]string{{"principalKind": "group", "principalId": "nope", "access": "view"}, {"principalKind": "user", "principalId": reader.id, "access": "owner"}, {"principalKind": "everyone", "principalId": reader.id, "access": "view"}} {
		h.call(owner, "PUT", "/api/docs/pages/"+top.ID+"/permissions", map[string]any{"fingerprint": pr.Fingerprint, "rules": []map[string]string{bad}}, 400)
	}
}

// TestEditing covers saves and conflicts, versions and restore, drafts,
// slugs and redirects, moves, the trash, and content limits.
func TestEditing(t *testing.T) {
	h := newHarness(t)
	ann := h.person("ann", "operator", "1")
	ben := h.person("ben", "operator", "1")
	s := decode[Space](t, h.call(ann, "POST", "/api/docs/spaces", map[string]any{"name": "Team", "key": "team", "visibility": "internal"}, 201))
	h.call(ann, "POST", "/api/docs/spaces", map[string]any{"name": "Team Again", "key": "team"}, 409)
	h.call(ann, "POST", "/api/docs/spaces", map[string]any{"name": "Bad", "key": "Bad Key"}, 400)
	h.call(ann, "POST", "/api/docs/spaces", map[string]any{"name": "Bad", "icon": "skull"}, 400)
	rules := decode[Rules](t, h.call(ann, "GET", "/api/docs/spaces/"+s.ID+"/permissions", nil, 200))
	h.call(ann, "PUT", "/api/docs/spaces/"+s.ID+"/permissions", map[string]any{"fingerprint": rules.Fingerprint, "rules": []map[string]string{{"principalKind": "everyone", "access": "edit"}}}, 200)
	p := decode[Page](t, h.call(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Setup Guide", "body": "one\ntwo\n"}, 201))
	dup := decode[Page](t, h.call(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Setup Guide"}, 201))
	if dup.Slug != "setup-guide-2" {
		t.Fatalf("free slug %q", dup.Slug)
	}
	h.call(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "X", "slug": "setup-guide"}, 409)
	// Two people edit revision 1: the second save is a conflict that
	// carries the page as it is now, and nothing is overwritten.
	p2 := decode[Page](t, h.call(ann, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Setup Guide", "body": "one\ntwo\nthree\n", "baseRevision": 1, "note": "Add three"}, 200))
	if p2.Revision != 2 {
		t.Fatalf("revision %d", p2.Revision)
	}
	c := decode[Conflict](t, h.call(ben, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Setup Guide", "body": "zero\none\ntwo\n", "baseRevision": 1}, 409))
	if c.Code != "conflict" || c.Current.Revision != 2 || !strings.Contains(c.Current.Body, "three") || !strings.Contains(c.Error, "ann") {
		t.Fatalf("conflict %+v", c)
	}
	h.call(ben, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Setup Guide", "body": "zero\none\ntwo\nthree\n", "baseRevision": 2}, 200)
	// Drafts are each person's own and go with a save.
	h.call(ann, "PUT", "/api/docs/pages/"+p.ID+"/draft", map[string]any{"title": "", "body": "draft text", "baseRevision": 3}, 200)
	h.call(ben, "GET", "/api/docs/pages/"+p.ID+"/draft", nil, 404)
	if d := decode[Draft](t, h.call(ann, "GET", "/api/docs/pages/"+p.ID+"/draft", nil, 200)); d.Body != "draft text" || d.Title != "Setup Guide" {
		t.Fatalf("draft %+v", d)
	}
	if got := decode[Page](t, h.call(ann, "GET", "/api/docs/pages/"+p.ID, nil, 200)); !got.HasDraft {
		t.Fatal("hasDraft")
	}
	// Versions keep every save with its author; restoring adds one.
	vs := decode[[]PageVersion](t, h.call(ben, "GET", "/api/docs/pages/"+p.ID+"/versions", nil, 200))
	if len(vs) != 3 || vs[0].AuthorName != "ben" || vs[1].Note != "Add three" || vs[2].Kind != "create" || vs[0].Body != "" {
		t.Fatalf("versions %+v", vs)
	}
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/versions/1/restore", map[string]any{"baseRevision": 2}, 409)
	r := decode[Page](t, h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/versions/1/restore", map[string]any{"baseRevision": 3}, 200))
	if r.Revision != 4 || r.Body != "one\ntwo\n" {
		t.Fatalf("restored %+v", r)
	}
	h.call(ann, "GET", "/api/docs/pages/"+p.ID+"/versions/9", nil, 404)
	// Renaming keeps the old path working.
	child := decode[Page](t, h.call(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "parentId": p.ID, "title": "Network"}, 201))
	h.call(ann, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "Install Guide", "slug": "install-guide", "body": r.Body, "baseRevision": 4}, 200)
	res := decode[Resolved](t, h.call(ann, "GET", "/api/docs/spaces/team/resolve?path=setup-guide/network", nil, 200))
	if res.PageID != child.ID || !res.Redirected || res.Path != "install-guide/network" {
		t.Fatalf("redirect %+v", res)
	}
	// Moving under another page and back to the top, in order.
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/move", map[string]any{"parentId": child.ID}, 400)
	h.call(ann, "POST", "/api/docs/pages/"+child.ID+"/move", map[string]any{"parentId": "", "position": 0}, 200)
	tree := decode[[]TreeNode](t, h.call(ann, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200))
	if len(tree) != 3 || tree[0].ID != child.ID || tree[0].ParentID != "" {
		t.Fatalf("tree after move %+v", tree)
	}
	res = decode[Resolved](t, h.call(ann, "GET", "/api/docs/spaces/team/resolve?path=install-guide/network", nil, 200))
	if res.PageID != child.ID || res.Path != "network" {
		t.Fatalf("redirect after move %+v", res)
	}
	// Deleting moves the subtree to the trash; restoring brings it back.
	h.call(ann, "POST", "/api/docs/pages/"+child.ID+"/move", map[string]any{"parentId": p.ID}, 200)
	h.call(ben, "DELETE", "/api/docs/pages/"+p.ID, map[string]any{}, 200)
	h.call(ann, "GET", "/api/docs/spaces/team/resolve?path=install-guide", nil, 404)
	h.call(ann, "PUT", "/api/docs/pages/"+p.ID, map[string]any{"title": "x", "body": "", "baseRevision": 5}, 409)
	trash := decode[Trash](t, h.call(ann, "GET", "/api/docs/trash", nil, 200))
	if len(trash.Pages) != 1 || trash.Pages[0].Pages != 2 || trash.Pages[0].DeletedBy != "ben" {
		t.Fatalf("trash %+v", trash)
	}
	h.call(ann, "POST", "/api/docs/pages/"+child.ID+"/restore", map[string]any{}, 409)
	h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/restore", map[string]any{}, 200)
	if tree = decode[[]TreeNode](t, h.call(ann, "GET", "/api/docs/spaces/"+s.ID+"/tree", nil, 200)); len(tree) != 3 {
		t.Fatalf("restored tree %+v", tree)
	}
	// Limits come from the settings, which only administrators change.
	set := decode[Settings](t, h.call(ann, "GET", "/api/docs/settings", nil, 200))
	h.call(ann, "PUT", "/api/docs/settings", map[string]any{"createRole": "viewer"}, 403)
	root := h.person("root", "admin", "1")
	h.call(root, "PUT", "/api/docs/settings", map[string]any{"createRole": "admin", "defaultVisibility": "internal", "maxPageKb": 16, "maxImageMb": 1, "maxPageImagesMb": 50, "maxSpaceImagesMb": 1024, "autosaveSeconds": 10, "version": set.Version, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": []string{"pdf", "txt"}, "maxFileMb": 25, "svgImages": true, "optimiseImages": true, "maxImageWidth": 2400, "scannerRequired": true}, 200)
	h.call(root, "PUT", "/api/docs/settings", map[string]any{"createRole": "admin", "defaultVisibility": "internal", "maxPageKb": 16, "maxImageMb": 1, "maxPageImagesMb": 50, "maxSpaceImagesMb": 1024, "autosaveSeconds": 10, "version": set.Version, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": []string{"pdf", "txt"}, "maxFileMb": 25, "svgImages": true, "optimiseImages": true, "maxImageWidth": 2400, "scannerRequired": true}, 409)
	h.call(ann, "PUT", "/api/docs/pages/"+dup.ID, map[string]any{"title": "Big", "body": strings.Repeat("x", 17*1024), "baseRevision": 1}, 413)
	h.call(ann, "POST", "/api/docs/spaces", map[string]any{"name": "Later"}, 403)
	// Images: real image bytes only, never HTML; SVG only cleaned of
	// scripts, served sandboxed.
	svg := decode[Attachment](t, h.call(ann, "POST", "/api/docs/pages/"+dup.ID+"/attachments?name=x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 201))
	if got := rawCall(h, ann, "GET", svg.URL, nil).Body.String(); strings.Contains(got, "script") {
		t.Fatalf("SVG kept its script: %s", got)
	}
	h.call(ann, "POST", "/api/docs/pages/"+dup.ID+"/attachments?name=x.png", []byte(`<html><script>alert(1)</script></html>`), 415)
	// The space goes to the trash whole and comes back; only its owner or
	// an administrator moves it.
	sp := decode[Space](t, h.call(ann, "GET", "/api/docs/spaces/team", nil, 200))
	h.call(ben, "DELETE", "/api/docs/spaces/team", map[string]any{"version": sp.Version}, 403)
	h.call(ann, "DELETE", "/api/docs/spaces/team", map[string]any{"version": sp.Version}, 200)
	h.call(ben, "GET", "/api/docs/pages/"+p.ID, nil, 404)
	if trash = decode[Trash](t, h.call(ann, "GET", "/api/docs/trash", nil, 200)); len(trash.Spaces) != 1 {
		t.Fatalf("space trash %+v", trash)
	}
	h.call(ann, "POST", "/api/docs/spaces/"+s.ID+"/restore", map[string]any{"version": sp.Version + 1}, 200)
	h.call(ben, "GET", "/api/docs/pages/"+p.ID, nil, 200)
}

// TestAttachmentHeaders: an image is served as the type its bytes showed,
// never sniffed, and sandboxed.
func TestAttachmentHeaders(t *testing.T) {
	h := newHarness(t)
	ann := h.person("ann", "operator", "1")
	s := decode[Space](t, h.call(ann, "POST", "/api/docs/spaces", map[string]any{"name": "Pics"}, 201))
	p := decode[Page](t, h.call(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Pics"}, 201))
	gif := []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	a := decode[Attachment](t, h.call(ann, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=..%2F..%2Fevil%22.gif", gif, 201))
	if a.Name != "evil.gif" || a.ContentType != "image/gif" {
		t.Fatalf("attachment %+v", a)
	}
	req := newRequest(ann, "GET", a.URL)
	rec := serve(h, req)
	hd := rec.Header()
	if rec.Code != 200 || hd.Get("Content-Type") != "image/gif" || hd.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(hd.Get("Content-Security-Policy"), "sandbox") || !strings.HasPrefix(hd.Get("Content-Disposition"), "inline") {
		t.Fatalf("headers %d %v", rec.Code, hd)
	}
}
