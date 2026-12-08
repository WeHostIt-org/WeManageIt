package search

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// schemaV3 keeps each person's level of detail for search results. It is
// user data, backed up like any table.
const schemaV3 = `
CREATE TABLE search_prefs(user_id text PRIMARY KEY,prefs jsonb NOT NULL DEFAULT '{}',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO module_migrations VALUES('search',3);`

// Prefs is how much a person sees of each search result: a tier, or
// custom with the items they ticked.
type Prefs struct {
	// Level is minimal (the default), basic, standard, detailed, full or
	// custom.
	Level string `json:"level"`
	// Items are what custom shows: name, type, location, status, snippet,
	// tags, description, id, changed, and key fields as key:<type>/<field>.
	// Name is always shown. Kept when another level is chosen, so going
	// back to custom restores them.
	Items []string `json:"items"`
}

// CommonItems are the items every result type has, in display order.
var CommonItems = []string{"name", "type", "location", "status", "snippet", "tags", "description", "id", "changed"}

var keyItem = regexp.MustCompile(`^key:[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,99}/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)

const maxItems = 300

// Normalize checks a choice and fills the defaults.
func (p Prefs) Normalize() (Prefs, error) {
	p.Level = strings.ToLower(strings.TrimSpace(p.Level))
	if p.Level == "" {
		p.Level = "minimal"
	}
	if p.Level != "custom" && !slices.Contains(Tiers, p.Level) {
		return p, errors.New("level is one of minimal, basic, standard, detailed, full or custom")
	}
	if len(p.Items) > maxItems {
		return p, errors.New("Choose at most 300 items")
	}
	out := []string{"name"}
	for _, it := range p.Items {
		it = strings.TrimSpace(it)
		if !slices.Contains(CommonItems, it) && !keyItem.MatchString(it) {
			return p, errors.New("Unknown item " + it)
		}
		if !slices.Contains(out, it) {
			out = append(out, it)
		}
	}
	p.Items = out
	return p, nil
}

// LoadPrefs reads a person's choice; Minimal when they have none.
func (m *Module) LoadPrefs(ctx context.Context, userID string) Prefs {
	p := Prefs{}
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT prefs FROM search_prefs WHERE user_id=$1`, userID).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &p)
	}
	if n, err := p.Normalize(); err == nil {
		return n
	}
	n, _ := Prefs{}.Normalize()
	return n
}

func (m *Module) prefsHTTP(w http.ResponseWriter, r *http.Request) {
	u := workspaces.Caller(r.Context())
	if u.ID == "" {
		platform.Error(w, 401, "Sign in first")
		return
	}
	if r.Method == http.MethodPut {
		var in Prefs
		if !platform.Decode(w, r, &in) {
			return
		}
		p, err := in.Normalize()
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		raw, _ := json.Marshal(p)
		if _, err := m.DB.Exec(r.Context(), `INSERT INTO search_prefs(user_id,prefs) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET prefs=$2,updated_at=now()`, u.ID, raw); err != nil {
			platform.Error(w, 500, "Could not save your search settings")
			return
		}
		platform.JSON(w, 200, p)
		return
	}
	platform.JSON(w, 200, m.LoadPrefs(r.Context(), u.ID))
}
