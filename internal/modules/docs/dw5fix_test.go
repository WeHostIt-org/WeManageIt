package docs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Regression tests for the DW5 security review.

// An unproved host name never routes: not for a disabled site, not for a
// site of a restricted space, and it blocks no one else's claim. Only a
// proved name of an enabled public site answers, and stops when its
// record goes.
func TestReviewSiteHostClaims(t *testing.T) {
	h := newHarness(t)
	op := h.person("op", "admin", "")
	app := func(h *harness) http.Handler {
		mux := http.NewServeMux()
		h.m.RegisterPublic(mux)
		return h.m.SiteHosts(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, sitePrefix) {
				mux.ServeHTTP(w, r)
				return
			}
			w.WriteHeader(200)
			_, _ = w.Write([]byte("APP"))
		}))
	}(h)
	mine := decode[Space](t, h.call(op, "POST", "/api/docs/spaces", map[string]any{"name": "Mine", "visibility": "restricted"}, 201))
	h.call(op, "PUT", "/api/docs/spaces/"+mine.ID+"/site", map[string]any{"enabled": false, "slug": "mine-x", "title": "x", "hostname": "status.example.org", "version": 0}, 200)
	h.m.sites.forget()
	for _, p := range []string{"/", "/api/auth/login", "/ws", "/status/x"} {
		if rec := get(t, app, "status.example.org", p); rec.Code != 200 || rec.Body.String() != "APP" {
			t.Fatalf("an unproved claim took over %s: %d", p, rec.Code)
		}
	}
	// Another space claims and proves the same name: the first claim does
	// not stop it.
	pub := decode[Space](t, h.call(op, "POST", "/api/docs/spaces", map[string]any{"name": "Open", "visibility": "public"}, 201))
	site := decode[PublicSite](t, h.call(op, "PUT", "/api/docs/spaces/"+pub.ID+"/site", map[string]any{"enabled": true, "slug": "open-docs", "title": "Open", "hostname": "status.example.org", "version": 0}, 200))
	old := SiteResolver
	t.Cleanup(func() { SiteResolver = old })
	SiteResolver = fakeTXT{"_wemanageit-docs.status.example.org": {site.HostToken}}
	if v := decode[PublicSite](t, h.call(op, "POST", "/api/docs/spaces/"+pub.ID+"/site/verify", nil, 200)); v.HostState != "verified" {
		t.Fatalf("the real owner could not prove the name: %+v", v)
	}
	// Once proved, no one else proves it.
	other := decode[PublicSite](t, h.call(op, "GET", "/api/docs/spaces/"+mine.ID+"/site", nil, 200))
	SiteResolver = fakeTXT{"_wemanageit-docs.status.example.org": {site.HostToken, other.HostToken}}
	if v := decode[PublicSite](t, h.call(op, "POST", "/api/docs/spaces/"+mine.ID+"/site/verify", nil, 200)); v.HostState == "verified" {
		t.Fatal("a second site proved a taken name")
	}
	p := decode[Page](t, h.call(op, "POST", "/api/docs/pages", map[string]any{"spaceId": pub.ID, "title": "Start", "body": "hello world"}, 201))
	h.call(op, "POST", "/api/docs/pages/"+p.ID+"/publish", map[string]any{"revision": p.Revision}, 204)
	h.m.sites.forget()
	if rec := get(t, app, "status.example.org", "/start"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello world") {
		t.Fatalf("proved host: %d", rec.Code)
	}
	// A name a tenant or another module holds now is not served.
	h.m.HostTaken = func(_ context.Context, host string) bool { return host == "status.example.org" }
	h.m.sites.forget()
	if rec := get(t, app, "status.example.org", "/start"); rec.Body.String() != "APP" {
		t.Fatalf("a held name still routes to the site: %d", rec.Code)
	}
	req := httptest.NewRequest("GET", "/pub/docs/open-docs/start", nil)
	req.Host = "status.example.org"
	if h.m.SiteSurface(req) {
		t.Fatal("a held name counts as a site surface")
	}
	h.m.HostTaken = nil
	// The daily check: a record that is gone stops the site at once.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_public_sites SET checked_at=now()-interval '2 days' WHERE space_id=$1`, pub.ID); err != nil {
		t.Fatal(err)
	}
	SiteResolver = fakeTXT{}
	h.drain()
	h.m.sites.forget()
	if v := decode[PublicSite](t, h.call(op, "GET", "/api/docs/spaces/"+pub.ID+"/site", nil, 200)); v.HostState != "failed" {
		t.Fatalf("recheck kept a name whose record is gone: %+v", v)
	}
	if rec := get(t, app, "status.example.org", "/start"); rec.Body.String() != "APP" {
		t.Fatal("a name whose record is gone still routes")
	}
	// Unproved claims expire after a week and must be made again.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_public_sites SET host_claimed_at=now()-interval '8 days' WHERE space_id=$1`, mine.ID); err != nil {
		t.Fatal(err)
	}
	h.drain()
	v := decode[PublicSite](t, h.call(op, "GET", "/api/docs/spaces/"+mine.ID+"/site", nil, 200))
	if v.HostState != "expired" {
		t.Fatalf("claim did not expire: %+v", v)
	}
	h.call(op, "POST", "/api/docs/spaces/"+mine.ID+"/site/verify", nil, 409)
	again := decode[PublicSite](t, h.call(op, "PUT", "/api/docs/spaces/"+mine.ID+"/site", map[string]any{"enabled": false, "slug": "mine-x", "title": "x", "hostname": "status.example.org", "version": v.Version}, 200))
	if again.HostState != "pending" || again.HostToken == "" || again.HostToken == other.HostToken {
		t.Fatalf("a new claim: %+v", again)
	}
	// Names held elsewhere are refused at claim time.
	h.m.HostTaken = func(_ context.Context, host string) bool { return host == "tenant.example.net" }
	h.call(op, "PUT", "/api/docs/spaces/"+mine.ID+"/site", map[string]any{"enabled": false, "slug": "mine-x", "title": "x", "hostname": "tenant.example.net", "version": again.Version}, 409)
	if h.m.HostVerified(h.ctx, "status.example.org.") || h.m.HostVerified(h.ctx, "status.example.org") {
		t.Fatal("a name whose record is gone still counts as proved")
	}
}

