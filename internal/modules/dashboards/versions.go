package dashboards

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// DashboardVersion is one saved version of a dashboard. The last 50 are
// kept.
type DashboardVersion struct {
	Version   int    `json:"version"`
	Message   string `json:"message"`
	CreatedBy string `json:"createdBy"`
	// CreatedByName is the user name of who saved it, when known.
	CreatedByName string    `json:"createdByName"`
	CreatedAt     time.Time `json:"createdAt"`
	// Data is the dashboard as saved: name, description, look, widgets,
	// layouts, columns, time, variables, annotations, links, tags… Only in
	// GET …/versions/{version}.
	Data json.RawMessage `json:"data,omitempty"`
}

func (m *Module) listVersions(w http.ResponseWriter, r *http.Request) {
	d, _, err := m.find(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT v.version,v.message,COALESCE(v.created_by::text,''),COALESCE(u.username,''),v.created_at
 FROM dashboard_versions v LEFT JOIN users u ON u.id=v.created_by WHERE v.dashboard_id=$1 ORDER BY v.version DESC`, d.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	defer rows.Close()
	out := []DashboardVersion{}
	for rows.Next() {
		var v DashboardVersion
		if err := rows.Scan(&v.Version, &v.Message, &v.CreatedBy, &v.CreatedByName, &v.CreatedAt); err != nil {
			platform.Error(w, 500, "Could not load the versions")
			return
		}
		out = append(out, v)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the versions")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) loadVersion(r *http.Request, id string) (DashboardVersion, error) {
	n, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || n < 1 {
		return DashboardVersion{}, fail(404, "Version not found")
	}
	var v DashboardVersion
	err = m.DB.QueryRow(r.Context(), `SELECT v.version,v.message,COALESCE(v.created_by::text,''),COALESCE(u.username,''),v.created_at,v.data
 FROM dashboard_versions v LEFT JOIN users u ON u.id=v.created_by WHERE v.dashboard_id=$1 AND v.version=$2`, id, n).
		Scan(&v.Version, &v.Message, &v.CreatedBy, &v.CreatedByName, &v.CreatedAt, &v.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, fail(404, "Version not found")
	}
	return v, err
}

func (m *Module) readVersion(w http.ResponseWriter, r *http.Request) {
	d, _, err := m.find(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	v, err := m.loadVersion(r, d.ID)
	if err != nil {
		answer(w, err, "Could not load the version")
		return
	}
	platform.JSON(w, 200, v)
}

// restoreVersion saves an earlier version as the newest one. The folder
// stays where it is.
func (m *Module) restoreVersion(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	d, level, err := m.find(r.Context(), u, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Dashboard not found")
		return
	}
	if level < levelEdit {
		platform.Error(w, 403, "You may view this dashboard but not change it")
		return
	}
	v, err := m.loadVersion(r, d.ID)
	if err != nil {
		answer(w, err, "Could not load the version")
		return
	}
	var s snapshot
	if err := json.Unmarshal(v.Data, &s); err != nil {
		platform.Error(w, 500, "This version cannot be read")
		return
	}
	in := Input{Name: s.Name, Description: s.Description, Look: s.Look, Widgets: s.Widgets, Layouts: s.Layouts, Locked: s.Locked,
		Compact: &s.Compact, Version: d.Version, Columns: s.Columns, Time: s.Time, Variables: s.Variables, Annotations: s.Annotations,
		Links: s.Links, Tags: s.Tags, KeepColours: &s.KeepColours, Message: "Restored version " + strconv.Itoa(v.Version)}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	d, err = m.save(r.Context(), u, d, level, in)
	if err != nil {
		answer(w, err, "Could not restore the version")
		return
	}
	platform.JSON(w, 200, d)
}
