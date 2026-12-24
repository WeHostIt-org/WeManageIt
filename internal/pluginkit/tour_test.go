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
		return Manifest{ID: "dev.example.panel", API: 21, Page: &Page{Title: "Panel", Tour: &Tour{Version: 1, Steps: []TourStep{
			{Target: "page-title", Title: "Your panel", Text: "Every game server.\nSee [Alerts](#Alerts), [Identity](#Identity%20%26%20access), [Explore](#observe/explore), [here](#plugin/dev.example.panel) and [Logs](#plugin/dev.example.panel/logs)."},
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
		"parameters":     {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](#Welcome?tour=core)" }, "links lead to"},
		"a download":     {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](#observe/snapshot/k?csv=1)" }, "links lead to"},
		"one resource":   {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](#server/e1/terminal)" }, "links lead to"},
		"another plugin": {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](#plugin/dev.example.panel2)" }, "links lead to"},
		"own, elsewhere": {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](#plugin/dev.example.panel/logs?detail=1)" }, "links lead to"},
		"reversed name":  {func(m *Manifest) { m.Name = "\u202ecisab" }, "name may not hold control"},
		"control title":  {func(m *Manifest) { m.Page.Tour.Steps[0].Title = "a\nb" }, "control or text direction"},
		"escape in text": {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "a\x1b[31m" }, "control or text direction"},
		"reversed title": {func(m *Manifest) { m.Page.Tour.Steps[0].Title = "\u202etxet" }, "control or text direction"},
		"reversed text":  {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "a \u2066b" }, "control or text direction"},
		"script link":    {func(m *Manifest) { m.Page.Tour.Steps[0].Text = "[x](javascript:x)" }, "links lead to"},
	} {
		m := good()
		c.change(&m)
		if p := problems(m); !strings.Contains(p, c.want) {
			t.Errorf("%s: %q, want %q", name, p, c.want)
		}
	}
}
