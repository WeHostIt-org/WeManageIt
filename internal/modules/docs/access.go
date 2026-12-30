package docs

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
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

// restricted says a page is not for everyone who may read the space: the
// space is restricted, or a deny for anyone (everyone, a group or a person)
// is set on the space or on the page or a page above it. Rights in Docs
// only ever widen through allows, so a deny is the only way a page of an
// internal or public space narrows. Exports (for what leaves Core),
// Git sync, public sites and anything else that hands pages beyond Docs'
// own checks use this one function.
func (w *world) restricted(id string) bool {
	if w.space.Visibility != "internal" && w.space.Visibility != "public" {
		return true
	}
	if n := w.nodes[id]; n == nil || n.Deleted {
		return true
	}
	onChain := map[string]bool{}
	for _, c := range w.chain(id) {
		onChain[c] = true
	}
	for _, r := range w.rules {
		if r.Access == "deny" && (r.PageID == "" || onChain[r.PageID]) {
			return true
		}
	}
	return false
}

// administers says the person manages Docs here: an administrator on the
// platform, an Owner or Admin inside a tenant.
func administers(ctx context.Context, u platform.User) bool { return tenant.Manages(ctx, u.Role) }

// roleHere is the person's role as the settings' create role compares it.
func roleHere(ctx context.Context, u platform.User) string {
	if administers(ctx, u) {
		return "admin"
	}
	return u.Role
}

// groups and groupMembers are the groups rights may name: Core's own, and
// inside a tenant the groups its Owners and Admins made. Every query names
// the tenant.
const (
	groups       = `(SELECT id,name,tenant_id FROM iam_groups UNION ALL SELECT id,name,tenant_id FROM tenant_groups) docs_groups`
	groupMembers = `(SELECT group_id,user_id,tenant_id FROM iam_group_members UNION ALL SELECT x.group_id,x.user_id,g.tenant_id FROM tenant_group_members x JOIN tenant_groups g ON g.id=x.group_id) docs_group_members`
)

// audit records what was done in the trail of the caller's tenant. Confined
// work cannot write the trail, so it is written as the platform's work there.
func (m *Module) audit(r *http.Request, action, resource string, details ...any) {
	if tenant.Of(r.Context()) == tenant.Platform && len(details) == 0 {
		platform.Audit(m.DB, r, action, resource, "success")
		return
	}
	ctx, cancel := context.WithTimeout(tenant.With(tenant.AsPlatform(context.WithoutCancel(r.Context())), tenant.Of(r.Context())), 5*time.Second)
	defer cancel()
	var d any
	if len(details) > 0 {
		d = details[0]
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, resource, "success", d)); err != nil {
		slog.ErrorContext(ctx, "docs audit", "action", action, "error", err)
	}
}