// Site search reads only what readers see; addresses and navigation hold
// only slugs stored at publish of served pages; the ETag follows the page
// set; files wait for the revision that shows them.
func TestReviewSiteSearchPathsFiles(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	srv := h.site()
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Handbook", "visibility": "public"}, 201))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "handbook", "title": "Handbook", "version": 0}, 200)
	parent := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Secret Merger Plans", "body": "unpublished"}, 201))
	body := "Hello.\n\n<!-- zebracodename note -->\n\n```live\nrunbook RB-1\n```\n\nSee [plan](/hidden-wombat-plan).\n"
	child := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "parentId": parent.ID, "title": "FAQ", "body": body}, 201))
	h.call(root, "POST", "/api/docs/pages/"+child.ID+"/publish", map[string]any{"revision": child.Revision}, 204)
	index := get(t, srv, "core.example", "/pub/docs/handbook/")
	if strings.Contains(index.Body.String(), "secret-merger-plans") || !strings.Contains(index.Body.String(), "/pub/docs/handbook/faq") {
		t.Fatalf("navigation: %s", index.Body.String())
	}
	if got := get(t, srv, "core.example", "/pub/docs/handbook/secret-merger-plans/faq"); got.Code != 404 {
		t.Fatalf("the Docs path of a page under an unpublished one: %d", got.Code)
	}
	page := get(t, srv, "core.example", "/pub/docs/handbook/faq")
	if page.Code != 200 {
		t.Fatalf("page: %d", page.Code)
	}
	for _, w := range []string{"zebracodename", "rb-1", "wombat"} {
		if strings.Contains(strings.ToLower(page.Body.String()), w) {
			t.Fatalf("rendered holds %s", w)
		}
		res := get(t, srv, "core.example", "/pub/docs/handbook/_search?q="+w)
		if !strings.Contains(res.Body.String(), "0 pages match") {
			t.Fatalf("search matches hidden %q", w)
		}
	}
	res := get(t, srv, "core.example", "/pub/docs/handbook/_search?q=hello")
	if !strings.Contains(res.Body.String(), "1 pages match") {
		t.Fatalf("search misses shown text: %s", res.Body.String())
	}
	// Search pages are never indexed and do not repeat the query in their
	// description.
	res = get(t, srv, "core.example", "/pub/docs/handbook/_search?q=buy+cheap+pills")
	if res.Header().Get("X-Robots-Tag") != "noindex, nofollow" || strings.Contains(res.Body.String(), `name="description"`) || !strings.Contains(res.Body.String(), `name="robots" content="noindex`) {
		t.Fatalf("search page: %s %s", res.Header(), res.Body.String())
	}
	// A rename after publishing does not show until published again.
	cur := decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+child.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+child.ID, map[string]any{"title": "Layoffs Next Week", "slug": "layoffs-next-week", "body": body, "baseRevision": cur.Revision}, 200)
	if got := get(t, srv, "core.example", "/pub/docs/handbook/"); strings.Contains(got.Body.String(), "layoffs") || strings.Contains(got.Body.String(), "Layoffs") {
		t.Fatal("a draft rename shows on the site")
	}
	if got := get(t, srv, "core.example", "/pub/docs/handbook/faq"); got.Code != 200 {
		t.Fatalf("published address after a rename: %d", got.Code)
	}
	// The ETag changes when another page leaves the site.
	other := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Other Topic", "body": "x"}, 201))
	h.call(root, "POST", "/api/docs/pages/"+other.ID+"/publish", map[string]any{"revision": other.Revision}, 204)
	first := get(t, srv, "core.example", "/pub/docs/handbook/faq")
	pr := decode[Rules](t, h.call(root, "GET", "/api/docs/pages/"+other.ID+"/permissions", nil, 200))
	h.call(root, "PUT", "/api/docs/pages/"+other.ID+"/permissions", map[string]any{"rules": []map[string]any{{"principalKind": "everyone", "access": "deny"}}, "fingerprint": pr.Fingerprint}, 200)
	req := httptest.NewRequest("GET", "/pub/docs/handbook/faq", nil)
	req.Host = "core.example"
	req.RemoteAddr = "203.0.113.8:1"
	req.Header.Set("If-None-Match", first.Header().Get("ETag"))
	again := httptest.NewRecorder()
	srv.ServeHTTP(again, req)
	if again.Code == 304 || strings.Contains(again.Body.String(), "Other Topic") {
		t.Fatalf("stale page after a page left the site: %d", again.Code)
	}
	// A file uploaded after publishing waits for the revision that shows it.
	later := decode[Attachment](t, h.upload(root, "/api/docs/pages/"+child.ID+"/attachments?name=d.png", realPNG(t, 2, 2), 201))
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_attachments SET scan='clean' WHERE id=$1`, later.ID); err != nil {
		t.Fatal(err)
	}
	if got := get(t, srv, "core.example", "/pub/docs/handbook/_files/"+later.ID+"/d.png"); got.Code != 404 {
		t.Fatalf("a file only the draft has was served: %d", got.Code)
	}
	cur = decode[Page](t, h.call(root, "GET", "/api/docs/pages/"+child.ID, nil, 200))
	cur = decode[Page](t, h.call(root, "PUT", "/api/docs/pages/"+child.ID, map[string]any{"title": "FAQ", "slug": "faq", "body": "![d](/api/docs/attachments/" + later.ID + ")", "baseRevision": cur.Revision}, 200))
	h.call(root, "POST", "/api/docs/pages/"+child.ID+"/publish", map[string]any{"revision": cur.Revision}, 204)
	if got := get(t, srv, "core.example", "/pub/docs/handbook/_files/"+later.ID+"/d.png"); got.Code != 200 {
		t.Fatalf("a file the published page shows: %d", got.Code)
	}
}

// Limits count an IPv6 /64 as one client, and password tries are capped
// per site across clients.
func TestReviewSiteLimits(t *testing.T) {
	a := httptest.NewRequest("GET", "/", nil)
	a.RemoteAddr = "[2001:db8:1:2::1]:1"
	b := httptest.NewRequest("GET", "/", nil)
	b.RemoteAddr = "[2001:db8:1:2:ffff::9]:1"
	if clientBucket(a) != clientBucket(b) || clientBucket(a) != "2001:db8:1:2::/64" {
		t.Fatalf("buckets %q %q", clientBucket(a), clientBucket(b))
	}
	l := &limiter{window: time.Minute, max: 2}
	if !l.allow("a", 1) || l.allow("a", 1) {
		t.Fatal("limit per key")
	}
	// Past max keys, new keys share the overflow allowance.
	l.allow("b", 1)
	for i := 0; i < 50; i++ {
		if !l.allow("c"+string(rune('a'+i%26)), 1) {
			t.Fatalf("overflow refused early at %d", i)
		}
	}
	if l.allow("zz", 1) {
		t.Fatal("overflow has no ceiling")
	}

	h := newHarness(t)
	root := h.person("root", "admin", "")
	srv := h.site()
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Gated", "visibility": "public"}, 201))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "gated-site", "title": "Gated", "gate": "password", "password": "correct horse battery", "version": 0}, 200)
	try := func(n int) int {
		req := httptest.NewRequest("POST", "/pub/docs/gated-site/_gate", strings.NewReader(url.Values{"password": {"wrong"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100." + string(rune('0'+n%10)) + string(rune('0'+n/10%10)) + ":1"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}
	limited := false
	for i := 0; i < gateSiteRate+5; i++ {
		if try(i) == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("password tries from many clients are not capped per site")
	}
}

// Links into Core: with a trailing dot, or to a name a tenant holds, are
// plain text.
func TestReviewSiteCoreLinks(t *testing.T) {
	l := siteLinks{core: []string{"core.example.com"}, reserved: func(h string) bool { return h == "tenant.example.net" }, base: "/"}
	for _, d := range []string{"https://core.example.com./api", "https://CORE.example.com/x", "https://tenant.example.net/login", "https://tenant.example.net./"} {
		if _, ok, _ := l.point(d); ok {
			t.Fatalf("%s is linked", d)
		}
	}
	if _, ok, _ := l.point("https://example.org/"); !ok {
		t.Fatal("an outside link is dropped")
	}
}
