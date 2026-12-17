package docs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Page is a page with its Markdown.
type Page struct {
	ID        string `json:"id"`
	SpaceID   string `json:"spaceId"`
	SpaceKey  string `json:"spaceKey"`
	SpaceName string `json:"spaceName"`
	ParentID  string `json:"parentId,omitempty"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	// Path is the page's address in its space: the slugs of the pages
	// above it and its own, joined by "/".
	Path string `json:"path"`
	// Revision counts saved versions; a save names the revision it was
	// made from and is refused when the page has moved on since.
	Revision      int        `json:"revision"`
	Position      int        `json:"position"`
	CreatedByName string     `json:"createdByName"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedByName string     `json:"updatedByName"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	DeletedAt     *time.Time `json:"deletedAt,omitempty"`
	// Access is the caller's level on the page: view, edit or admin.
	Access string `json:"access"`
	// Breadcrumbs are the pages above it the caller may read, top first.
	Breadcrumbs []Crumb `json:"breadcrumbs"`
	// HasDraft says the caller has an autosaved draft of it.
	HasDraft bool `json:"hasDraft"`
}

// Crumb is a page above another.
type Crumb struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"path"`
}

// TreeNode is a page in a space's tree, as the caller sees it: a page
// whose parent they may not read hangs from the nearest one they may.
type TreeNode struct {
	ID       string `json:"id"`
	ParentID string `json:"parentId,omitempty"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	Path     string `json:"path"`
	Position int    `json:"position"`
	Access   string `json:"access"`
}

// PageInput creates a page.
type PageInput struct {
	SpaceID  string `json:"spaceId"`
	ParentID string `json:"parentId"`
	Title    string `json:"title"`
	Slug     string `json:"slug"`
	Body     string `json:"body"`
}

// SaveInput saves a page: baseRevision is the revision the change was made
// from.
type SaveInput struct {
	Title        string `json:"title"`
	Slug         string `json:"slug"`
	Body         string `json:"body"`
	Note         string `json:"note"`
	BaseRevision int    `json:"baseRevision"`
}

// MoveInput moves a page under another (parentId empty for the top of the
// space), at position among its new siblings (0 first).
type MoveInput struct {
	ParentID string `json:"parentId"`
	Position int    `json:"position"`
}

// Conflict is the answer to a save made from an old revision: the page as
// it is now, so the editor can show both and let the person choose.
type Conflict struct {
	Error   string `json:"error"`
	Code    string `json:"code"`
	Current Page   `json:"current"`
}

const pageColumns = `id::text,space_id::text,COALESCE(parent_id::text,''),slug,title,body,revision,position,created_by_name,created_at,updated_by_name,updated_at,deleted_at`

func scanPage(row pgx.Row) (Page, error) {
	var p Page
	err := row.Scan(&p.ID, &p.SpaceID, &p.ParentID, &p.Slug, &p.Title, &p.Body, &p.Revision, &p.Position, &p.CreatedByName, &p.CreatedAt, &p.UpdatedByName, &p.UpdatedAt, &p.DeletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errNotFound
	}
	return p, err
}

// pageWorld loads a page of the caller's tenant with its space's rights.
// need is the level the caller must have; below View it answers
// errNotFound, so a page they may not read looks like no page. A page in
// the trash needs Edit (only people who may restore it see it).
func (m *Module) pageWorld(ctx context.Context, v Viewer, id string, need Level) (*world, Page, error) {
	if !uuidPattern.MatchString(id) {
		return nil, Page{}, errNotFound
	}
	p, err := scanPage(m.DB.QueryRow(ctx, `SELECT `+pageColumns+` FROM docs_pages WHERE tenant_id=$1 AND id=$2`, tenantOf(ctx), id))
	if err != nil {
		return nil, p, err
	}
	wd, err := m.loadWorld(ctx, v, p.SpaceID, false)
	if err != nil {
		return nil, p, err
	}
	level := wd.level(id)
	if level < View || (p.DeletedAt != nil && level < Edit) {
		return nil, p, errNotFound
	}
	if level < need {
		return nil, p, refuse(403, "You may only read this page")
	}
	wd.fill(&p)
	return wd, p, nil
}

// fill adds what the world knows to a page: its space, path, breadcrumbs
// and the caller's access.
func (w *world) fill(p *Page) {
	p.SpaceKey, p.SpaceName = w.space.Key, w.space.Name
	p.Path = w.path(p.ID)
	p.Access = w.level(p.ID).String()
	p.Breadcrumbs = []Crumb{}
	chain := w.chain(p.ID)
	for _, id := range chain[:max(len(chain)-1, 0)] {
		if w.level(id) >= View {
			p.Breadcrumbs = append(p.Breadcrumbs, Crumb{ID: id, Title: w.nodes[id].Title, Path: w.path(id)})
		}
	}
}

func (m *Module) settingsOrDefault(ctx context.Context) Settings {
	s, err := m.settings(ctx)
	if err != nil {
		return Settings{MaxPageKB: 1024, MaxImageMB: 5, AutosaveSeconds: 5}
	}
	return s
}

func (m *Module) checkContent(ctx context.Context, title, body string) error {
	if strings.TrimSpace(title) == "" || len([]rune(title)) > 200 {
		return refuse(400, "Give the page a title of at most 200 characters")
	}
	if limit := m.settingsOrDefault(ctx).MaxPageKB * 1024; len(body) > limit {
		return refuse(413, fmt.Sprintf("The page is larger than %d KB, the limit set in Docs settings", limit/1024))
	}
	if strings.ContainsRune(body, 0) || strings.ContainsRune(title, 0) {
		return refuse(400, "The page contains a NUL character")
	}
	return nil
}

func (m *Module) tree(w http.ResponseWriter, r *http.Request) {
	wd, err := m.loadWorld(r.Context(), m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	out := []TreeNode{}
	for id, n := range wd.nodes {
		if n.Deleted || wd.level(id) < View {
			continue
		}
		parent := ""
		chain := wd.chain(id)
		for i := len(chain) - 2; i >= 0; i-- {
			if wd.level(chain[i]) >= View && !wd.nodes[chain[i]].Deleted {
				parent = chain[i]
				break
			}
		}
		out = append(out, TreeNode{ID: id, ParentID: parent, Title: n.Title, Slug: n.Slug, Path: wd.path(id), Position: n.Position, Access: wd.level(id).String()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	platform.JSON(w, 200, out)
}

// Resolved is where a path leads.
type Resolved struct {
	PageID string `json:"pageId"`
	Path   string `json:"path"`
	// Redirected says the path is an old one, kept after a rename or move.
	Redirected bool `json:"redirected"`
}

// resolve finds the page a path names, following redirects. A page the
// caller may not read is not found, whichever way it is reached.
func (m *Module) resolve(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, err := m.loadWorld(ctx, m.viewer(r), r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	path := strings.Trim(r.URL.Query().Get("path"), "/")
	if path == "" || len(path) > 2000 {
		platform.Error(w, 404, "Page not found")
		return
	}
	parent := ""
	found := ""
	for _, seg := range strings.Split(path, "/") {
		found = ""
		for id, n := range wd.nodes {
			if !n.Deleted && n.ParentID == parent && n.Slug == seg {
				found = id
				break
			}
		}
		if found == "" {
			break
		}
		parent = found
	}
	if found != "" && wd.level(found) >= View {
		platform.JSON(w, 200, Resolved{PageID: found, Path: wd.path(found)})
		return
	}
	var to string
	if err := m.DB.QueryRow(ctx, `SELECT page_id::text FROM docs_redirects WHERE tenant_id=$1 AND space_id=$2 AND path=$3`, tenantOf(ctx), wd.space.ID, path).Scan(&to); err == nil {
		if n := wd.nodes[to]; n != nil && !n.Deleted && wd.level(to) >= View {
			platform.JSON(w, 200, Resolved{PageID: to, Path: wd.path(to), Redirected: true})
			return
		}
	}
	platform.Error(w, 404, "Page not found")
}

func (m *Module) getPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	_, p, err := m.pageWorld(ctx, v, r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM docs_drafts WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3)`, tenantOf(ctx), p.ID, v.UserID).Scan(&p.HasDraft)
	platform.JSON(w, 200, p)
}

