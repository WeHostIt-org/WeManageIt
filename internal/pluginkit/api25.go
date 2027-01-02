package pluginkit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"wemanageit/internal/plaintext"
)

// Plugin API 25 adds two things for a plugin of a whole product rather than
// of one service. Its page may be a workspace area of its own (area "own",
// ownArea), whose sidebar lists the page's tabs. And a section may show a
// page of the connected service itself, in a closed frame (frame).

// AreaOwn is the area of a plugin whose page is a workspace area of its own.
// It is not one of Areas: only a plugin that declares ownArea has it.
const AreaOwn = "own"

// OwnArea is what the workspace switcher says about a plugin's own area.
type OwnArea struct {
	Title string `json:"title"`
	// Line says in a few words what is there.
	Line string `json:"line"`
}

// reservedTitles are the names of WeManageIt's own areas and places, which a
// plugin's area may not go by.
var reservedTitles = []string{
	"Dashboard", "Overview", "Infrastructure", "Automation", "Backup & Recovery", "Security & Access", "Integrations", "Websites", "Web Views", "File Sharing",
	"Status", "Incidents", "Notifications", "Observe", "Remote Access", "Docs", "Artificial Intelligence", "Infrastructure as Code", "Work", "Advertising", "Business",
	"Settings", "Marketplace", "Wiki", "Account", "WeManageIt",
}

// plainTitle is a title without case, spaces and signs, to compare; "&" is
// "and".
func plainTitle(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, strings.ReplaceAll(s, "&", "and"))
}

// HasArea says whether id is a place this plugin's page may appear in.
func (m *Manifest) HasArea(id string) bool {
	return ValidArea(id) || id == AreaOwn && m.OwnArea != nil
}

// eachSection calls do for every section of the page, with whether it has
// the page's width: a tab's, or a detail's that opens as a page.
func (m *Manifest) eachSection(do func(v View, wide bool)) {
	if m.Page == nil {
		return
	}
	var walk func(list []View, wide bool)
	walk = func(list []View, wide bool) {
		for _, v := range list {
			do(v, wide)
			if v.Detail != nil {
				walk(v.Detail.Sections, v.Detail.Page)
			}
		}
	}
	for _, t := range m.Page.Tabs {
		walk(t.Sections, true)
	}
}

// api25Problems checks the plugin's own area, its tabs' icons and frames.
func (m *Manifest) api25Problems(conn map[string]Field, bad func(string, ...any)) {
	uses := m.OwnArea != nil || m.Area == AreaOwn
	if uses {
		if m.OwnArea == nil || m.Area != AreaOwn || m.Page == nil {
			bad("area %q and ownArea go together, on a plugin with a page", AreaOwn)
		}
		if a := m.OwnArea; a != nil {
			for name, v := range map[string]struct {
				text string
				max  int
			}{"title": {a.Title, 24}, "line": {a.Line, 60}} {
				if strings.TrimSpace(v.text) == "" || utf8.RuneCountInString(v.text) > v.max || plaintext.Control(v.text, false) {
					bad("ownArea %s is 1-%d characters", name, v.max)
				}
			}
			for _, t := range reservedTitles {
				if plainTitle(a.Title) == plainTitle(t) {
					bad("ownArea title: %s is WeManageIt's own", t)
				}
			}
		}
	}
	if m.Page != nil {
		for _, t := range m.Page.Tabs {
			if t.Icon == "" {
				continue
			}
			uses = true
			if !lucidePattern.MatchString(t.Icon) {
				bad("tab %q: icon is lucide:<name>", t.ID)
			}
		}
	}
	m.eachSection(func(v View, wide bool) {
		if v.Type != "frame" {
			if v.Address != "" {
				uses = true
				bad("section %q: address is for frames", v.Title)
			}
			return
		}
		uses = true
		if f, ok := conn[v.Address]; !ok || f.Type != "url" {
			bad("frame %q: address names a url field of the connection", v.Title)
		} else if f.Default != nil && f.Default != "" {
			bad("frame %q: its address has no default, so an administrator enters it", v.Title)
		}
		if strings.TrimSpace(v.Title) == "" {
			bad("a frame needs a title, which screen readers read")
		}
		if !wide {
			bad("frame %q: only a tab or a detail with page is wide enough", v.Title)
		}
	})
	if uses && m.API < 25 {
		bad("area own, ownArea, a tab's icon and frame sections need api 25")
	}
}

// Frames are the connection's address fields whose pages this plugin shows.
func (m *Manifest) Frames() []string {
	out := []string{}
	m.eachSection(func(v View, _ bool) {
		if v.Type == "frame" && !contains(out, v.Address) {
			out = append(out, v.Address)
		}
	})
	return out
}

// grants25 names what API 25 asks consent for: showing pages of the service
// itself, which runs that service's own code beside WeManageIt's, in a frame.
func (m *Manifest) grants25() []string {
	out := m.Frames()
	for i := range out {
		out[i] = "frame:" + out[i]
	}
	return out
}
