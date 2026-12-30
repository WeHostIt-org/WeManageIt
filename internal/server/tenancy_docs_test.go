package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type docsPage struct {
	ID, Title, Path string
	Revision        int
}

// join invites a person to c's tenant and signs them in there.
func (f tenancyFixture) join(c *http.Client, role, name string) *http.Client {
	f.t.Helper()
	var out struct{ Token string }
	f.decode(f.expect(c, "POST", "/api/tenant/invitations", map[string]any{"role": role}, nil, 201, ""), &out)
	f.accept(out.Token, name)
	return f.login(name, "", 200)
}

// attach uploads a file to a Docs page.
func (f tenancyFixture) attach(c *http.Client, page, name string, data []byte, status int) string {
	f.t.Helper()
	req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/api/docs/pages/"+page+"/attachments?name="+name, bytes.NewReader(data))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Origin", f.srv.URL)
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != status {
		f.t.Fatalf("attach %s: %d %s", name, res.StatusCode, b)
	}
	var out struct{ ID string }
	_ = json.Unmarshal(b, &out)
	return out.ID
}

// docsSpace makes a space with one page in it.
func (f tenancyFixture) docsSpace(c *http.Client, key, visibility, words string) (string, docsPage) {
	f.t.Helper()
	var s struct{ ID string }
	f.decode(f.expect(c, "POST", "/api/docs/spaces", map[string]any{"key": key, "name": words + " space", "visibility": visibility}, nil, 201, ""), &s)
	var p docsPage
	f.decode(f.expect(c, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": words + " page", "body": "# " + words + "\n\nThe " + words + " text."}, nil, 201, ""), &p)
	return s.ID, p
}

// tenantDocs tries every open Docs route as alpha's Owner on what bravo and
// the platform wrote.
func (f tenancyFixture) tenantDocs(cover func(...string), clean func(string, string, []byte), ann, ben *http.Client) {
	t := f.t
	sees := func(c *http.Client, method, path string, body any) {
		t.Helper()
		clean("alpha", method+" "+path, f.expect(c, method, path, body, nil, 200, ""))
	}
	space, page := f.docsSpace(ben, "handbook", "public", "bravo-secret")
	platform, _ := f.docsSpace(f.admin, "platform-secret", "public", "platform-secret")
	file := f.attach(ben, page.ID, "bravo-secret.txt", []byte("bravo-secret file"), 201)
	var comment struct{ ID string }
	f.decode(f.expect(ben, "POST", "/api/docs/pages/"+page.ID+"/comments", map[string]any{"body": "bravo-secret remark"}, nil, 201, ""), &comment)
	// The same key in another tenant is free, and names alpha's own.
	own, mine := f.docsSpace(ann, "handbook", "internal", "alpha")

	cover("GET /api/docs/settings", "GET /api/docs/principals", "GET /api/docs/search", "GET /api/docs/recent-searches", "DELETE /api/docs/recent-searches",
		"GET /api/docs/trash", "GET /api/docs/templates", "GET /api/docs/spaces", "POST /api/docs/spaces", "PUT /api/docs/settings", "POST /api/docs/attachments/rescan")
	for _, p := range []string{"settings", "principals", "search?q=secret", "recent-searches", "trash", "templates", "spaces", "spaces/handbook", "spaces/handbook/tree"} {
		sees(ann, "GET", "/api/docs/"+p, nil)
	}
	var people struct{ People []struct{ Name string } }
	f.decode(f.expect(ann, "GET", "/api/docs/principals", nil, nil, 200, ""), &people)
	for _, x := range people.People {
		if x.Name == "ben" || x.Name == "infra-admin" {
			t.Fatalf("alpha may name %s", x.Name)
		}
	}

	none := map[string]any{}
	for _, id := range []string{space, platform} {
		for _, q := range []struct {
			pattern string
			body    any
		}{
			{"GET /api/docs/spaces/{space}", nil}, {"PUT /api/docs/spaces/{space}", map[string]any{"key": "taken", "name": "Taken", "visibility": "internal", "version": 1}},
			{"DELETE /api/docs/spaces/{space}", nil}, {"POST /api/docs/spaces/{space}/restore", map[string]any{"version": 1}},
			{"GET /api/docs/spaces/{space}/tree", nil}, {"GET /api/docs/spaces/{space}/resolve?path=x", nil}, {"GET /api/docs/spaces/{space}/links", nil},
			{"GET /api/docs/spaces/{space}/tags", nil}, {"GET /api/docs/spaces/{space}/health", nil}, {"GET /api/docs/spaces/{space}/export", nil},
			{"GET /api/docs/spaces/{space}/permissions", nil}, {"PUT /api/docs/spaces/{space}/permissions", map[string]any{"rules": []any{}}},
			{"GET /api/docs/spaces/{space}/site", nil}, {"PUT /api/docs/spaces/{space}/site", map[string]any{"slug": "taken", "title": "Taken"}},
			{"POST /api/docs/spaces/{space}/site/verify", nil}, {"GET /api/docs/spaces/{space}/site/pages", nil},
		} {
			pattern, _, _ := strings.Cut(q.pattern, "?")
			cover(pattern)
			method, path, _ := strings.Cut(q.pattern, " ")
			clean("alpha", q.pattern, f.expect(ann, method, strings.Replace(path, "{space}", id, 1), q.body, nil, 404, ""))
		}
	}
	for _, q := range []struct {
		pattern string
		body    any
	}{
		{"GET /api/docs/pages/{id}", nil}, {"PUT /api/docs/pages/{id}", map[string]any{"title": "Taken", "body": "x", "baseRevision": 1}}, {"DELETE /api/docs/pages/{id}", nil},
		{"POST /api/docs/pages/{id}/restore", nil}, {"POST /api/docs/pages/{id}/move", map[string]any{"position": 0}},
		{"POST /api/docs/pages/{id}/publish", map[string]any{"revision": 1}}, {"POST /api/docs/pages/{id}/unpublish", nil},
		{"GET /api/docs/pages/{id}/export", nil}, {"GET /api/docs/pages/{id}/versions", nil}, {"GET /api/docs/pages/{id}/versions/{revision}", nil},
		{"POST /api/docs/pages/{id}/versions/{revision}/restore", none}, {"GET /api/docs/pages/{id}/draft", nil},
		{"PUT /api/docs/pages/{id}/draft", map[string]any{"title": "x", "body": "x", "baseRevision": 1}}, {"DELETE /api/docs/pages/{id}/draft", nil},
		{"GET /api/docs/pages/{id}/permissions", nil}, {"PUT /api/docs/pages/{id}/permissions", map[string]any{"rules": []any{}}},
		{"PUT /api/docs/pages/{id}/properties", map[string]any{"tags": []string{"x"}}}, {"GET /api/docs/pages/{id}/backlinks", nil},
		{"GET /api/docs/pages/{id}/aliases", nil}, {"POST /api/docs/pages/{id}/aliases", map[string]any{"path": "x"}}, {"DELETE /api/docs/pages/{id}/aliases?path=x", nil},
		{"GET /api/docs/pages/{id}/attachments", nil}, {"GET /api/docs/pages/{id}/comments", nil}, {"POST /api/docs/pages/{id}/comments", map[string]any{"body": "x"}},
		{"PUT /api/docs/pages/{id}/watch", nil},
	} {
		pattern, _, _ := strings.Cut(q.pattern, "?")
		cover(pattern)
		method, path, _ := strings.Cut(q.pattern, " ")
		path = strings.NewReplacer("{id}", page.ID, "{revision}", "1").Replace(path)
		clean("alpha", q.pattern, f.expect(ann, method, path, q.body, nil, 404, ""))
	}
	cover("POST /api/docs/pages/{id}/attachments", "GET /api/docs/attachments/{id}", "PUT /api/docs/comments/{id}", "DELETE /api/docs/comments/{id}", "POST /api/docs/pages", "GET /api/docs/sites/{slug}/sign-in",
		"DELETE /api/docs/pages/{id}/watch")
	f.expect(ann, "DELETE", "/api/docs/pages/"+page.ID+"/watch", nil, nil, 204, "") // nothing of alpha's to stop
	f.attach(ann, page.ID, "x.txt", []byte("x"), 404)
	f.expect(ann, "GET", "/api/docs/attachments/"+file, nil, nil, 404, "")
	f.expect(ann, "PUT", "/api/docs/comments/"+comment.ID, map[string]any{"body": "x"}, nil, 404, "")
	f.expect(ann, "DELETE", "/api/docs/comments/"+comment.ID, nil, nil, 404, "")
	f.expect(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": space, "title": "In bravo"}, nil, 404, "")
	f.expect(ann, "POST", "/api/docs/pages", map[string]any{"spaceId": own, "parentId": page.ID, "title": "Under bravo"}, nil, 404, "")
	f.expect(ann, "POST", "/api/docs/pages/"+mine.ID+"/move", map[string]any{"parentId": page.ID}, nil, 404, "")
	f.expect(ann, "GET", "/api/docs/sites/handbook/sign-in", nil, nil, 404, "")
	// What reads the platform's modules does not exist in a tenant.
	for _, q := range []string{"POST /api/docs/live", "POST /api/docs/live/run", "GET /api/docs/imports", "POST /api/docs/imports", "GET /api/docs/spaces/handbook/git", "GET /api/docs/pages/" + mine.ID + "/services", "POST /api/docs/pages/" + mine.ID + "/runbook", "GET /api/docs/spaces/handbook/site/route"} {
		method, path, _ := strings.Cut(q, " ")
		f.expect(ann, method, path, nil, nil, 404, "")
	}
}

// TestTenantDocs checks Docs inside a tenant: who writes and reads, rights
// for the tenant's own groups, what its people are told, its trail, the
// storage limit and the public site.
func TestTenantDocs(t *testing.T) {
	f, alpha, _, ann, ben := ownServersFixture(t, "tenantdocs")
	db := f.app.Auth.DB
	otto, vera := f.join(ann, "operator", "otto"), f.join(ann, "viewer", "vera")
	id := func(name string) (id string) {
		if err := db.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return
	}

	// Operators write; Viewers read what the space shows them. Owners and
	// Admins administer every space and the settings.
	f.expect(vera, "POST", "/api/docs/spaces", map[string]any{"name": "Vera's"}, nil, 403, "")
	space, page := f.docsSpace(otto, "runway", "restricted", "restricted")
	f.expect(vera, "GET", "/api/docs/pages/"+page.ID, nil, nil, 404, "")
	f.expect(ann, "GET", "/api/docs/pages/"+page.ID, nil, nil, 200, "")
	f.expect(ben, "GET", "/api/docs/pages/"+page.ID, nil, nil, 404, "")
	var settings map[string]any
	f.decode(f.expect(otto, "GET", "/api/docs/settings", nil, nil, 200, ""), &settings)
	if settings["canManage"] != false || settings["canCreateSpaces"] != true || settings["tenant"] != true {
		t.Fatalf("an Operator's settings %v", settings)
	}
	f.decode(f.expect(ann, "GET", "/api/docs/settings", nil, nil, 200, ""), &settings)
	if settings["canManage"] != true || settings["canSetScanner"] != false {
		t.Fatalf("the Owner's settings %v", settings)
	}
	change := map[string]any{}
	for _, k := range []string{"createRole", "defaultVisibility", "maxPageKb", "maxImageMb", "maxPageImagesMb", "maxSpaceImagesMb", "autosaveSeconds", "searchLanguage", "tocMinHeadings", "fileTypes", "maxFileMb", "svgImages", "optimiseImages", "maxImageWidth", "scannerRequired", "unscannedDownload", "version"} {
		change[k] = settings[k]
	}
	change["createRole"] = "admin"
	f.expect(otto, "PUT", "/api/docs/settings", change, nil, 403, "")
	f.expect(ann, "PUT", "/api/docs/settings", change, nil, 200, "")
	f.expect(otto, "POST", "/api/docs/spaces", map[string]any{"name": "Late"}, nil, 403, "")
	var other string
	if err := db.QueryRow(f.ctx, `SELECT COALESCE((SELECT create_role FROM docs_settings WHERE tenant_id=1),'operator')`).Scan(&other); err != nil || other != "operator" {
		t.Fatalf("the platform's Docs settings changed: %s %v", other, err)
	}

	// A group of the tenant's own gives rights on a page.
	var groups []struct{ ID string }
	f.decode(f.expect(ann, "POST", "/api/tenant/groups", map[string]any{"name": "Night Shift", "role": "viewer", "members": []string{id("vera")}}, nil, 200, ""), &groups)
	group := groups[0]
	var rights struct{ Fingerprint string }
	f.decode(f.expect(otto, "GET", "/api/docs/spaces/"+space+"/permissions", nil, nil, 200, ""), &rights)
	f.expect(otto, "PUT", "/api/docs/spaces/"+space+"/permissions", map[string]any{"fingerprint": rights.Fingerprint, "rules": []map[string]string{{"principalKind": "user", "principalId": id("ben"), "access": "view"}}}, nil, 400, "No such person")
	f.expect(otto, "PUT", "/api/docs/spaces/"+space+"/permissions", map[string]any{"fingerprint": rights.Fingerprint, "rules": []map[string]string{{"principalKind": "group", "principalId": group.ID, "access": "edit"}}}, nil, 200, "")
	f.expect(vera, "GET", "/api/docs/pages/"+page.ID, nil, nil, 200, "")
	f.expect(vera, "PUT", "/api/docs/pages/"+page.ID, map[string]any{"title": "Runway", "body": "Edited by the night shift.", "baseRevision": page.Revision}, nil, 200, "")

	// A mention reaches the person's inbox in this tenant and nobody else.
	f.expect(vera, "POST", "/api/docs/pages/"+page.ID+"/comments", map[string]any{"body": "@otto and @ben, please look"}, nil, 201, "")
	until(t, "the mention", func() bool {
		var n int
		return db.QueryRow(f.ctx, `SELECT count(*) FROM user_notifications WHERE tenant_id=$1 AND user_id::text=$2 AND link LIKE '#docs/runway/%'`, alpha, id("otto")).Scan(&n) == nil && n > 0
	})
	var strays int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM user_notifications WHERE link LIKE '#docs/%' AND (tenant_id<>$1 OR user_id::text=$2)`, alpha, id("ben")).Scan(&strays); err != nil || strays != 0 {
		t.Fatalf("%d notices went elsewhere (%v)", strays, err)
	}

	// The trail is the tenant's own.
	var here, away int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE tenant_id=$1),count(*) FILTER (WHERE tenant_id<>$1) FROM audit WHERE action IN ('docs.space.create','docs.permissions.update','docs.comment.create')`, alpha).Scan(&here, &away); err != nil || here != 3 || away != 0 {
		t.Fatalf("the trail has %d entries here and %d elsewhere (%v)", here, away, err)
	}

	// The platform's limit on files.
	f.attach(otto, page.ID, "small.txt", bytes.Repeat([]byte("a"), 600), 201)
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/quota", alpha), map[string]any{"overrides": map[string]any{"docs_files": map[string]any{"hard": 1000}}, "version": 0}, nil, 200, "")
	f.attach(otto, page.ID, "large.txt", bytes.Repeat([]byte("b"), 600), 413)
	f.attach(otto, page.ID, "tiny.txt", []byte("tiny"), 201)

	// A public site is the Owner's to open, and serves this tenant's pages.
	guide, article := f.docsSpace(ann, "guide", "public", "Welcome")
	site := map[string]any{"enabled": true, "slug": "alpha-guide", "title": "Alpha Guide"}
	f.expect(otto, "PUT", "/api/docs/spaces/"+guide+"/site", site, nil, 403, "")
	f.expect(ann, "PUT", "/api/docs/spaces/"+guide+"/site", site, nil, 200, "")
	f.expect(ann, "POST", "/api/docs/pages/"+article.ID+"/publish", map[string]any{"revision": article.Revision}, nil, 204, "")
	var public struct{ Path string }
	f.decode(f.expect(ann, "GET", "/api/docs/spaces/"+guide+"/site", nil, nil, 200, ""), &public)
	until(t, "the public site", func() bool {
		res, body := f.do(anonymous(), "GET", public.Path, nil, nil)
		return res == 200 && strings.Contains(string(body), "Alpha Guide")
	})

	// It wears the tenant's colour, logo and icon, and never those of
	// another.
	page1 := func(want int) string {
		res, body := f.do(anonymous(), "GET", public.Path, nil, nil)
		if res != want {
			t.Fatalf("the site answered %d, want %d", res, want)
		}
		return string(body)
	}
	if b := page1(200); strings.Contains(b, "_brand/") || !strings.Contains(b, "#0b6e6e") {
		t.Fatal("a site without branding is not plain")
	}
	f.expect(ann, "PUT", "/api/tenant/branding", map[string]any{"accentLight": "#0b5cad", "accentDark": "#7cc4ff", "version": 0}, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/branding/logo", map[string]any{"data": testPNG(64, 32)}, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/branding/icon", map[string]any{"data": testPNG(32, 32)}, nil, 200, "")
	b := page1(200)
	if !strings.Contains(b, "a{color:#0b5cad}") || !strings.Contains(b, `<link rel="icon" type="image/png" href="/pub/docs/alpha-guide/_brand/icon-`) {
		t.Fatal("the site does not show the tenant's branding")
	}
	_, logo, _ := strings.Cut(b, `<img src="`)
	logo, _, _ = strings.Cut(logo, `"`)
	if res, img := f.do(anonymous(), "GET", logo, nil, nil); res != 200 || !bytes.HasPrefix(img, []byte("\x89PNG")) {
		t.Fatalf("the logo %q answers %d", logo, res)
	}
	if res, _ := f.do(anonymous(), "GET", public.Path+"_brand/logo-999", nil, nil); res != 404 {
		t.Fatalf("a logo that is not the site's answers %d", res)
	}

	// Withholding Docs, or archiving the tenant, takes the site down.
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_sections(tenant_id,audience,section,hidden) VALUES($1,'tenant','tenant/docs',true)`, alpha); err != nil {
		t.Fatal(err)
	}
	page1(404)
	if _, err := db.Exec(f.ctx, `DELETE FROM tenant_sections WHERE tenant_id=$1 AND section='tenant/docs'`, alpha); err != nil {
		t.Fatal(err)
	}
	page1(200)
	if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='archived' WHERE id=$1`, alpha); err != nil {
		t.Fatal(err)
	}
	page1(404)
}
