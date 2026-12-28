package sections_test

import (
	"strings"
	"testing"

	"wemanageit/internal/modules/alerts"
	. "wemanageit/internal/sections"
)

func TestResolvePrecedence(t *testing.T) {
	locks := Resolve([]Policy{
		{Scope: "instance", Section: "observe", Mode: Hidden},
		{Scope: "instance", Section: "status", Mode: Hidden},
		{Scope: "group", ScopeName: "Ops", Section: "status", Mode: Shown},
		{Scope: "group", ScopeName: "Finance", Section: "status", Mode: Hidden},
		{Scope: "group", ScopeName: "Finance", Section: "websites", Mode: Hidden},
		{Scope: "user", Section: "websites", Mode: Shown},
		{Scope: "group", ScopeName: "Ops", Section: "incidents", Mode: Choice},
		{Scope: "instance", Section: "incidents", Mode: Hidden},
		{Scope: "user", Section: "automation/runbooks", Mode: Shown},
		{Scope: "instance", Section: "observe/explore", Mode: Shown},
	})
	want := map[string]Lock{
		// The instance decides when nobody else does.
		"observe": {Mode: Hidden, Source: "instance"},
		// Groups beat the instance; when they disagree, shown wins.
		"status": {Mode: Shown, Source: "group", Name: "Ops", Conflict: true},
		// The person's own setting beats their groups'.
		"websites": {Mode: Shown, Source: "user"},
		// User's Choice at a level passes the decision on.
		"incidents": {Mode: Hidden, Source: "instance"},
		// A page Always Shown keeps its workspace.
		"automation/runbooks": {Mode: Shown, Source: "user"},
		"automation":          {Mode: Shown, Source: "page", Name: "automation/runbooks"},
		// A workspace Always Hidden hides its pages.
		"observe/explore": {Mode: Hidden, Source: "workspace", Name: "observe"},
	}
	if len(locks) != len(want) {
		t.Fatalf("locks %+v", locks)
	}
	for k, w := range want {
		if locks[k] != w {
			t.Errorf("%s: got %+v, want %+v", k, locks[k], w)
		}
	}
}

