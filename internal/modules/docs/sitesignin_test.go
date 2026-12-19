package docs

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestPublicSiteSignInGate: with the sign-in gate, readers without the
// cookie are sent to Core's own sign-in page (on Core's origin, so the
// API call it makes carries the SameSite=Strict session), whose API gives
// a signed-in person of the site's tenant the way back with a ticket; a ticket works once, only unchanged
// and only for its site, and turns into the site's reader cookie. On the
// site's own host name the link goes to Core's public address.
func TestPublicSiteSignInGate(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	reader := h.person("reader", "viewer", "")
	srv := h.site()
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Members", "visibility": "public"}, 201))
	p := decode[Page](t, h.call(root, "POST", "/api/docs/pages", map[string]any{"spaceId": s.ID, "title": "Start", "body": "members only"}, 201))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "members", "title": "Members", "gate": "sso", "version": 0}, 400)
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "members", "title": "Members", "gate": "signin", "version": 0}, 200)
	h.call(root, "POST", "/api/docs/pages/"+p.ID+"/publish", map[string]any{"revision": p.Revision}, 204)

	shut := get(t, srv, "core.example", "/pub/docs/members/start")
	if shut.Code != 401 || strings.Contains(shut.Body.String(), "members only") || !strings.Contains(shut.Body.String(), `href="/site-sign-in?next=start&amp;site=members"`) {
		t.Fatalf("gated page: %d %s", shut.Code, shut.Body.String())
	}
	signIn := func(who person, path string) *httptest.ResponseRecorder {
		req := newRequest(who, "GET", path)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		return rec
	}
	rec := signIn(reader, "/api/docs/sites/members/sign-in?next=start")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("sign-in: %d %s", rec.Code, rec.Body.String())
	}
	to, _ := url.Parse(decode[SiteTicket](t, rec.Body.Bytes()).URL)
	if to.Path != "/pub/docs/members/_ticket" {
		t.Fatalf("sent to %s", to)
	}
	// A changed ticket is refused.
	q := to.Query()
	q.Set("next", "other")
	if got := get(t, srv, "core.example", to.Path+"?"+q.Encode()); got.Code != 401 || len(got.Result().Cookies()) != 0 {
		t.Fatalf("changed ticket: %d", got.Code)
	}
	got := get(t, srv, "core.example", to.String())
	cookies := got.Result().Cookies()
	if got.Code != 303 || got.Header().Get("Location") != "/pub/docs/members/start" || len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].MaxAge != signinHours*3600 {
		t.Fatalf("ticket: %d %s %v", got.Code, got.Header().Get("Location"), cookies)
	}
	if again := get(t, srv, "core.example", to.String()); again.Code != 401 || len(again.Result().Cookies()) != 0 {
		t.Fatalf("ticket used twice: %d", again.Code)
	}
	if page := get(t, srv, "core.example", "/pub/docs/members/start", cookies[0]); page.Code != 200 || !strings.Contains(page.Body.String(), "members only") {
		t.Fatalf("with the cookie: %d", page.Code)
	}
	// Another tenant's person, and sites with another gate, are not found.
	if rec := signIn(h.person("other", "admin", "2"), "/api/docs/sites/members/sign-in"); rec.Code != 404 {
		t.Fatalf("other tenant: %d", rec.Code)
	}
	cur := decode[PublicSite](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/site", nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "members", "title": "Members", "gate": "none", "version": cur.Version}, 200)
	if rec := signIn(reader, "/api/docs/sites/members/sign-in"); rec.Code != 404 {
		t.Fatalf("open site: %d", rec.Code)
	}
	// Changing the gate signs every reader out.
	cur = decode[PublicSite](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/site", nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID+"/site", map[string]any{"enabled": true, "slug": "members", "title": "Members", "gate": "signin", "version": cur.Version}, 200)
	if page := get(t, srv, "core.example", "/pub/docs/members/start", cookies[0]); page.Code != 401 {
		t.Fatalf("old cookie after the gate changed: %d", page.Code)
	}
	// Paths outside the site are never a destination.
	for _, bad := range []string{"//evil.example", "../x", "_gate", "a?b"} {
		if siteNext(bad) != "" {
			t.Fatalf("next %q allowed", bad)
		}
	}
	// Each person asks for a few tickets a minute at most.
	limited := 0
	for range signinPerMinute + 1 {
		if signIn(reader, "/api/docs/sites/members/sign-in").Code == 429 {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("no per-person limit on sign-ins")
	}
	// One person counts once a minute toward the site's limit.
	var siteHits int
	if err := h.m.DB.QueryRow(h.ctx, `SELECT hits FROM docs_limits WHERE key=$1`, "signin-site:"+s.ID).Scan(&siteHits); err != nil || siteHits > 2 {
		t.Fatalf("one person used %d of the site's sign-ins: %v", siteHits, err)
	}
	_ = http.StatusOK
}
