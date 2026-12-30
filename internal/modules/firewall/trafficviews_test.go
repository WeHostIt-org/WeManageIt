package firewall

import (
	"context"
	"encoding/json"
	"testing"

	"wemanageit/internal/platform"
)

// TestTrafficViews saves, shares, lists and removes views.
func TestTrafficViews(t *testing.T) {
	f := newFixture(t)
	f.m.HasRight = func(_ context.Context, user, right string) bool { return user == "lead" && right == InvestigateRight }
	f.m.CanRead = func(_ context.Context, user, _, _ string) bool { return user != "outsider" }
	lead, kim, outsider := platform.User{ID: "lead", Username: "lea", Role: "viewer"}, platform.User{ID: "kim", Username: "kim", Role: "viewer"}, platform.User{ID: "outsider", Username: "oli", Role: "viewer"}
	list := func(u platform.User) TrafficViews {
		t.Helper()
		code, body := f.as(u, "GET", "/api/firewall/traffic/views", nil)
		var v TrafficViews
		json.Unmarshal(body, &v)
		if code != 200 || v.Views == nil {
			t.Fatalf("list %d %s", code, body)
		}
		return v
	}
	save := func(u platform.User, in TrafficViewInput) (int, SavedTrafficView) {
		code, body := f.as(u, "POST", "/api/firewall/traffic/views", in)
		var v SavedTrafficView
		json.Unmarshal(body, &v)
		return code, v
	}
	code, shared := save(lead, TrafficViewInput{Name: " SMTP Out ", Shared: true, Query: TrafficQuery{Hours: 24, Server: f.env, Direction: "out", Port: 25, Address: "203.0.113.0/24"}})
	if code != 201 || shared.Name != "SMTP Out" || !shared.Mine || shared.Owner != "lea" {
		t.Fatalf("save %d %+v", code, shared)
	}
	if code, _ = save(kim, TrafficViewInput{Name: "x", Shared: true, Query: TrafficQuery{Hours: 1}}); code != 403 {
		t.Fatalf("shared without the right %d", code)
	}
	code, own := save(kim, TrafficViewInput{Name: "Mine", Query: TrafficQuery{Hours: 1}})
	if code != 201 {
		t.Fatal(code)
	}
	for _, bad := range []TrafficViewInput{{Query: TrafficQuery{Hours: 1}}, {Name: "x", Query: TrafficQuery{Hours: 2}}, {Name: "x", Query: TrafficQuery{Hours: 1, Port: 70000}}, {Name: "x", Query: TrafficQuery{Hours: 1, Direction: "up"}}, {Name: "x", Query: TrafficQuery{Hours: 1, Address: "nope"}}} {
		if code, _ := save(kim, bad); code != 400 {
			t.Errorf("%+v answered %d", bad, code)
		}
	}
	if code, _ := save(outsider, TrafficViewInput{Name: "x", Query: TrafficQuery{Hours: 1, Server: f.env}}); code != 404 {
		t.Fatalf("a Server they may not read %d", code)
	}
	if v := list(kim); len(v.Views) != 2 || v.CanShare || v.Views[1].Mine || v.Views[1].Query.Port != 25 {
		t.Fatalf("kim %+v", v)
	}
	if v := list(lead); len(v.Views) != 1 || !v.CanShare {
		t.Fatalf("lead %+v", v)
	}
	if v := list(outsider); len(v.Views) != 0 {
		t.Fatalf("outsider sees a view of a Server they may not read: %+v", v)
	}
	if code, _ := f.as(kim, "DELETE", "/api/firewall/traffic/views/"+shared.ID, nil); code != 404 {
		t.Fatalf("removed another's %d", code)
	}
	if code, _ := f.as(kim, "DELETE", "/api/firewall/traffic/views/"+own.ID, nil); code != 204 {
		t.Fatalf("remove own %d", code)
	}
	if code, _ := f.call("admin", "DELETE", "/api/firewall/traffic/views/"+shared.ID, nil); code != 204 {
		t.Fatalf("administrator removes a shared one %d", code)
	}
}
