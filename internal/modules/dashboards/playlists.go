package dashboards

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Playlists cycle through dashboards on a timer, for wall screens (TV
// mode). Items name a dashboard by uid or every dashboard with a tag.
// Anyone signed in may list and play playlists; playing returns only the
// dashboards the viewer may read, resolved in the query. Operators and
// administrators create and change them.

const playlistSchema = `CREATE TABLE dashboard_playlists(id uuid PRIMARY KEY,uid text NOT NULL UNIQUE,name text NOT NULL,
 interval text NOT NULL DEFAULT '5m',items jsonb NOT NULL DEFAULT '[]',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());`

// Playlist is a named list of dashboards to show in turn.
type Playlist struct {
	ID        string         `json:"id"`
	UID       string         `json:"uid"`
	Name      string         `json:"name"`
	Interval  string         `json:"interval"`
	Items     []PlaylistItem `json:"items"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

// PlaylistItem is a dashboard (by uid) or every dashboard with a tag.
type PlaylistItem struct {
	// Type is dashboard_by_uid or dashboard_by_tag, as in Grafana.
	Type  string `json:"type"`
	Value string `json:"value"`
}

// PlaylistInput creates or changes a playlist.
type PlaylistInput struct {
	Name     string         `json:"name"`
	Interval string         `json:"interval"`
	Items    []PlaylistItem `json:"items"`
}

// PlaylistStop is one dashboard a playlist shows, as the viewer may read it.
type PlaylistStop struct {
	ID   string `json:"id"`
	UID  string `json:"uid"`
	Name string `json:"name"`
}

var intervalPattern = regexp.MustCompile(`^[1-9][0-9]{0,3}(s|m|h)$`)

func checkPlaylist(in *PlaylistInput) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 120 {
		return errors.New("Name the playlist in up to 120 characters")
	}
	if in.Interval == "" {
		in.Interval = "5m"
	}
	if !intervalPattern.MatchString(in.Interval) {
		return errors.New("interval is a duration such as 30s, 5m or 1h")
	}
	if d, _ := time.ParseDuration(in.Interval); d < 10*time.Second {
		return errors.New("Each dashboard shows for at least 10 seconds")
	}
	if len(in.Items) == 0 || len(in.Items) > 100 {
		return errors.New("A playlist holds 1 to 100 items")
	}
	for i, it := range in.Items {
		it.Value = strings.TrimSpace(it.Value)
		in.Items[i].Value = it.Value
		switch it.Type {
		case "dashboard_by_uid":
			if !uidPattern.MatchString(it.Value) {
				return fmt.Errorf("item %d: a dashboard's uid", i+1)
			}
		case "dashboard_by_tag":
			if it.Value == "" || len(it.Value) > 100 {
				return fmt.Errorf("item %d: a tag of up to 100 characters", i+1)
			}
		default:
			return fmt.Errorf("item %d: type is dashboard_by_uid or dashboard_by_tag", i+1)
		}
	}
	return nil
}

func (m *Module) registerPlaylists(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/dashboard-playlists", m.listPlaylists)
	mux.HandleFunc("POST /api/dashboard-playlists", m.createPlaylist)
	mux.HandleFunc("GET /api/dashboard-playlists/{id}", m.readPlaylist)
	mux.HandleFunc("PUT /api/dashboard-playlists/{id}", m.updatePlaylist)
	mux.HandleFunc("DELETE /api/dashboard-playlists/{id}", m.deletePlaylist)
	mux.HandleFunc("GET /api/dashboard-playlists/{id}/dashboards", m.playlistDashboards)
}

const playlistColumns = `id::text,uid,name,interval,items,created_at,updated_at`

func scanPlaylist(row interface{ Scan(...any) error }) (Playlist, error) {
	var p Playlist
	var items []byte
	if err := row.Scan(&p.ID, &p.UID, &p.Name, &p.Interval, &items, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return p, err
	}
	_ = json.Unmarshal(items, &p.Items)
	if p.Items == nil {
		p.Items = []PlaylistItem{}
	}
	return p, nil
}

func (m *Module) listPlaylists(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+playlistColumns+` FROM dashboard_playlists ORDER BY lower(name) LIMIT 500`)
	if err != nil {
		platform.Error(w, 500, "Could not load playlists")
		return
	}
	defer rows.Close()
	out := []Playlist{}
	for rows.Next() {
		p, err := scanPlaylist(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load playlists")
			return
		}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) readPlaylist(w http.ResponseWriter, r *http.Request) {
	p, err := scanPlaylist(m.DB.QueryRow(r.Context(), `SELECT `+playlistColumns+` FROM dashboard_playlists WHERE id::text=$1 OR uid=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Playlist not found")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) createPlaylist(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	var in PlaylistInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkPlaylist(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	items, _ := json.Marshal(in.Items)
	id, uid := platform.ID(), newUID()
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO dashboard_playlists(id,uid,name,interval,items,created_by) VALUES($1,$2,$3,$4,$5,(SELECT id FROM users WHERE id::text=$6))`,
		id, uid, in.Name, in.Interval, items, u.ID); err != nil {
		platform.Error(w, 500, "Could not create the playlist")
		return
	}
	platform.Audit(m.DB, r, "dashboard.playlist.create", id, "success")
	platform.JSON(w, 201, Playlist{ID: id, UID: uid, Name: in.Name, Interval: in.Interval, Items: in.Items, CreatedAt: time.Now(), UpdatedAt: time.Now()})
}

func (m *Module) updatePlaylist(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	var in PlaylistInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkPlaylist(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	items, _ := json.Marshal(in.Items)
	tag, err := m.DB.Exec(r.Context(), `UPDATE dashboard_playlists SET name=$2,interval=$3,items=$4,updated_at=now() WHERE id::text=$1 OR uid=$1`,
		r.PathValue("id"), in.Name, in.Interval, items)
	if err != nil {
		platform.Error(w, 500, "Could not save the playlist")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Playlist not found")
		return
	}
	platform.Audit(m.DB, r, "dashboard.playlist.update", r.PathValue("id"), "success")
	m.readPlaylist(w, r)
}

func (m *Module) deletePlaylist(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM dashboard_playlists WHERE id::text=$1 OR uid=$1`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not delete the playlist")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Playlist not found")
		return
	}
	platform.Audit(m.DB, r, "dashboard.playlist.delete", r.PathValue("id"), "success")
	w.WriteHeader(204)
}

