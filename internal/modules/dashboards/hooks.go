package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/grafana"
)

// Read returns a dashboard's JSON and name as a user would see it (for
// scheduled reports, which run with their creator's access).
func (m *Module) Read(ctx context.Context, dashboardID, userID string) (json.RawMessage, string, error) {
	u := platform.User{ID: userID}
	_ = m.DB.QueryRow(ctx, `SELECT username, role FROM users WHERE id::text=$1`, userID).Scan(&u.Username, &u.Role)
	d, _, err := m.find(ctx, u, dashboardID)
	if err != nil {
		return nil, "", err
	}
	b, err := json.Marshal(d)
	return b, d.Name, err
}

// FolderByTitle finds the top-level folder with this title, making it
// when there is none, for Grafana instance migrations that keep the source
// instance's folders. An empty title or Grafana's "General" is no folder
// (""). Making the folder goes through the same handler (and checks) as
// POST /api/dashboard-folders; the import then checks edit access to it.
func (m *Module) FolderByTitle(ctx context.Context, r *http.Request, title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || strings.EqualFold(title, "General") {
		return "", nil
	}
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM dashboard_folders WHERE parent_id IS NULL AND title=$1 ORDER BY created_at LIMIT 1`, title).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	body, _ := json.Marshal(FolderInput{Title: title})
	req := httptest.NewRequest("POST", "/api/dashboard-folders", bytes.NewReader(body))
	req = req.WithContext(platform.WithUser(ctx, platform.CurrentUser(r)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.createFolder(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return "", errors.New("folder " + title + ": " + e.Error)
	}
	var f Folder
	if err := json.Unmarshal(rec.Body.Bytes(), &f); err != nil {
		return "", err
	}
	return f.ID, nil
}

// ImportGrafana imports a Grafana dashboard as the person making r, for
// Grafana instance migrations; it goes through the same handler (and
// checks) as POST /api/dashboard-import/grafana.
func (m *Module) ImportGrafana(ctx context.Context, r *http.Request, raw json.RawMessage, inputs map[string]string, folderID string, keepColours bool) (string, []grafana.PanelReport, error) {
	body, _ := json.Marshal(GrafanaImportInput{Dashboard: raw, Inputs: inputs, FolderID: folderID, KeepColours: keepColours})
	req := httptest.NewRequest("POST", "/api/dashboard-import/grafana", bytes.NewReader(body)).WithContext(ctx)
	req = req.WithContext(platform.WithUser(ctx, platform.CurrentUser(r)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.importGrafana(rec, req)
	var res GrafanaImportResult
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		return "", nil, errors.New(e.Error)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		return "", nil, err
	}
	var report []grafana.PanelReport
	if res.Plan != nil && res.Plan.Result != nil {
		report = res.Plan.Result.Report.Panels
	}
	id := ""
	if res.Dashboard != nil {
		id = res.Dashboard.ID
	}
	return id, report, nil
}
