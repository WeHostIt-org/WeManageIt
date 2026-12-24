package pluginkit

import (
	"slices"
	"strings"
	"testing"
)

// TestEventChangeManifest: an event type may be a change from API 18 on,
// in one of the timeline's areas.
func TestEventChangeManifest(t *testing.T) {
	for name, c := range map[string]struct {
		api  int
		area string
		want string
	}{
		"valid":        {18, "deployments", ""},
		"older api":    {17, "deployments", "needs api 18"},
		"unknown area": {18, "everything", "change.area is one of"},
		"no area":      {18, "", "change.area is one of"},
	} {
		m := Manifest{API: c.api, Events: []Event{{ID: "released", Label: "Released", Change: &EventChange{Area: c.area}}, {ID: "plain", Label: "Plain"}}}
		var bad []string
		m.api18Problems(func(f string, a ...any) { bad = append(bad, f) })
		if c.want == "" && len(bad) != 0 || c.want != "" && !slices.ContainsFunc(bad, func(s string) bool { return strings.Contains(s, c.want) }) {
			t.Errorf("%s: %v, want %q", name, bad, c.want)
		}
	}
}