// The header choice and the pinned workspaces are checked and copied;
// leaving them out says so, and an empty list clears the pins.
func TestSwitcherAndPins(t *testing.T) {
	p, err := Prefs{Switcher: "classic", PinnedAreas: []string{"observe", "docs", "observe"}}.Normalize()
	if err != nil || p.Switcher != "classic" || strings.Join(p.PinnedAreas, " ") != "observe docs" {
		t.Fatalf("%+v %v", p, err)
	}
	if p, err = (Prefs{}).Normalize(); err != nil || p.Switcher != "" || p.PinnedAreas != nil {
		t.Fatalf("left out: %+v %v", p, err)
	}
	if p, err = (Prefs{PinnedAreas: []string{}}).Normalize(); err != nil || p.PinnedAreas == nil || len(p.PinnedAreas) != 0 {
		t.Fatalf("cleared: %+v %v", p, err)
	}
	if p, err = (Prefs{Switcher: "menu"}).Normalize(); err != nil || p.Switcher != "menu" {
		t.Fatalf("the menu in the new header: %+v %v", p, err)
	}
	for _, bad := range []Prefs{{Switcher: "old"}, {PinnedAreas: []string{"<b>"}}, {PinnedAreas: []string{""}}, {PinnedAreas: []string{"observe/traces"}}} {
		if p, err := bad.Normalize(); err == nil {
			t.Errorf("accepted %+v as %+v", bad, p)
		}
	}
	many := []string{}
	for i := range 51 {
		many = append(many, "area-"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if _, err := (Prefs{PinnedAreas: many}).Normalize(); err == nil {
		t.Error("accepted 51 pins")
	}
}

func TestVisible(t *testing.T) {
	e := Effective{
		Prefs: Prefs{Hidden: []string{"websites", "observe/traces", "status", "automation"}},
		Locks: Resolve([]Policy{
			{Scope: "instance", Section: "status", Mode: Shown},
			{Scope: "instance", Section: "backup-recovery", Mode: Hidden},
			{Scope: "instance", Section: "automation/runbooks", Mode: Shown},
		}),
	}
	cases := map[string]bool{
		"":                        true,
		"overview":                true,
		"websites":                false,
		"websites/sites":          false, // its workspace is hidden
		"observe":                 true,
		"observe/traces":          false,
		"observe/explore":         true,
		"status":                  true, // Always Shown beats the person's choice
		"backup-recovery":         false,
		"backup-recovery/backups": false,
		"automation/runbooks":     true, // Always Shown keeps its workspace
		"automation/flows":        true,
	}
	for k, want := range cases {
		if got := e.Visible(k); got != want {
			t.Errorf("Visible(%q) = %v, want %v", k, got, want)
		}
	}
	if !e.AlwaysHidden("backup-recovery/backups") || e.AlwaysHidden("websites") {
		t.Fatal("AlwaysHidden")
	}
}

func TestSilenced(t *testing.T) {
	e := Effective{Prefs: Prefs{Hidden: []string{"backup-recovery", "observe/alert-rules"}}, Locks: map[string]Lock{}}
	cases := []struct {
		eventType, level string
		silenced         bool
	}{
		{"alert.backup_run", "warning", true},
		{"backup.failed", "critical", false}, // critical always arrives
		{"backup.partial", "warning", true},
		{"alert.observability_rule", "info", true},
		{"alert.observability_datasource", "warning", false}, // another page of Observe
		{"alert.identity", "info", false},                    // account security has no section
		{"alert.instance_health", "warning", false},
		{"source.custom", "info", false},
		{"alert.container_state", "warning", false},
	}
	for _, c := range cases {
		if got := e.Silenced(c.eventType, c.level); got != c.silenced {
			t.Errorf("Silenced(%s, %s) = %v", c.eventType, c.level, got)
		}
	}
}

// TestEventSectionsNamed keeps every mapped section a valid name, and
// every alert type either mapped or deliberately left without a section.
func TestEventSectionsNamed(t *testing.T) {
	for k, s := range EventSections() {
		if !ValidKey(s) {
			t.Errorf("%s maps to %q", k, s)
		}
	}
	none := map[string]bool{alerts.Identity: true, alerts.InstanceHealth: true, alerts.SecretBackend: true}
	for _, a := range alerts.Types {
		if (ForEvent("alert."+a) == "") != none[a] {
			t.Errorf("alert type %s: section %q", a, ForEvent("alert."+a))
		}
	}
	if ForEvent("alert.plugin:pangolin:down") != "integrations" {
		t.Fatal("plugin alerts")
	}
}

func TestPrefsNormalize(t *testing.T) {
	p, err := Prefs{Hidden: []string{"observe", " observe ", "status/monitors"}, SidebarCollapsed: true}.Normalize()
	if err != nil || strings.Join(p.Hidden, ",") != "observe,status/monitors" || !p.SidebarCollapsed {
		t.Fatalf("%+v %v", p, err)
	}
	for _, bad := range []string{"Observe", "a/b/c", "", "x y"} {
		if _, err := (Prefs{Hidden: []string{bad}}).Normalize(); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// TestPrefsPanes keeps a pane's size only for the panes the web app has,
// from 1 to 99 percent.
func TestPrefsPanes(t *testing.T) {
	p, err := Prefs{Panes: map[string]float64{"scripts/list": 18.5}}.Normalize()
	if err != nil || p.Panes["scripts/list"] != 18.5 {
		t.Fatalf("panes %+v %v", p, err)
	}
	for _, bad := range []map[string]float64{{"scripts/other": 20}, {"scripts/list": 0}, {"scripts/list": 100}} {
		if _, err := (Prefs{Panes: bad}).Normalize(); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
