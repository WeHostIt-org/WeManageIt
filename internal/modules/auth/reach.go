package auth

import (
	"context"
	"net/http"
	"strings"

	"wemanageit/internal/platform"
)

// Authorized applies permissions and rights (see authorize) to requests
// that are already authenticated, such as the API calls MCP tools make on
// the client's behalf.
func (m *Module) Authorized(next http.Handler) http.Handler {
	return m.authorize(m.reaching(next))
}

// InProcess guards Core's API for calls made in process on someone's
// behalf (Docs, MCP, Flow nodes and the assistant): the tenant gate first,
// as for a request from outside, so a tenant's routes, suspension and
// policy apply to the inner operation too, then authorize, which keeps
// the caller's run caps and step-up rules.
func (m *Module) InProcess(next http.Handler) http.Handler {
	return m.tenantGated(m.Authorized(next))
}

// reaching gives the handlers below authorize the person's Reach.
func (m *Module) reaching(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(platform.WithReacher(r.Context(), m.Reach)))
	})
}

// LivePermits re-checks a live socket's person (see platform.LiveSocket):
// they are active and hold grant, either role:<role> (an active elevation
// counts) or what Permits accepts. Administrators, elevated ones included,
// hold every grant.
func (m *Module) LivePermits(ctx context.Context, userID, grant string) bool {
	var role, elevated string
	if err := m.DB.QueryRow(ctx, `SELECT u.role,COALESCE((SELECT e.role FROM auth_elevations e WHERE e.user_id=u.id AND e.state='active' AND e.expires_at>now() ORDER BY e.role='admin' DESC LIMIT 1),'')
 FROM users u WHERE u.id::text=$1 AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, userID).Scan(&role, &elevated); err != nil {
		return false
	}
	if roleRank(elevated) > roleRank(role) {
		role = elevated
	}
	if need, ok := strings.CutPrefix(grant, "role:"); ok {
		return need != "" && roleRank(role) >= roleRank(need)
	}
	if role == "admin" {
		return true
	}
	return m.Permits(ctx, userID, grant)
}

// Holdings is what one person holds, loaded once, for modules that decide
// many items themselves (the inventory): role, permission mode, rights,
// groups, and their explicit permissions on resources.
type Holdings struct {
	Admin       bool
	Resources   bool
	Transparent bool
	Rights      map[string]bool
	Groups      []string
	permit      func(kind, id, level string) bool
}

// Permit reports whether the person holds level (read, execute or write)
// on one resource through permissions, groups or role templates, whatever
// the mode.
func (a Holdings) Permit(kind, id, level string) bool {
	return a.permit != nil && a.permit(kind, id, level)
}

// AccessFor loads a person's Holdings.
func (m *Module) AccessFor(ctx context.Context, u platform.User) Holdings {
	policy := m.accessSettings(ctx)
	out := Holdings{Admin: u.Role == "admin", Resources: policy.Mode == "resources", Transparent: policy.Transparent, Rights: map[string]bool{}, Groups: []string{}}
	if u.ID == "" {
		return out
	}
	e, err := m.effectiveFor(ctx, u.ID)
	if err != nil {
		return out
	}
	for name := range e.Rights {
		out.Rights[name] = true
	}
	for _, p := range principalsOf(ctx, m.DB, u.ID) {
		if g, ok := strings.CutPrefix(p, "group:"); ok {
			out.Groups = append(out.Groups, g)
		}
	}
	seen := map[[3]string]bool{}
	out.permit = func(kind, id, level string) bool {
		if id == "" {
			return false
		}
		k := [3]string{kind, id, level}
		if ok, done := seen[k]; done {
			return ok
		}
		ok := m.permits(ctx, e, policy, resourceTarget{Kind: kind, ID: id, Level: level})
		seen[k] = ok
		return ok
	}
	return out
}

// Reach builds the platform.Reach of the person making r at level ("read",
// "execute:terminal"…). Administrators, requests a right covers and
// everyone outside resource mode reach everything; in resource mode the
// rest reach what their permissions allow, as authorize decides for one
// resource. It loads the person's permissions once, so a handler can filter
// many items with it.
func (m *Module) Reach(r *http.Request, level string) platform.Reach {
	all := func(string, string) bool { return true }
	ctx := r.Context()
	u := platform.CurrentUser(r)
	role := u.Role
	if d, raised := platform.DelegationFrom(ctx); raised {
		if strings.HasPrefix(d.Grant, "right:") {
			return all
		}
		role = d.Role
	}
	policy := m.accessSettings(ctx)
	if role == "admin" || policy.Mode != "resources" {
		return all
	}
	none := func(string, string) bool { return false }
	if u.ID == "" {
		return none
	}
	e, err := m.effectiveFor(ctx, u.ID)
	if err != nil {
		return none
	}
	// A right that covers this operation reaches every resource, as it
	// does in authorize (which raises the request only when the role is
	// short of the operation's).
	if m.Operations != nil {
		if op, ok := findOperation(m.operations(), r.Method, r.URL.EscapedPath()); ok {
			for name := range e.Rights {
				if right, ok := rightOf(name); ok && right.matches(op.Method, op.Path) {
					return all
				}
			}
		}
	}
	level, specific, _ := strings.Cut(level, ":")
	seen := map[[2]string]bool{}
	return func(kind, id string) bool {
		if id == "" {
			return false
		}
		key := [2]string{kind, id}
		if ok, done := seen[key]; done {
			return ok
		}
		ok := m.permits(ctx, e, policy, resourceTarget{Kind: kind, ID: id, Level: level, Specific: specific})
		seen[key] = ok
		return ok
	}
}
