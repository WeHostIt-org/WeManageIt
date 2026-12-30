package docs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestSiteCache (WMI-1769): a site cached and protected at the provider that
// routes its host name says so in its headers only once that is made, and
// its copies are cleared when what readers see changes, not otherwise.
func TestSiteCache(t *testing.T) {
	w := newRouteWorld(t)
	var opts []RouteOptions
	h := w.h
	h.m.Routers = func(context.Context) ([]SiteRouter, error) {
		return []SiteRouter{{ID: "dev.example.router|a", Name: "Router", Label: "Record", Caches: true, Protects: true}, {ID: "dev.example.router|b", Name: "Plain", Label: "Record"}}, nil
	}
	h.m.RouteApply = func(_ context.Context, _, _, _, _ string, o RouteOptions) (string, string, error) {
		opts = append(opts, o)
		return "r1", "made", nil
	}
	purges, fail := 0, false
	h.m.RoutePurge = func(_ context.Context, router, key, host, id string) error {
		if router != "dev.example.router|a" || key != w.key || host != "docs.example.com" || id != "r1" {
			t.Errorf("purge %s %s %s %s", router, key, host, id)
		}
		purges++
		if fail {
			return errors.New("the provider said no")
		}
		return nil
	}
	pass := func(want int) {
		t.Helper()
		purges = 0
		for _, f := range []func(context.Context) (int, error){h.m.routeBatch, h.m.purgeBatch, h.m.purgeBatch} {
			if _, err := f(h.ctx); err != nil {
				t.Fatal(err)
			}
		}
		if purges != want {
			t.Fatalf("%d purges, want %d", purges, want)
		}
	}
	edge := func(path string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "https://docs.example.com"+path, nil)
		rec := httptest.NewRecorder()
		h.m.SiteHosts(http.NotFoundHandler()).ServeHTTP(rec, r.WithContext(tenant.With(r.Context(), tenant.Platform)))
		return fmt.Sprint(rec.Code, " ", rec.Header().Get("Cache-Control"), "|", rec.Header().Get("CDN-Cache-Control"))
	}
	put := func(body map[string]any, status int) {
		t.Helper()
		body["version"] = w.get(t).Version
		h.call(w.root, "PUT", w.base+"/route", body, status)
	}
	put(map[string]any{"via": "dev.example.router|b", "cache": true}, 400)
	put(map[string]any{"via": "dev.example.router|b", "protect": true}, 400)
	put(map[string]any{"via": "dev.example.router|a"}, 200)
	pass(0)
	if got := edge("/"); got != "200 no-cache|" {
		t.Fatalf("a site that is not cached: %s", got)
	}

	// Turning both on changes the route in place, then clears once.
	put(map[string]any{"via": "dev.example.router|a", "cache": true, "protect": true}, 200)
	if got := edge("/"); got != "200 no-cache|" {
		t.Fatalf("before the route is changed: %s", got)
	}
	pass(1)
	if len(opts) != 2 || opts[1] != (RouteOptions{Cache: true, Protect: true}) {
		t.Fatalf("options %+v", opts)
	}
	if got := w.get(t); !got.Cache || !got.Protect || got.PurgedAt == nil || got.PurgeError != "" {
		t.Fatalf("routing %+v", got)
	}
	pass(0)
	for path, want := range map[string]string{"/": "200 no-cache|public, max-age=600", "/sitemap.xml": "200 no-cache|public, max-age=600", "/_search?q=x": "200 no-cache|", "/nothing": "404 no-store|"} {
		if got := edge(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}

	// Publishing and unpublishing change what readers see; a draft does not.
	p := decode[Page](t, h.call(w.root, "POST", "/api/docs/pages", map[string]any{"spaceId": w.space, "title": "Guide", "body": "Hello"}, 201))
	pass(0)
	h.call(w.root, "POST", "/api/docs/pages/"+p.ID+"/publish", map[string]any{"revision": p.Revision}, 204)
	pass(1)
	h.call(w.root, "POST", "/api/docs/pages/"+p.ID+"/unpublish", map[string]any{}, 204)
	fail = true
	pass(1) // and waits before it tries again
	if got := w.get(t); !strings.Contains(got.PurgeError, "said no") {
		t.Fatalf("the failure is not shown: %+v", got)
	}
	fail = false
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_public_sites SET route_purge_tried=now()-interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	pass(1)

	// Behind a password nothing may be kept.
	cur := decode[PublicSite](t, h.call(w.root, "GET", w.base, nil, 200))
	w.cfg["version"], w.cfg["gate"], w.cfg["password"] = cur.Version, "password", "a long password"
	h.call(w.root, "PUT", w.base, w.cfg, 200)
	if got := edge("/"); got != "401 private, no-store|" {
		t.Fatalf("a site with a password: %s", got)
	}
	pass(1)
}
