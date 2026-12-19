package docs

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type fakeTXT map[string][]string

func (f fakeTXT) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := f[name]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// site serves the public side as a browser without a session would reach
// it: Core's address and a site's own host name.
func (h *harness) site() http.Handler {
	mux := http.NewServeMux()
	h.m.RegisterPublic(mux)
	return h.m.SiteHosts(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r)
	}))
}

func get(t *testing.T, srv http.Handler, host, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Host = host
	req.RemoteAddr = "203.0.113.7:1234"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// TestPublicSites: only published pages of a public space are served, as
// published; drafts, restricted pages, unpublished links and files, live
// blocks and HTML never reach the site, and changes take effect at once.
func TestPublicSites(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	editor := h.person("editor", "operator", "")
	srv := h.site()
	internal := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Inside", "visibility": "internal"}, 201))
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Handbook", "visibility": "public"}, 201))
	cfg := map[string]any{"enabled": true, "slug": "handbook", "title": "Handbook", "accent": "teal", "version": 0}
	// Only public spaces publish, and only their administrators manage it.
	h.call(root, "PUT", "/api/docs/spaces/"+internal.ID+"/site", cfg, 409)
	h.call(editor, "PUT", "/api/docs/spaces/"+s.ID+"/site", cfg, 403)
	cfg["slug"] = "../x"
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", cfg, 400)
	cfg["slug"] = "handbook"
	site := decode[PublicSite](t, h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", cfg, 200))
	if site.Path != "/pub/docs/handbook/" {
		t.Fatalf("site %+v", site)
	}
	secret := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Secret", "body": "inner workings"}, 201))
	other := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Other", "body": "not published"}, 201))
	guide := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Guide", "body": "x"}, 201))
	clean := decode[Attachment](t, h.upload(root, "/api/docs/pages/"+guide.ID+"/attachments?name=a.png", realPNG(t, 2, 2), 201))
	unchecked := decode[Attachment](t, h.upload(root, "/api/docs/pages/"+guide.ID+"/attachments?name=b.png", realPNG(t, 3, 3), 201))
	onOther := decode[Attachment](t, h.upload(root, "/api/docs/pages/"+other.ID+"/attachments?name=c.png", realPNG(t, 4, 4), 201))
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_attachments SET scan='clean' WHERE id=ANY($1::uuid[])`, []string{clean.ID, onOther.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_attachments SET scan='unscanned' WHERE id=$1`, unchecked.ID); err != nil {
		t.Fatal(err)
	}
	body := "Read [other](/other), [secret](/secret), [elsewhere](#docs/inside/x), [app](/api/docs/spaces), [web](https://example.com) and [itself](#top).\n\n" +
		"![ok](/api/docs/attachments/" + clean.ID + ") ![no](/api/docs/attachments/" + unchecked.ID + ") ![theirs](/api/docs/attachments/" + onOther.ID + ")\n\n" +
		"<script>alert(1)</script>\n\n<img src=x onerror=alert(2)>\n\n```live\nrunbook RB-1\n```\n\n```\nplain code\n```\n"
	guide = decode[Page](t, h.call(root, "PUT", "/api/docs/pages/"+guide.ID, map[string]any{"title": "Guide", "body": body, "baseRevision": guide.Revision}, 200))
	// Nothing is served before a page is published.
	if rec := get(t, srv, "core.example", "/pub/docs/handbook/guide"); rec.Code != 404 {
		t.Fatalf("unpublished page: %d", rec.Code)
	}
	// The link audit names what the site leaves out.
	pages := decode[[]PublicPage](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/site/pages", nil, 200))
	var audit PublicPage
	for _, p := range pages {
		if p.PageID == guide.ID {
			audit = p
		}
	}
	joined := strings.Join(audit.Issues, "|")
	for _, want := range []string{"not published", "other spaces", "Live blocks", "HTML", "malware scanner", "into WeManageIt"} {
		if !strings.Contains(joined, want) {
			t.Errorf("audit lacks %q: %v", want, audit.Issues)
		}
	}
	// Publishing takes the reviewed revision only, by administrators only.
	h.call(editor, "POST", "/api/docs/pages/"+guide.ID+"/publish", map[string]any{"revision": guide.Revision}, 403)
	h.call(root, "POST", "/api/docs/pages/"+guide.ID+"/publish", map[string]any{"revision": guide.Revision - 1}, 409)
	h.call(root, "POST", "/api/docs/pages/"+guide.ID+"/publish", map[string]any{"revision": guide.Revision}, 204)
	h.call(root, "POST", "/api/docs/pages/"+secret.ID+"/publish", map[string]any{"revision": secret.Revision}, 204)
	rec := get(t, srv, "core.example", "/pub/docs/handbook/guide")
	page := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("published page: %d %s", rec.Code, page)
	}
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("headers %v", rec.Header())
	}
	cond := httptest.NewRequest("GET", "/pub/docs/handbook/guide", nil)
	cond.Host = "core.example"
	cond.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	again := httptest.NewRecorder()
	srv.ServeHTTP(again, cond)
	if again.Code != 304 {
		t.Fatalf("conditional request: %d", again.Code)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "script-src") || strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("csp %q", csp)
	}
	for _, bad := range []string{"<script", "onerror", "alert(", "inner workings", "/api/", "#docs/", "runbook RB-1", unchecked.ID, onOther.ID, `href="/pub/docs/handbook/other"`} {
		if strings.Contains(page, bad) {
			t.Errorf("site page holds %q", bad)
		}
	}
	for _, want := range []string{`href="/pub/docs/handbook/secret"`, `href="https://example.com"`, "plain code", "/pub/docs/handbook/_files/" + clean.ID + "/", "Read other, ", `href="#top"`} {
		if !strings.Contains(page, want) {
			t.Errorf("site page lacks %q", want)
		}
	}
	if got := get(t, srv, "core.example", "/pub/docs/handbook/_files/"+clean.ID+"/a.png"); got.Code != 200 || got.Body.Len() == 0 || got.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("clean file: %d %s", got.Code, got.Header().Get("Cache-Control"))
	}
	// Behind a password, files stay out of shared caches as pages do.
	{
		cur := decode[PublicSite](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/site", nil, 200))
		gated := map[string]any{"enabled": true, "slug": "handbook", "title": "Handbook", "accent": "teal", "gate": "password", "password": "correct horse battery", "version": cur.Version}
		h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", gated, 200)
		req := httptest.NewRequest("POST", "/pub/docs/handbook/_gate", strings.NewReader(url.Values{"password": {"correct horse battery"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Host = "core.example"
		in := httptest.NewRecorder()
		srv.ServeHTTP(in, req)
		if len(in.Result().Cookies()) != 1 {
			t.Fatalf("gate: %d", in.Code)
		}
		if got := get(t, srv, "core.example", "/pub/docs/handbook/_files/"+clean.ID+"/a.png", in.Result().Cookies()[0]); got.Code != 200 || got.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("gated file: %d %s", got.Code, got.Header().Get("Cache-Control"))
		}
		cur = decode[PublicSite](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/site", nil, 200))
		h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "handbook", "title": "Handbook", "accent": "teal", "gate": "none", "version": cur.Version}, 200)
	}
	for _, id := range []string{unchecked.ID, onOther.ID} {
		if got := get(t, srv, "core.example", "/pub/docs/handbook/_files/"+id+"/x.png"); got.Code != 404 {
			t.Fatalf("file %s: %d", id, got.Code)
		}
	}
	// A draft stays a draft until published again.
	guide = decode[Page](t, h.call(root, "PUT", "/api/docs/pages/"+guide.ID, map[string]any{"title": "Guide", "body": "draft words", "baseRevision": guide.Revision}, 200))
	if strings.Contains(get(t, srv, "core.example", "/pub/docs/handbook/guide").Body.String(), "draft words") {
		t.Fatal("a draft reached the site")
	}
	// Search, robots and the sitemap know only published pages.
	if res := get(t, srv, "core.example", "/pub/docs/handbook/_search?q=published").Body.String(); strings.Contains(res, "Other") {
		t.Fatalf("search shows an unpublished page: %s", res)
	}
	if res := get(t, srv, "core.example", "/pub/docs/handbook/_search?q=inner").Body.String(); !strings.Contains(res, "1 pages match") {
		t.Fatalf("search: %s", res)
	}
	sitemap := get(t, srv, "core.example", "/pub/docs/handbook/sitemap.xml").Body.String()
	if !strings.Contains(sitemap, "/pub/docs/handbook/guide") || strings.Contains(sitemap, "other") {
		t.Fatalf("sitemap %s", sitemap)
	}
	// A deny for everyone on a published page takes it off at once, and
	// links to it become text.
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+secret.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+secret.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "everyone", "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	if got := get(t, srv, "core.example", "/pub/docs/handbook/secret"); got.Code != 404 {
		t.Fatalf("denied page served: %d", got.Code)
	}
	if strings.Contains(get(t, srv, "core.example", "/pub/docs/handbook/guide").Body.String(), "/pub/docs/handbook/secret") {
		t.Fatal("a link to a denied page stays")
	}
	h.call(root, "POST", "/api/docs/pages/"+other.ID+"/publish", map[string]any{"revision": other.Revision}, 204)
	// Unpublishing takes effect at once.
	h.call(root, "POST", "/api/docs/pages/"+other.ID+"/unpublish", nil, 204)
	if got := get(t, srv, "core.example", "/pub/docs/handbook/other"); got.Code != 404 {
		t.Fatalf("unpublished page served: %d", got.Code)
	}
	// A space that is no longer public serves nothing.
	sp := decode[Space](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID, map[string]any{"name": sp.Name, "key": sp.Key, "icon": sp.Icon, "description": sp.Description, "visibility": "internal", "ownerId": sp.OwnerID, "homePageId": sp.HomePageID, "version": sp.Version}, 200)
	if got := get(t, srv, "core.example", "/pub/docs/handbook/guide"); got.Code != 404 {
		t.Fatalf("site of an internal space: %d", got.Code)
	}
	h.call(root, "POST", "/api/docs/pages/"+guide.ID+"/publish", map[string]any{"revision": guide.Revision}, 409)
}

// TestPublicSiteHostAndGate: a host name serves the site only once its
// TXT record proves it, and nothing else of Core there; the password gate
// lets readers in only with the password; clients are limited.
func TestPublicSiteHostAndGate(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	srv := h.site()
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Public", "visibility": "public"}, 201))
	cfg := map[string]any{"enabled": true, "slug": "public-docs", "title": "Public Docs", "hostname": "https://docs.example.com/", "version": 0}
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", cfg, 400)
	cfg["hostname"] = "Docs.Example.com"
	site := decode[PublicSite](t, h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", cfg, 200))
	if site.Hostname != "docs.example.com" || site.HostState != "pending" || site.HostRecord != "_wemanageit-docs.docs.example.com" || site.HostToken == "" {
		t.Fatalf("site %+v", site)
	}
	p := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Start", "body": "hello world"}, 201))
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/publish", map[string]any{"revision": p.Revision}, 204)
	h.m.sites.forget()
	if got := get(t, srv, "docs.example.com", "/start"); got.Code != 404 {
		t.Fatalf("unverified host served: %d", got.Code)
	}
	old := SiteResolver
	t.Cleanup(func() { SiteResolver = old })
	SiteResolver = fakeTXT{"_wemanageit-docs.docs.example.com": {"wrong"}}
	if v := decode[PublicSite](t, h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/site/verify", nil, 200)); v.HostState != "failed" {
		t.Fatalf("verify with a wrong record: %+v", v)
	}
	SiteResolver = fakeTXT{"_wemanageit-docs.docs.example.com": {site.HostToken}}
	if v := decode[PublicSite](t, h.call(root, "POST", "/api/docs/spaces/"+s.ID+"/site/verify", nil, 200)); v.HostState != "verified" || v.URL != "https://docs.example.com/" {
		t.Fatalf("verify: %+v", v)
	}
	if got := get(t, srv, "docs.example.com", "/start"); got.Code != 200 || !strings.Contains(got.Body.String(), "hello world") {
		t.Fatalf("site host: %d", got.Code)
	}
	if got := get(t, srv, "docs.example.com", "/robots.txt"); !strings.Contains(got.Body.String(), "Sitemap: https://docs.example.com/sitemap.xml") {
		t.Fatalf("robots %s", got.Body.String())
	}
	for _, path := range []string{"/api/docs/spaces", "/pub/docs/public-docs/start", "/api/auth/login", "/#docs"} {
		if got := get(t, srv, "docs.example.com", path); got.Code != 404 {
			t.Fatalf("%s on the site host: %d", path, got.Code)
		}
	}
	// Another tenant's or Core's own names are never taken.
	h.m.CoreNames = func() []string { return []string{"core.example.com"} }
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "public-docs", "title": "Public Docs", "hostname": "core.example.com", "version": site.Version + 0}, 400)

	// The password gate.
	cur := decode[PublicSite](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/site", nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "public-docs", "title": "Public Docs", "hostname": "docs.example.com", "gate": "password", "version": cur.Version}, 400)
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "public-docs", "title": "Public Docs", "hostname": "docs.example.com", "gate": "password", "password": "correct horse battery", "version": cur.Version}, 200)
	shut := get(t, srv, "core.example", "/pub/docs/public-docs/start")
	if shut.Code != 401 || strings.Contains(shut.Body.String(), "hello world") || shut.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("gated page: %d %s", shut.Code, shut.Header())
	}
	if got := get(t, srv, "core.example", "/pub/docs/public-docs/sitemap.xml"); got.Code == 200 {
		t.Fatal("a gated site lists its pages")
	}
	try := func(pw string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/pub/docs/public-docs/_gate", strings.NewReader(url.Values{"password": {pw}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.9:999"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	if rec := try("wrong password"); rec.Code != 401 || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong password: %d", rec.Code)
	}
	ok := try("correct horse battery")
	cookies := ok.Result().Cookies()
	if ok.Code != 303 || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Path != "/pub/docs/public-docs/" {
		t.Fatalf("right password: %d %v", ok.Code, cookies)
	}
	if got := get(t, srv, "core.example", "/pub/docs/public-docs/start", cookies[0]); got.Code != 200 {
		t.Fatalf("with the cookie: %d", got.Code)
	}
	forged := &http.Cookie{Name: cookies[0].Name, Value: "9999999999.00"}
	if got := get(t, srv, "core.example", "/pub/docs/public-docs/start", forged); got.Code != 401 {
		t.Fatalf("forged cookie: %d", got.Code)
	}
	for i := 0; i < gateRate; i++ {
		try("again wrong")
	}
	if rec := try("correct horse battery"); rec.Code != 429 {
		t.Fatalf("password tries are not limited: %d", rec.Code)
	}
	// Requests per client are limited.
	limited := false
	for i := 0; i < siteRate+5; i++ {
		if get(t, srv, "core.example", "/pub/docs/public-docs/start").Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("requests are not limited")
	}
	_ = io.Discard
}
