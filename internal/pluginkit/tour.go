package pluginkit

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Plugin API 21 adds page.tour: a short tour of the plugin's own page
// (docs/ONBOARDING.md, "Tours From Plugins"). It is words and the names of
// two places on the page, nothing else: no markup, no link outside the app
// and no code, so it needs no consent. The browser draws its text with the
// same parser as Core's tours, which knows bold, code and links to pages.

// Tour is a tour of the plugin's page (API 21).
type Tour struct {
	// Version is raised to offer the tour again.
	Version int        `json:"version"`
	Steps   []TourStep `json:"steps"`
}

// TourStep is one card of a tour.
type TourStep struct {
	// Target is page-title, page-tabs or empty for a card in the middle.
	Target string `json:"target,omitempty"`
	Title  string `json:"title"`
	Text   string `json:"text"`
}

const maxTourSteps = 12

var tourLink = regexp.MustCompile(`\]\(([^)]*)\)`)

// tourProblems checks page.tour.
func (m *Manifest) tourProblems(bad func(string, ...any)) {
	if m.Page == nil || m.Page.Tour == nil {
		return
	}
	if m.API < 21 {
		bad("page.tour needs api 21")
	}
	t := m.Page.Tour
	if t.Version < 1 || t.Version > 100000 {
		bad("page.tour: version starts at 1")
	}
	if len(t.Steps) == 0 || len(t.Steps) > maxTourSteps {
		bad("page.tour: declare 1-%d steps", maxTourSteps)
	}
	for i, s := range t.Steps {
		if s.Target != "" && s.Target != "page-title" && s.Target != "page-tabs" {
			bad("page.tour step %d: target is page-title or page-tabs", i+1)
		}
		if strings.TrimSpace(s.Title) == "" || utf8.RuneCountInString(s.Title) > 80 {
			bad("page.tour step %d: title is 1-80 characters", i+1)
		}
		if strings.TrimSpace(s.Text) == "" || utf8.RuneCountInString(s.Text) > 400 {
			bad("page.tour step %d: text is 1-400 characters", i+1)
		}
		for _, l := range tourLink.FindAllStringSubmatch(s.Text, -1) {
			if !strings.HasPrefix(l[1], "#") {
				bad("page.tour step %d: links lead to pages of the app, such as #Alerts", i+1)
			}
		}
	}
}
