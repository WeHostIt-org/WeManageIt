package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/sections"
)

// TestHiddenSections saves a person's hidden sections and the
// administrator's master control, works out who sees what (the person's
// own lock beats their groups', which beat the instance's; groups that
// disagree show it), and keeps alerts from hidden sections out of the
// inbox and the Alerts list, except critical ones.
func TestHiddenSections(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Audit.DB
	viewer := f.ids["inc-viewer"]
	read := func() sections.Effective {
		var e sections.Effective
		json.Unmarshal(f.call(f.viewer, "GET", "/api/me/sections", nil, 200), &e)
		return e
	}

	// A person sets only their own choice.
	f.call(f.viewer, "PUT", "/api/me/sections", map[string]any{"hidden": []string{"Backups"}}, 400)
	f.call(f.viewer, "PUT", "/api/me/sections", map[string]any{"hidden": []string{"backup-recovery", "observe/traces"}, "sidebarCollapsed": true}, 200)
	if e := read(); len(e.Hidden) != 2 || !e.SidebarCollapsed || e.Visible("backup-recovery/backups") || !e.Visible("observe") {
		t.Fatalf("own %+v", e)
	}
	// Whether lists group their repeats is kept with them: a save that
	// leaves a list out, or all of them, changes nothing about it.
	f.call(f.viewer, "PUT", "/api/me/sections", map[string]any{"hidden": []string{}, "grouped": map[string]bool{"hosts": true}}, 400)
	own := map[string]any{"hidden": []string{"backup-recovery", "observe/traces"}, "sidebarCollapsed": true}
	for _, grouped := range []map[string]bool{{"alerts": false}, {"executions": true}, nil} {
		if delete(own, "grouped"); grouped != nil {
			own["grouped"] = grouped
		}
		f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	}
	if e := read(); len(e.Hidden) != 2 || len(e.Grouped) != 2 || e.Grouped["alerts"] || !e.Grouped["executions"] {
		t.Fatalf("grouped %+v", e)
	}
	// So is the size they dragged each pane to: saving one keeps the others,
	// and a save without panes keeps them all.
	for _, bad := range []map[string]float64{{"scripts/other": 20}, {"scripts/list": 0}, {"scripts/list": 100}} {
		f.call(f.viewer, "PUT", "/api/me/sections", map[string]any{"hidden": []string{}, "panes": bad}, 400)
	}
	for _, panes := range []map[string]float64{{"scripts/list": 18.5}, {"scripts/results": 40}, nil} {
		if delete(own, "panes"); panes != nil {
			own["panes"] = panes
		}
		f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	}
	if e := read(); len(e.Panes) != 2 || e.Panes["scripts/list"] != 18.5 || e.Panes["scripts/results"] != 40 || len(e.Grouped) != 2 {
		t.Fatalf("panes %+v", e)
	}
	// So are the switcher and its pins. A save without them keeps them, an
	// empty list of pins clears them, and the instance's choice is sent too.
	if e := read(); e.Switcher != "" || e.SwitcherDefault != "new" {
		t.Fatalf("switcher %+v", e)
	}
	for _, bad := range []map[string]any{{"hidden": []string{}, "switcher": "old"}, {"hidden": []string{}, "pinnedAreas": []string{"observe/traces"}}, {"hidden": []string{}, "pinnedAreas": []string{"Observe"}}} {
		f.call(f.viewer, "PUT", "/api/me/sections", bad, 400)
	}
	own["switcher"], own["pinnedAreas"] = "classic", []string{"observe", "status", "observe"}
	f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	delete(own, "switcher")
	delete(own, "pinnedAreas")
	f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	if e := read(); e.Switcher != "classic" || len(e.PinnedAreas) != 2 || e.PinnedAreas[0] != "observe" || len(e.Panes) != 2 {
		t.Fatalf("switcher kept %+v", e)
	}
	// So are the tabs of other workspaces' pages they turned on.
	own["added"] = []string{"infrastructure/issues"}
	f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	delete(own, "added")
	f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	if e := read(); len(e.Added) != 1 || e.Added[0] != "infrastructure/issues" {
		t.Fatalf("added %+v", e)
	}
	own["added"] = []string{}
	f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	delete(own, "added")
	if e := read(); len(e.Added) != 0 {
		t.Fatalf("added cleared %+v", e)
	}
	own["pinnedAreas"] = []string{}
	f.call(f.viewer, "PUT", "/api/me/sections", own, 200)
	delete(own, "pinnedAreas")
	if e := read(); len(e.PinnedAreas) != 0 || e.Switcher != "classic" {
		t.Fatalf("pins cleared %+v", e)
	}
	var general map[string]any
	json.Unmarshal(f.call(f.admin, "GET", "/api/settings", nil, 200), &general)
	general["switcher"] = "sideways"
	f.call(f.admin, "PUT", "/api/settings", general, 400)
	general["switcher"] = "classic"
	f.call(f.viewer, "PUT", "/api/settings", general, 403)
	f.call(f.admin, "PUT", "/api/settings", general, 200)
	var theirs sections.Effective
	json.Unmarshal(f.call(f.operator, "GET", "/api/me/sections", nil, 200), &theirs)
	if theirs.SwitcherDefault != "classic" || theirs.Switcher != "" || len(theirs.PinnedAreas) != 0 {
		t.Fatalf("instance switcher %+v", theirs)
	}
	// /api/me carries it, so the web app draws the right sidebar at once.
	var me struct{ Sections *sections.Effective }
	json.Unmarshal(f.call(f.viewer, "GET", "/api/me", nil, 200), &me)
	if me.Sections == nil || !me.Sections.SidebarCollapsed {
		t.Fatalf("me %+v", me)
	}
	var other sections.Effective
	json.Unmarshal(f.call(f.operator, "GET", "/api/me/sections", nil, 200), &other)
	if len(other.Hidden) != 0 || len(other.Grouped) != 0 || len(other.Panes) != 0 {
		t.Fatalf("operator %+v", other)
	}

	// Only administrators read or set the master control.
	set := map[string]any{"scope": "instance", "modes": map[string]string{"status": "hidden"}}
	f.call(f.viewer, "PUT", "/api/sections/policies", set, 403)
	f.call(f.operator, "PUT", "/api/sections/policies", set, 403)
	f.call(f.viewer, "GET", "/api/sections/policies", nil, 403)
	f.call(f.viewer, "GET", "/api/sections/people/"+viewer, nil, 403)
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "instance", "modes": map[string]string{"status": "maybe"}}, 400)
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "planet", "modes": map[string]string{"status": "hidden"}}, 400)
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "group", "scopeId": viewer, "modes": map[string]string{"status": "hidden"}}, 404)
	f.call(f.admin, "PUT", "/api/sections/policies", set, 200)

	var ops, finance struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Ops"}, 200), &ops)
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Finance"}, 200), &finance)
	for _, g := range []string{ops.ID, finance.ID} {
		f.call(f.admin, "PUT", "/api/iam/groups/"+g+"/members/"+viewer, nil, 200)
	}
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "group", "scopeId": ops.ID, "modes": map[string]string{"status": "shown", "websites": "hidden"}}, 200)
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "group", "scopeId": finance.ID, "modes": map[string]string{"status": "hidden"}}, 200)
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "user", "scopeId": viewer, "modes": map[string]string{"websites": "shown", "backup-recovery": "shown"}}, 200)

	e := read()
	if l := e.Locks["status"]; l.Mode != "shown" || l.Source != "group" || l.Name != "Ops" || !l.Conflict {
		t.Fatalf("groups disagree %+v", l)
	}
	if l := e.Locks["websites"]; l.Mode != "shown" || l.Source != "user" {
		t.Fatalf("user beats group %+v", l)
	}
	// Always Shown beats the person's own choice to hide Backup & Recovery.
	if !e.Visible("backup-recovery/backups") {
		t.Fatal("always shown")
	}
	// The operator is in no group: the instance's Always Hidden applies.
	json.Unmarshal(f.call(f.operator, "GET", "/api/me/sections", nil, 200), &other)
	if other.Visible("status") || !other.AlwaysHidden("status/monitors") {
		t.Fatalf("instance %+v", other)
	}
	var seen sections.Effective
	json.Unmarshal(f.call(f.admin, "GET", "/api/sections/people/"+f.ids["inc-operator"], nil, 200), &seen)
	if seen.Visible("status") {
		t.Fatalf("admin's view of the operator %+v", seen)
	}
	var list struct{ Policies []sections.Policy }
	json.Unmarshal(f.call(f.admin, "GET", "/api/sections/policies", nil, 200), &list)
	// Six set here, and Advertising and Business, which start hidden.
	if len(list.Policies) != 8 {
		t.Fatalf("policies %+v", list.Policies)
	}
	// Back to User's Choice: kept as choice, no longer listed.
	f.call(f.admin, "PUT", "/api/sections/policies", map[string]any{"scope": "user", "scopeId": viewer, "modes": map[string]string{"backup-recovery": "choice"}}, 200)
	if read().Visible("backup-recovery") {
		t.Fatal("choice gives it back to the person")
	}
	var audited int
	db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='settings.sections'`).Scan(&audited)
	if audited != 5 {
		t.Fatalf("audited %d", audited)
	}

	// Notifications: the viewer hid Backup & Recovery. A warning from it
	// stays out of their inbox and Alerts list; a critical one arrives. The
	// operator, who did not hide it, gets both.
	f.call(f.viewer, "PUT", "/api/notifications/settings", map[string]any{"minLevel": "info"}, 200)
	f.call(f.operator, "PUT", "/api/notifications/settings", map[string]any{"minLevel": "info"}, 200)
	for _, a := range []alerts.Event{
		{Key: "backup:policy:a", Type: alerts.BackupRun, Level: "warning", Title: "Backup partly failed: a"},
		{Key: "backup:policy:b", Type: alerts.BackupRun, Level: "critical", Title: "Backup failed: b"},
		{Key: "cert:x", Type: alerts.UptimeCertificate, Level: "warning", Title: "Certificate expiring: x"},
	} {
		if err := f.app.Alerts.Raise(f.ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	titles := func(c *http.Client, path string) map[string]bool {
		var in struct {
			Items []struct{ Title string }
		}
		var list []struct{ Title string }
		out := map[string]bool{}
		if path == "/api/notifications" {
			json.Unmarshal(f.call(c, "GET", path, nil, 200), &in)
			list = in.Items
		} else {
			json.Unmarshal(f.call(c, "GET", path, nil, 200), &list)
		}
		for _, i := range list {
			out[i.Title] = true
		}
		return out
	}
	got := titles(f.viewer, "/api/notifications")
	if got["Backup partly failed: a"] || !got["Backup failed: b"] || !got["Certificate expiring: x"] {
		t.Fatalf("viewer inbox %v", got)
	}
	got = titles(f.operator, "/api/notifications")
	if !got["Backup partly failed: a"] || !got["Backup failed: b"] || got["Certificate expiring: x"] {
		// The operator's instance hides Status: its warning stays away.
		t.Fatalf("operator inbox %v", got)
	}
	got = titles(f.viewer, "/api/alerts")
	if got["Backup partly failed: a"] || !got["Backup failed: b"] {
		t.Fatalf("viewer alerts %v", got)
	}
	if got = titles(f.viewer, "/api/alerts?include=hidden"); !got["Backup partly failed: a"] {
		t.Fatalf("viewer alerts with hidden %v", got)
	}

	// Needs Attention and the summary counts follow the same rule.
	attention := func(c *http.Client) map[string]bool {
		var a struct{ Items []struct{ Title string } }
		json.Unmarshal(f.call(c, "GET", "/api/attention", nil, 200), &a)
		out := map[string]bool{}
		for _, i := range a.Items {
			out[i.Title] = true
		}
		return out
	}
	if got = attention(f.viewer); got["Backup partly failed: a"] || !got["Backup failed: b"] || !got["Certificate expiring: x"] {
		t.Fatalf("viewer attention %v", got)
	}
	if got = attention(f.operator); !got["Backup partly failed: a"] || got["Certificate expiring: x"] {
		t.Fatalf("operator attention %v", got)
	}
	summary := func(c *http.Client) (open, critical int) {
		var s struct{ Alerts struct{ Open, Critical int } }
		json.Unmarshal(f.call(c, "GET", "/api/summary", nil, 200), &s)
		return s.Alerts.Open, s.Alerts.Critical
	}
	// Three open alerts, one critical: each person misses the one warning
	// from a section hidden for them (the instance hides Status from the
	// administrator too).
	for who, c := range map[string]*http.Client{"viewer": f.viewer, "operator": f.operator, "admin": f.admin} {
		if open, critical := summary(c); open != 2 || critical != 1 {
			t.Fatalf("%s summary %d open, %d critical", who, open, critical)
		}
	}

	// Search: the types of a hidden section are not offered, nor searched.
	searchTypes := func(c *http.Client) map[string]bool {
		var r struct {
			Types []struct{ Name, Section string }
		}
		json.Unmarshal(f.call(c, "GET", "/api/search/types", nil, 200), &r)
		out := map[string]bool{}
		for _, ty := range r.Types {
			out[ty.Name] = true
			if ty.Section == "" {
				t.Errorf("search type %s has no section", ty.Name)
			}
		}
		return out
	}
	if got = searchTypes(f.viewer); got["backup-policy"] || !got["server"] {
		t.Fatalf("viewer search types %v", got)
	}
	if got = searchTypes(f.admin); !got["backup-policy"] {
		t.Fatalf("admin search types %v", got)
	}
}