// freeSlug is slug, or slug-2, slug-3… when a live sibling has it.
func (w *world) freeSlug(parent, slug, except string) string {
	taken := map[string]bool{}
	for id, n := range w.nodes {
		if !n.Deleted && n.ParentID == parent && id != except {
			taken[n.Slug] = true
		}
	}
	if !taken[slug] {
		return slug
	}
	for i := 2; ; i++ {
		suffix := fmt.Sprintf("-%d", i)
		base := slug
		if len(base)+len(suffix) > 80 {
			base = strings.Trim(base[:80-len(suffix)], "-")
		}
		if !taken[base+suffix] {
			return base + suffix
		}
	}
}

func (w *world) slugTaken(parent, slug, except string) bool {
	return w.freeSlug(parent, slug, except) != slug
}

func (m *Module) createPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in PageInput
	if !platform.Decode(w, r, &in) {
		return
	}
	v := m.viewer(r)
	wd, err := m.loadWorld(ctx, v, in.SpaceID, false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	if in.ParentID != "" {
		n := wd.nodes[in.ParentID]
		if n == nil || n.Deleted || wd.level(in.ParentID) < View {
			platform.Error(w, 404, "Parent page not found")
			return
		}
		if wd.level(in.ParentID) < Edit {
			platform.Error(w, 403, "You may not add pages under this page")
			return
		}
	} else if wd.spaceLevel() < Edit {
		platform.Error(w, 403, "You may not add pages at the top of this space")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if err := m.checkContent(ctx, in.Title, in.Body); err != nil {
		fail(w, err, "Page")
		return
	}
	if in.Slug == "" {
		in.Slug = wd.freeSlug(in.ParentID, Slugify(in.Title, 80), "")
	} else if !slugPattern.MatchString(in.Slug) {
		platform.Error(w, 400, "The slug is lowercase letters, digits and hyphens, at most 80")
		return
	} else if wd.slugTaken(in.ParentID, in.Slug, "") {
		platform.Error(w, 409, "Another page here already has the slug "+in.Slug)
		return
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	t := tenantOf(ctx)
	var parent any
	if in.ParentID != "" {
		parent = in.ParentID
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body,created_by,created_by_name,updated_by,updated_by_name)
 VALUES($1,$2,$3,$4,(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$2 AND space_id=$3 AND parent_id IS NOT DISTINCT FROM $4::uuid AND deleted_at IS NULL),$5,$6,$7,$8,$9,$8,$9)`,
			id, t, wd.space.ID, parent, in.Slug, in.Title, in.Body, u.ID, u.Username); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,author_id,author_name) VALUES($1,$2,1,'create',$3,$4,$5,$6,$7)`, id, t, in.Title, in.Slug, in.Body, u.ID, u.Username)
		return err
	})
	if uniqueViolation(err) {
		platform.Error(w, 409, "Another page here already has the slug "+in.Slug)
		return
	}
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.create", id, "success")
	_, p, err := m.pageWorld(ctx, v, id, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 201, p)
}

