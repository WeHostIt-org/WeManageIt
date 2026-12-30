package docs

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// routeWorld is a site with a verified host name, routed through router a.
type routeWorld struct {
	h         *harness
	root      person
	base, key string
	space     string
	calls     []string
	apply     func(ctx context.Context) error
	remove    func(ctx context.Context) error
	gate      error
	gateAsked []string
	cfg       map[string]any
}

func newRouteWorld(t *testing.T) *routeWorld {
	h := newHarness(t)
	w := &routeWorld{h: h, root: h.person("root", "admin", "")}
	h.m.Routers = func(context.Context) ([]SiteRouter, error) {
		return []SiteRouter{{ID: "dev.example.router|a", Name: "Router (A)", Label: "Proxy route"}}, nil
	}
	h.m.RouteApply = func(ctx context.Context, router, key, host, target string, _ RouteOptions) (string, string, error) {
		w.calls = append(w.calls, "apply "+host+" "+target)
		if w.apply != nil {
			if err := w.apply(ctx); err != nil {
				return "", "", err
			}
		}
		return "r1", "made", nil
	}
	h.m.RouteRemove = func(ctx context.Context, router, key, host, id string) error {
		w.calls = append(w.calls, "remove "+host+" "+id)
		if w.remove != nil {
			return w.remove(ctx)
		}
		return nil
	}
	h.m.RouteGate = func(_ context.Context, u platform.User, kind, label string) error {
		w.gateAsked = append(w.gateAsked, u.Username+" "+kind+" "+label)
		return w.gate
	}
	h.m.DefaultTarget = func(context.Context) string { return "https://wmi.example.com" }
	s := decode[Space](t, h.call(w.root, "POST", "/api/docs/spaces", map[string]any{"name": "Public", "visibility": "public"}, 201))
	w.space, w.base = s.ID, "/api/docs/spaces/"+s.ID+"/site"
	w.key = "docs-site:" + s.ID + ":docs.example.com"
	w.cfg = map[string]any{"enabled": true, "slug": "public-docs", "title": "Public Docs", "hostname": "docs.example.com", "version": 0}
	site := decode[PublicSite](t, h.call(w.root, "PUT", w.base, w.cfg, 200))
	old := SiteResolver
	t.Cleanup(func() { SiteResolver = old })
	SiteResolver = fakeTXT{"_wemanageit-docs.docs.example.com": {site.HostToken}}
	h.call(w.root, "POST", w.base+"/verify", nil, 200)
	return w
}

func (w *routeWorld) get(t *testing.T) SiteRouting {
	t.Helper()
	return decode[SiteRouting](t, w.h.call(w.root, "GET", w.base+"/route", nil, 200))
}

func (w *routeWorld) choose(t *testing.T, target string) SiteRouting {
	t.Helper()
	return decode[SiteRouting](t, w.h.call(w.root, "PUT", w.base+"/route", map[string]any{"via": "dev.example.router|a", "target": target, "version": w.get(t).Version}, 200))
}

