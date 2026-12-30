package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// API keys do not reach account security, with one exception: the keys of
// a service account a super administrator let manage access. Such a key
// changes groups, permissions and role templates, so that Terraform and
// Ansible can, and nothing else under /api/iam. It hands out only what its
// account holds itself, never reaches administrators, its own access or
// identity administration, and runs as a delegation, so every check on
// delegated callers holds for it.

const accessKeySchema = `
ALTER TABLE users ADD COLUMN IF NOT EXISTS manage_access boolean NOT NULL DEFAULT false;
`

// accessKeyRoutes is everything such a key reaches of what other keys do
// not.
var accessKeyRoutes = []Operation{
	{Method: "GET", Path: "/api/iam/catalog"},
	{Method: "GET", Path: "/api/iam/principals"},
	{Method: "GET", Path: "/api/iam/groups"},
	{Method: "POST", Path: "/api/iam/groups"},
	{Method: "PUT", Path: "/api/iam/groups/{id}"},
	{Method: "DELETE", Path: "/api/iam/groups/{id}"},
	{Method: "GET", Path: "/api/iam/groups/{id}/members"},
	{Method: "PUT", Path: "/api/iam/groups/{id}/members/{user}"},
	{Method: "DELETE", Path: "/api/iam/groups/{id}/members/{user}"},
	{Method: "GET", Path: "/api/iam/permissions"},
	{Method: "POST", Path: "/api/iam/permissions"},
	{Method: "DELETE", Path: "/api/iam/permissions/{id}"},
	{Method: "GET", Path: "/api/iam/roles"},
	{Method: "POST", Path: "/api/iam/roles"},
	{Method: "PUT", Path: "/api/iam/roles/{id}"},
	{Method: "DELETE", Path: "/api/iam/roles/{id}"},
	{Method: "POST", Path: "/api/iam/roles/{id}/assignments"},
	{Method: "DELETE", Path: "/api/iam/roles/{id}/assignments/{principal}"},
}

// accessKeyRoute reports whether a request is for one of them.
func accessKeyRoute(r *http.Request) bool {
	_, ok := findOperation(accessKeyRoutes, r.Method, r.URL.EscapedPath())
	return ok
}

// accessKey marks a request made with a key that manages access.
type accessKey struct{}

func byAccessKey(r *http.Request) bool {
	return r.Context().Value(accessKey{}) == true
}

// asAccessKey lets a key of a service account that manages access through
// to those routes, as a delegation. whole says that the key was made here
// and has its account's own role.
func (m *Module) asAccessKey(w http.ResponseWriter, r *http.Request, u platform.User, keyTenant int64, whole bool) (*http.Request, bool) {
	ctx := r.Context()
	var service, manages, super bool
	if err := m.DB.QueryRow(ctx, `SELECT kind='service',manage_access,super_admin FROM users WHERE id::text=$1`, u.ID).Scan(&service, &manages, &super); err != nil {
		platform.Error(w, 503, "Could not check the API key")
		return r, false
	}
	switch {
	case !service || !manages || super || tenant.ID(keyTenant) != tenant.Platform:
		platform.Error(w, 403, "Use a browser session for account security, or the key of a service account that manages groups and roles")
		return r, false
	case !whole:
		platform.Error(w, 403, "Groups and roles need a key with its service account's own role")
		return r, false
	case duplicateBodyKeys(r):
		platform.Error(w, 400, "Request body names a field more than once")
		return r, false
	case r.Method != http.MethodGet && m.touchesAdministrator(ctx, r):
		platform.Error(w, 403, "API keys do not reach administrators or the administrator role; use a browser session")
		return r, false
	}
	ctx = platform.WithDelegation(ctx, platform.Delegation{Grant: "key:access", Role: u.Role})
	u.Role = "admin"
	return r.WithContext(context.WithValue(platform.WithUser(ctx, u), accessKey{}, true)), true
}

// guardAccessManager lets only super administrators change a service
// account that manages access, or make keys for it.
func (m *Module) guardAccessManager(w http.ResponseWriter, r *http.Request, manages bool) bool {
	return !manages || m.guardSuperAdmin(w, r, "This service account's keys manage groups and roles; only super administrators change it or make keys for it")
}

// groupWithin refuses a delegated caller a group whose role is above their
// own, or whose rights and permissions they do not hold: whoever they put
// in it would get those.
func (m *Module) groupWithin(ctx context.Context, q querier, r *http.Request, groupID, role string) error {
	if d, ok := platform.DelegationFrom(ctx); !ok || m.isSuperAdmin(ctx, platform.CurrentUser(r).ID) {
		return nil
	} else if roleRank(role) > roleRank(d.Role) {
		return errors.New("You can only give a group a role up to your own")
	}
	if groupID == "" {
		return nil
	}
	rights, grants := []string{}, []Grant{}
	rows, err := q.Query(ctx, `SELECT r.rights,r.permissions FROM iam_role_assignments a JOIN iam_roles r ON r.id=a.role_id WHERE a.principal='group:'||$1 AND (a.expires_at IS NULL OR a.expires_at>now())
 UNION ALL SELECT '{}'::text[],jsonb_build_array(jsonb_build_object('kind',kind,'target',target,'level',level,'specific',specific)) FROM iam_permissions WHERE principal='group:'||$1 AND (expires_at IS NULL OR expires_at>now())`, groupID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var some []string
		var raw []byte
		if err := rows.Scan(&some, &raw); err != nil {
			return err
		}
		var given []Grant
		if err := json.Unmarshal(raw, &given); err != nil {
			return err
		}
		rights, grants = append(rights, some...), append(grants, given...)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return m.mayHandOut(r, rights, grants)
}

// managesGroup reports whether the caller manages the group in person.
func managesGroup(r *http.Request, g Group) bool {
	return !byAccessKey(r) && slices.ContainsFunc(g.Managers, func(u UserRef) bool { return u.ID == platform.CurrentUser(r).ID })
}

// AccessPrincipal is who a permission, a membership or a role template
// goes to.
type AccessPrincipal struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is person, service or group.
	Kind string `json:"kind"`
	// Principal is user:<id> or group:<id>.
	Principal string `json:"principal"`
}

// findPrincipal finds an account or group by its exact name, in any letter
// case, so that code can name people without listing the accounts.
func (m *Module) findPrincipal(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	name, group := strings.TrimSpace(r.URL.Query().Get("name")), false
	switch r.URL.Query().Get("kind") {
	case "", "user":
	case "group":
		group = true
	default:
		platform.Error(w, 400, "kind is user or group")
		return
	}
	if name == "" || len(name) > 320 {
		platform.Error(w, 400, "Name an account or group")
		return
	}
	query, prefix := `SELECT id::text,username,kind FROM users WHERE lower(username)=lower($1)`, "user:"
	if group {
		query, prefix = `SELECT id::text,name,'group' FROM iam_groups WHERE lower(name)=lower($1)`, "group:"
	}
	var out AccessPrincipal
	err := m.DB.QueryRow(r.Context(), query, name).Scan(&out.ID, &out.Name, &out.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Nothing has that name")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not look the name up")
		return
	}
	out.Principal = prefix + out.ID
	platform.JSON(w, 200, out)
}
