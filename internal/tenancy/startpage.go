package tenancy

import (
	"encoding/json"
	"net/http"
	"strings"

	"wemanageit/internal/platform"
)

// OwnStartPage is the tenant's links and announcements, for its members.
func (m *Module) OwnStartPage(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	if m.StartPage == nil {
		platform.Error(w, 404, "This edition has no Start page")
		return
	}
	out, err := m.StartPage(r.Context(), int64(a.Tenant))
	if err != nil {
		platform.Error(w, 500, "Could not load the Start page")
		return
	}
	platform.JSON(w, 200, out)
}

// PutStartPage changes it: a Tenant Admin or Owner, not through support
// access.
func (m *Module) PutStartPage(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	if roleRank(a.Role) < roleRank("admin") {
		platform.Error(w, 403, "Your role in this tenant does not allow this")
		return
	}
	if m.SaveStartPage == nil {
		platform.Error(w, 404, "This edition has no Start page")
		return
	}
	var in json.RawMessage
	if !platform.Decode(w, r, &in) {
		return
	}
	out, failed, err := m.SaveStartPage(r.Context(), int64(a.Tenant), in, platform.CurrentUser(r).Username)
	switch {
	case failed:
		platform.Error(w, 500, "Could not save the Start page")
	case err != nil && strings.Contains(err.Error(), "changed since"):
		platform.Error(w, 409, err.Error())
	case err != nil:
		platform.Error(w, 400, err.Error())
	default:
		platform.JSON(w, 200, out)
	}
}
