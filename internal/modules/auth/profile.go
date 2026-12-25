package auth

import (
	"net/http"
	"strings"
	"unicode"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/quickaccess"
	"wemanageit/internal/sections"
	"wemanageit/internal/version"
)

const profileSchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '';
-- The person's own date and time preferences (internal/datetime); {} is
-- auto for every field, which falls back to the instance default.
ALTER TABLE users ADD COLUMN IF NOT EXISTS datetime_prefs jsonb NOT NULL DEFAULT '{}';
`

// Me is the signed-in person: the login identity, which never changes
// here, and the name to show.
type Me struct {
	platform.User
	// DisplayName is the name to show: chosen by the person, or their
	// directory's name for accounts a directory manages; empty shows the
	// username.
	DisplayName string `json:"displayName"`
	// ServerVersion is Core's version, for clients that show it or check
	// they are compatible (the desktop app). The sign-in page never shows it.
	ServerVersion string `json:"serverVersion,omitempty"`
	// Kind is person, service, guest or share. A Share User's home is
	// Home, the File Share page; the main app sends them there.
	Kind string `json:"kind"`
	Home string `json:"home,omitempty"`
	// Sections is what the person sees: the workspaces and pages they hid,
	// the administrator's locks, and whether the sidebar is collapsed, so the
	// web app draws the right navigation from the first paint.
	Sections *sections.Effective `json:"sections,omitempty"`
	// QuickAccess is the person's favourite pages, so the header's Quick
	// Access menu and the page stars need no request of their own.
	QuickAccess *quickaccess.List `json:"quickAccess,omitempty"`
}

// displayName reads a person's name to show.
func (m *Module) displayName(r *http.Request, id string) (name string, managed bool) {
	var own, directory *string
	_ = m.DB.QueryRow(r.Context(), `SELECT u.display_name,d.directory_name FROM users u LEFT JOIN auth_directory_users d ON d.user_id=u.id WHERE u.id::text=$1`, id).Scan(&own, &directory)
	if directory != nil {
		return *directory, true
	}
	if own != nil {
		return *own, false
	}
	return "", false
}

func (m *Module) me(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	name, _ := m.displayName(r, u.ID)
	me := Me{User: u, DisplayName: name, ServerVersion: version.Version, Kind: "person"}
	_ = m.DB.QueryRow(r.Context(), `SELECT kind FROM users WHERE id::text=$1`, u.ID).Scan(&me.Kind)
	// Inside another tenant than the platform, or for someone who is not
	// platform staff, /api/me is only the person: the platform's version,
	// sections and default favourites are the platform's own
	// (docs/TENANCY.md).
	if tenant.Of(r.Context()) != tenant.Platform || !tenant.Staff(r.Context()) {
		me.ServerVersion = ""
		platform.JSON(w, 200, me)
		return
	}
	if me.Kind == "share" {
		me.Home = "/files/"
	}
	if me.Kind == "customer" {
		me.Home = "/support/"
	}
	if e, err := sections.ForUser(r.Context(), m.DB, u.ID); err == nil {
		e.SwitcherDefault = sections.InstanceSwitcher(r.Context(), m.DB)
		me.Sections = &e
	}
	if me.Kind != "share" && me.Kind != "customer" {
		limit := quickaccess.InstanceLimit(r.Context(), m.DB)
		// Default favourites the person has not received yet arrive first.
		quickaccess.SeedQuietly(r.Context(), m.DB, u.ID, limit)
		if q, err := quickaccess.Load(r.Context(), m.DB, u.ID, limit); err == nil {
			me.QuickAccess = &q
		}
	}
	platform.JSON(w, 200, me)
}

// setProfile changes the signed-in person's display name. The username
// they sign in with stays; directory accounts take their name from the
// directory.
func (m *Module) setProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DisplayName string `json:"displayName"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if len([]rune(in.DisplayName)) > 80 || strings.IndexFunc(in.DisplayName, unicode.IsControl) >= 0 {
		platform.Error(w, 400, "Use a name of up to 80 characters on one line")
		return
	}
	u := platform.CurrentUser(r)
	if _, managed := m.displayName(r, u.ID); managed {
		platform.Error(w, 409, "Your directory sets your name; change it there")
		return
	}
	if in.DisplayName != "" && m.isCustomer(r.Context(), u.ID) && staffNameTaken(r.Context(), m.DB, in.DisplayName) {
		platform.Error(w, 409, "Choose another name: a member of staff goes by this one")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE users SET display_name=$2 WHERE id::text=$1`, u.ID, in.DisplayName); err != nil {
		platform.Error(w, 500, "Could not save your name")
		return
	}
	platform.Audit(m.DB, r, "user.profile", u.ID, "success")
	platform.JSON(w, 200, Me{User: u, DisplayName: in.DisplayName})
}
