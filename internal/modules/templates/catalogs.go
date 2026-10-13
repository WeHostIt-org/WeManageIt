package templates

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Catalog publishes templates to people who are not administrators, for
// the environments of its groups (every environment they operate when it
// has none). Entries can predefine parameter values people cannot change.
type Catalog struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Entries     []Entry   `json:"entries"`
	GroupIDs    []string  `json:"groupIds"`
	Published   bool      `json:"published"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UpdatedBy   string    `json:"updatedBy"`
	// Templates are the entries' templates, redacted for people who are
	// not administrators (catalog listings only).
	Templates []Template `json:"templates,omitempty"`
}

// Entry is a template in a catalog with its predefined values.
type Entry struct {
	TemplateID string            `json:"templateId"`
	Presets    map[string]string `json:"presets"`
}

func (m *Module) registerCatalogs(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/templates/catalogs", m.listCatalogs)
	mux.HandleFunc("POST /api/templates/catalogs", m.saveCatalog)
	mux.HandleFunc("PUT /api/templates/catalogs/{id}", m.saveCatalog)
	mux.HandleFunc("DELETE /api/templates/catalogs/{id}", m.removeCatalog)
}

func (m *Module) catalogs(ctx context.Context, where string, args ...any) ([]Catalog, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,entries,group_ids::text[],published,version,updated_at,updated_by FROM app_catalogs `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Catalog{}
	for rows.Next() {
		var c Catalog
		var entries []byte
		if err = rows.Scan(&c.ID, &c.Name, &c.Description, &entries, &c.GroupIDs, &c.Published, &c.Version, &c.UpdatedAt, &c.UpdatedBy); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(entries, &c.Entries); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// listCatalogs returns every catalog with its templates to administrators,
// and published catalogs with redacted templates to others.
func (m *Module) listCatalogs(w http.ResponseWriter, r *http.Request) {
	admin := platform.CurrentUser(r).Role == "admin"
	where := "WHERE published"
	if admin {
		where = ""
	}
	list, err := m.catalogs(r.Context(), where)
	if err != nil {
		platform.Error(w, 500, "Could not load catalogs")
		return
	}
	for i := range list {
		list[i].Templates = []Template{}
		for _, e := range list[i].Entries {
			t, err := m.template(r.Context(), e.TemplateID)
			if err != nil {
				continue
			}
			if !admin {
				t = redact(t)
				// Predefined values are fixed and hidden.
				for j := range t.Parameters {
					if _, ok := e.Presets[t.Parameters[j].Name]; ok {
						t.Parameters[j].Preset, t.Parameters[j].Default = true, ""
					}
				}
			}
			list[i].Templates = append(list[i].Templates, t)
		}
		if !admin {
			for j := range list[i].Entries {
				list[i].Entries[j].Presets = map[string]string{}
			}
		}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Catalog
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Entries == nil {
		in.Entries = []Entry{}
	}
	if in.GroupIDs == nil {
		in.GroupIDs = []string{}
	}
	switch {
	case in.Name == "" || len(in.Name) > 80 || strings.ContainsAny(in.Name, "\r\n"):
		platform.Error(w, 400, "Give the catalog a name of up to 80 characters")
		return
	case len(in.Description) > 1000:
		platform.Error(w, 400, "Keep the description under 1,000 characters")
		return
	case len(in.Entries) > 200 || len(in.GroupIDs) > 50:
		platform.Error(w, 400, "Use at most 200 templates and 50 groups")
		return
	}
	seen := map[string]bool{}
	for i, e := range in.Entries {
		t, err := m.template(r.Context(), e.TemplateID)
		if err != nil {
			platform.Error(w, 400, "One of the templates no longer exists")
			return
		}
		if seen[e.TemplateID] {
			platform.Error(w, 400, t.Title+" is in the catalog twice")
			return
		}
		seen[e.TemplateID] = true
		if e.Presets == nil {
			in.Entries[i].Presets = map[string]string{}
		}
		// Predefined values must be valid values of known parameters.
		if _, err = resolve(t, e.Presets, nil, true); err != nil && !strings.HasSuffix(err.Error(), "is required") {
			platform.Error(w, 400, t.Title+": "+err.Error())
			return
		}
		for name := range e.Presets {
			found := false
			for _, p := range t.Parameters {
				found = found || p.Name == name
			}
			if !found {
				platform.Error(w, 400, t.Title+": "+name+" is not a parameter")
				return
			}
		}
	}
	var n int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM fleet_groups WHERE id::text=ANY($1)`, in.GroupIDs).Scan(&n); err != nil || n != len(in.GroupIDs) {
		platform.Error(w, 400, "One of the chosen groups no longer exists")
		return
	}
	entries, _ := json.Marshal(in.Entries)
	id, u := r.PathValue("id"), platform.CurrentUser(r)
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO app_catalogs(id,name,description,entries,group_ids,published,owner_id,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.Name, in.Description, entries, in.GroupIDs, in.Published, u.ID, u.Username)
	} else {
		tag, e := m.DB.Exec(r.Context(), `UPDATE app_catalogs SET name=$2,description=$3,entries=$4,group_ids=$5,published=$6,owner_id=$7,updated_by=$8,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$9`, id, in.Name, in.Description, entries, in.GroupIDs, in.Published, u.ID, u.Username, in.Version)
		err = e
		if e == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The catalog changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the catalog. Check that its name is unique.")
		return
	}
	platform.Audit(m.DB, r, "template.catalog.save", id, "success")
	list, err := m.catalogs(r.Context(), "WHERE id::text=$1", id)
	if err != nil || len(list) == 0 {
		platform.Error(w, 500, "Could not load the catalog")
		return
	}
	platform.JSON(w, 200, list[0])
}

func (m *Module) removeCatalog(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM app_catalogs WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Catalog not found")
		return
	}
	platform.Audit(m.DB, r, "template.catalog.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// publisher is the administrator who last saved a catalog: self-service
// deployments from it run with that administrator's authority.
func (m *Module) publisher(ctx context.Context, catalogID string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.role FROM app_catalogs c JOIN users u ON u.id=c.owner_id WHERE c.id::text=$1 AND u.role='admin' AND u.status='active'`, catalogID).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("The administrator who published this catalog is no longer active; an administrator must save it again")
	}
	return u, nil
}
