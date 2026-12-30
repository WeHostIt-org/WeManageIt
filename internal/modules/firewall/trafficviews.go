package firewall

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Saved Traffic views: a period, a Server and what the flows are narrowed
// to, kept under a name. A shared view is listed for everyone who sees the
// Firewall, and shows each of them only the Servers they may read.

const schemaTrafficViews = `
CREATE TABLE fw_traffic_views(
 id uuid PRIMARY KEY, name text NOT NULL, query jsonb NOT NULL, shared boolean NOT NULL DEFAULT false,
 owner_id text NOT NULL, owner_name text NOT NULL DEFAULT '', created_at timestamptz NOT NULL);
CREATE INDEX fw_traffic_views_owner ON fw_traffic_views(owner_id);
INSERT INTO module_migrations VALUES('firewall',15);`

// viewsPerPerson caps the views one person keeps.
const viewsPerPerson = 50

// TrafficQuery is what a view shows.
type TrafficQuery struct {
	// Hours is 1, 24 or 168.
	Hours     int    `json:"hours"`
	Server    string `json:"server,omitempty"`
	Direction string `json:"direction,omitempty"`
	Address   string `json:"address,omitempty"`
	Port      int    `json:"port,omitempty"`
	Process   string `json:"process,omitempty"`
}

func (q *TrafficQuery) normalize() error {
	q.Address, q.Process = strings.TrimSpace(q.Address), printable(strings.TrimSpace(q.Process), 200)
	switch {
	case q.Hours != 1 && q.Hours != 24 && q.Hours != 168:
		return errors.New("A view shows 1, 24 or 168 hours")
	case q.Server != "" && !uuidLike(q.Server):
		return errors.New("Choose a Server")
	case q.Direction != "" && !flowDirections[q.Direction]:
		return errors.New("direction is out, in, local or forward")
	case q.Port < 0 || q.Port > 65535:
		return errors.New("A port is 1 to 65535")
	}
	if q.Address != "" {
		p, err := parseQuery(q.Address)
		if err != nil {
			return errors.New("Narrow the flows to an address or a range")
		}
		q.Address = displayPrefix(p)
	}
	return nil
}

// SavedTrafficView is a view as listed.
type SavedTrafficView struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Query  TrafficQuery `json:"query"`
	Shared bool         `json:"shared"`
	Owner  string       `json:"owner"`
	// Mine is whether the caller saved it (and may remove it).
	Mine      bool      `json:"mine"`
	CreatedAt time.Time `json:"createdAt"`
}

// TrafficViews is the list, with whether the caller may share one.
type TrafficViews struct {
	Views    []SavedTrafficView `json:"views"`
	CanShare bool               `json:"canShare"`
}

// TrafficViewInput saves a view.
type TrafficViewInput struct {
	Name   string       `json:"name"`
	Query  TrafficQuery `json:"query"`
	Shared bool         `json:"shared"`
}

func (m *Module) listTrafficViews(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	visible := m.visibleTo(ctx, u)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,query,shared,owner_id,owner_name,created_at FROM fw_traffic_views WHERE owner_id=$1 OR shared ORDER BY lower(name),created_at LIMIT 500`, u.ID)
	out := TrafficViews{Views: []SavedTrafficView{}, CanShare: m.mayInvestigate(ctx, u)}
	if err == nil {
		var v SavedTrafficView
		var raw []byte
		var owner string
		_, err = pgx.ForEachRow(rows, []any{&v.ID, &v.Name, &raw, &v.Shared, &owner, &v.Owner, &v.CreatedAt}, func() error {
			v.Query, v.Mine = TrafficQuery{}, owner == u.ID
			_ = json.Unmarshal(raw, &v.Query)
			// A view of a Server the reader may not see is not for them.
			if v.Query.Server == "" || visible(v.Query.Server) {
				out.Views = append(out.Views, v)
			}
			return nil
		})
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the saved views")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveTrafficView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in TrafficViewInput
	if decodeLimited(w, r, &in, 8<<10) != nil {
		platform.Error(w, 400, "Invalid view")
		return
	}
	in.Name = printable(strings.TrimSpace(in.Name), 80)
	if in.Name == "" {
		platform.Error(w, 400, "Name the view")
		return
	}
	if err := in.Query.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Query.Server != "" && !m.visibleTo(ctx, u)(in.Query.Server) {
		platform.Error(w, 404, "Server not found")
		return
	}
	if in.Shared && !m.mayInvestigate(ctx, u) {
		platform.Error(w, 403, "Sharing a view needs the Firewall Investigations right")
		return
	}
	raw, _ := json.Marshal(in.Query)
	v := SavedTrafficView{ID: platform.ID(), Name: in.Name, Query: in.Query, Shared: in.Shared, Owner: u.Username, Mine: true, CreatedAt: m.now().UTC()}
	tag, err := m.DB.Exec(ctx, `INSERT INTO fw_traffic_views(id,name,query,shared,owner_id,owner_name,created_at) SELECT $1,$2,$3,$4,$5::text,$6,$7
 WHERE (SELECT count(*) FROM fw_traffic_views WHERE owner_id=$5::text)<$8`, v.ID, v.Name, raw, v.Shared, u.ID, v.Owner, v.CreatedAt, viewsPerPerson)
	switch {
	case err != nil:
		platform.Error(w, 500, "Could not save the view")
		return
	case tag.RowsAffected() == 0:
		platform.Error(w, 409, "Remove a view first: each person keeps at most 50")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.traffic.view.save", v.ID, "success", map[string]any{"name": v.Name, "shared": v.Shared}))
	_ = live.Publish(ctx, m.DB, "/firewall/traffic/views")
	platform.JSON(w, 201, v)
}

// removeTrafficView removes one's own view; administrators also remove
// shared ones.
func (m *Module) removeTrafficView(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	var name string
	if err := m.DB.QueryRow(ctx, `DELETE FROM fw_traffic_views WHERE id::text=$1 AND (owner_id=$2 OR (shared AND $3)) RETURNING name`, id, u.ID, u.Role == "admin").Scan(&name); err != nil {
		platform.Error(w, 404, "There is no such view of yours")
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.traffic.view.remove", id, "success", map[string]any{"name": name}))
	_ = live.Publish(ctx, m.DB, "/firewall/traffic/views")
	w.WriteHeader(http.StatusNoContent)
}
