package auth

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// The access inspector answers the reverse question to a user's access
// explanation: who can perform an operation, or reach an automation
// workspace, and why. It uses the same decision as enforcement (Allows on
// the role Protect resolves for every HTTP, WebSocket, CLI and API-key
// request), so it cannot show access the server would refuse.

// Holder is someone with access, and where the access comes from.
type Holder struct {
	UserID   string     `json:"userId"`
	Username string     `json:"username"`
	Role     string     `json:"role"`
	Source   string     `json:"source"`
	Via      string     `json:"via"`
	Expires  *time.Time `json:"expires"`
	Status   string     `json:"status"`
	// Keys counts the person's API keys that can also call it.
	Keys int `json:"keys"`
}

// ResourceAccess lists who can use a resource.
type ResourceAccess struct {
	Resource string   `json:"resource"`
	Access   string   `json:"access"`
	Holders  []Holder `json:"holders"`
	// Blocked lists accounts whose role would allow it but whose status
	// (pending, disabled, suspended, expired) does not.
	Blocked []Holder `json:"blocked"`
	Notes   []string `json:"notes"`
}

// findOperation matches a method and a concrete path (escaped, as it came
// on the wire: see pathSegments) or a template against the catalog. Like
// the router, it picks the most specific entry whatever the catalog's
// order: at the first segment where two matches differ, a literal beats a
// parameter, which beats a trailing {rest...}. HEAD matches GET operations,
// as the router serves them.
func findOperation(ops []Operation, method, path string) (Operation, bool) {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	segments := pathSegments(path)
	var best Operation
	var bestRank []int
	for _, op := range ops {
		if op.Method != method {
			continue
		}
		if rank, ok := matchRank(op.Path, segments); ok && (bestRank == nil || moreSpecific(rank, bestRank)) {
			best, bestRank = op, rank
		}
	}
	return best, bestRank != nil
}

// MatchOperation is findOperation for other packages' tests and tools.
func MatchOperation(ops []Operation, method, path string) (Operation, bool) {
	return findOperation(ops, method, path)
}

// pathSegments splits an escaped path into its unescaped segments, so an
// encoded slash (%2F) stays inside its segment as it does for the router.
func pathSegments(path string) []string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if s, err := url.PathUnescape(p); err == nil {
			parts[i] = s
		}
	}
	return parts
}

func isParam(segment string) bool {
	return strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}")
}

func isRest(segment string) bool { return isParam(segment) && strings.HasSuffix(segment, "...}") }

// matchRank matches a template against path segments and ranks each
// template segment: 2 literal, 1 parameter, 0 the rest wildcard.
func matchRank(template string, path []string) ([]int, bool) {
	t := strings.Split(strings.Trim(template, "/"), "/")
	rest := len(t) > 0 && isRest(t[len(t)-1])
	if rest && len(path) < len(t)-1 || !rest && len(path) != len(t) {
		return nil, false
	}
	rank := make([]int, len(t))
	for i, seg := range t {
		switch {
		case rest && i == len(t)-1:
			rank[i] = 0
		case isParam(seg):
			rank[i] = 1
		case seg == path[i]:
			rank[i] = 2
		default:
			return nil, false
		}
	}
	return rank, true
}

// moreSpecific reports whether rank a beats rank b.
func moreSpecific(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return len(a) > len(b)
}

func (m *Module) resourceAccess(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	if ws := q.Get("workspace"); ws != "" {
		out, err := m.workspaceHolders(ctx, ws)
		if err != nil {
			platform.Error(w, 404, "Workspace not found")
			return
		}
		platform.JSON(w, 200, out)
		return
	}
	if m.Operations == nil {
		platform.Error(w, 503, "The operation catalog is unavailable")
		return
	}
	if q.Get("method") == "" {
		platform.JSON(w, 200, m.Operations())
		return
	}
	op, ok := findOperation(m.Operations(), strings.ToUpper(q.Get("method")), q.Get("path"))
	if !ok {
		platform.Error(w, 404, "No such operation")
		return
	}
	out := ResourceAccess{Resource: op.Method + " " + op.Path + " · " + op.Title, Access: op.Access, Holders: []Holder{}, Blocked: []Holder{}, Notes: []string{}}
	switch op.Access {
	case "public":
		out.Notes = append(out.Notes, "Anyone can call it without signing in.")
	case "session", "session-admin":
		out.Notes = append(out.Notes, "It needs a browser session: API keys and run tokens are refused.")
	}
	if strings.HasPrefix(op.Path, "/api/auth") || strings.HasPrefix(op.Path, "/api/users") || strings.HasPrefix(op.Path, "/api/me/") {
		out.Notes = append(out.Notes, "API keys can never call account and identity operations.")
	}
	rows, err := m.DB.Query(ctx, `SELECT u.id,u.username,u.role,u.role_source,u.status,u.expires_at,
 (SELECT count(*) FROM auth_api_keys k WHERE k.user_id=u.id AND k.expires_at>now() AND (CASE k.role WHEN 'admin' THEN 3 WHEN 'operator' THEN 2 ELSE 1 END)>=$1),
 COALESCE((SELECT p.name FROM auth_providers p WHERE 'provider:'||p.id::text=u.role_source),'')
 FROM users u ORDER BY u.username`, map[string]int{"operator": 2, "admin": 3, "session-admin": 3}[op.Access])
	if err != nil {
		platform.Error(w, 500, "Could not load users")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var h Holder
		var provider string
		if rows.Scan(&h.UserID, &h.Username, &h.Role, &h.Source, &h.Status, &h.Expires, &h.Keys, &provider) != nil {
			continue
		}
		if !Allows(h.Role, op.Access) {
			continue
		}
		h.Via = roleVia(h.Role, h.Source, provider)
		if op.Access == "session" || op.Access == "session-admin" {
			h.Keys = 0
		}
		if h.Status != "active" || (h.Expires != nil && h.Expires.Before(time.Now())) {
			out.Blocked = append(out.Blocked, h)
			continue
		}
		out.Holders = append(out.Holders, h)
	}
	platform.JSON(w, 200, out)
}