func (w *routeWorld) pass(t *testing.T, want ...string) {
	t.Helper()
	w.calls = nil
	if _, err := w.h.m.routeBatch(w.h.ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Join(w.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls %q, want %q", w.calls, want)
	}
}

// TestSiteRouteTargetOnly (review M1): changing only the target changes
// the live route.
func TestSiteRouteTargetOnly(t *testing.T) {
	w := newRouteWorld(t)
	w.choose(t, "https://wmi.example.com")
	w.pass(t, "apply docs.example.com https://wmi.example.com")
	w.pass(t)
	w.choose(t, "https://10.0.0.9:8443")
	w.pass(t, "apply docs.example.com https://10.0.0.9:8443")
	w.pass(t)
	// An empty target follows Core's public address.
	if got := w.choose(t, ""); got.Target != "" {
		t.Fatalf("target %q", got.Target)
	}
	w.pass(t, "apply docs.example.com https://wmi.example.com")
	w.pass(t)
}

// TestSiteRouteHangingRouter (review M2): a plugin call that hangs is
// cut off, and a pass stops within its budget.
func TestSiteRouteHangingRouter(t *testing.T) {
	w := newRouteWorld(t)
	oldCall, oldBudget := routeCall, routeBudget
	t.Cleanup(func() { routeCall, routeBudget = oldCall, oldBudget })
	routeCall, routeBudget = 200*time.Millisecond, time.Second
	w.apply = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	w.choose(t, "")
	start := time.Now()
	w.pass(t, "apply docs.example.com https://wmi.example.com")
	if time.Since(start) > 5*time.Second {
		t.Fatalf("a hanging router held the pass for %s", time.Since(start))
	}
	if got := w.get(t); got.State != "failed" || !strings.Contains(got.Error, "deadline") {
		t.Fatalf("state %+v", got)
	}
}

// TestSiteRoutePartialAndForget (review L1): an apply that fails part-way
// leaves its host and connection recorded, so the route is removed later
// by key; a removal that keeps failing can be forgotten, with a recent
// sign-in, and the answer says what may be left.
func TestSiteRoutePartialAndForget(t *testing.T) {
	w := newRouteWorld(t)
	w.apply = func(context.Context) error { return errors.New("made the record, then failed") }
	w.choose(t, "")
	w.pass(t, "apply docs.example.com https://wmi.example.com")
	if got := w.get(t); got.State != "failed" || got.Host != "docs.example.com" {
		t.Fatalf("attempt not recorded: %+v", got)
	}
	// The site goes offline: what the attempt left is removed by key.
	cur := decode[PublicSite](t, w.h.call(w.root, "GET", w.base, nil, 200))
	w.cfg["enabled"], w.cfg["version"] = false, cur.Version
	w.h.call(w.root, "PUT", w.base, w.cfg, 200)
	w.remove = func(context.Context) error { return errors.New("the plugin is not installed") }
	if _, err := w.h.m.DB.Exec(w.h.ctx, `UPDATE docs_public_sites SET route_at=NULL WHERE space_id=$1`, w.space); err != nil {
		t.Fatal(err)
	}
	w.pass(t, "remove docs.example.com ")
	w.pass(t) // waits before trying again
	// Forget Route needs a recent sign-in.
	w.h.m.StepUp = func(rw http.ResponseWriter, r *http.Request) bool {
		platform.Error(rw, 403, "Confirm it's you")
		return false
	}
	w.h.call(w.root, "POST", w.base+"/route/forget", map[string]any{"version": w.get(t).Version}, 403)
	w.h.m.StepUp = func(http.ResponseWriter, *http.Request) bool { return true }
	w.h.call(w.root, "POST", w.base+"/route/forget", map[string]any{"version": w.get(t).Version - 1}, 409)
	got := decode[SiteRouting](t, w.h.call(w.root, "POST", w.base+"/route/forget", map[string]any{"version": w.get(t).Version}, 200))
	if got.Via != "" || got.Host != "" || got.State != "none" || !strings.Contains(got.Notice, "docs.example.com") || !strings.Contains(got.Notice, "may still exist") {
		t.Fatalf("forgotten %+v", got)
	}
	var n int
	if err := w.h.m.DB.QueryRow(w.h.ctx, `SELECT count(*) FROM audit WHERE action='docs.site.route.forget' AND resource=$1 AND details->>'host'='docs.example.com'`, w.space).Scan(&n); err != nil || n != 1 {
		t.Fatalf("forget audit %d %v", n, err)
	}
	w.pass(t)
}

// TestSiteRouteAuditAndFreeze (review L2): background changes are audited
// for the administrator who saved the choice and wait during a freeze.
func TestSiteRouteAuditAndFreeze(t *testing.T) {
	w := newRouteWorld(t)
	w.gate = errors.New("Freeze: year-end")
	w.choose(t, "")
	w.pass(t)
	if got := w.get(t); got.State != "waiting" || !strings.Contains(got.Error, "year-end") {
		t.Fatalf("waiting %+v", got)
	}
	if len(w.gateAsked) != 1 || w.gateAsked[0] != "root docs.site.route Route for docs.example.com" {
		t.Fatalf("asked %q", w.gateAsked)
	}
	w.pass(t) // waits for routeRetry
	w.gate = nil
	if _, err := w.h.m.DB.Exec(w.h.ctx, `UPDATE docs_public_sites SET route_at=now()-interval '20 minutes' WHERE space_id=$1`, w.space); err != nil {
		t.Fatal(err)
	}
	w.pass(t, "apply docs.example.com https://wmi.example.com")
	var actor, outcome, via string
	if err := w.h.m.DB.QueryRow(w.h.ctx, `SELECT actor,outcome,details->>'connection' FROM audit WHERE action='docs.site.route.apply' AND resource=$1`, w.space).Scan(&actor, &outcome, &via); err != nil {
		t.Fatal(err)
	}
	if actor != "root via Docs routes" || outcome != "success" || via != "dev.example.router|a" {
		t.Fatalf("audit %q %q %q", actor, outcome, via)
	}
}

// TestRouteTarget (review L3): what a target may be.
func TestRouteTarget(t *testing.T) {
	for raw, want := range map[string]string{
		"HTTPS://WMI.example.com/": "https://wmi.example.com",
		"http://10.0.0.5:8080":     "http://10.0.0.5:8080",
		"https://[2001:db8::1]":    "https://[2001:db8::1]",
		"https://wmi":              "https://wmi",
	} {
		if got, err := routeTarget(raw, "docs.example.com"); err != nil || got != want {
			t.Errorf("%s: %q %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "ftp://x.example.com", "https://x.example.com/a", "https://u@x.example.com", "https://x.example.com?a",
		"https://x_y.example.com", "https://-x.example.com", "https://x.example.com:0", "https://x.example.com:65536", "https://x.example.com:",
		"https://docs.example.com", "https://DOCS.example.com:8443", "https://x.example.com#f"} {
		if got, err := routeTarget(raw, "docs.example.com"); err == nil {
			t.Errorf("%s accepted as %q", raw, got)
		}
	}
}
