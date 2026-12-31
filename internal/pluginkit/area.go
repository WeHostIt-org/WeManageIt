package pluginkit

import (
	"errors"
	"regexp"
	"strings"
)

// Areas are the ids of the web's workspace areas (workspaceAreas and
// areaIds in web/src/lib/workspaces.ts), the places a plugin's page may
// appear in its sidebar's Plugins group. Every installed plugin is also
// listed under Integrations. The API contract carries the list as the enum
// of PluginAreaInput.area, and the web's unit test checks the two agree.
var Areas = []string{
	"dashboard", "overview", "infrastructure", "automation", "backup-recovery", "security-access", AreaIntegrations,
	"websites", "web-views", "file-sharing", "status", "incidents", "notifications", "observe", "remote-access", "docs", "ai", "iac", "work", "advertising", "business",
}

// AreaIntegrations is Integrations, where every plugin is listed: a plugin
// placed there appears in no other area.
const AreaIntegrations = "integrations"

// ValidArea says whether id names a workspace area.
func ValidArea(id string) bool { return contains(Areas, id) }

// SuggestedArea is the area the manifest suggests, Integrations when it
// names none.
func (m *Manifest) SuggestedArea() string {
	if m.Area == "" {
		return AreaIntegrations
	}
	return m.Area
}

// areaPattern is what an area id looks like, known or not.
var areaPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// areaProblems checks the suggested area: API 9, since earlier Cores
// refuse a manifest with a field they do not know. An area this Core does
// not know (a newer Core's) is accepted and means Integrations only, as a
// category it does not know means other.
func (m *Manifest) areaProblems(bad func(string, ...any)) {
	if m.Area == "" {
		return
	}
	if m.API < 9 {
		bad("area needs api 9")
	}
	if !areaPattern.MatchString(m.Area) {
		bad("area must be an area id such as %s", strings.Join(Areas, ", "))
	}
	if m.Page == nil {
		bad("area places the plugin's page: declare a page")
	}
}

// CleanAreas checks a list of workspaces something belongs to and answers
// it without repeats, in the workspaces' order.
func CleanAreas(ids []string) ([]string, error) {
	out := []string{}
	for _, id := range ids {
		if !ValidArea(id) {
			return nil, errors.New("workspaces are named by their IDs, such as infrastructure")
		}
	}
	for _, id := range Areas {
		if contains(ids, id) {
			out = append(out, id)
		}
	}
	return out, nil
}