// viewer loads the caller's groups.
func (m *Module) viewer(r *http.Request) Viewer {
	u := platform.CurrentUser(r)
	v := Viewer{UserID: u.ID, Admin: administers(r.Context(), u), Groups: map[string]bool{}}
	if u.ID == "" {
		return v
	}
	rows, err := m.DB.Query(r.Context(), `SELECT group_id::text FROM `+groupMembers+` WHERE tenant_id=$1 AND user_id::text=$2`, tenantOf(r.Context()), u.ID)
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

// maxDepth is how deep pages nest: a page and the pages above it are at
// most this many.
const maxDepth = 20

// world is one space's rights and tree, loaded once per request, so many
// pages can be decided without more queries. Levels, paths and depths are
// worked out once per page, from the top down, and remembered, so a whole
// tree costs time in proportion to its size, however deep it is.
type world struct {
	v     Viewer
	space spaceRow
	rules []Rule
	nodes map[string]*node
	// reach says the caller may see something in the space. When they may
	// not (a restricted space with no rule for them), its pages are not
	// loaded at all.
	reach bool
	// byPage is every rule by its page ("" for the space).
	byPage map[string][]Rule
	// root is what a page at the top of the space inherits; fixed is the
	// level of every page when the space alone decides (owner, instance
	// administrator, space administrator, space deny).
	root   inherit
	fixed  *Level
	memo   map[string]inherit
	paths  map[string]string
	depths map[string]int
	clear  map[string]bool
	kids   map[string][]string
}

// inherit is what a page passes to the pages under it: whether a deny for
// the caller reached it, and the highest allow so far.
type inherit struct {
	deny bool
	max  Level
}

// loadWorld reads a space (by ID or key) with its rules and its page tree.
// A deleted space is found only when withDeleted is set.
func (m *Module) loadWorld(ctx context.Context, v Viewer, ref string, withDeleted bool) (*world, error) {
	return m.loadWorldWith(ctx, m.DB, v, ref, withDeleted)
}

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (m *Module) loadWorldWith(ctx context.Context, q querier, v Viewer, ref string, withDeleted bool) (*world, error) {
	s, err := m.spaceByRefWith(ctx, q, ref)
	if err != nil {
		return nil, err
	}
	if s.deleted && !withDeleted {
		return nil, errNotFound
	}
	w := &world{v: v, space: s, nodes: map[string]*node{}}
	t := tenantOf(ctx)
	rows, err := q.Query(ctx, `SELECT id::text,COALESCE(page_id::text,''),principal_kind,principal_id,principal_name,access FROM docs_permissions WHERE tenant_id=$1 AND space_id=$2 ORDER BY created_at,id`, t, s.ID)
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
	w.prepare()
	if !w.reach {
		return w, nil
	}
	rows, err = q.Query(ctx, `SELECT id::text,COALESCE(parent_id::text,''),slug,title,position,deleted_at IS NOT NULL FROM docs_pages WHERE tenant_id=$1 AND space_id=$2`, t, s.ID)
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

// prepare indexes the rules and decides what the space alone decides, the
// same way Evaluate does.
func (w *world) prepare() {
	w.byPage = map[string][]Rule{}
	for _, r := range w.rules {
		w.byPage[r.PageID] = append(w.byPage[r.PageID], r)
	}
	w.reset()
	v := w.v
	set := func(l Level) { w.fixed = &l }
	switch {
	case v.UserID == "":
		set(None)
	case v.Admin || (w.space.OwnerID != "" && w.space.OwnerID == v.UserID):
		set(Admin)
	default:
		base := None
		if w.space.Visibility == "internal" || w.space.Visibility == "public" {
			base = View
		}
		deny, admin := false, false
		for _, r := range w.byPage[""] {
			if !r.matches(v) {
				continue
			}
			switch r.Access {
			case "deny":
				deny = true
			case "admin":
				admin = true
			}
			if l := levelOf(r.Access); l > base {
				base = l
			}
		}
		switch {
		case deny:
			set(None)
		case admin:
			set(Admin)
		}
		w.root = inherit{max: base}
	}
	if w.fixed != nil {
		w.reach = *w.fixed >= View
		return
	}
	w.reach = w.root.max >= View
	for _, r := range w.rules {
		if r.PageID != "" && r.Access != "deny" && r.matches(v) {
			w.reach = true
		}
	}
}

// reset forgets what was worked out from the tree.
func (w *world) reset() {
	w.memo, w.paths, w.depths, w.clear, w.kids = map[string]inherit{}, map[string]string{}, map[string]int{}, map[string]bool{}, nil
}

// spaceLevel is the caller's level on the space itself.
func (w *world) spaceLevel() Level {
	if w.fixed != nil {
		return *w.fixed
	}
	return w.root.max
}

// up is id and the pages above it, nearest first, stopping before the
// first page known already (known) and at a loop. stop is that known page.
func (w *world) up(id string, known func(string) bool) (ids []string, stop string) {
	seen := map[string]bool{}
	for cur := id; cur != "" && !seen[cur]; {
		if known != nil && known(cur) {
			return ids, cur
		}
		n := w.nodes[cur]
		if n == nil {
			return ids, ""
		}
		seen[cur] = true
		ids = append(ids, cur)
		cur = n.ParentID
	}
	return ids, ""
}

// chain is a page's ancestors and itself, from the top down.
func (w *world) chain(id string) []string {
	ids, _ := w.up(id, nil)
	if len(ids) == 0 {
		return []string{id}
	}
	for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
		ids[i], ids[j] = ids[j], ids[i]
	}
	return ids
}

func (w *world) state(id string) inherit {
	if s, ok := w.memo[id]; ok {
		return s
	}
	ids, stop := w.up(id, func(c string) bool { _, ok := w.memo[c]; return ok })
	cur := w.root
	if stop != "" {
		cur = w.memo[stop]
	}
	for i := len(ids) - 1; i >= 0; i-- {
		for _, r := range w.byPage[ids[i]] {
			if !r.matches(w.v) {
				continue
			}
			if r.Access == "deny" {
				cur.deny = true
			} else if l := levelOf(r.Access); l > cur.max {
				cur.max = l
			}
		}
		w.memo[ids[i]] = cur
	}
	if s, ok := w.memo[id]; ok {
		return s
	}
	return w.root
}

// level is the caller's level on a page.
func (w *world) level(id string) Level {
	if w.fixed != nil {
		return *w.fixed
	}
	s := w.state(id)
	if s.deny {
		return None
	}
	return s.max
}

// path is a page's path in its space: its ancestors' slugs and its own.
func (w *world) path(id string) string {
	if p, ok := w.paths[id]; ok {
		return p
	}
	ids, stop := w.up(id, func(c string) bool { _, ok := w.paths[c]; return ok })
	cur := ""
	if stop != "" {
		cur = w.paths[stop]
	}
	for i := len(ids) - 1; i >= 0; i-- {
		if cur != "" {
			cur += "/"
		}
		cur += w.nodes[ids[i]].Slug
		w.paths[ids[i]] = cur
	}
	return w.paths[id]
}

// depth is how many pages a page and the pages above it are (1 at the
// top; 0 for no page).
func (w *world) depth(id string) int {
	if d, ok := w.depths[id]; ok {
		return d
	}
	ids, stop := w.up(id, func(c string) bool { _, ok := w.depths[c]; return ok })
	cur := 0
	if stop != "" {
		cur = w.depths[stop]
	}
	for i := len(ids) - 1; i >= 0; i-- {
		cur++
		w.depths[ids[i]] = cur
	}
	return w.depths[id]
}

// aboveReadable says the caller may read every page above a page.
func (w *world) aboveReadable(id string) bool {
	n := w.nodes[id]
	if n == nil || n.ParentID == "" {
		return true
	}
	if c, ok := w.clear[id]; ok {
		return c
	}
	ids, stop := w.up(n.ParentID, func(c string) bool { _, ok := w.clear[c]; return ok })
	cur := true
	if stop != "" {
		cur = w.clear[stop] && w.level(stop) >= View
	}
	for i := len(ids) - 1; i >= 0; i-- {
		w.clear[ids[i]] = cur
		cur = cur && w.level(ids[i]) >= View
	}
	w.clear[id] = cur
	return cur
}

// shownPath is a page's path as the caller may see it: when a page above
// it is hidden from them, its ID instead, so no hidden slug shows.
// resolve takes either.
func (w *world) shownPath(id string) string {
	if w.aboveReadable(id) {
		return w.path(id)
	}
	return id
}

func (w *world) children() map[string][]string {
	if w.kids == nil {
		w.kids = map[string][]string{}
		for _, n := range w.nodes {
			w.kids[n.ParentID] = append(w.kids[n.ParentID], n.ID)
		}
	}
	return w.kids
}

// subtree is a page and every page under it, live or not.
func (w *world) subtree(id string) []string {
	children := w.children()
	out := []string{}
	seen := map[string]bool{}
	stack := []string{id}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		out = append(out, cur)
		stack = append(stack, children[cur]...)
	}
	return out
}

