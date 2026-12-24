package pluginkit

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"wemanageit/internal/plaintext"
)

// Plugin API 21 adds page.tour: a short tour of the plugin's own page
// (docs/ONBOARDING.md, "Tours From Plugins"). It is words and the names of
// two places on the page, nothing else: no markup, no link outside the app
// and no code, so it needs no consent. The browser draws its text with the
// same parser as Core's tours, which knows bold, code and links to pages,
// under the plugin's name as Core has it.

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

var (
	tourLink = regexp.MustCompile(`\]\(([^)]*)\)`)
	// tourPage is the bare link of a page of Core's: no parameters and no
	// one thing on the page, so following it only opens the page. Which
	// pages there are is the web app's to know: it draws a link to any
	// other as plain words (tours.ts, pluginLink).
	tourPage = regexp.MustCompile(`^#(observe/)?[A-Za-z]([A-Za-z0-9&-]|%20|%26)*$`)
)

// ownTourLink says whether a link leads to the plugin's own page or one of
// its tabs.
func (m *Manifest) ownTourLink(link string) bool {
	rest, ok := strings.CutPrefix(link, "#plugin/"+m.ID)
	if !ok || rest == "" {
		return ok
	}
	tab, ok := strings.CutPrefix(rest, "/")
	return ok && tabPattern.MatchString(tab)
}

// tourProblems checks page.tour.
func (m *Manifest) tourProblems(bad func(string, ...any)) {
	if m.Page == nil || m.Page.Tour == nil {
		return
	}
	if m.API < 21 {
		bad("page.tour needs api 21")
	}
	t := m.Page.Tour
	// Every card says which plugin it is from.
	if plaintext.Control(m.Name, false) {
		bad("name may not hold control or text direction characters")
	}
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
		if plaintext.Control(s.Title, false) || plaintext.Control(s.Text, true) {
			bad("page.tour step %d: title and text may not hold control or text direction characters", i+1)
		}
		if strings.TrimSpace(s.Text) == "" || utf8.RuneCountInString(s.Text) > 400 {
			bad("page.tour step %d: text is 1-400 characters", i+1)
		}
		for _, l := range tourLink.FindAllStringSubmatch(s.Text, -1) {
			if !tourPage.MatchString(l[1]) && !m.ownTourLink(l[1]) {
				bad("page.tour step %d: links lead to a page of the app, such as #Alerts, or to this plugin's own, #plugin/%s", i+1, m.ID)
			}
		}
	}
}
