package tenancy

import (
	"net/http"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/tenancy/workload"
)

// AppInput installs an app of the catalog as one of the tenant's Stacks.
type AppInput struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	// Address is the server's address the app is opened at.
	Address string            `json:"address"`
	Values  map[string]string `json:"values"`
	// SHA256 is the app's, as the list of apps gave it: the app is only
	// installed when it still is the one that was chosen.
	SHA256 string `json:"sha256"`
}

// OwnApps lists the catalog apps the platform lets the tenant install.
func (m *Module) OwnApps(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	if m.Apps == nil {
		platform.JSON(w, 200, []any{})
		return
	}
	out, err := m.Apps(r.Context(), int64(a.Tenant))
	if err != nil {
		platform.Error(w, 500, "Could not load the apps")
		return
	}
	platform.JSON(w, 200, out)
}

// InstallApp renders an app the tenant may install and creates it as a
// Stack: the server must be offered to the tenant, and the workload policy
// and the tenant's limits check it like a Compose file the tenant wrote.
func (m *Module) InstallApp(w http.ResponseWriter, r *http.Request) {
	a, ok := writer(w, r)
	if !ok {
		return
	}
	var in AppInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !shortStack.MatchString(in.Name) {
		platform.Error(w, 400, "Use a name of lower-case letters, digits, dashes and underscores, up to 41 characters")
		return
	}
	// Checked before the app is rendered, so its errors say nothing about
	// servers the tenant does not have.
	if !m.offered(w, r, a.Tenant, in.ServerID) {
		return
	}
	if m.AppDefinition == nil {
		platform.Error(w, 404, "App not found")
		return
	}
	definition, err := m.AppDefinition(r.Context(), int64(a.Tenant), r.PathValue("source"), r.PathValue("app"), in.SHA256, in.Name, in.Address, in.Values)
	if err != nil {
		code := 400
		switch {
		case err.Error() == "App not found":
			code = 404
		case strings.Contains(err.Error(), "changed since you reviewed it"):
			code = 409
		}
		platform.Error(w, code, err.Error())
		return
	}
	if len(definition) > workload.MaxComposeBytes {
		platform.Error(w, 400, "Compose files are at most 256 KB")
		return
	}
	m.createStack(w, r, a, StackInput{ServerID: in.ServerID, Name: in.Name, Definition: definition})
}
