package pangolin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Identity and role alignment between WeManageIt and a Pangolin
// organization. Pangolin decides who can reach a resource on the network;
// WeManageIt decides what someone may do in WeManageIt. They are aligned,
// never merged:
//
//   - People correspond only through stable identifiers: a Pangolin OIDC
//     user whose identity provider an administrator verified as the same
//     provider (and whose username is that provider's subject), or a link
//     an administrator approved. Emails and names are never matched.
//   - Each binding has one owner per grant. Aligned bindings only report
//     drift. Import bindings take Pangolin role membership as evidence for
//     a WeManageIt role, never above operator. Managed bindings assign a
//     Pangolin role to members of an identity-provider group, and remove
//     only the assignments they made. A role is never imported and managed
//     at once, which would let each side recreate what the other revoked.
//   - Changes are planned, reviewed and applied by a job with per-person
//     evidence; Pangolin administrator roles need explicit confirmation,
//     and a Pangolin login or role never grants WeManageIt administration.
const identitySchema = `
CREATE TABLE IF NOT EXISTS pangolin_idp_links(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,pangolin_idp_id text NOT NULL,
 provider_id uuid NOT NULL,verified_by text NOT NULL,verified_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connection_id,pangolin_idp_id));
CREATE TABLE IF NOT EXISTS pangolin_user_links(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 pangolin_user_id text NOT NULL,approved_by text NOT NULL,approved_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connection_id,user_id),UNIQUE(connection_id,pangolin_user_id));
CREATE TABLE IF NOT EXISTS pangolin_role_bindings(id uuid PRIMARY KEY,connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,name text NOT NULL,
 provider_id uuid,group_id text NOT NULL DEFAULT '',pangolin_role_id integer NOT NULL,pangolin_role text NOT NULL,mode text NOT NULL CHECK(mode IN ('aligned','import','managed')),
 wmi_role text NOT NULL DEFAULT '',allow_admin_role boolean NOT NULL DEFAULT false,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),version integer NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS pangolin_role_assignments(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,pangolin_user_id text NOT NULL,role_id integer NOT NULL,
 binding_id uuid NOT NULL,assigned_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connection_id,pangolin_user_id,role_id));
CREATE TABLE IF NOT EXISTS pangolin_role_settings(connection_id uuid PRIMARY KEY REFERENCES pangolin_connections(id) ON DELETE CASCADE,multi_role text NOT NULL DEFAULT 'unknown');
CREATE TABLE IF NOT EXISTS pangolin_role_runs(id uuid PRIMARY KEY,connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,plan_id text NOT NULL,
 actor text NOT NULL,state text NOT NULL DEFAULT 'running',items jsonb NOT NULL DEFAULT '[]',summary text NOT NULL DEFAULT '',started_at timestamptz NOT NULL DEFAULT now(),finished_at timestamptz);
`

// OrgUser is a member of the Pangolin organization, read through the API.
type OrgUser struct {
	ID       string   `json:"id"`
	Username string   `json:"username"`
	Email    string   `json:"email"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	IdpID    string   `json:"idpId"`
	IdpName  string   `json:"idpName"`
	RoleIDs  []int    `json:"roleIds"`
	Roles    []string `json:"roles"`
	Owner    bool     `json:"isOwner"`
}

// parseOrgUsers reads both the single-role (roleId, roleName) and the
// multi-role (roles) shapes Pangolin releases have answered with.
func parseOrgUsers(raw []json.RawMessage) ([]OrgUser, error) {
	out := []OrgUser{}
	for _, item := range raw {
		var v map[string]any
		if err := json.Unmarshal(item, &v); err != nil {
			return nil, errors.New("Pangolin's user list did not have the expected fields")
		}
		u := OrgUser{RoleIDs: []int{}, Roles: []string{}}
		u.ID = str(v["id"])
		if u.ID == "" {
			u.ID = str(v["userId"])
		}
		u.Username, u.Email, u.Name, u.Type = str(v["username"]), str(v["email"]), str(v["name"]), str(v["type"])
		u.IdpID, u.IdpName = str(v["idpId"]), str(v["idpName"])
		u.Owner, _ = v["isOwner"].(bool)
		if roles, ok := v["roles"].([]any); ok {
			for _, r := range roles {
				if m, ok := r.(map[string]any); ok {
					if id, err := strconv.Atoi(str(m["roleId"])); err == nil {
						u.RoleIDs = append(u.RoleIDs, id)
						name := str(m["roleName"])
						if name == "" {
							name = str(m["name"])
						}
						u.Roles = append(u.Roles, name)
					}
				}
			}
		} else if id, err := strconv.Atoi(str(v["roleId"])); err == nil {
			u.RoleIDs, u.Roles = []int{id}, []string{str(v["roleName"])}
		}
		if u.ID == "" {
			return nil, errors.New("Pangolin's user list has users without an ID")
		}
		out = append(out, u)
	}
	return out, nil
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// Binding aligns one identity-provider group with one Pangolin role.
type Binding struct {
	ID             string    `json:"id"`
	ConnectionID   string    `json:"connectionId"`
	Name           string    `json:"name"`
	ProviderID     string    `json:"providerId"`
	Provider       string    `json:"provider"`
	Group          string    `json:"group"`
	PangolinRoleID int       `json:"pangolinRoleId"`
	PangolinRole   string    `json:"pangolinRole"`
	Mode           string    `json:"mode"`
	WMIRole        string    `json:"wmiRole"`
	AllowAdminRole bool      `json:"allowAdminRole"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
	Version        int       `json:"version"`
}

