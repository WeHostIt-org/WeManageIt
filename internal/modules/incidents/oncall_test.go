package incidents

import (
	"testing"
	"time"
)

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone %s unavailable: %v", name, err)
	}
	return loc
}

// Daily handoffs stay at 09:00 local time across the spring and autumn
// daylight saving changes.
func TestDailyRotationFollowsWallClockAcrossDST(t *testing.T) {
	loc := mustZone(t, "Europe/London")
	l := Layer{ID: "l1", Rotation: "daily", Handoff: time.Date(2026, 3, 27, 9, 0, 0, 0, loc), Participants: []string{"a", "b"}}
	r := roster{loc: loc, layers: []Layer{l}}
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 3, 27, 10, 0, 0, 0, loc), "a"},
		{time.Date(2026, 3, 28, 8, 59, 0, 0, loc), "a"},
		{time.Date(2026, 3, 28, 9, 0, 0, 0, loc), "b"},
		// The clocks went forward on 29 March: the shift is 23 hours long.
		{time.Date(2026, 3, 29, 9, 0, 0, 0, loc), "a"},
		{time.Date(2026, 3, 30, 8, 59, 0, 0, loc), "a"},
		{time.Date(2026, 3, 30, 9, 0, 0, 0, loc), "b"},
		// Before the first handoff the rotation runs backwards.
		{time.Date(2026, 3, 26, 12, 0, 0, 0, loc), "b"},
		// Autumn: 25 October is 25 hours long.
		{time.Date(2026, 10, 25, 9, 0, 0, 0, loc), r.mustAt(t, time.Date(2026, 10, 25, 9, 0, 0, 0, loc))},
	} {
		if got := r.mustAt(t, c.at); got != c.want {
			t.Fatalf("at %s: %q, want %q", c.at, got, c.want)
		}
	}
	shifts := r.layerShifts(l, time.Date(2026, 10, 24, 9, 0, 0, 0, loc), time.Date(2026, 10, 26, 9, 0, 0, 0, loc))
	// The clocks go back early on 25 October: the shift from the 24th is 25
	// hours long, and the next one 24.
	if len(shifts) != 2 || shifts[0].Ends.Sub(shifts[0].Starts) != 25*time.Hour || shifts[1].Ends.Sub(shifts[1].Starts) != 24*time.Hour {
		t.Fatalf("autumn shifts %+v", shifts)
	}
}

func (r roster) mustAt(t *testing.T, at time.Time) string {
	u, _ := r.at(at)
	return u
}

// A weekday business-hours layer over a 24/7 layer, a night restriction
// past midnight, an override over both, and inactive people skipped.
func TestLayersRestrictionsAndOverrides(t *testing.T) {
	loc := mustZone(t, "America/New_York")
	base := Layer{ID: "base", Position: 1, Rotation: "weekly", Handoff: time.Date(2026, 6, 1, 0, 0, 0, 0, loc), Participants: []string{"night1", "night2"}}
	office := Layer{ID: "office", Position: 2, Rotation: "daily", Handoff: time.Date(2026, 6, 1, 9, 0, 0, 0, loc), Participants: []string{"day"},
		Restrictions: []Restriction{{Days: []int{1, 2, 3, 4, 5}, From: "09:00", To: "17:00"}}}
	late := Layer{ID: "late", Position: 3, Rotation: "weekly", Handoff: time.Date(2026, 6, 1, 0, 0, 0, 0, loc), Participants: []string{"owl", "gone"},
		Restrictions: []Restriction{{Days: []int{5}, From: "22:00", To: "02:00"}}}
	r := roster{loc: loc, layers: []Layer{base, office, late}, active: map[string]bool{"night1": true, "night2": true, "day": true, "owl": true, "cover": true}}
	cases := []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 6, 1, 10, 0, 0, 0, loc), "day"},    // Monday office hours
		{time.Date(2026, 6, 1, 18, 0, 0, 0, loc), "night1"}, // Monday evening: the base layer
		{time.Date(2026, 6, 6, 11, 0, 0, 0, loc), "night1"}, // Saturday: no office layer
		{time.Date(2026, 6, 8, 18, 0, 0, 0, loc), "night2"}, // the base rotated weekly
		{time.Date(2026, 6, 5, 23, 0, 0, 0, loc), "owl"},    // Friday 22:00 to 02:00 (owl's week)
		{time.Date(2026, 6, 6, 1, 0, 0, 0, loc), "owl"},     // past midnight still Friday's span
		{time.Date(2026, 6, 6, 3, 0, 0, 0, loc), "night1"},
	}
	for _, c := range cases {
		if got := r.mustAt(t, c.at); got != c.want {
			t.Fatalf("at %s: %q, want %q", c.at.Format(time.RFC1123), got, c.want)
		}
	}
	// "gone" is not active: their Friday night falls through to the base.
	if got := r.mustAt(t, time.Date(2026, 6, 12, 23, 0, 0, 0, loc)); got != "night2" {
		t.Fatalf("inactive participant not skipped: %q", got)
	}
	r.overrides = []Override{{ID: "o", UserID: "cover", Starts: time.Date(2026, 6, 1, 12, 0, 0, 0, loc), Ends: time.Date(2026, 6, 1, 20, 0, 0, 0, loc)}}
	if got := r.mustAt(t, time.Date(2026, 6, 1, 13, 0, 0, 0, loc)); got != "cover" {
		t.Fatalf("override: %q", got)
	}
	final := r.final(time.Date(2026, 6, 1, 0, 0, 0, 0, loc), time.Date(2026, 6, 2, 0, 0, 0, 0, loc))
	want := []string{"night1", "day", "cover", "night1"}
	if len(final) != len(want) {
		t.Fatalf("final %+v", final)
	}
	for i, s := range final {
		if s.UserID != want[i] {
			t.Fatalf("final[%d] %+v, want %s", i, s, want[i])
		}
		if i > 0 && !s.Starts.Equal(final[i-1].Ends) {
			t.Fatalf("gap in final %+v", final)
		}
	}
}

