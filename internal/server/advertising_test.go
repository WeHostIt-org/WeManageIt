package server

import (
	"testing"

	"wemanageit/internal/modules/advertising"
)

// Advertising arrives hidden, which an administrator can change, and its
// rights reach it through the whole of Core.
func TestAdvertising(t *testing.T) {
	f := newInfraFixture(t, "advertising", nil)
	ben := f.user("ben", "viewer")
	type lock struct{ Mode, Source string }
	locked := func() (lock, bool) {
		var v struct{ Locks map[string]lock }
		f.decode(f.call(ben, "GET", "/api/me/sections", nil, 200), &v)
		l, ok := v.Locks["advertising"]
		return l, ok
	}
	if l, ok := locked(); !ok || l.Mode != "hidden" {
		t.Fatalf("a new workspace is not hidden: %+v %v", l, ok)
	}

	// Hiding is no permission: the rights decide, and starting again hides
	// nothing an administrator has shown.
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "instance", "scopeId": "", "modes": map[string]string{"advertising": "choice"}}, 200)
	if l, ok := locked(); ok {
		t.Fatalf("still hidden after an administrator showed it: %+v", l)
	}
	if _, err := advertising.New(f.ctx, f.app.AI.DB, f.app.AI.Vault); err != nil {
		t.Fatal(err)
	}
	if l, ok := locked(); ok {
		t.Fatalf("hidden again by a restart: %+v", l)
	}

	var o struct{ Manage bool }
	f.decode(f.call(ben, "GET", "/api/advertising", nil, 200), &o)
	if o.Manage {
		t.Error("a viewer manages Advertising")
	}
	f.call(ben, "GET", "/api/advertising/connections", nil, 403)
	app := map[string]any{"clientId": "123", "clientSecret": "secret", "revision": 0}
	f.call(ben, "PUT", "/api/advertising/networks/meta", app, 403)

	var me struct{ ID string }
	f.decode(f.call(ben, "GET", "/api/me", nil, 200), &me)
	var role struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Marketing", "rights": []string{advertising.ManageRight}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + me.ID}, 200)
	f.call(ben, "PUT", "/api/advertising/networks/meta", app, 200)
	f.call(ben, "GET", "/api/advertising/connections", nil, 200)
}