// IdpLink records an administrator's verification that a Pangolin
// identity provider is the same as a WeManageIt provider, and that
// Pangolin usernames from it are that provider's subjects.
type IdpLink struct {
	PangolinIdpID string    `json:"pangolinIdpId"`
	ProviderID    string    `json:"providerId"`
	Provider      string    `json:"provider"`
	VerifiedBy    string    `json:"verifiedBy"`
	VerifiedAt    time.Time `json:"verifiedAt"`
}

// UserLink is an approved correspondence for one person.
type UserLink struct {
	UserID         string    `json:"userId"`
	Username       string    `json:"username"`
	PangolinUserID string    `json:"pangolinUserId"`
	ApprovedBy     string    `json:"approvedBy"`
	ApprovedAt     time.Time `json:"approvedAt"`
}

// IdentityState is a connection's identity alignment configuration.
type IdentityState struct {
	IdpLinks  []IdpLink  `json:"idpLinks"`
	UserLinks []UserLink `json:"userLinks"`
	Bindings  []Binding  `json:"bindings"`
	MultiRole string     `json:"multiRole"`
	Runs      []RoleRun  `json:"runs"`
}

func (m *Module) identityState(ctx context.Context, conn string) (IdentityState, error) {
	s := IdentityState{IdpLinks: []IdpLink{}, UserLinks: []UserLink{}, Bindings: []Binding{}, MultiRole: "unknown", Runs: []RoleRun{}}
	rows, err := m.DB.Query(ctx, `SELECT l.pangolin_idp_id,l.provider_id,COALESCE(p.name,'a removed provider'),l.verified_by,l.verified_at FROM pangolin_idp_links l LEFT JOIN auth_providers p ON p.id=l.provider_id WHERE l.connection_id::text=$1 ORDER BY 1`, conn)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var l IdpLink
		if rows.Scan(&l.PangolinIdpID, &l.ProviderID, &l.Provider, &l.VerifiedBy, &l.VerifiedAt) == nil {
			s.IdpLinks = append(s.IdpLinks, l)
		}
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT l.user_id,u.username,l.pangolin_user_id,l.approved_by,l.approved_at FROM pangolin_user_links l JOIN users u ON u.id=l.user_id WHERE l.connection_id::text=$1 ORDER BY 2`, conn)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var l UserLink
		if rows.Scan(&l.UserID, &l.Username, &l.PangolinUserID, &l.ApprovedBy, &l.ApprovedAt) == nil {
			s.UserLinks = append(s.UserLinks, l)
		}
	}
	rows.Close()
	if s.Bindings, err = m.bindings(ctx, conn); err != nil {
		return s, err
	}
	_ = m.DB.QueryRow(ctx, `SELECT multi_role FROM pangolin_role_settings WHERE connection_id::text=$1`, conn).Scan(&s.MultiRole)
	s.Runs, err = m.roleRuns(ctx, conn)
	return s, err
}

func (m *Module) bindings(ctx context.Context, conn string) ([]Binding, error) {
	rows, err := m.DB.Query(ctx, `SELECT b.id,b.connection_id,b.name,COALESCE(b.provider_id::text,''),COALESCE(p.name,''),b.group_id,b.pangolin_role_id,b.pangolin_role,b.mode,b.wmi_role,b.allow_admin_role,b.created_by,b.created_at,b.version
 FROM pangolin_role_bindings b LEFT JOIN auth_providers p ON p.id=b.provider_id WHERE b.connection_id::text=$1 ORDER BY b.name`, conn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Binding{}
	for rows.Next() {
		var b Binding
		if err = rows.Scan(&b.ID, &b.ConnectionID, &b.Name, &b.ProviderID, &b.Provider, &b.Group, &b.PangolinRoleID, &b.PangolinRole, &b.Mode, &b.WMIRole, &b.AllowAdminRole, &b.CreatedBy, &b.CreatedAt, &b.Version); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (m *Module) getIdentity(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.Get(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Connection not found")
		return
	}
	s, err := m.identityState(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load identity alignment")
		return
	}
	platform.JSON(w, 200, s)
}

// guard applies the shared administrator and step-up checks for identity
// changes on a connection.
func (m *Module) guard(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") || (m.Recent != nil && !m.Recent(w, r)) {
		return false
	}
	if _, err := m.Get(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Connection not found")
		return false
	}
	return true
}

func (m *Module) saveIdpLink(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	var in struct {
		PangolinIdpID string `json:"pangolinIdpId"`
		ProviderID    string `json:"providerId"`
		// Attest confirms that the Pangolin identity provider uses the same
		// issuer and client registration family, and takes usernames from
		// the subject claim.
		Attest bool `json:"attest"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.PangolinIdpID = strings.TrimSpace(in.PangolinIdpID)
	if in.PangolinIdpID == "" || len(in.PangolinIdpID) > 64 || !in.Attest {
		platform.Error(w, 400, "Name the Pangolin identity provider and confirm it is the same provider, with usernames taken from the subject")
		return
	}
	var kind string
	if err := m.DB.QueryRow(r.Context(), `SELECT kind FROM auth_providers WHERE id::text=$1`, in.ProviderID).Scan(&kind); err != nil || (kind != "oidc" && kind != "google") {
		platform.Error(w, 400, "Choose a WeManageIt OIDC or Google provider")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO pangolin_idp_links(connection_id,pangolin_idp_id,provider_id,verified_by) VALUES($1,$2,$3,$4)
 ON CONFLICT(connection_id,pangolin_idp_id) DO UPDATE SET provider_id=$3,verified_by=$4,verified_at=now()`, r.PathValue("id"), in.PangolinIdpID, in.ProviderID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the provider link")
		return
	}
	platform.Audit(m.DB, r, "pangolin.identity.idp-link", r.PathValue("id"), "Pangolin IdP "+in.PangolinIdpID+" is provider "+in.ProviderID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeIdpLink(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM pangolin_idp_links WHERE connection_id::text=$1 AND pangolin_idp_id=$2`, r.PathValue("id"), r.PathValue("idp"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Link not found")
		return
	}
	platform.Audit(m.DB, r, "pangolin.identity.idp-unlink", r.PathValue("id"), r.PathValue("idp"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) saveUserLink(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	var in struct {
		UserID         string `json:"userId"`
		PangolinUserID string `json:"pangolinUserId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.PangolinUserID = strings.TrimSpace(in.PangolinUserID)
	if in.PangolinUserID == "" || len(in.PangolinUserID) > 128 {
		platform.Error(w, 400, "Choose the Pangolin user")
		return
	}
	var ok bool
	if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND status<>'deleted')`, in.UserID).Scan(&ok); !ok {
		platform.Error(w, 400, "Choose a WeManageIt account")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO pangolin_user_links(connection_id,user_id,pangolin_user_id,approved_by) VALUES($1,$2,$3,$4)`, r.PathValue("id"), in.UserID, in.PangolinUserID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 409, "One of them is already linked; remove that link first")
		return
	}
	platform.Audit(m.DB, r, "pangolin.identity.user-link", in.UserID, "Pangolin user "+in.PangolinUserID)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removeUserLink(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM pangolin_user_links WHERE connection_id::text=$1 AND user_id::text=$2`, r.PathValue("id"), r.PathValue("user"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Link not found")
		return
	}
	platform.Audit(m.DB, r, "pangolin.identity.user-unlink", r.PathValue("user"), r.PathValue("id"))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// BindingInput creates or edits a binding.
type BindingInput struct {
	Name           string `json:"name"`
	ProviderID     string `json:"providerId"`
	Group          string `json:"group"`
	PangolinRoleID int    `json:"pangolinRoleId"`
	Mode           string `json:"mode"`
	WMIRole        string `json:"wmiRole"`
	AllowAdminRole bool   `json:"allowAdminRole"`
	Version        int    `json:"version"`
}

func (m *Module) saveBinding(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	var in BindingInput
	if !platform.Decode(w, r, &in) {
		return
	}
	conn := r.PathValue("id")
	in.Name, in.Group = strings.TrimSpace(in.Name), strings.TrimSpace(in.Group)
	switch {
	case in.Name == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Name the binding (up to 80 characters)")
		return
	case in.Mode != "aligned" && in.Mode != "import" && in.Mode != "managed":
		platform.Error(w, 400, "Choose aligned, import or managed")
		return
	case in.Mode != "import" && (in.ProviderID == "" || in.Group == "" || len(in.Group) > 512):
		platform.Error(w, 400, "Name the provider and the group's exact identifier")
		return
	case in.Mode == "import" && in.WMIRole != "viewer" && in.WMIRole != "operator":
		// A Pangolin role is network evidence; it never grants WeManageIt
		// administration.
		platform.Error(w, 400, "Imported Pangolin roles grant viewer or operator, never administrator")
		return
	case in.Mode != "import":
		in.WMIRole = ""
	}
	if in.ProviderID != "" {
		var ok bool
		if m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM auth_providers WHERE id::text=$1)`, in.ProviderID).Scan(&ok); !ok {
			platform.Error(w, 400, "Provider not found")
			return
		}
	}
	c, cn, err := m.Connect(r.Context(), conn)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	roles, err := m.orgRoles(r.Context(), c, cn)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var role *Role
	for i := range roles {
		if roles[i].RoleID == in.PangolinRoleID {
			role = &roles[i]
		}
	}
	switch {
	case role == nil:
		platform.Error(w, 400, "That Pangolin role does not exist in this organization")
		return
	case role.IsAdmin && in.Mode == "managed" && !in.AllowAdminRole:
		platform.Error(w, 400, role.Name+" is a Pangolin administrator role: assigning it needs explicit confirmation (allowAdminRole)")
		return
	}
	// One owner per grant: a role is either managed or imported, so the two
	// directions cannot recreate each other's revocations.
	var clash string
	_ = m.DB.QueryRow(r.Context(), `SELECT name FROM pangolin_role_bindings WHERE connection_id::text=$1 AND pangolin_role_id=$2 AND id::text<>$3 AND ((mode='import' AND $4='managed') OR (mode='managed' AND $4='import')) LIMIT 1`,
		conn, in.PangolinRoleID, r.PathValue("binding"), in.Mode).Scan(&clash)
	if clash != "" {
		platform.Error(w, 409, "Binding "+clash+" already "+map[string]string{"managed": "imports", "import": "manages"}[in.Mode]+" this role: one direction per role, or each side would undo the other")
		return
	}
	var provider any
	if in.ProviderID != "" {
		provider = in.ProviderID
	}
	id := r.PathValue("binding")
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_role_bindings(id,connection_id,name,provider_id,group_id,pangolin_role_id,pangolin_role,mode,wmi_role,allow_admin_role,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			id, conn, in.Name, provider, in.Group, in.PangolinRoleID, role.Name, in.Mode, in.WMIRole, in.AllowAdminRole && role.IsAdmin, platform.CurrentUser(r).Username)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = m.DB.Exec(r.Context(), `UPDATE pangolin_role_bindings SET name=$3,provider_id=$4,group_id=$5,pangolin_role_id=$6,pangolin_role=$7,mode=$8,wmi_role=$9,allow_admin_role=$10,version=version+1 WHERE id::text=$1 AND connection_id::text=$2 AND version=$11`,
			id, conn, in.Name, provider, in.Group, in.PangolinRoleID, role.Name, in.Mode, in.WMIRole, in.AllowAdminRole && role.IsAdmin, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The binding changed since you opened it; reload and review it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the binding")
		return
	}
	platform.Audit(m.DB, r, "pangolin.identity.binding", id, fmt.Sprintf("%s: %s → %s (%s)", in.Name, in.Group, role.Name, in.Mode))
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) removeBinding(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM pangolin_role_bindings WHERE id::text=$1 AND connection_id::text=$2`, r.PathValue("binding"), r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Binding not found")
		return
	}
	// Assignments it made stay in Pangolin, now unowned: removing a
	// binding never silently revokes access.
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM pangolin_role_assignments WHERE binding_id::text=$1`, r.PathValue("binding"))
	platform.Audit(m.DB, r, "pangolin.identity.binding.remove", r.PathValue("binding"), "assignments left in place, unowned")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) orgRoles(ctx context.Context, c *Client, conn Connection) ([]Role, error) {
	roles := []Role{}
	if err := c.list(ctx, "/org/"+url.PathEscape(conn.OrgID)+"/roles", "roles", "", &roles); err != nil {
		return nil, err
	}
	return roles, nil
}

func (m *Module) orgUsers(ctx context.Context, c *Client, conn Connection) ([]OrgUser, error) {
	raw := []json.RawMessage{}
	if err := c.list(ctx, "/org/"+url.PathEscape(conn.OrgID)+"/users", "users", "", &raw); err != nil {
		return nil, err
	}
	return parseOrgUsers(raw)
}

// RoleItem is one change, drift or problem in a role plan.
type RoleItem struct {
	BindingID      string   `json:"bindingId"`
	Binding        string   `json:"binding"`
	Mode           string   `json:"mode"`
	Action         string   `json:"action"`
	UserID         string   `json:"userId"`
	Username       string   `json:"username"`
	PangolinUserID string   `json:"pangolinUserId"`
	PangolinUser   string   `json:"pangolinUser"`
	RoleID         int      `json:"roleId"`
	Role           string   `json:"role"`
	WMIRole        string   `json:"wmiRole"`
	Reason         string   `json:"reason"`
	Before         []string `json:"before"`
	// Blocked says why it cannot be applied as planned.
	Blocked string `json:"blocked"`
	// Since is when the WeManageIt account lost access, for measuring how
	// long Pangolin kept it.
	Since *time.Time `json:"since,omitempty"`
}

// RoleReach is what one Pangolin role reaches on the network.
type RoleReach struct {
	RoleID    int      `json:"roleId"`
	Role      string   `json:"role"`
	Admin     bool     `json:"admin"`
	Resources []string `json:"resources"`
	// Unrestricted lists raw TCP/UDP resources: Pangolin cannot put them
	// behind sign-in, so roles do not limit who reaches them.
	Unrestricted []string `json:"unrestricted"`
}

// Person is a correspondence (or its absence) between the two systems.
type Person struct {
	UserID         string   `json:"userId"`
	Username       string   `json:"username"`
	PangolinUserID string   `json:"pangolinUserId"`
	PangolinUser   string   `json:"pangolinUser"`
	IdpID          string   `json:"idpId"`
	IdpName        string   `json:"idpName"`
	Via            string   `json:"via"`
	Roles          []string `json:"roles"`
	WMIRole        string   `json:"wmiRole"`
	Status         string   `json:"status"`
}

// RolePlan is a reviewed view of what alignment would change.
type RolePlan struct {
	ID           string      `json:"id"`
	ConnectionID string      `json:"connectionId"`
	Edition      string      `json:"edition"`
	MultiRole    string      `json:"multiRole"`
	Changes      []RoleItem  `json:"changes"`
	Drift        []RoleItem  `json:"drift"`
	Blocked      []RoleItem  `json:"blocked"`
	People       []Person    `json:"people"`
	Unlinked     []Person    `json:"unlinked"`
	Reach        []RoleReach `json:"reach"`
	Notes        []string    `json:"notes"`
	GeneratedAt  time.Time   `json:"generatedAt"`
}

type wmiAccount struct {
	id, username, role, source, status string
	changed                            *time.Time
	offboarded                         bool
	groups                             map[string][]string
	subjects                           map[string]string
}

// plan reads both sides and works out what each binding would change.
// It changes nothing.
func (m *Module) plan(ctx context.Context, connID string) (RolePlan, error) {
	p := RolePlan{ConnectionID: connID, Changes: []RoleItem{}, Drift: []RoleItem{}, Blocked: []RoleItem{}, People: []Person{}, Unlinked: []Person{}, Reach: []RoleReach{}, Notes: []string{}, GeneratedAt: time.Now().UTC()}
	c, conn, err := m.Connect(ctx, connID)
	if err != nil {
		return p, err
	}
	if profile, err := m.Profile(ctx, c, conn); err == nil {
		p.Edition = profile.Edition
	}
	state, err := m.identityState(ctx, connID)
	if err != nil {
		return p, err
	}
	p.MultiRole = state.MultiRole
	roles, err := m.orgRoles(ctx, c, conn)
	if err != nil {
		return p, err
	}
	users, err := m.orgUsers(ctx, c, conn)
	if err != nil {
		return p, err
	}
	roleByID := map[int]Role{}
	for _, r := range roles {
		roleByID[r.RoleID] = r
	}
	// WeManageIt accounts with their identities and last reported groups.
	accounts := map[string]*wmiAccount{}
	rows, err := m.DB.Query(ctx, `SELECT u.id,u.username,u.role,u.role_source,u.status,u.status_changed_at,u.offboarded_at IS NOT NULL,COALESCE(i.provider_id::text,''),COALESCE(i.subject,''),COALESCE(i.groups,'{}')
 FROM users u LEFT JOIN auth_identities i ON i.user_id=u.id ORDER BY u.username`)
	if err != nil {
		return p, err
	}
	for rows.Next() {
		var a wmiAccount
		var provider, subject string
		var groups []string
		if rows.Scan(&a.id, &a.username, &a.role, &a.source, &a.status, &a.changed, &a.offboarded, &provider, &subject, &groups) != nil {
			continue
		}
		if accounts[a.id] == nil {
			a.groups, a.subjects = map[string][]string{}, map[string]string{}
			accounts[a.id] = &a
		}
		if provider != "" {
			accounts[a.id].groups[provider] = groups
			accounts[a.id].subjects[provider] = subject
		}
	}
	rows.Close()
	// Correspondence: approved links first, then verified provider
	// subjects. Two candidates for one person are a collision, not a guess.
	idpProvider := map[string]string{}
	for _, l := range state.IdpLinks {
		idpProvider[l.PangolinIdpID] = l.ProviderID
	}
	approved := map[string]string{}
	for _, l := range state.UserLinks {
		approved[l.PangolinUserID] = l.UserID
	}
	bySubject := map[string]string{}
	for _, a := range accounts {
		for provider, subject := range a.subjects {
			bySubject[provider+"\x00"+subject] = a.id
		}
	}
	link := map[string]string{} // Pangolin user → WeManageIt account
	via := map[string]string{}
	claimed := map[string][]string{}
	for _, u := range users {
		if id, ok := approved[u.ID]; ok {
			link[u.ID], via[u.ID] = id, "approved link"
		} else if provider, ok := idpProvider[u.IdpID]; ok && u.Type == "oidc" {
			if id, ok := bySubject[provider+"\x00"+u.Username]; ok {
				link[u.ID], via[u.ID] = id, "verified provider subject"
			}
		}
		if id, ok := link[u.ID]; ok {
			claimed[id] = append(claimed[id], u.ID)
		}
	}
	for id, list := range claimed {
		if len(list) > 1 {
			for _, uid := range list {
				delete(link, uid)
				p.Blocked = append(p.Blocked, RoleItem{UserID: id, Username: accounts[id].username, PangolinUserID: uid, Action: "collision", Blocked: "Several Pangolin users correspond to this account: approve one link explicitly"})
			}
		}
	}
	userByID := map[string]OrgUser{}
	for _, u := range users {
		userByID[u.ID] = u
		person := Person{PangolinUserID: u.ID, PangolinUser: orDash(u.Username, u.Email), IdpID: u.IdpID, IdpName: u.IdpName, Roles: u.Roles}
		if id, ok := link[u.ID]; ok {
			a := accounts[id]
			person.UserID, person.Username, person.Via, person.WMIRole, person.Status = a.id, a.username, via[u.ID], a.role, a.status
			p.People = append(p.People, person)
		} else {
			p.Unlinked = append(p.Unlinked, person)
		}
	}
	reverse := map[string]string{}
	for uid, id := range link {
		reverse[id] = uid
	}
	// Assignments this connection made.
	owned := map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT pangolin_user_id,role_id,binding_id::text FROM pangolin_role_assignments WHERE connection_id::text=$1`, connID); err == nil {
		for rows.Next() {
			var uid, binding string
			var role int
			if rows.Scan(&uid, &role, &binding) == nil {
				owned[uid+"\x00"+strconv.Itoa(role)] = binding
			}
		}
		rows.Close()
	}
	var contained int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM pangolin_containments WHERE connection_id::text=$1 AND state='applied'`, connID).Scan(&contained)
	if contained > 0 {
		p.Notes = append(p.Notes, fmt.Sprintf("%d emergency containments are active: role additions wait until they are released, so a sign-in or reconcile cannot undo them", contained))
	}
	for _, b := range state.Bindings {
		role, exists := roleByID[b.PangolinRoleID]
		base := RoleItem{BindingID: b.ID, Binding: b.Name, Mode: b.Mode, RoleID: b.PangolinRoleID, Role: b.PangolinRole}
		switch {
		case !exists:
			base.Action, base.Blocked = "binding", "The Pangolin role was deleted: edit or remove this binding"
			p.Blocked = append(p.Blocked, base)
			continue
		case role.Name != b.PangolinRole:
			base.Action, base.Blocked = "binding", fmt.Sprintf("The Pangolin role was renamed from %s to %s: review the binding before it applies", b.PangolinRole, role.Name)
			p.Blocked = append(p.Blocked, base)
			continue
		case role.IsAdmin && b.Mode == "managed" && !b.AllowAdminRole:
			base.Action, base.Blocked = "binding", "This is a Pangolin administrator role and the binding does not confirm assigning it"
			p.Blocked = append(p.Blocked, base)
			continue
		}
		for _, u := range users {
			id, linked := link[u.ID]
			has := slices.Contains(u.RoleIDs, b.PangolinRoleID)
			item := base
			item.PangolinUserID, item.PangolinUser, item.Before = u.ID, orDash(u.Username, u.Email), u.Roles
			if linked {
				item.UserID, item.Username = id, accounts[id].username
			}
			switch b.Mode {
			case "import":
				if !linked {
					if has {
						item.Action, item.Blocked = "grant", "Holds the role but corresponds to no WeManageIt account: approve a link"
						p.Blocked = append(p.Blocked, item)
					}
					continue
				}
				a := accounts[id]
				source := "pangolin:" + b.ID
				item.WMIRole = b.WMIRole
				switch {
				case has && a.status == "active" && rank(b.WMIRole) > rank(a.role):
					item.Action, item.Reason = "grant", "Holds "+role.Name+" in Pangolin"
					p.Changes = append(p.Changes, item)
				case !has && a.source == source:
					item.Action, item.Reason, item.WMIRole = "revoke", "No longer holds "+role.Name+" in Pangolin", "viewer"
					p.Changes = append(p.Changes, item)
				}
			case "aligned", "managed":
				if !linked {
					if has && b.Mode == "aligned" {
						item.Action, item.Reason = "drift", "Holds the role in Pangolin but corresponds to no WeManageIt account"
						p.Drift = append(p.Drift, item)
					}
					continue
				}
				a := accounts[id]
				member := slices.Contains(a.groups[b.ProviderID], b.Group)
				active := a.status == "active"
				ownedBy := owned[u.ID+"\x00"+strconv.Itoa(b.PangolinRoleID)]
				if b.Mode == "aligned" {
					switch {
					case member && active && !has:
						item.Action, item.Reason = "drift", "In "+b.Group+" but lacks "+role.Name+" in Pangolin"
						p.Drift = append(p.Drift, item)
					case has && (!member || !active):
						item.Action, item.Reason = "drift", "Holds "+role.Name+" in Pangolin but "+map[bool]string{true: "is no longer in " + b.Group, false: "the account is " + a.status}[active]
						p.Drift = append(p.Drift, item)
					}
					continue
				}
				switch {
				case member && active && !has:
					item.Action, item.Reason = "add-role", "In "+b.Group
					if contained > 0 {
						item.Blocked = "An emergency containment is active"
					} else if p.MultiRole == "no" && len(u.RoleIDs) > 0 {
						item.Blocked = "This Pangolin edition gives each person one role: assigning " + role.Name + " would drop " + strings.Join(u.Roles, ", ") + ". Use a role that includes both, or assign it in Pangolin"
					}
				case has && ownedBy == b.ID && (!member || !active):
					item.Action = "remove-role"
					if !active {
						item.Reason, item.Since = "The WeManageIt account is "+a.status, a.changed
					} else {
						item.Reason = "No longer in " + b.Group
					}
					if len(u.RoleIDs) == 1 {
						if active {
							item.Blocked = "This is their only Pangolin role; Pangolin needs one. Give them another role first"
						} else {
							// The account is gone in WeManageIt: leave the organization,
							// never the Pangolin user account itself.
							item.Action, item.Reason = "remove-membership", item.Reason+": remove them from this organization (their Pangolin account and other organizations stay)"
						}
					}
				case has && ownedBy == "" && (!member || !active):
					item.Action, item.Reason = "drift", "Holds "+role.Name+" assigned outside WeManageIt: left as it is"
					p.Drift = append(p.Drift, item)
					continue
				default:
					continue
				}
				if item.Blocked != "" {
					p.Blocked = append(p.Blocked, item)
				} else {
					p.Changes = append(p.Changes, item)
				}
			}
		}
	}
	// What each role reaches, from the synced inventory; network reach is
	// shown apart from WeManageIt permissions.
	reach := map[int]*RoleReach{}
	for _, r := range roles {
		reach[r.RoleID] = &RoleReach{RoleID: r.RoleID, Role: r.Name, Admin: r.IsAdmin, Resources: []string{}, Unrestricted: []string{}}
	}
	if rows, err := m.DB.Query(ctx, `SELECT external_id,name,data FROM pangolin_objects WHERE connection_id::text=$1 AND kind='resource' ORDER BY name LIMIT 200`, connID); err == nil {
		type res struct {
			id, name string
			raw      bool
		}
		list := []res{}
		for rows.Next() {
			var x res
			var data []byte
			if rows.Scan(&x.id, &x.name, &data) == nil {
				var rr Resource
				_ = json.Unmarshal(data, &rr)
				x.raw = rr.HTTP != nil && !*rr.HTTP
				list = append(list, x)
			}
		}
		rows.Close()
		path := "/public-resource/"
		if pr, err := m.Profile(ctx, c, conn); err == nil && pr.Routes == RoutesLegacy {
			path = "/resource/"
		}
		for _, x := range list {
			var got struct {
				Roles []Role `json:"roles"`
			}
			if c.Get(ctx, path+url.PathEscape(x.id)+"/roles", &got) != nil {
				continue
			}
			for _, r := range got.Roles {
				if rr := reach[r.RoleID]; rr != nil {
					if x.raw {
						rr.Unrestricted = append(rr.Unrestricted, x.name)
					} else {
						rr.Resources = append(rr.Resources, x.name)
					}
				}
			}
		}
	}
	for _, r := range roles {
		p.Reach = append(p.Reach, *reach[r.RoleID])
	}
	sort.Slice(p.Reach, func(i, j int) bool { return p.Reach[i].Role < p.Reach[j].Role })
	p.Notes = append(p.Notes, "Pangolin roles decide who can reach resources on the network; WeManageIt roles decide what people may do here. Neither grants the other's administration.")
	if p.MultiRole == "unknown" {
		p.Notes = append(p.Notes, "Whether this Pangolin gives people several roles is learned at the first role assignment.")
	}
	// The plan's identity covers what would change, so a reconcile applies
	// exactly what was reviewed.
	sum := sha256.New()
	for _, it := range p.Changes {
		fmt.Fprintf(sum, "%s|%s|%s|%d|%s\n", it.BindingID, it.Action, it.PangolinUserID, it.RoleID, it.UserID)
	}
	p.ID = hex.EncodeToString(sum.Sum(nil))[:16]
	return p, nil
}

func orDash(a, b string) string {
	if a != "" {
		return a
	}
	if b != "" {
		return b
	}
	return "—"
}

func rank(role string) int {
	return map[string]int{"viewer": 1, "operator": 2, "admin": 3}[role]
}

func (m *Module) planRoles(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.Get(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 404, "Connection not found")
		return
	}
	p, err := m.plan(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

type roleJob struct {
	ConnectionID string `json:"connectionId"`
	PlanID       string `json:"planId"`
	RunID        string `json:"runId"`
}

// reconcileRoles queues the reviewed plan. It applies only if nothing
// changed since the review.
func (m *Module) reconcileRoles(w http.ResponseWriter, r *http.Request) {
	if !m.guard(w, r) {
		return
	}
	var in struct {
		PlanID string `json:"planId"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if m.Jobs == nil {
		platform.Error(w, 503, "Jobs are unavailable")
		return
	}
	run := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO pangolin_role_runs(id,connection_id,plan_id,actor,state) VALUES($1,$2,$3,$4,'queued')`, run, r.PathValue("id"), in.PlanID, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not queue the reconcile")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "pangolin.roles", "pangolin:"+r.PathValue("id")+":roles", "Align Pangolin roles", roleJob{ConnectionID: r.PathValue("id"), PlanID: in.PlanID, RunID: run})
	if err != nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE pangolin_role_runs SET state='failed',summary=$2,finished_at=now() WHERE id=$1`, run, err.Error())
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.identity.reconcile", r.PathValue("id"), "queued plan "+in.PlanID)
	platform.JSON(w, 202, map[string]any{"job": j, "runId": run})
}

// RoleRun is a reconcile and its evidence.
type RoleRun struct {
	ID         string        `json:"id"`
	PlanID     string        `json:"planId"`
	Actor      string        `json:"actor"`
	State      string        `json:"state"`
	Items      []RunEvidence `json:"items"`
	Summary    string        `json:"summary"`
	StartedAt  time.Time     `json:"startedAt"`
	FinishedAt *time.Time    `json:"finishedAt"`
}

// RunEvidence is one change as applied: before, after, attempts, error,
// and for revocations how long access outlived the WeManageIt change.
type RunEvidence struct {
	RoleItem
	State            string   `json:"state"`
	Attempts         int      `json:"attempts"`
	Error            string   `json:"error"`
	After            []string `json:"after"`
	RevocationSecond *int     `json:"revocationSeconds,omitempty"`
}

func (m *Module) roleRuns(ctx context.Context, conn string) ([]RoleRun, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,plan_id,actor,state,items,summary,started_at,finished_at FROM pangolin_role_runs WHERE connection_id::text=$1 ORDER BY started_at DESC LIMIT 20`, conn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoleRun{}
	for rows.Next() {
		var x RoleRun
		if rows.Scan(&x.ID, &x.PlanID, &x.Actor, &x.State, &x.Items, &x.Summary, &x.StartedAt, &x.FinishedAt) == nil {
			if x.Items == nil {
				x.Items = []RunEvidence{}
			}
			out = append(out, x)
		}
	}
	return out, rows.Err()
}

// runRoles applies a reviewed plan, item by item, with bounded retries;
// one failure does not stop the others, and the run says which applied.
func (m *Module) runRoles(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var job roleJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	finish := func(state, summary string, items []RunEvidence) {
		b, _ := json.Marshal(items)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_role_runs SET state=$2,summary=$3,items=$4,finished_at=now() WHERE id=$1`, job.RunID, state, summary, b)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE pangolin_role_runs SET state='running' WHERE id=$1`, job.RunID)
	p, err := m.plan(ctx, job.ConnectionID)
	if err != nil {
		finish("failed", err.Error(), []RunEvidence{})
		return err
	}
	if p.ID != job.PlanID {
		err = errors.New("Pangolin or WeManageIt changed since the plan was reviewed; review the new plan")
		finish("failed", err.Error(), []RunEvidence{})
		return err
	}
	c, conn, err := m.Connect(ctx, job.ConnectionID)
	if err != nil {
		finish("failed", err.Error(), []RunEvidence{})
		return err
	}
	items := []RunEvidence{}
	failed := 0
	for _, it := range p.Changes {
		ev := RunEvidence{RoleItem: it, State: "applied"}
		var err error
		switch it.Action {
		case "add-role":
			err = m.addRole(ctx, c, job.ConnectionID, it, &ev)
		case "remove-role":
			err = retry(ctx, &ev, func() error {
				return c.Do(ctx, "DELETE", "/user/"+url.PathEscape(it.PangolinUserID)+"/remove-role/"+strconv.Itoa(it.RoleID), nil, nil)
			})
			if err == nil || isStatus(err, 404) {
				err = nil
				_, _ = m.DB.Exec(ctx, `DELETE FROM pangolin_role_assignments WHERE connection_id::text=$1 AND pangolin_user_id=$2 AND role_id=$3`, job.ConnectionID, it.PangolinUserID, it.RoleID)
			}
		case "remove-membership":
			err = retry(ctx, &ev, func() error {
				return c.Do(ctx, "DELETE", "/org/"+url.PathEscape(conn.OrgID)+"/user/"+url.PathEscape(it.PangolinUserID), nil, nil)
			})
			if err == nil || isStatus(err, 404) {
				err = nil
				_, _ = m.DB.Exec(ctx, `DELETE FROM pangolin_role_assignments WHERE connection_id::text=$1 AND pangolin_user_id=$2`, job.ConnectionID, it.PangolinUserID)
			}
		case "grant", "revoke":
			ev.Attempts = 1
			err = m.importGrant(ctx, it)
		}
		if err != nil {
			ev.State, ev.Error = "failed", err.Error()
			failed++
		}
		if ev.State == "applied" && it.Since != nil && (it.Action == "remove-role" || it.Action == "remove-membership") {
			s := int(time.Since(*it.Since).Seconds())
			ev.RevocationSecond = &s
		}
		fmt.Fprintf(out, "%s %s %s %s: %s %s\n", it.Binding, it.Action, it.PangolinUser, it.Role, ev.State, ev.Error)
		items = append(items, ev)
	}
	// Refresh what each person holds now, for the after side of the evidence.
	if users, err := m.orgUsers(ctx, c, conn); err == nil {
		byID := map[string]OrgUser{}
		for _, u := range users {
			byID[u.ID] = u
		}
		for i := range items {
			if u, ok := byID[items[i].PangolinUserID]; ok {
				items[i].After = u.Roles
			} else {
				items[i].After = []string{}
			}
		}
	}
	state, summary := "succeeded", fmt.Sprintf("%d changes applied", len(items))
	switch {
	case failed == len(items) && failed > 0:
		state, summary = "failed", fmt.Sprintf("All %d changes failed", failed)
	case failed > 0:
		state, summary = "partial", fmt.Sprintf("%d of %d changes applied; %d failed", len(items)-failed, len(items), failed)
	}
	summary += ". Pangolin sessions already open are not ended through the Integration API; they last until Pangolin's own session expiry."
	finish(state, summary, items)
	if state == "failed" {
		return errors.New(summary)
	}
	return nil
}

// retry runs a change up to three times while Pangolin answers that a
// retry may help.
func retry(ctx context.Context, ev *RunEvidence, f func() error) error {
	wait := 300 * time.Millisecond
	var err error
	for ev.Attempts = 1; ev.Attempts <= 3; ev.Attempts++ {
		if err = f(); err == nil {
			return nil
		}
		var api *APIError
		if !errors.As(err, &api) || (api.Status != 429 && api.Status < 500) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait *= 2
	}
	ev.Attempts--
	return err
}

// addRole assigns a role, learning whether the edition supports several
// roles per person. It never falls back to replacing someone's roles.
func (m *Module) addRole(ctx context.Context, c *Client, connID string, it RoleItem, ev *RunEvidence) error {
	err := retry(ctx, ev, func() error {
		return c.Do(ctx, "POST", "/user/"+url.PathEscape(it.PangolinUserID)+"/add-role/"+strconv.Itoa(it.RoleID), nil, nil)
	})
	if isStatus(err, 404) {
		_, _ = m.DB.Exec(ctx, `INSERT INTO pangolin_role_settings(connection_id,multi_role) VALUES($1,'no') ON CONFLICT(connection_id) DO UPDATE SET multi_role='no'`, connID)
		if len(it.Before) > 0 {
			return errors.New("This Pangolin gives each person one role; assigning it would replace " + strings.Join(it.Before, ", ") + ". Review the plan again")
		}
		err = retry(ctx, ev, func() error {
			return c.Do(ctx, "POST", "/role/"+strconv.Itoa(it.RoleID)+"/add/"+url.PathEscape(it.PangolinUserID), nil, nil)
		})
	} else if err == nil {
		_, _ = m.DB.Exec(ctx, `INSERT INTO pangolin_role_settings(connection_id,multi_role) VALUES($1,'yes') ON CONFLICT(connection_id) DO UPDATE SET multi_role='yes'`, connID)
	}
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO pangolin_role_assignments(connection_id,pangolin_user_id,role_id,binding_id) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, connID, it.PangolinUserID, it.RoleID, it.BindingID)
	return err
}

// importGrant applies Pangolin role membership to a WeManageIt role it
// owns, never above operator and never lowering a role it did not grant.
func (m *Module) importGrant(ctx context.Context, it RoleItem) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var role, source string
	if err = tx.QueryRow(ctx, `SELECT role,role_source FROM users WHERE id::text=$1 FOR UPDATE`, it.UserID).Scan(&role, &source); err != nil {
		return err
	}
	owner := "pangolin:" + it.BindingID
	switch it.Action {
	case "grant":
		if rank(it.WMIRole) <= rank(role) || rank(it.WMIRole) > rank("operator") {
			return tx.Commit(ctx)
		}
		_, err = tx.Exec(ctx, `UPDATE users SET role=$2,role_source=$3,privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, it.UserID, it.WMIRole, owner)
	case "revoke":
		if source != owner {
			return tx.Commit(ctx)
		}
		_, err = tx.Exec(ctx, `UPDATE users SET role='viewer',role_source='default',privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, it.UserID)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('pangolin-import','auth.pangolin.'||$2::text,$1,$3)`, it.UserID, it.Action, it.Reason+" ("+it.Binding+")")
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (m *Module) listRoleRuns(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	runs, err := m.roleRuns(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load reconcile runs")
		return
	}
	platform.JSON(w, 200, runs)
}