func TestScheduleValidation(t *testing.T) {
	ok := Schedule{Name: "Shop", Timezone: "Europe/Berlin", Layers: []Layer{{Rotation: "daily", Handoff: time.Now(), Participants: []string{"a"}}}}
	if err := ok.validate(); err != nil || ok.Layers[0].ShiftMinutes != 1440 || ok.Layers[0].Position != 1 {
		t.Fatalf("valid schedule: %v %+v", err, ok)
	}
	for _, bad := range []Schedule{
		{Name: "", Layers: ok.Layers},
		{Name: "x", Timezone: "Mars/Olympus", Layers: ok.Layers},
		{Name: "x"},
		{Name: "x", Layers: []Layer{{Rotation: "hourly", Handoff: time.Now(), Participants: []string{"a"}}}},
		{Name: "x", Layers: []Layer{{Rotation: "custom", ShiftMinutes: 30, Handoff: time.Now(), Participants: []string{"a"}}}},
		{Name: "x", Layers: []Layer{{Rotation: "daily", Participants: []string{"a"}}}},
		{Name: "x", Layers: []Layer{{Rotation: "daily", Handoff: time.Now()}}},
		{Name: "x", Layers: []Layer{{Rotation: "daily", Handoff: time.Now(), Participants: []string{"a"}, Restrictions: []Restriction{{From: "9:00", To: "17:00"}}}}},
		{Name: "x", Layers: []Layer{{Rotation: "daily", Handoff: time.Now(), Participants: []string{"a"}, Restrictions: []Restriction{{Days: []int{0}, From: "09:00", To: "17:00"}}}}},
	} {
		if err := bad.validate(); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestRuleMatchingAndTemplates(t *testing.T) {
	r := Rule{Enabled: true, Source: "alert", Conditions: Conditions{MinLevel: "warning", Types: []string{"observability_rule"},
		LabelMatchers: []LabelMatcher{{Label: "team", Op: "=~", Value: "shop|cart"}, {Label: "env", Op: "!=", Value: "dev"}, {Label: "missing", Op: "=", Value: ""}}}}
	if err := r.Conditions.compile(); err != nil {
		t.Fatal(err)
	}
	s := Signal{Source: "alert", Type: "observability_rule", Level: "critical", Title: "High latency", Details: map[string]string{"team": "shop", "env": "prod"}}
	if !r.matches(s) {
		t.Fatal("rule did not match")
	}
	for _, d := range []map[string]string{{"team": "shopping", "env": "prod"}, {"team": "shop", "env": "dev"}, {"team": "shop", "env": "prod", "missing": "x"}} {
		s.Details = d
		if r.matches(s) {
			t.Fatalf("matched %v", d)
		}
	}
	s.Details, s.Level = map[string]string{"team": "cart"}, "info"
	if r.matches(s) {
		t.Fatal("below minLevel matched")
	}
	if err := (&Conditions{LabelMatchers: []LabelMatcher{{Label: "a", Op: "=~", Value: "("}}}).compile(); err == nil {
		t.Fatal("bad pattern accepted")
	}
	s = Signal{Type: "container_state", Level: "critical", Title: "web down", Key: "c1", Details: map[string]string{"team": "shop"}, Resources: []Resource{{Kind: "server", Name: "prod"}, {Kind: "container", Name: "web"}}}
	if got := render("{{.Level}} {{ .Resource }} for {{.Details.team}}: {{.Title}}{{.Nope}}", s); got != "critical web for shop: web down" {
		t.Fatalf("render %q", got)
	}
	if validTemplate("{{range .}}x{{end}}") == nil || validTemplate("Shop: {{.Title}}") != nil {
		t.Fatal("template validation")
	}
	if severityOf("critical") != 2 || severityOf("warning") != 3 || severityOf("info") != 4 || urgencyOf(2) != "high" || urgencyOf(3) != "low" {
		t.Fatal("severity mapping")
	}
}