// recordRedirects keeps the current paths of pages that are about to move,
// so links to them still lead there.
func recordRedirects(ctx context.Context, tx pgx.Tx, wd *world, ids []string) error {
	for _, id := range ids {
		if n := wd.nodes[id]; n == nil || n.Deleted {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_redirects(space_id,tenant_id,path,page_id) VALUES($1,$2,$3,$4) ON CONFLICT(space_id,path) DO UPDATE SET page_id=EXCLUDED.page_id,created_at=now()`,
			wd.space.ID, tenantOf(ctx), wd.path(id), id); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) savePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	var in SaveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if err := m.checkContent(ctx, in.Title, in.Body); err != nil {
		fail(w, err, "Page")
		return
	}
	if in.Slug == "" {
		in.Slug = p.Slug
	}
	if !slugPattern.MatchString(in.Slug) {
		platform.Error(w, 400, "The slug is lowercase letters, digits and hyphens, at most 80")
		return
	}
	if len([]rune(in.Note)) > 300 {
		platform.Error(w, 400, "Keep the change note to 300 characters")
		return
	}
	if in.Slug != p.Slug && wd.slugTaken(p.ParentID, in.Slug, p.ID) {
		platform.Error(w, 409, "Another page here already has the slug "+in.Slug)
		return
	}
	u := platform.CurrentUser(r)
	t := tenantOf(ctx)
	var current Page
	conflict := false
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		cur, err := scanPage(tx.QueryRow(ctx, `SELECT `+pageColumns+` FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, t, p.ID))
		if err != nil {
			return err
		}
		if cur.Revision != in.BaseRevision {
			current, conflict = cur, true
			return nil
		}
		if cur.Title == in.Title && cur.Body == in.Body && cur.Slug == in.Slug {
			current = cur
			return nil
		}
		if in.Slug != cur.Slug {
			if err := recordRedirects(ctx, tx, wd, wd.subtree(p.ID)); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET title=$3,slug=$4,body=$5,revision=revision+1,updated_by=$6,updated_by_name=$7,updated_at=now() WHERE tenant_id=$1 AND id=$2`, t, p.ID, in.Title, in.Slug, in.Body, u.ID, u.Username); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'edit',$4,$5,$6,$7,$8,$9)`,
			p.ID, t, cur.Revision+1, in.Title, in.Slug, in.Body, strings.TrimSpace(in.Note), u.ID, u.Username); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM docs_drafts WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3`, t, p.ID, u.ID)
		return err
	})
	if uniqueViolation(err) {
		platform.Error(w, 409, "Another page here already has the slug "+in.Slug)
		return
	}
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if conflict {
		wd.fill(&current)
		platform.JSON(w, 409, Conflict{Error: fmt.Sprintf("%s saved this page while you were editing it (revision %d). Compare the two and choose what to keep.", current.UpdatedByName, current.Revision), Code: "conflict", Current: current})
		return
	}
	platform.Audit(m.DB, r, "docs.page.update", p.ID, "success")
	_, p, err = m.pageWorld(ctx, v, p.ID, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) movePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is in the trash; restore it first")
		return
	}
	var in MoveInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.ParentID != "" {
		n := wd.nodes[in.ParentID]
		if n == nil || n.Deleted || wd.level(in.ParentID) < View {
			platform.Error(w, 404, "Parent page not found")
			return
		}
		if wd.level(in.ParentID) < Edit {
			platform.Error(w, 403, "You may not add pages under that page")
			return
		}
		for _, id := range wd.subtree(p.ID) {
			if id == in.ParentID {
				platform.Error(w, 400, "A page cannot move under itself")
				return
			}
		}
	} else if wd.spaceLevel() < Edit {
		platform.Error(w, 403, "You may not add pages at the top of this space")
		return
	}
	moved := in.ParentID != p.ParentID
	if moved && wd.slugTaken(in.ParentID, p.Slug, p.ID) {
		platform.Error(w, 409, "A page there already has the slug "+p.Slug+"; rename one of them first")
		return
	}
	// The new order of the destination's live pages.
	var siblings []*node
	for id, n := range wd.nodes {
		if !n.Deleted && n.ParentID == in.ParentID && id != p.ID {
			siblings = append(siblings, n)
		}
	}
	sort.Slice(siblings, func(i, j int) bool {
		if siblings[i].Position != siblings[j].Position {
			return siblings[i].Position < siblings[j].Position
		}
		return siblings[i].ID < siblings[j].ID
	})
	pos := min(max(in.Position, 0), len(siblings))
	order := make([]string, 0, len(siblings)+1)
	for i, s := range siblings {
		if i == pos {
			order = append(order, p.ID)
		}
		order = append(order, s.ID)
	}
	if pos == len(siblings) {
		order = append(order, p.ID)
	}
	t := tenantOf(ctx)
	var parent any
	if in.ParentID != "" {
		parent = in.ParentID
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if moved {
			if err := recordRedirects(ctx, tx, wd, wd.subtree(p.ID)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE docs_pages SET parent_id=$3 WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL`, t, p.ID, parent); err != nil {
				return err
			}
		}
		for i, id := range order {
			if _, err := tx.Exec(ctx, `UPDATE docs_pages SET position=$3 WHERE tenant_id=$1 AND id=$2`, t, id, i); err != nil {
				return err
			}
		}
		return nil
	})
	if uniqueViolation(err) {
		platform.Error(w, 409, "A page there already has the slug "+p.Slug+"; rename one of them first")
		return
	}
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.move", p.ID, "success")
	_, p, err = m.pageWorld(ctx, v, p.ID, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 200, p)
}