// playlistDashboards resolves a playlist's items to the dashboards the
// viewer may read, in playlist order. Access is part of the query.
func (m *Module) playlistDashboards(w http.ResponseWriter, r *http.Request) {
	p, err := scanPlaylist(m.DB.QueryRow(r.Context(), `SELECT `+playlistColumns+` FROM dashboard_playlists WHERE id::text=$1 OR uid=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Playlist not found")
		return
	}
	u := platform.CurrentUser(r)
	levels, err := m.folderLevels(r.Context(), u)
	if err != nil {
		platform.Error(w, 500, "Could not load the playlist")
		return
	}
	folders := []string{}
	for id, l := range levels {
		if l >= levelView {
			folders = append(folders, id)
		}
	}
	out := []PlaylistStop{}
	seen := map[string]bool{}
	for _, it := range p.Items {
		cond := `uid=$3`
		if it.Type == "dashboard_by_tag" {
			cond = `$3=ANY(tags)`
		}
		rows, err := m.DB.Query(r.Context(), `SELECT id::text,uid,name FROM dashboards
 WHERE (`+cond+`) AND ($4 OR (owner_kind='user' AND owner_user::text=$1) OR folder_id::text=ANY($2)) ORDER BY lower(name) LIMIT 200`,
			u.ID, folders, it.Value, u.Role == "admin")
		if err != nil {
			platform.Error(w, 500, "Could not load the playlist")
			return
		}
		for rows.Next() {
			var s PlaylistStop
			if err := rows.Scan(&s.ID, &s.UID, &s.Name); err == nil && !seen[s.ID] {
				seen[s.ID] = true
				out = append(out, s)
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, map[string]any{"playlist": p, "dashboards": out})
}
