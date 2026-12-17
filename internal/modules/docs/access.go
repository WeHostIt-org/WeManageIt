package docs

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Level is what a person may do with a space or a page.
type Level int

const (
	None Level = iota
	View
	Edit
	Admin
)

func (l Level) String() string {
	return [...]string{"none", "view", "edit", "admin"}[l]
}

func levelOf(access string) Level {
	switch access {
	case "view":
		return View
	case "edit":
		return Edit
	case "admin":
		return Admin
	}
	return None
}

// Viewer is the person whose rights are decided.
type Viewer struct {
	UserID string
	// Admin is an instance administrator, who administers every space of
	// the tenant.
	Admin  bool
	Groups map[string]bool
}

// Rule is one entry of a space's rights: a principal (everyone, a group or
// a person: Applies To) and an access (view, edit, admin or deny) on the
// whole space (PageID empty) or on a page and every page under it.
type Rule struct {
	ID            string `json:"id"`
	PageID        string `json:"pageId,omitempty"`
	PrincipalKind string `json:"principalKind"`
	PrincipalID   string `json:"principalId"`
	PrincipalName string `json:"principalName"`
	Access        string `json:"access"`
}

func (r Rule) matches(v Viewer) bool {
	switch r.PrincipalKind {
	case "everyone":
		return v.UserID != ""
	case "group":
		return v.Groups[r.PrincipalID]
	case "user":
		return r.PrincipalID != "" && r.PrincipalID == v.UserID
	}
	return false
}

// Evaluate decides a person's level on a space (chain empty) or on the
// last page of chain, the page's ancestors from the top down:
//
//  1. Instance administrators and the space's owner administer it.
//  2. A deny on the space for the person removes all access; an admin
//     rule on the space makes them a space administrator, whom page-level
//     denies do not reach (so a space always has someone who sees it all).
//  3. A deny on the page or any page above it removes all access.
//  4. Otherwise the highest of the space's visibility (internal and public
//     spaces are readable by everyone signed in) and every matching allow
//     on the space, the page and the pages above it: rights are inherited
//     down the tree.
func Evaluate(v Viewer, ownerID, visibility string, rules []Rule, chain []string) Level {
	if v.UserID == "" {
		return None
	}
	if v.Admin || (ownerID != "" && ownerID == v.UserID) {
		return Admin
	}
	onChain := map[string]bool{}
	for _, id := range chain {
		onChain[id] = true
	}
	level := None
	if visibility == "internal" || visibility == "public" {
		level = View
	}
	spaceAdmin, spaceDeny, pageDeny := false, false, false
	for _, r := range rules {
		if !r.matches(v) {
			continue
		}
		if r.PageID == "" {
			switch r.Access {
			case "deny":
				spaceDeny = true
			case "admin":
				spaceAdmin = true
			}
		} else if !onChain[r.PageID] {
			continue
		} else if r.Access == "deny" {
			pageDeny = true
		}
		if l := levelOf(r.Access); l > level {
			level = l
		}
	}
	switch {
	case spaceDeny:
		return None
	case spaceAdmin:
		return Admin
	case pageDeny:
		return None
	}
	return level
}

// viewer loads the caller's groups.
func (m *Module) viewer(r *http.Request) Viewer {
	u := platform.CurrentUser(r)
	v := Viewer{UserID: u.ID, Admin: u.Role == "admin", Groups: map[string]bool{}}
	if u.ID == "" {
		return v
	}
	rows, err := m.DB.Query(r.Context(), `SELECT group_id::text FROM iam_group_members WHERE user_id::text=$1`, u.ID)
	if err != nil {
		return v
	}
	defer rows.Close()
	for rows.Next() {
		var g string
		if rows.Scan(&g) == nil {
			v.Groups[g] = true
		}
	}
	return v
}

// spaceRow is a space as access checks need it.
type spaceRow struct {
	Space
	deleted bool
}

// node is a page of the tree as access checks need it.
type node struct {
	ID, ParentID, Slug, Title string
	Position                  int
	Deleted                   bool
}

// world is one space's rights and tree, loaded once per request, so many
// pages can be decided without more queries.
type world struct {
	v     Viewer
	space spaceRow
	rules []Rule
	nodes map[string]*node
	memo  map[string]Level
}

// loadWorld reads a space (by ID or key) with its rules and its page tree.
// A deleted space is found only when withDeleted is set.
func (m *Module) loadWorld(ctx context.Context, v Viewer, ref string, withDeleted bool) (*world, error) {
	s, err := m.spaceByRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	if s.deleted && !withDeleted {
		return nil, errNotFound
	}
	w := &world{v: v, space: s, nodes: map[string]*node{}, memo: map[string]Level{}}
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,COALESCE(page_id::text,''),principal_kind,principal_id,principal_name,access FROM docs_permissions WHERE tenant_id=$1 AND space_id=$2 ORDER BY created_at,id`, t, s.ID)
	if err != nil {
		return nil, err
	}
	w.rules, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rule, error) {
		var r Rule
		return r, row.Scan(&r.ID, &r.PageID, &r.PrincipalKind, &r.PrincipalID, &r.PrincipalName, &r.Access)
	})
	if err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text,COALESCE(parent_id::text,''),slug,title,position,deleted_at IS NOT NULL FROM docs_pages WHERE tenant_id=$1 AND space_id=$2`, t, s.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		n := &node{}
		if err := rows.Scan(&n.ID, &n.ParentID, &n.Slug, &n.Title, &n.Position, &n.Deleted); err != nil {
			return nil, err
		}
		w.nodes[n.ID] = n
	}
	return w, rows.Err()
}

// spaceLevel is the caller's level on the space itself.
func (w *world) spaceLevel() Level {
	return Evaluate(w.v, w.space.OwnerID, w.space.Visibility, w.rules, nil)
}

// chain is a page's ancestors and itself, from the top down.
func (w *world) chain(id string) []string {
	var out []string
	seen := map[string]bool{}
	for cur := id; cur != "" && !seen[cur]; {
		seen[cur] = true
		out = append([]string{cur}, out...)
		n := w.nodes[cur]
		if n == nil {
			break
		}
		cur = n.ParentID
	}
	return out
}

// level is the caller's level on a page.
func (w *world) level(id string) Level {
	if l, ok := w.memo[id]; ok {
		return l
	}
	l := Evaluate(w.v, w.space.OwnerID, w.space.Visibility, w.rules, w.chain(id))
	w.memo[id] = l
	return l
}

// path is a page's path in its space: its ancestors' slugs and its own.
func (w *world) path(id string) string {
	out := ""
	for _, c := range w.chain(id) {
		n := w.nodes[c]
		if n == nil {
			continue
		}
		if out != "" {
			out += "/"
		}
		out += n.Slug
	}
	return out
}

// subtree is a page and every page under it, live or not.
func (w *world) subtree(id string) []string {
	children := map[string][]string{}
	for _, n := range w.nodes {
		children[n.ParentID] = append(children[n.ParentID], n.ID)
	}
	out := []string{}
	var walk func(string)
	seen := map[string]bool{}
	walk = func(cur string) {
		if seen[cur] {
			return
		}
		seen[cur] = true
		out = append(out, cur)
		for _, c := range children[cur] {
			walk(c)
		}
	}
	walk(id)
	return out
}
