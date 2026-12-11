package search

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/search/query"
)

// SavedSearch is a stored query. Its results are always computed as the
// person viewing it: sharing never lends the owner's access (§9.7).
type SavedSearch struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Query      string    `json:"query"`
	Scope      string    `json:"scope"`
	SharedWith []string  `json:"sharedWith"`
	Pinned     bool      `json:"pinned"`
	Mine       bool      `json:"mine"`
	Version    int       `json:"version"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// SavedSearchInput saves a search.
type SavedSearchInput struct {
	Name       string   `json:"name"`
	Query      string   `json:"query"`
	Scope      string   `json:"scope"`
	SharedWith []string `json:"sharedWith"`
	Pinned     bool     `json:"pinned"`
	Version    int      `json:"version"`
}

// SavedSearchList lists saved searches.
type SavedSearchList struct {
	Items []SavedSearch `json:"items"`
}

// savedTenant is the tenant a saved search belongs to: the one the
// request acts in (the gate decides it), so a search saved in one tenant
// is never listed, changed or deleted from another or from the platform.
func savedTenant(r *http.Request) int64 { return int64(tenant.Of(r.Context())) }

const savedColumns = `id::text,name,query,scope,shared_with,pinned,owner_id,version,created_at,updated_at`

// principals are the share targets the caller belongs to.
func (m *Module) principals(r *http.Request) []string {
	u := workspaces.Caller(r.Context())
	out := []string{}
	for _, q := range []string{
		// The built-in Everyone group is not a share target (decision 7).
		`SELECT 'group:'||gm.group_id::text FROM iam_group_members gm JOIN iam_groups g ON g.id=gm.group_id WHERE gm.user_id::text=$1 AND NOT g.everyone`,
		`SELECT 'workspace:'||workspace_id::text FROM workspace_members WHERE user_id::text=$1`,
	} {
		rows, err := m.DB.Query(r.Context(), q, u.ID)
		if err != nil {
			continue
		}
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				out = append(out, p)
			}
		}
		rows.Close()
	}
	return out
}

func (m *Module) listSaved(w http.ResponseWriter, r *http.Request) {
	u := workspaces.Caller(r.Context())
	rows, err := m.DB.Query(r.Context(), `SELECT `+savedColumns+` FROM search_saved WHERE tenant_id=$3 AND (owner_id=$1 OR shared_with && $2::text[]) ORDER BY pinned DESC,lower(name)`, u.ID, m.principals(r), savedTenant(r))
	if err != nil {
		platform.Error(w, 500, "Could not load saved searches")
		return
	}
	defer rows.Close()
	out := SavedSearchList{Items: []SavedSearch{}}
	for rows.Next() {
		var s SavedSearch
		var owner string
		if err := rows.Scan(&s.ID, &s.Name, &s.Query, &s.Scope, &s.SharedWith, &s.Pinned, &owner, &s.Version, &s.CreatedAt, &s.UpdatedAt); err != nil {
			platform.Error(w, 500, "Could not load saved searches")
			return
		}
		s.Mine = owner == u.ID
		if !s.Mine {
			// Someone else's share list is theirs.
			s.SharedWith = []string{}
		}
		out.Items = append(out.Items, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveSearch(w http.ResponseWriter, r *http.Request) {
	var in SavedSearchInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := workspaces.Caller(r.Context())
	in.Name, in.Query = strings.TrimSpace(in.Name), strings.TrimSpace(in.Query)
	if in.Scope == "" {
		in.Scope = "all"
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 100:
		platform.Error(w, 400, "Name the search (up to 100 characters)")
		return
	case in.Query == "" || len(in.Query) > query.MaxLength:
		platform.Error(w, 400, "The query is 1–2000 characters")
		return
	case !contains([]string{"all", "entities", "records", "logs"}, in.Scope):
		platform.Error(w, 400, "scope is all, entities, records or logs")
		return
	}
	if _, err := query.Parse(in.Query); err != nil {
		queryError(w, err)
		return
	}
	// Shares go to groups and workspaces the owner belongs to; never to
	// individuals or everyone (decision 7).
	mine := m.principals(r)
	if in.SharedWith == nil {
		in.SharedWith = []string{}
	}
	for _, p := range in.SharedWith {
		if !strings.HasPrefix(p, "group:") && !strings.HasPrefix(p, "workspace:") {
			platform.Error(w, 400, "Share with a group (group:<id>) or a workspace (workspace:<id>)")
			return
		}
		if !contains(mine, p) {
			platform.Error(w, 400, "Share only with groups and workspaces you belong to")
			return
		}
	}
	var err error
	var s SavedSearch
	var owner string
	if id := r.PathValue("id"); id != "" {
		err = m.DB.QueryRow(r.Context(), `UPDATE search_saved SET name=$3,query=$4,scope=$5,shared_with=$6,pinned=$7,version=version+1,updated_at=now()
 WHERE id::text=$1 AND owner_id=$2 AND version=$8 AND tenant_id=$9 RETURNING `+savedColumns, id, u.ID, in.Name, in.Query, in.Scope, in.SharedWith, in.Pinned, in.Version, savedTenant(r)).
			Scan(&s.ID, &s.Name, &s.Query, &s.Scope, &s.SharedWith, &s.Pinned, &owner, &s.Version, &s.CreatedAt, &s.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM search_saved WHERE id::text=$1 AND owner_id=$2 AND tenant_id=$3)`, id, u.ID, savedTenant(r)).Scan(&exists)
			if exists {
				platform.Error(w, 409, "The search changed since you opened it; reload it")
			} else {
				platform.Error(w, 404, "Saved search not found")
			}
			return
		}
	} else {
		err = m.DB.QueryRow(r.Context(), `INSERT INTO search_saved(id,owner_id,name,query,scope,shared_with,pinned,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+savedColumns,
			platform.ID(), u.ID, in.Name, in.Query, in.Scope, in.SharedWith, in.Pinned, savedTenant(r)).
			Scan(&s.ID, &s.Name, &s.Query, &s.Scope, &s.SharedWith, &s.Pinned, &owner, &s.Version, &s.CreatedAt, &s.UpdatedAt)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "You already have a saved search with that name")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the search")
		return
	}
	s.Mine = true
	status := 200
	if r.Method == http.MethodPost {
		status = 201
	}
	platform.Audit(m.DB, r, "search.saved.save", s.ID, "success")
	platform.JSON(w, status, s)
}

func (m *Module) deleteSaved(w http.ResponseWriter, r *http.Request) {
	u := workspaces.Caller(r.Context())
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM search_saved WHERE id::text=$1 AND owner_id=$2 AND tenant_id=$3`, r.PathValue("id"), u.ID, savedTenant(r))
	if err != nil {
		platform.Error(w, 500, "Could not delete the saved search")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Saved search not found")
		return
	}
	platform.Audit(m.DB, r, "search.saved.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