// height is how many levels a page's live subtree has (1 for a page with
// no live pages under it).
func (w *world) height(id string) int {
	top, h := w.depth(id), 1
	for _, c := range w.subtree(id) {
		if n := w.nodes[c]; n != nil && !n.Deleted {
			h = max(h, w.depth(c)-top+1)
		}
	}
	return h
}

// moved is the world as it would be with a page under another parent, to
// decide what a move would change.
func (w *world) moved(id, parent string) *world {
	c := *w
	c.nodes = make(map[string]*node, len(w.nodes))
	for k, n := range w.nodes {
		c.nodes[k] = n
	}
	if n := w.nodes[id]; n != nil {
		cp := *n
		cp.ParentID = parent
		cp.Deleted = false
		c.nodes[id] = &cp
	}
	c.reset()
	return &c
}

// inherited is every rule (for anyone) a page under parent would inherit
// from the pages above it, as a set.
func (w *world) inherited(parent string) map[string]bool {
	out := map[string]bool{}
	if parent == "" {
		return out
	}
	for _, id := range w.chain(parent) {
		for _, r := range w.byPage[id] {
			out[r.PrincipalKind+"|"+r.PrincipalID+"|"+r.Access] = true
		}
	}
	return out
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// placeLevel is the caller's level where pages would go: on the page
// parent, or on the space for its top.
func (w *world) placeLevel(parent string) Level {
	if parent == "" {
		return w.spaceLevel()
	}
	return w.level(parent)
}

// checkPlace decides whether the caller may put page id (with every page
// under it) under parent, coming from under from. When that changes the
// rights anyone inherits there, it needs Admin on the page and on the new
// place; and it may never give the caller more than they have now.
func (w *world) checkPlace(id, from, parent string) error {
	if !sameSet(w.inherited(from), w.inherited(parent)) {
		if w.level(id) < Admin || w.placeLevel(parent) < Admin {
			return refuse(403, "Moving the page there changes who may read or edit it, so it needs Admin on the page and on the new place")
		}
	}
	after := w.moved(id, parent)
	for _, c := range w.subtree(id) {
		if after.level(c) > w.level(c) {
			return refuse(403, "Moving the page there would give you more rights on it than you have now")
		}
	}
	return nil
}
