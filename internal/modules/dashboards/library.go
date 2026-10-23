package dashboards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// LibraryPanel is a panel kept once and used on many dashboards: a
// widget's config {"library": "<uid>"} shows it, and editing it changes it
// everywhere. In a folder it follows the folder's permissions; outside one
// it belongs to the person who made it.
type LibraryPanel struct {
	UID      string `json:"uid"`
	FolderID string `json:"folderId"`
	Name     string `json:"name"`
	// Type is the panel's widget type (obs.timeseries, obs.stat…).
	Type string `json:"type"`
	// Model is the panel's Grafana-shaped config.
	Model     json.RawMessage `json:"model"`
	Version   int             `json:"version"`
	CreatedBy string          `json:"createdBy"`
	UpdatedBy string          `json:"updatedBy"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Access    string          `json:"access"`
}

// LibraryPanelInput creates or changes a library panel.
type LibraryPanelInput struct {
	// UID is optional on create and cannot change.
	UID      string          `json:"uid,omitempty"`
	FolderID string          `json:"folderId"`
	Name     string          `json:"name"`
	Type     string          `json:"type"`
	Model    json.RawMessage `json:"model"`
	// Version is required on update; 409 when it changed elsewhere.
	Version int `json:"version,omitempty"`
}

// LibraryConnections are the dashboards that use a library panel.
type LibraryConnections struct {
	// Count is every dashboard using it; Dashboards the ones the caller may
	// open.
	Count      int       `json:"count"`
	Dashboards []Summary `json:"dashboards"`
}

const maxLibraryPanels = 2000

const libraryColumns = `uid,COALESCE(folder_id::text,''),name,type,model,version,COALESCE(created_by::text,''),COALESCE(updated_by::text,''),updated_at`

func scanLibrary(row pgx.Row) (LibraryPanel, error) {
	var p LibraryPanel
	err := row.Scan(&p.UID, &p.FolderID, &p.Name, &p.Type, &p.Model, &p.Version, &p.CreatedBy, &p.UpdatedBy, &p.UpdatedAt)
	return p, err
}

func libraryLevel(p LibraryPanel, u platform.User, levels map[string]int) int {
	switch {
	case u.Role == "admin":
		return levelAdmin
	case p.FolderID != "":
		return levels[p.FolderID]
	case p.CreatedBy != "" && p.CreatedBy == u.ID:
		return levelAdmin
	}
	return levelNone
}

// library loads a library panel the caller may see, with their level.
func (m *Module) library(ctx context.Context, u platform.User, uid string) (LibraryPanel, int, error) {
	p, err := scanLibrary(m.DB.QueryRow(ctx, `SELECT `+libraryColumns+` FROM dashboard_library_panels WHERE uid=$1`, uid))
	if errors.Is(err, pgx.ErrNoRows) {
		return LibraryPanel{}, levelNone, fail(404, "Library panel not found")
	}
	if err != nil {
		return LibraryPanel{}, levelNone, err
	}
	levels, err := m.folderLevels(ctx, u)
	if err != nil {
		return LibraryPanel{}, levelNone, err
	}
	level := libraryLevel(p, u, levels)
	if level == levelNone {
		return LibraryPanel{}, levelNone, fail(404, "Library panel not found")
	}
	p.Access = levelNames[level]
	return p, level, nil
}

func checkLibraryInput(in *LibraryPanelInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 {
		return errors.New("Name the library panel in up to 80 characters")
	}
	if in.UID != "" && !uidPattern.MatchString(in.UID) {
		return errors.New("uid holds up to 40 letters, digits, dashes and underscores")
	}
	if in.FolderID != "" && !uuidish.MatchString(in.FolderID) {
		return errors.New("folderId must be a folder's ID")
	}
	s, ok := spec(in.Type)
	if !ok || !s.Panel || in.Type == "obs.row" {
		return errors.New("type must be a panel type such as obs.timeseries")
	}
	if emptyJSON(in.Model) {
		in.Model = json.RawMessage(`{}`)
	}
	w := Widget{ID: "library", Type: in.Type, Config: in.Model}
	if err := checkWidget(&w, false); err != nil {
		return err
	}
	c, _ := w.settings()
	if _, ok := c["library"]; ok {
		return errors.New("A library panel cannot use another library panel")
	}
	if _, ok := c["libraryPanel"]; ok {
		return errors.New("A library panel cannot use another library panel")
	}
	return nil
}

func (m *Module) listLibrary(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	levels, err := m.folderLevels(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not load the library panels")
		return
	}
	q := r.URL.Query()
	rows, err := m.DB.Query(r.Context(), `SELECT `+libraryColumns+` FROM dashboard_library_panels
 WHERE ($1='' OR folder_id::text=$1) AND ($2='' OR name ILIKE '%'||$2||'%') AND ($3='' OR type=$3) ORDER BY lower(name),uid LIMIT $4`,
		q.Get("folderId"), q.Get("q"), q.Get("type"), maxLibraryPanels)
	if err != nil {
		platform.Error(w, 500, "Could not load the library panels")
		return
	}
	defer rows.Close()
	out := []LibraryPanel{}
	for rows.Next() {
		p, err := scanLibrary(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load the library panels")
			return
		}
		if level := libraryLevel(p, u, levels); level > levelNone {
			p.Access = levelNames[level]
			out = append(out, p)
		}
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load the library panels")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) readLibrary(w http.ResponseWriter, r *http.Request) {
	p, _, err := m.library(r.Context(), platform.CurrentUser(r), r.PathValue("uid"))
	if err != nil {
		answer(w, err, "Could not load the library panel")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) createLibrary(w http.ResponseWriter, r *http.Request) {
	var in LibraryPanelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	if err := checkLibraryInput(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var folder *string
	if in.FolderID != "" {
		if err := m.needFolder(r.Context(), u, in.FolderID, levelEdit); err != nil {
			answer(w, err, "Could not create the library panel")
			return
		}
		folder = &in.FolderID
	}
	var count int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM dashboard_library_panels`).Scan(&count); err != nil {
		platform.Error(w, 500, "Could not create the library panel")
		return
	}
	if count >= maxLibraryPanels {
		platform.Error(w, 400, fmt.Sprintf("There can be up to %d library panels", maxLibraryPanels))
		return
	}
	if in.UID == "" {
		in.UID = newUID()
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO dashboard_library_panels(id,uid,folder_id,name,type,model,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,(SELECT id FROM users WHERE id::text=$7),(SELECT id FROM users WHERE id::text=$7))`,
		platform.ID(), in.UID, folder, in.Name, in.Type, in.Model, u.ID); err != nil {
		if uniqueViolation(err) {
			platform.Error(w, 409, "Another library panel has the uid "+in.UID)
			return
		}
		platform.Error(w, 500, "Could not create the library panel")
		return
	}
	p, _, err := m.library(r.Context(), u, in.UID)
	if err != nil {
		answer(w, err, "Could not read the new library panel")
		return
	}
	platform.JSON(w, 201, p)
}

func (m *Module) updateLibrary(w http.ResponseWriter, r *http.Request) {
	var in LibraryPanelInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	p, level, err := m.library(r.Context(), u, r.PathValue("uid"))
	if err != nil {
		answer(w, err, "Could not save the library panel")
		return
	}
	if level < levelEdit {
		platform.Error(w, 403, "You may view this library panel but not change it")
		return
	}
	if in.UID != "" && in.UID != p.UID {
		platform.Error(w, 400, "A library panel's uid cannot change")
		return
	}
	in.UID = p.UID
	if err := checkLibraryInput(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var folder *string
	if in.FolderID != "" {
		folder = &in.FolderID
	}
	if in.FolderID != p.FolderID {
		if level < levelAdmin && p.FolderID != "" {
			// Moving out of a folder needs admin there; moving in needs edit.
			platform.Error(w, 403, "You need admin access to move this library panel")
			return
		}
		if in.FolderID != "" {
			if err := m.needFolder(r.Context(), u, in.FolderID, levelEdit); err != nil {
				answer(w, err, "Could not save the library panel")
				return
			}
		}
	}
	res, err := m.DB.Exec(r.Context(), `UPDATE dashboard_library_panels SET folder_id=$2,name=$3,type=$4,model=$5,version=version+1,
 updated_by=(SELECT id FROM users WHERE id::text=$6),updated_at=now() WHERE uid=$1 AND version=$7`, p.UID, folder, in.Name, in.Type, in.Model, u.ID, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the library panel")
		return
	}
	if res.RowsAffected() == 0 {
		platform.Error(w, 409, "This library panel changed elsewhere; reload it and try again")
		return
	}
	p, _, err = m.library(r.Context(), u, p.UID)
	if err != nil {
		answer(w, err, "Could not read the library panel")
		return
	}
	platform.JSON(w, 200, p)
}

// connections finds the dashboards whose widgets (or a group's) use uid.
func (m *Module) connections(ctx context.Context, uid string) ([]Summary, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+summaryColumns+` FROM dashboards
 WHERE jsonb_path_exists(widgets,'$.** ? (@.library == $u || @.library.uid == $u || @.libraryPanel.uid == $u)',jsonb_build_object('u',$1::text))
 ORDER BY lower(name),id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Summary{}
	for rows.Next() {
		s, err := scanSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) libraryConnections(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	p, _, err := m.library(r.Context(), u, r.PathValue("uid"))
	if err != nil {
		answer(w, err, "Could not load the library panel")
		return
	}
	all, err := m.connections(r.Context(), p.UID)
	if err != nil {
		platform.Error(w, 500, "Could not load the dashboards using this library panel")
		return
	}
	levels, err := m.folderLevels(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not load the dashboards using this library panel")
		return
	}
	out := LibraryConnections{Count: len(all), Dashboards: []Summary{}}
	for _, s := range all {
		level := levels[s.FolderID]
		if u.Role == "admin" || (s.Owner == "user" && s.OwnerID == u.ID) {
			level = levelAdmin
		}
		if level > levelNone {
			s.Access = levelNames[level]
			out.Dashboards = append(out.Dashboards, s)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) deleteLibrary(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	p, level, err := m.library(r.Context(), u, r.PathValue("uid"))
	if err != nil {
		answer(w, err, "Could not delete the library panel")
		return
	}
	if level < levelEdit {
		platform.Error(w, 403, "You may view this library panel but not delete it")
		return
	}
	used, err := m.connections(r.Context(), p.UID)
	if err != nil {
		platform.Error(w, 500, "Could not delete the library panel")
		return
	}
	if len(used) > 0 {
		platform.Error(w, 409, fmt.Sprintf("This library panel is used on %d dashboards; remove it from them first", len(used)))
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM dashboard_library_panels WHERE uid=$1`, p.UID); err != nil {
		platform.Error(w, 500, "Could not delete the library panel")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
