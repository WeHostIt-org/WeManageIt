package pluginkit

import (
	"fmt"
	"strings"
	"testing"
)

// TestTourManifest: a plugin's page may carry a tour from API 21, made of
// a few steps of words that point only at the page's title or tabs.
func TestTourManifest(t *testing.T) {
	good := func() Manifest {
		return Manifest{API: 21, Page: &Page{Title: "Panel", Tour: &Tour{Version: 1, Steps: []TourStep{
			{Target: "page-title", Title: "Your panel", Text: "Every game server. See [Alerts](#Alerts)."},
			{Title: "Done", Text: "That is all."},
		}}}}
	}
	problems := func(m Manifest) string {
		var out []string
		m.tourProblems(func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) })
		return strings.Join(out, "\n")
	}
	if p := problems(good()); p != "" {
		t.Fatalf("a valid tour: %s", p)
	}
	for name, c := range map[string]struct {
		change func(*Manifest)
		want   string
	}{
		"older api":      {func(m *Manifest) { m.API = 20 }, "needs api 21"},
		"no version":     {func(m *Manifest) { m.Page.Tour.Version = 0 }, "version starts at 1"},
		"no steps":       {func(m *Manifest) { m.Page.Tour.Steps = nil }, "1-12 steps"},
		"too many":       {func(m *Manifest) { m.Page.Tour.Steps = make([]TourStep, 13) }, "1-12 steps"},
		"another target": {func(m *Manifest) { m.Page.Tour.Steps[0].Target = "account" }, "target is"},
		"no title":       {func(m *Manifest) { m.Page.Tour.Steps[0].Title = " " }, "title is"},
		"long text":      {func(m *Manifest) { m.Page.Tour.Steps[0].Text = strings.Repeat("a", 401) }, "text is"},
		"outside link":   {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](https://example.com)" }, "links lead to"},
		"script link":    {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](javascript:x)" }, "links lead to"},
	} {
		m := good()
		c.change(&m)
		if p := problems(m); !strings.Contains(p, c.want) {
			t.Errorf("%s: %q, want %q", name, p, c.want)
		}
	}
}
