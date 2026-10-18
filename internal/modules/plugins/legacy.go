package plugins

import (
	"net/http"
	"sort"

	"wemanageit/internal/platform"
)

// LegacyState says what an earlier WeManageIt kept of an integration that
// became an official plugin, so the pages it used to live on can say that
// its data waits for the plugin, or was carried over.
type LegacyState struct {
	Plugin string `json:"plugin"`
	// Rows is how many rows the integration's former tables hold.
	Rows int64 `json:"rows"`
	// Installed is whether the plugin is installed; Connections counts the
	// connections it has, carried over or new.
	Installed   bool `json:"installed"`
	Connections int  `json:"connections"`
}

func (m *Module) registerLegacy(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/legacy", m.legacyState)
}

// legacyState lists the former built-in integrations whose tables still
// hold rows.
func (m *Module) legacyState(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ids := make([]string, 0, len(m.Host.Legacy))
	for id := range m.Host.Legacy {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := []LegacyState{}
	for _, id := range ids {
		tables, err := m.legacyTables(r.Context(), m.Host.Legacy[id])
		if err != nil {
			platform.Error(w, 500, "Could not read what earlier versions kept")
			return
		}
		s := LegacyState{Plugin: id}
		for _, t := range tables {
			if !tableName.MatchString(t) {
				continue
			}
			var n int64
			if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM `+t).Scan(&n); err != nil {
				platform.Error(w, 500, "Could not read what earlier versions kept")
				return
			}
			s.Rows += n
		}
		if s.Rows == 0 {
			continue
		}
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM plugins WHERE id=$1), (SELECT count(*) FROM plugin_connections WHERE plugin=$1)`, id).
			Scan(&s.Installed, &s.Connections)
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}
