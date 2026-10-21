package auth

import (
	"encoding/json"
	"net/http"

	"wemanageit/internal/platform"
)

// Guards for identity operations that reach an administrator through an ID
// that is not the administrator's own: an elevation, a migration, a
// review, a session or a SCIM connector. Each loads its own target, so a
// handler calls it right after its role check. guardAdministrators,
// guardSuperAdmin, guardProvider and guardConnector are in groups.go.

// guardElevation refuses a delegated approval of an elevation to
// administrator: approving it makes someone an administrator.
func (m *Module) guardElevation(w http.ResponseWriter, r *http.Request) bool {
	if !delegated(r) {
		return true
	}
	if approve, _ := jsonBody(r)[platform.FoldKey("approve")].(bool); !approve {
		return true
	}
	var role string
	_ = m.DB.QueryRow(r.Context(), `SELECT role FROM auth_elevations WHERE id::text=$1`, r.PathValue("id")).Scan(&role)
	if role != "admin" {
		return true
	}
	platform.Error(w, 403, "Only an administrator approves an elevation to administrator")
	return false
}

// guardMigration guards each account a provider migration links a sign-in
// to: linking one to an administrator signs its holder in as them.
func (m *Module) guardMigration(w http.ResponseWriter, r *http.Request) bool {
	items, _ := jsonBody(r)[platform.FoldKey("items")].([]any)
	for _, v := range items {
		item, _ := v.(map[string]any)
		for k, id := range item {
			if s, ok := id.(string); ok && platform.FoldKey(k) == platform.FoldKey("userId") && !m.guardAdministrators(w, r, s, false) {
				return false
			}
		}
	}
	return true
}

// guardMigrationRollback guards each account a rollback unlinks.
func (m *Module) guardMigrationRollback(w http.ResponseWriter, r *http.Request) bool {
	var items []MigrationItem
	var raw []byte
	if m.DB.QueryRow(r.Context(), `SELECT items FROM auth_migrations WHERE id::text=$1`, r.PathValue("id")).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &items)
	}
	for _, it := range items {
		if !m.guardAdministrators(w, r, it.UserID, false) {
			return false
		}
	}
	return true
}

// guardReviewClose guards each account closing a review suspends.
func (m *Module) guardReviewClose(w http.ResponseWriter, r *http.Request) bool {
	rows, err := m.DB.Query(r.Context(), `SELECT user_id::text FROM auth_review_items WHERE review_id::text=$1 AND decision='revoke'`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not close the review")
		return false
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if !m.guardAdministrators(w, r, id, false) {
			return false
		}
	}
	return true
}

// guardSession guards the account whose session is revoked.
func (m *Module) guardSession(w http.ResponseWriter, r *http.Request) bool {
	var user string
	_ = m.DB.QueryRow(r.Context(), `SELECT user_id::text FROM sessions WHERE id::text=$1`, r.PathValue("id")).Scan(&user)
	return user == "" || m.guardAdministrators(w, r, user, false)
}

// guardMappingProvider guards the provider a role-mapping operation
// changes, found by query from id: a deny, narrower or removed rule
// demotes or locks out the administrators it signs in.
func (m *Module) guardMappingProvider(w http.ResponseWriter, r *http.Request, query, id string) bool {
	var provider string
	if id == "" || m.DB.QueryRow(r.Context(), query, id).Scan(&provider) != nil || provider == "" {
		return true
	}
	return m.guardProvider(w, r, provider)
}

// guardConnectorSave guards changing a SCIM connector that provisions
// administrators, and pointing one at a provider that signs them in.
func (m *Module) guardConnectorSave(w http.ResponseWriter, r *http.Request) bool {
	if id := r.PathValue("id"); id != "" && !m.guardConnector(w, r, id) {
		return false
	}
	provider, _ := jsonBody(r)[platform.FoldKey("providerId")].(string)
	return provider == "" || m.guardProvider(w, r, provider)
}
