package server

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/quickaccess"
)

// TestQuickAccessDefaults checks the administrator's default favourites:
// only administrators manage them; they reach everyone, a group's members
// or one person (Applies To), once each, at the end of the workspace; a
// default someone removed never comes back; a page they already have is
// not added twice; the cap holds; and every change is audited.
func TestQuickAccessDefaults(t *testing.T) {
	f := newIncidentFixture(t)
	viewer, operator := f.ids["inc-viewer"], f.ids["inc-operator"]
	read := func(c *http.Client) quickaccess.List {
		var l quickaccess.List
		f.decode(f.call(c, "GET", "/api/me/quick-access", nil, 200), &l)
		return l
	}
	keys := func(l quickaccess.List) []string {
		out := []string{}
		for _, it := range l.Items {
			out = append(out, it.PageKey+"|"+it.Href+"|"+it.Label)
		}
		return out
	}
	// The viewer already starred Servers.
	f.call(f.viewer, "POST", "/api/me/quick-access/items", map[string]any{"kind": "page", "pageKey": "infrastructure/servers"}, 200)

	// Only administrators read or change defaults.
	f.call(f.viewer, "GET", "/api/quick-access/defaults", nil, 403)
	f.call(f.viewer, "POST", "/api/quick-access/defaults", map[string]any{"scope": "instance", "kind": "page", "pageKey": "observe/explore"}, 403)

	var ops struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Ops"}, 200), &ops)
	f.call(f.admin, "PUT", "/api/iam/groups/"+ops.ID+"/members/"+operator, nil, 200)

	add := func(body map[string]any, want int) quickaccess.Defaults {
		var d quickaccess.Defaults
		b := f.call(f.admin, "POST", "/api/quick-access/defaults", body, want)
		if want == 200 {
			f.decode(b, &d)
		}
		return d
	}
	add(map[string]any{"scope": "instance", "kind": "page", "pageKey": "infrastructure/servers"}, 200)
	add(map[string]any{"scope": "instance", "kind": "view", "pageKey": "observe/explore", "href": "#observe/explore?queries=%5B%7B%22expr%22%3A%22up%22%7D%5D", "label": "Explore: Up"}, 200)
	add(map[string]any{"scope": "group", "scopeId": ops.ID, "kind": "page", "pageKey": "incidents/on-call"}, 200)
	list := add(map[string]any{"scope": "user", "scopeId": viewer, "kind": "page", "pageKey": "status/monitors", "label": "Uptime"}, 200)
	if len(list.Defaults) != 4 || list.Defaults[0].Scope != "instance" || list.Defaults[1].Position != 1 || list.Defaults[2].ScopeName != "Ops" {
		t.Fatalf("defaults %+v", list.Defaults)
	}
	// Refused: duplicates, unknown targets, bad entries, secrets.
	add(map[string]any{"scope": "instance", "kind": "page", "pageKey": "infrastructure/servers"}, 409)
	add(map[string]any{"scope": "group", "scopeId": "00000000-0000-0000-0000-000000000000", "kind": "page", "pageKey": "observe/explore"}, 404)
	add(map[string]any{"scope": "everyone", "kind": "page", "pageKey": "observe/explore"}, 400)
	add(map[string]any{"scope": "instance", "kind": "view", "pageKey": "observe/explore", "href": "https://evil.example"}, 400)
	add(map[string]any{"scope": "instance", "kind": "page", "pageKey": "nowhere/page"}, 400)
	add(map[string]any{"scope": "instance", "kind": "page", "pageKey": "observe/traces", "label": "wmi_abcdefghijklmnop"}, 400)

	// The viewer receives the instance's and their own, after what they
	// had; Servers, already there, is not added again.
	got := keys(read(f.viewer))
	want := []string{"infrastructure/servers||", "observe/explore|#observe/explore?queries=%5B%7B%22expr%22%3A%22up%22%7D%5D|Explore: Up", "status/monitors||Uptime"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("viewer got %v", got)
	}
	// The operator, in Ops, receives the instance's and the group's.
	if got := keys(read(f.operator)); len(got) != 3 || !slices.Contains(got, "incidents/on-call||") {
		t.Fatalf("operator got %v", got)
	}

	// A default the viewer removes is never seeded again, even after
	// another read or another default arriving.
	l := read(f.viewer)
	for _, it := range l.Items {
		if it.PageKey == "status/monitors" {
			f.call(f.viewer, "DELETE", "/api/me/quick-access/items/"+it.ID, nil, 200)
		}
	}
	add(map[string]any{"scope": "instance", "kind": "page", "pageKey": "observe/alert-rules"}, 200)
	got = keys(read(f.viewer))
	if slices.Contains(got, "status/monitors||Uptime") || !slices.Contains(got, "observe/alert-rules||") || len(got) != 3 {
		t.Fatalf("after removal %v", got)
	}
	var me struct{ QuickAccess *quickaccess.List }
	f.decode(f.call(f.viewer, "GET", "/api/me", nil, 200), &me)
	if me.QuickAccess == nil || len(me.QuickAccess.Items) != 3 {
		t.Fatalf("me %+v", me.QuickAccess)
	}

	// Removing a default leaves the entries people already have.
	var all quickaccess.Defaults
	f.decode(f.call(f.admin, "GET", "/api/quick-access/defaults", nil, 200), &all)
	var explore string
	for _, d := range all.Defaults {
		if d.Kind == "view" {
			explore = d.ID
		}
	}
	f.decode(f.call(f.admin, "DELETE", "/api/quick-access/defaults/"+explore, nil, 200), &all)
	f.call(f.admin, "DELETE", "/api/quick-access/defaults/"+explore, nil, 404)
	if len(all.Defaults) != 4 || all.Defaults[1].Position != 1 {
		t.Fatalf("after delete %+v", all.Defaults)
	}
	if got := keys(read(f.viewer)); len(got) != 3 {
		t.Fatalf("viewer lost an entry %v", got)
	}

	// At their limit, a default waits until there is room.
	f.call(f.admin, "PUT", "/api/settings", map[string]any{"instanceName": "WeManageIt", "refreshSeconds": 15, "quickAccessLimit": 10}, 200)
	for _, p := range []string{"status/status-pages", "status/maintenance", "incidents/incidents", "notifications/channels", "automation/flows", "automation/runbooks", "automation/executions"} {
		f.call(f.viewer, "POST", "/api/me/quick-access/items", map[string]any{"kind": "page", "pageKey": p}, 200)
	}
	add(map[string]any{"scope": "user", "scopeId": viewer, "kind": "page", "pageKey": "observe/traces"}, 200)
	if l := read(f.viewer); len(l.Items) != 10 {
		t.Fatalf("over the limit: %d", len(l.Items))
	}
	l = read(f.viewer)
	f.call(f.viewer, "DELETE", "/api/me/quick-access/items/"+l.Items[len(l.Items)-1].ID, nil, 200)
	if got := keys(read(f.viewer)); !slices.Contains(got, "observe/traces||") {
		t.Fatalf("waiting default not added once there was room: %v", got)
	}

	// Every change is audited.
	var audited int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='settings.quick-access-defaults'`).Scan(&audited)
	if audited != 7 {
		t.Fatalf("audited %d changes, want 7", audited)
	}
}

// TestQuickAccess adds, renames, moves and removes a person's favourites,
// and checks that each person only ever reads and changes their own, that
// the administrator's cap holds, that duplicates, unknown pages and unsafe
// links are refused, and that Sections decide what shows: a person's own
// hiding keeps a starred page, an administrator's Always Hidden hides it.
func TestQuickAccess(t *testing.T) {
	f := newIncidentFixture(t)
	read := func() quickaccess.List {
		var l quickaccess.List
		f.decode(f.call(f.viewer, "GET", "/api/me/quick-access", nil, 200), &l)
		return l
	}
	list := read()
	if len(list.Items) != 0 || list.Limit != quickaccess.DefaultLimit || list.Recent != quickaccess.DefaultRecent {
		t.Fatalf("empty %+v", list)
	}
	add := func(body map[string]any, want int) quickaccess.List {
		var l quickaccess.List
		b := f.call(f.viewer, "POST", "/api/me/quick-access/items", body, want)
		if want == 200 {
			f.decode(b, &l)
		}
		return l
	}
	add(map[string]any{"kind": "page", "pageKey": "infrastructure/servers"}, 200)
	add(map[string]any{"kind": "page", "pageKey": "infrastructure/containers"}, 200)
	add(map[string]any{"kind": "page", "pageKey": "observe/explore", "label": "Explore"}, 200)
	list = add(map[string]any{"kind": "view", "pageKey": "observe/explore", "href": "#observe/explore?q=rate(http_requests_total[5m])", "label": "Core Latency"}, 200)
	if len(list.Items) != 4 || list.Items[0].PageKey != "infrastructure/servers" || list.Items[1].Position != 1 || list.Items[2].Position != 0 || list.Items[3].Position != 1 {
		t.Fatalf("added %+v", list.Items)
	}

	// Duplicates, unknown pages and unsafe links are refused.
	add(map[string]any{"kind": "page", "pageKey": "infrastructure/servers"}, 409)
	add(map[string]any{"kind": "view", "pageKey": "observe/explore", "href": "#observe/explore?q=rate(http_requests_total[5m])"}, 409)
	for _, key := range []string{"nowhere/servers", "Servers", "infrastructure", "infrastructure/servers/extra", "../etc", ""} {
		add(map[string]any{"kind": "page", "pageKey": key}, 400)
	}
	add(map[string]any{"kind": "folder", "pageKey": "infrastructure/servers"}, 400)
	add(map[string]any{"kind": "page", "pageKey": "infrastructure/images", "href": "#Images"}, 400)
	for _, href := range []string{"https://evil.example/x", "//evil.example/x", "javascript:alert(1)", "JavaScript:alert(1)", "/\\evil.example", "data:text/html,x", " #Servers", "#observe/explore?token=abc", "#Servers?api_key=abc", "/x?password=1"} {
		add(map[string]any{"kind": "view", "pageKey": "observe/explore", "href": href}, 400)
	}
	// No secrets in labels or links.
	add(map[string]any{"kind": "page", "pageKey": "infrastructure/images", "label": "wmi_abcdefghijklmnop"}, 400)
	add(map[string]any{"kind": "view", "pageKey": "observe/explore", "href": "#observe/explore?q=wmi_abcdefghijklmnop"}, 400)
	add(map[string]any{"kind": "page", "pageKey": "infrastructure/images", "label": strings.Repeat("x", 81)}, 400)

	// Own data only: another person sees none of it and cannot change it.
	var other quickaccess.List
	f.decode(f.call(f.operator, "GET", "/api/me/quick-access", nil, 200), &other)
	if len(other.Items) != 0 {
		t.Fatalf("operator sees %+v", other.Items)
	}
	first := list.Items[0].ID
	f.call(f.operator, "PUT", "/api/me/quick-access/items/"+first, map[string]string{"label": "Mine"}, 404)
	f.call(f.operator, "POST", "/api/me/quick-access/items/"+first+"/move", map[string]int{"position": 1}, 404)
	f.call(f.operator, "DELETE", "/api/me/quick-access/items/"+first, nil, 404)
	// A full save by someone else only replaces their own list.
	f.call(f.operator, "PUT", "/api/me/quick-access", map[string]any{"items": []map[string]any{{"id": first, "kind": "page", "pageKey": "status/monitors"}}}, 200)
	f.decode(f.call(f.operator, "GET", "/api/me/quick-access", nil, 200), &other)
	if len(other.Items) != 1 || other.Items[0].ID == first || len(read().Items) != 4 {
		t.Fatalf("operator's save touched the viewer's list: %+v", other.Items)
	}

	// Rename, move and remove.
	f.call(f.viewer, "PUT", "/api/me/quick-access/items/"+first, map[string]string{"label": "  Fleet  "}, 200)
	f.call(f.viewer, "PUT", "/api/me/quick-access/items/"+first, map[string]string{"label": "bad\nlabel"}, 400)
	f.call(f.viewer, "POST", "/api/me/quick-access/items/"+first+"/move", map[string]int{"position": 9}, 200)
	list = read()
	if list.Items[0].PageKey != "infrastructure/containers" || list.Items[1].ID != first || list.Items[1].Label != "Fleet" || list.Items[1].Position != 1 {
		t.Fatalf("renamed and moved %+v", list.Items)
	}
	f.call(f.viewer, "DELETE", "/api/me/quick-access/items/"+list.Items[0].ID, nil, 200)
	f.call(f.viewer, "DELETE", "/api/me/quick-access/items/"+list.Items[0].ID, nil, 404)
	list = read()
	if len(list.Items) != 3 || list.Items[0].ID != first || list.Items[0].Position != 0 {
		t.Fatalf("removed %+v", list.Items)
	}

	// A full save reorders, keeps entries named by id and sets Recent.
	keep := list.Items[0]
	f.call(f.viewer, "PUT", "/api/me/quick-access", map[string]any{"items": []map[string]any{
		{"kind": "page", "pageKey": "observe/alert-rules"},
		{"id": keep.ID, "kind": "page", "pageKey": keep.PageKey, "label": keep.Label},
		{"kind": "page", "pageKey": "observe/explore"},
	}, "recent": 3}, 200)
	list = read()
	if len(list.Items) != 3 || list.Recent != 3 || list.Items[0].ID != keep.ID || !list.Items[0].CreatedAt.Equal(keep.CreatedAt) || list.Items[1].PageKey != "observe/alert-rules" || list.Items[2].Position != 1 {
		t.Fatalf("saved %+v", list)
	}
	f.call(f.viewer, "PUT", "/api/me/quick-access", map[string]any{"items": []map[string]any{{"kind": "page", "pageKey": "observe/explore"}, {"kind": "page", "pageKey": "observe/explore"}}}, 409)
	f.call(f.viewer, "PUT", "/api/me/quick-access", map[string]any{"items": []map[string]any{}, "recent": 21}, 400)

	// /api/me carries it, so the web needs no request of its own.
	var me struct{ QuickAccess *quickaccess.List }
	f.decode(f.call(f.viewer, "GET", "/api/me", nil, 200), &me)
	if me.QuickAccess == nil || len(me.QuickAccess.Items) != 3 {
		t.Fatalf("me %+v", me.QuickAccess)
	}

	// Sections: the viewer hides Observe themselves; their stars stay
	// shown. The administrator sets Observe to Always Hidden for everyone;
	// the entries are kept and marked hidden by the administrator.
	f.call(f.viewer, "PUT", "/api/me/sections", map[string]any{"hidden": []string{"observe"}}, 200)
	for _, it := range read().Items {
		if it.HiddenByAdmin {
			t.Fatalf("own hiding hid a favourite %+v", it)
		}
	}
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "instance", "modes": map[string]string{"observe": "hidden"}}, 200)
	hidden := map[string]bool{}
	for _, it := range read().Items {
		hidden[it.PageKey] = it.HiddenByAdmin
	}
	if len(hidden) != 3 || !hidden["observe/explore"] || !hidden["observe/alert-rules"] || hidden["infrastructure/servers"] {
		t.Fatalf("always hidden %v", hidden)
	}

	// The administrator's cap: the smallest allowed, 10.
	f.call(f.admin, "PUT", "/api/settings", map[string]any{"instanceName": "WeManageIt", "refreshSeconds": 15, "quickAccessLimit": 5}, 400)
	f.call(f.admin, "PUT", "/api/settings", map[string]any{"instanceName": "WeManageIt", "refreshSeconds": 15, "quickAccessLimit": 10}, 200)
	pages := []string{"status/monitors", "status/status-pages", "status/maintenance", "incidents/incidents", "incidents/on-call", "notifications/channels", "automation/flows", "automation/runbooks"}
	for _, p := range pages[:7] {
		add(map[string]any{"kind": "page", "pageKey": p}, 200)
	}
	var capped struct{ Error string }
	json.Unmarshal(f.call(f.viewer, "POST", "/api/me/quick-access/items", map[string]any{"kind": "page", "pageKey": pages[7]}, 409), &capped)
	if !strings.Contains(capped.Error, "at most 10") {
		t.Fatalf("cap error %q", capped.Error)
	}
	if l := read(); len(l.Items) != 10 || l.Limit != 10 {
		t.Fatalf("capped %d of %d", len(l.Items), l.Limit)
	}
}
