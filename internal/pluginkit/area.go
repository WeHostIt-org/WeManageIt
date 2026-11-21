package pluginkit

import "strings"

// Areas are the ids of the web's workspace areas (workspaceAreas and
// areaIds in web/src/lib/workspaces.ts), the places a plugin's page may
// appear in its sidebar's Plugins group. Every installed plugin is also
// listed under Integrations. The API contract carries the list as the enum
// of PluginAreaInput.area, and the web's unit test checks the two agree.
var Areas = []string{
	"dashboard", "overview", "infrastructure", "automation", "backup-recovery", "security-access", AreaIntegrations,
	"websites", "web-views", "file-sharing", "status", "incidents", "notifications", "observe",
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

// areaProblems checks the suggested area: one of Areas, and API 9, since
// earlier Cores refuse a manifest with a field they do not know.
func (m *Manifest) areaProblems(bad func(string, ...any)) {
	if m.Area == "" {
		return
	}
	if m.API < 9 {
		bad("area needs api 9")
	}
	if !ValidArea(m.Area) {
		bad("area must be one of %s", strings.Join(Areas, ", "))
	}
	if m.Page == nil {
		bad("area places the plugin's page: declare a page")
	}
}
