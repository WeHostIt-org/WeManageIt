package proxmox

// WeManageIt's own access (PX5 review). Changes that would cut WeManageIt
// off are refused: disabling, expiring or regrouping the user its token
// belongs to, removing that user's, its groups' or its token's permission
// rows, and removing a group the user is in. ACL paths are compared in
// canonical form. A wide grant is any role that holds Permissions.Modify,
// User.Modify or Sys.Modify (or a built-in administrator role) on / or
// under /access, and adding a member to a group that holds one: it needs
// the typed name and a recent sign-in, which API keys and AI principals
// cannot give.

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
)

// widePrivileges make a role wide on / or /access.
var widePrivileges = []string{"Permissions.Modify", "User.Modify", "Sys.Modify"}

// canonicalACLPath cleans an ACL path: one leading slash, no trailing
// slash, no empty or dot segments. "" when it is not a path.
func canonicalACLPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return ""
	}
	c := path.Clean(p)
	if c != "/" && strings.HasSuffix(c, "/") {
		c = strings.TrimSuffix(c, "/")
	}
	if !pveACLPath.MatchString(c) {
		return ""
	}
	return c
}

// wideScope says whether a path is / or under /access.
func wideScope(p string) bool {
	return p == "/" || p == "/access" || strings.HasPrefix(p, "/access/")
}

// accessFacts is what the checks read from Proxmox.
type accessFacts struct {
	ownUser   string
	ownToken  string
	ownGroups []string
	wideRole  map[string]bool
	groupACL  map[string][]ACLEntry
}

// readAccessFacts reads the roles, the ACL and the own user's groups. An
// error means the checks cannot be made, so the change is refused.
func (m *Module) readAccessFacts(ctx context.Context, c *Client, cluster string) (accessFacts, error) {
	f := accessFacts{ownToken: m.ownToken(ctx, cluster), wideRole: map[string]bool{}, groupACL: map[string][]ACLEntry{}}
	f.ownUser, _, _ = strings.Cut(f.ownToken, "!")
	var roles []map[string]any
	if err := c.Get(ctx, "/access/roles", &roles); err != nil {
		return f, fmt.Errorf("could not read the roles: %w", err)
	}
	for _, v := range roles {
		id := field(v, "roleid")
		privs := strings.Split(field(v, "privs"), ",")
		if slices.Contains(wideRoles, id) || slices.ContainsFunc(widePrivileges, func(p string) bool { return slices.Contains(privs, p) }) {
			f.wideRole[id] = true
		}
	}
	var acl []map[string]any
	if err := c.Get(ctx, "/access/acl", &acl); err != nil {
		return f, fmt.Errorf("could not read the permissions: %w", err)
	}
	for _, v := range acl {
		if field(v, "type") == "group" {
			f.groupACL[field(v, "ugid")] = append(f.groupACL[field(v, "ugid")], ACLEntry{Path: canonicalACLPath(field(v, "path")), Type: "group", UGID: field(v, "ugid"), Role: field(v, "roleid")})
		}
	}
	if f.ownUser != "" {
		var u map[string]any
		if err := c.Get(ctx, "/access/users/"+url.PathEscape(f.ownUser), &u); err != nil {
			return f, fmt.Errorf("could not read WeManageIt's own user: %w", err)
		}
		f.ownGroups = splitGroups(u["groups"])
	}
	return f, nil
}

// splitGroups reads Proxmox's groups field: a list or a comma string.
func splitGroups(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []any:
		for _, g := range x {
			if s, ok := g.(string); ok && groupID.MatchString(s) {
				out = append(out, s)
			}
		}
	case string:
		for _, g := range strings.Split(x, ",") {
			if groupID.MatchString(g) {
				out = append(out, g)
			}
		}
	}
	slices.Sort(out)
	return out
}

// wideGrant says whether granting role on p is wide.
func (f accessFacts) wideGrant(role, p string) bool {
	return f.wideRole[role] && wideScope(p)
}

// wideGroup says whether a group holds a wide role on / or /access.
func (f accessFacts) wideGroup(g string) bool {
	for _, e := range f.groupACL[g] {
		if f.wideGrant(e.Role, e.Path) {
			return true
		}
	}
	return false
}

// ownACL says whether an ACL row is one WeManageIt's access rests on.
func (f accessFacts) ownACL(typ, ugid string) bool {
	switch typ {
	case "token":
		return ugid == f.ownToken
	case "user":
		return ugid == f.ownUser
	case "group":
		return slices.Contains(f.ownGroups, ugid)
	}
	return false
}
