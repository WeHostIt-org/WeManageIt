package auth

import (
	"net/http"
	"strings"

	"wemanageit/internal/platform"
)

// API key scopes (incidents-oncall.md §9.1): a key may list scopes, and
// then calls only routes whose scope it allows. An empty list keeps the
// key's role as its only limit.

const scopesSchema = `
ALTER TABLE auth_api_keys ADD COLUMN IF NOT EXISTS scopes text[] NOT NULL DEFAULT '{}';
`

// scoped refuses requests made with a scoped key outside its scopes. It
// runs before permissions, so a scope only ever narrows a key.
func (m *Module) scoped(w http.ResponseWriter, r *http.Request) bool {
	have := platform.ScopesFrom(r.Context())
	if len(have) == 0 {
		return true
	}
	op, ok := findOperation(m.operations(), methodOf(r), r.URL.EscapedPath())
	if !ok || m.ScopeOf == nil {
		platform.JSON(w, 403, map[string]string{"error": "scope", "message": "Scoped keys reach only the API's catalogued operations"})
		return false
	}
	need := m.ScopeOf(op.Method, op.Path)
	if !platform.ScopeAllows(have, need, m.ExplicitScopes) {
		platform.JSON(w, 403, map[string]string{"error": "scope", "need": need, "message": "This key's scopes do not include " + need})
		return false
	}
	return true
}

func methodOf(r *http.Request) string {
	if r.Method == http.MethodHead {
		return http.MethodGet
	}
	return r.Method
}

// cleanScopes validates the scopes a key is created with.
func (m *Module) cleanScopes(in []string) ([]string, bool) {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if m.ValidScope == nil || !m.ValidScope(s) || len(out) >= 50 {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}
