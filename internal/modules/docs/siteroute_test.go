package docs

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestSiteRoute (WMI-2308): an administrator chooses a plugin connection
// and a target; the route is made only once the host name is proved, for
// an online site of a Public space, taken away when that stops, moved when
// the choice changes, and a failure waits before it is tried again.
func TestSiteRoute(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	bob := h.person("bob", "operator", "")
	var calls []string
	failApply := false
	h.m.Routers = func(context.Context) ([]SiteRouter, error) {
		return []SiteRouter{{ID: "dev.example.router|a", Name: "Router (A)", Label: "Proxy route"}, {ID: "dev.example.router|b", Name: "Router (B)", Label: "Proxy route"}}, nil
	}
	h.m.RouteApply = func(_ context.Context, router, key, host, target string, _ RouteOptions) (string, string, error) {
		calls = append(calls, "apply "+router+" "+host+" "+target+" "+key)
		if failApply {
			return "", "", errors.New("the proxy said no")
		}
		return "r-" + host, "Resource made", nil
	}
	h.m.RouteRemove = func(_ context.Context, router, key, host, id string) error {
		calls = append(calls, "remove "+router+" "+host+" "+id)
		return nil
	}
	h.m.DefaultTarget = func(context.Context) string { return "https://wmi.example.com" }
	pass := func(want ...string) {
		t.Helper()
		calls = nil
		if _, err := h.m.routeBatch(h.ctx); err != nil {
			t.Fatal(err)
		}
		if strings.Join(calls, "\n") != strings.Join(want, "\n") {
			t.Fatalf("calls %q, want %q", calls, want)
		}
	}

	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Public", "visibility": "public"}, 201))
	base := "/api/docs/spaces/" + s.ID + "/site"
	h.call(root, "PUT", base+"/route", map[string]any{"via": "dev.example.router|a", "target": "https://wmi.example.com", "version": 0}, 409)
	cfg := map[string]any{"enabled": true, "slug": "public-docs", "title": "Public Docs", "hostname": "docs.example.com", "version": 0}
	site := decode[PublicSite](t, h.call(root, "PUT", base, cfg, 200))

	got := decode[SiteRouting](t, h.call(root, "GET", base+"/route", nil, 200))
	if got.State != "none" || got.DefaultTarget != "https://wmi.example.com" || len(got.Routers) != 2 {
		t.Fatalf("routing %+v", got)
	}
	h.call(bob, "GET", base+"/route", nil, 403)
	for _, bad := range []map[string]any{
		{"via": "dev.example.other|x", "target": "https://wmi.example.com", "version": got.Version},
		{"via": "dev.example.router|a", "target": "ftp://wmi.example.com", "version": got.Version},
		{"via": "dev.example.router|a", "target": "https://wmi.example.com/path", "version": got.Version},
		{"via": "dev.example.router|a", "target": "https://user@wmi.example.com", "version": got.Version},
	} {
		h.call(root, "PUT", base+"/route", bad, 400)
	}
	got = decode[SiteRouting](t, h.call(root, "PUT", base+"/route", map[string]any{"via": "dev.example.router|a", "target": "HTTPS://WMI.example.com/", "version": got.Version}, 200))
	if got.Target != "https://wmi.example.com" {
		t.Fatalf("target %q", got.Target)
	}
	h.call(root, "PUT", base+"/route", map[string]any{"via": "", "target": "", "version": got.Version - 1}, 409)

	// Not proved yet: nothing is made.
	pass()
	old := SiteResolver
	t.Cleanup(func() { SiteResolver = old })
	SiteResolver = fakeTXT{"_wemanageit-docs.docs.example.com": {site.HostToken}}
	h.call(root, "POST", base+"/verify", nil, 200)
	key := "docs-site:" + s.ID + ":docs.example.com"
	pass("apply dev.example.router|a docs.example.com https://wmi.example.com " + key)
	got = decode[SiteRouting](t, h.call(root, "GET", base+"/route", nil, 200))
	if got.State != "made" || got.Host != "docs.example.com" || got.Note != "Resource made" {
		t.Fatalf("made %+v", got)
	}
	pass()

	// The site goes offline: the route is taken away.
	cur := decode[PublicSite](t, h.call(root, "GET", base, nil, 200))
	cfg["enabled"], cfg["version"] = false, cur.Version
	h.call(root, "PUT", base, cfg, 200)
	pass("remove dev.example.router|a docs.example.com r-docs.example.com")
	pass()
	cur = decode[PublicSite](t, h.call(root, "GET", base, nil, 200))
	cfg["enabled"], cfg["version"] = true, cur.Version
	h.call(root, "PUT", base, cfg, 200)

	// A failure is kept and waits before it is tried again.
	failApply = true
	pass("apply dev.example.router|a docs.example.com https://wmi.example.com " + key)
	got = decode[SiteRouting](t, h.call(root, "GET", base+"/route", nil, 200))
	if got.State != "failed" || !strings.Contains(got.Error, "the proxy said no") {
		t.Fatalf("failed %+v", got)
	}
	pass()
	failApply = false
	// Changing the choice tries again at once, through the new connection,
	// after asking the first to remove what its failed attempt may have
	// left (no id: the plugin finds it by key).
	got = decode[SiteRouting](t, h.call(root, "PUT", base+"/route", map[string]any{"via": "dev.example.router|b", "target": "https://wmi.example.com", "version": got.Version}, 200))
	pass("remove dev.example.router|a docs.example.com ", "apply dev.example.router|b docs.example.com https://wmi.example.com "+key)
	// Moving to another connection takes the route away from the first.
	h.call(root, "PUT", base+"/route", map[string]any{"via": "dev.example.router|a", "target": "https://wmi.example.com", "version": got.Version}, 200)
	pass("remove dev.example.router|b docs.example.com r-docs.example.com",
		"apply dev.example.router|a docs.example.com https://wmi.example.com "+key)

	// The space stops being public: the route goes.
	sp := decode[Space](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID, nil, 200))
	h.call(root, "PUT", "/api/docs/spaces/"+s.ID, map[string]any{"name": sp.Name, "key": sp.Key, "icon": sp.Icon, "description": sp.Description, "visibility": "internal", "ownerId": sp.OwnerID, "homePageId": sp.HomePageID, "version": sp.Version}, 200)
	pass("remove dev.example.router|a docs.example.com r-docs.example.com")
}
