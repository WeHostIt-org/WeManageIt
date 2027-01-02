package plugins

import (
	"net/http"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Where an installed plugin's page appears. Every plugin is listed under
// Integrations; its manifest may suggest another workspace area (API 9),
// whose sidebar then lists it in a Plugins group, or an area of its own (API
// 25), and an administrator may
// choose another area or Integrations only. plugins.area keeps that choice:
// "" follows the manifest, so an update that changes the suggestion is
// followed until someone chooses.
const areaSchema = `ALTER TABLE plugins ADD COLUMN IF NOT EXISTS area text NOT NULL DEFAULT '';`

// AreaInput chooses where a plugin's page appears: an area id
// (pluginkit.Areas), "integrations" for Integrations only.
type AreaInput struct {
	Area string `json:"area"`
}

// placeArea fills an installed plugin's area from its manifest and the
// administrator's choice. A choice this Core no longer knows falls back to
// the suggestion.
func placeArea(p *Installed, chosen string) {
	p.SuggestedArea = p.Manifest.SuggestedArea()
	if !p.Manifest.HasArea(p.SuggestedArea) {
		p.SuggestedArea = pluginkit.AreaIntegrations
	}
	p.Area, p.AreaChosen = p.SuggestedArea, ""
	if pluginkit.ValidArea(chosen) {
		p.Area, p.AreaChosen = chosen, chosen
	}
}

func (m *Module) registerAreas(mux *http.ServeMux) {
	mux.HandleFunc("PUT /api/plugins/{id}/area", m.saveArea)
}

// saveArea chooses where a plugin's page appears. Like the plugin's
// connection, it is an administrator's setting; it is audited as
// plugin.area with the area before and after.
func (m *Module) saveArea(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in AreaInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Area = strings.TrimSpace(in.Area)
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if p.Manifest.Page == nil {
		platform.Error(w, 400, p.Manifest.Name+" has no page to place")
		return
	}
	if !p.Manifest.HasArea(in.Area) {
		platform.Error(w, 400, "area must be one of "+strings.Join(pluginkit.Areas, ", ")+", or own for a plugin with an area of its own")
		return
	}
	// The plugin's own suggestion is kept as "follow the manifest".
	chosen := in.Area
	if chosen == p.SuggestedArea {
		chosen = ""
	}
	if _, err = m.DB.Exec(r.Context(), `UPDATE plugins SET area=$2 WHERE id=$1`, p.ID, chosen); err != nil {
		platform.Error(w, 500, "Could not save where the plugin appears")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "plugin.area", p.ID, "success", map[string]string{"area": p.Area}, map[string]string{"area": in.Area})
	placeArea(&p, chosen)
	m.withReads(r.Context(), &p)
	platform.JSON(w, 200, p)
}