// deletePage moves a page and every page under it to the trash. Nothing is
// removed; restoring the page brings them all back.
func (m *Module) deletePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt != nil {
		platform.Error(w, 409, "The page is already in the trash")
		return
	}
	// Every live page under it goes too, so a person needs edit on each.
	var ids []string
	for _, id := range wd.subtree(p.ID) {
		if n := wd.nodes[id]; n != nil && !n.Deleted {
			if wd.level(id) < Edit {
				platform.Error(w, 403, "A page under this one is not yours to delete; ask its administrators")
				return
			}
			ids = append(ids, id)
		}
	}
	batch := platform.ID()
	t := tenantOf(ctx)
	u := platform.CurrentUser(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE docs_pages SET deleted_at=now(),deleted_by=$3,deleted_batch=$4,deleted_root=(id=$5::uuid) WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL`, t, ids, u.Username, batch, p.ID)
		return err
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.delete", p.ID, "success")
	platform.JSON(w, 200, map[string]any{"pageId": p.ID, "pages": len(ids)})
}

// restorePage brings a page back from the trash with the pages deleted
// with it. Its parent may be gone: then it returns to the top of the
// space; its slug may be taken: then it gets a free one.
func (m *Module) restorePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if p.DeletedAt == nil {
		platform.Error(w, 409, "The page is not in the trash")
		return
	}
	t := tenantOf(ctx)
	var batch string
	var root bool
	if err := m.DB.QueryRow(ctx, `SELECT deleted_batch::text,deleted_root FROM docs_pages WHERE tenant_id=$1 AND id=$2`, t, p.ID).Scan(&batch, &root); err != nil {
		fail(w, err, "Page")
		return
	}
	if !root {
		platform.Error(w, 409, "This page was deleted with the page above it; restore that one")
		return
	}
	parent := p.ParentID
	if parent != "" {
		if n := wd.nodes[parent]; n == nil || n.Deleted {
			parent = ""
		}
	}
	slug := wd.freeSlug(parent, p.Slug, p.ID)
	var parentArg any
	if parent != "" {
		parentArg = parent
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET parent_id=$3,slug=$4,position=(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$1 AND space_id=$5 AND parent_id IS NOT DISTINCT FROM $3::uuid AND deleted_at IS NULL) WHERE tenant_id=$1 AND id=$2`, t, p.ID, parentArg, slug, wd.space.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE docs_pages SET deleted_at=NULL,deleted_by='',deleted_batch=NULL,deleted_root=false WHERE tenant_id=$1 AND deleted_batch::text=$2`, t, batch)
		return err
	})
	if uniqueViolation(err) {
		platform.Error(w, 409, "A page there already has the same slug; rename it and try again")
		return
	}
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.restore", p.ID, "success")
	_, p, err = m.pageWorld(ctx, v, p.ID, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 200, p)
}

// exportPage downloads a page as a Markdown file.
func (m *Module) exportPage(w http.ResponseWriter, r *http.Request) {
	_, p, err := m.pageWorld(r.Context(), m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+p.Slug+".md\"; filename*=UTF-8''"+url.PathEscape(p.Slug)+".md")
	_, _ = w.Write([]byte("# " + p.Title + "\n\n" + p.Body))
}