// roleVia says, in words, where a role comes from.
func roleVia(role, source, provider string) string {
	switch {
	case source == "manual":
		return role + " role set by an administrator"
	case source == "default":
		return "default " + role + " role"
	case strings.HasPrefix(source, "provider:"):
		if provider == "" {
			provider = "a removed provider"
		}
		return role + " role from " + provider + " role mappings"
	case strings.HasPrefix(source, "elevation:"):
		return role + " role from a temporary elevation"
	case strings.HasPrefix(source, "plugin:"):
		return role + " role granted by the " + pluginOf(source) + " plugin"
	case strings.HasPrefix(source, "group:"):
		return role + " role from a group"
	}
	return role + " role (" + source + ")"
}

func (m *Module) workspaceHolders(ctx context.Context, id string) (ResourceAccess, error) {
	out := ResourceAccess{Access: "workspace", Holders: []Holder{}, Blocked: []Holder{}, Notes: []string{"Instance administrators can manage every workspace."}}
	if !hasTable(ctx, m.DB, "workspaces") {
		return out, errNoWorkspace
	}
	var name string
	if err := m.DB.QueryRow(ctx, `SELECT name FROM workspaces WHERE id::text=$1`, id).Scan(&name); err != nil {
		return out, err
	}
	out.Resource = "Workspace " + name
	rows, err := m.DB.Query(ctx, `SELECT u.id,u.username,u.role,m.role,u.status,u.expires_at,COALESCE(p.name,''),g.provider_id IS NOT NULL,m.added_by FROM workspace_members m JOIN users u ON u.id=m.user_id
 LEFT JOIN auth_grants g ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id LEFT JOIN auth_providers p ON p.id=g.provider_id WHERE m.workspace_id::text=$1
 UNION ALL SELECT u.id,u.username,u.role,'member',u.status,u.expires_at,'group '||wg.name,false,'' FROM workspace_groups wg JOIN users u ON u.id=ANY(wg.members) WHERE wg.workspace_id::text=$1
 UNION ALL SELECT u.id,u.username,u.role,'admin',u.status,u.expires_at,'instance administrator',false,'' FROM users u WHERE u.role='admin'
 ORDER BY 2`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var h Holder
		var instance, from, addedBy string
		var mapped bool
		if rows.Scan(&h.UserID, &h.Username, &instance, &h.Role, &h.Status, &h.Expires, &from, &mapped, &addedBy) != nil {
			continue
		}
		switch {
		case mapped:
			h.Via, h.Source = "workspace "+h.Role+" from "+from+" role mappings", "provider"
		case strings.HasPrefix(from, "group ") || from == "instance administrator":
			h.Via, h.Source = from, "inherited"
		case addedBy == "invitation":
			h.Via, h.Source = "workspace "+h.Role+" from an invitation", "invitation"
		default:
			h.Via, h.Source = "direct workspace "+h.Role+" membership", "manual"
		}
		if h.Status != "active" || (h.Expires != nil && h.Expires.Before(time.Now())) {
			out.Blocked = append(out.Blocked, h)
		} else {
			out.Holders = append(out.Holders, h)
		}
	}
	sort.SliceStable(out.Holders, func(i, j int) bool { return out.Holders[i].Username < out.Holders[j].Username })
	return out, rows.Err()
}

type workspaceError string

func (e workspaceError) Error() string { return string(e) }

const errNoWorkspace = workspaceError("workspaces are unavailable")

// maintain runs each minute: it withdraws provider grants whose evidence
// has gone stale, and disables accounts whose expiry has passed.
func (m *Module) maintain(ctx context.Context) {
	_, _ = m.expireEntitlements(ctx)
	_ = m.expireAccounts(ctx)
	m.expireElevations(ctx)
	days := m.securityPolicy(ctx).HistoryDays
	_, _ = m.DB.Exec(ctx, `DELETE FROM auth_policy_history WHERE created_at<now()-make_interval(days=>$1)`, days)
	_, _ = m.DB.Exec(ctx, `DELETE FROM auth_devices WHERE last_seen<now()-interval '180 days'`)
}

// expireAccounts disables accounts past their expiry (contractors), and
// ends their sessions and keys. The administrator who invited them can
// re-enable and extend them.
func (m *Module) expireAccounts(ctx context.Context) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `UPDATE users SET status='disabled',auth_epoch=auth_epoch+1 WHERE status IN ('active','suspended') AND expires_at<now()
 AND (role<>'admin' OR EXISTS(SELECT 1 FROM users o WHERE o.role='admin' AND o.status='active' AND (o.expires_at IS NULL OR o.expires_at>now()))) RETURNING id`)
	if err != nil {
		return err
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
		for _, table := range []string{"sessions", "auth_api_keys", "auth_app_grants", "auth_challenges"} {
			if _, err = tx.Exec(ctx, "DELETE FROM "+table+" WHERE user_id=$1", id); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('lifecycle','user.expired',$1,'disabled at account expiry')`, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
