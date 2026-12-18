package docs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	// Tags, the owner and the review-by date (YYYY-MM-DD) are the page's
	// properties.
	Tags      []string `json:"tags"`
	OwnerID   string   `json:"ownerId,omitempty"`
	OwnerName string   `json:"ownerName,omitempty"`
	ReviewBy  string   `json:"reviewBy,omitempty"`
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
	// Template starts the page from a built-in template (templates.go)
	// when body is empty.
	Template string `json:"template"`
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

const pageColumns = `id::text,space_id::text,COALESCE(parent_id::text,''),slug,title,body,revision,position,created_by_name,created_at,updated_by_name,updated_at,deleted_at,tags,owner_id,owner_name,COALESCE(to_char(review_by,'YYYY-MM-DD'),'')`

func scanPage(row pgx.Row) (Page, error) {
	var p Page
	err := row.Scan(&p.ID, &p.SpaceID, &p.ParentID, &p.Slug, &p.Title, &p.Body, &p.Revision, &p.Position, &p.CreatedByName, &p.CreatedAt, &p.UpdatedByName, &p.UpdatedAt, &p.DeletedAt, &p.Tags, &p.OwnerID, &p.OwnerName, &p.ReviewBy)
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
	p.Path = w.shownPath(p.ID)
	p.Access = w.level(p.ID).String()
	p.Breadcrumbs = []Crumb{}
	chain := w.chain(p.ID)
	for _, id := range chain[:max(len(chain)-1, 0)] {
		if w.level(id) >= View {
			p.Breadcrumbs = append(p.Breadcrumbs, Crumb{ID: id, Title: w.nodes[id].Title, Path: w.shownPath(id)})
		}
	}
}

func (m *Module) settingsOrDefault(ctx context.Context) Settings {
	s, err := m.settings(ctx)
	if err != nil {
		return Settings{MaxPageKB: 1024, MaxImageMB: 5, MaxPageImagesMB: 50, MaxSpaceImagesMB: 1024, AutosaveSeconds: 5, SearchLanguage: "simple", TocMinHeadings: 3, FileTypes: defaultFileTypes, MaxFileMB: 25, SvgImages: true, OptimiseImages: true, MaxImageWidth: 2400, ScannerRequired: true, ScannerMaxMB: 25, UnscannedDownload: "restricted"}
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
	// Live blocks never refuse a page: a fence that is not one is an
	// ordinary code block, and a page shows its first maxLiveBlocks.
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
	shown := func(id string) bool {
		n := wd.nodes[id]
		return n != nil && !n.Deleted && wd.level(id) >= View
	}
	// hang is the nearest page above a page that the caller sees, worked
	// out once per page.
	hang := map[string]string{}
	for id, n := range wd.nodes {
		if !shown(id) {
			continue
		}
		ids, stop := wd.up(n.ParentID, func(c string) bool { _, ok := hang[c]; return ok || shown(c) })
		parent := ""
		if stop != "" {
			if shown(stop) {
				parent = stop
			} else {
				parent = hang[stop]
			}
		}
		for _, x := range ids {
			hang[x] = parent
		}
		out = append(out, TreeNode{ID: id, ParentID: parent, Title: n.Title, Slug: n.Slug, Path: wd.shownPath(id), Position: n.Position, Access: wd.level(id).String()})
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
	children := wd.children()
	for _, seg := range strings.Split(path, "/") {
		found = ""
		for _, id := range children[parent] {
			if n := wd.nodes[id]; !n.Deleted && n.Slug == seg {
				found = id
				break
			}
		}
		if found == "" {
			break
		}
		parent = found
	}
	// A page below one the caller may not read is addressed by its ID.
	if n := wd.nodes[path]; found == "" && n != nil && !n.Deleted {
		found = path
	}
	if found != "" && wd.level(found) >= View {
		platform.JSON(w, 200, Resolved{PageID: found, Path: wd.shownPath(found)})
		return
	}
	// No page the caller may read lives at the path: an alias or old
	// address there leads to the first page they may read (aliases first,
	// then the newest), whatever lives there that they cannot see.
	rows, err := m.DB.Query(ctx, `SELECT page_id::text FROM docs_redirects WHERE tenant_id=$1 AND space_id=$2 AND path=$3 ORDER BY alias DESC,created_at DESC,page_id LIMIT 100`, tenantOf(ctx), wd.space.ID, path)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	targets, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Page")
		return
	}
	for _, to := range targets {
		if n := wd.nodes[to]; n != nil && !n.Deleted && wd.level(to) >= View {
			platform.JSON(w, 200, Resolved{PageID: to, Path: wd.shownPath(to), Redirected: true})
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
	if !m.decodePage(w, r, &in) {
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
		if wd.depth(in.ParentID)+1 > maxDepth {
			platform.Error(w, 400, fmt.Sprintf("Pages nest at most %d deep; put this page higher up", maxDepth))
			return
		}
	} else if wd.spaceLevel() < Edit {
		platform.Error(w, 403, "You may not add pages at the top of this space")
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Template != "" && in.Body == "" {
		if in.Body, err = templateBody(in.Template); err != nil {
			fail(w, err, "Page")
			return
		}
	}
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
		platform.Error(w, 409, slugTaken)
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
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		if in.ParentID != "" {
			up, live, err := ancestry(ctx, tx, in.ParentID)
			if err != nil {
				return err
			}
			if !live {
				return refuse(409, "The page above was moved to the trash meanwhile; reload and try again")
			}
			if len(up)+1 > maxDepth {
				return refuse(400, fmt.Sprintf("Pages nest at most %d deep; put this page higher up", maxDepth))
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body,created_by,created_by_name,updated_by,updated_by_name)
 VALUES($1,$2,$3,$4,(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$2 AND space_id=$3 AND parent_id IS NOT DISTINCT FROM $4::uuid AND deleted_at IS NULL),$5,$6,$7,$8,$9,$8,$9)`,
			id, t, wd.space.ID, parent, in.Slug, in.Title, in.Body, u.ID, u.Username); err != nil {
			return err
		}
		if err := indexPage(ctx, tx, t, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,author_id,author_name) VALUES($1,$2,1,'create',$3,$4,$5,$6,$7)`, id, t, in.Title, in.Slug, in.Body, u.ID, u.Username); err != nil {
			return err
		}
		return refreshLinks(ctx, tx, t, wd.space.ID, id, in.Body)
	})
	if uniqueViolation(err) {
		platform.Error(w, 409, slugTaken)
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
		// One old address per path (the newest page to leave it); aliases at
		// the same path stay, and lead first.
		if _, err := tx.Exec(ctx, `WITH d AS (DELETE FROM docs_redirects WHERE tenant_id=$2 AND space_id=$1 AND path=$3 AND page_id<>$4 AND NOT alias)
 INSERT INTO docs_redirects(space_id,tenant_id,path,page_id) VALUES($1,$2,$3,$4) ON CONFLICT(space_id,path,page_id) DO UPDATE SET created_at=now() WHERE NOT docs_redirects.alias`,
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
	if !m.decodePage(w, r, &in) {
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
		platform.Error(w, 409, slugTaken)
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
		if err := indexPage(ctx, tx, t, p.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO docs_page_versions(page_id,tenant_id,revision,kind,title,slug,body,note,author_id,author_name) VALUES($1,$2,$3,'edit',$4,$5,$6,$7,$8,$9)`,
			p.ID, t, cur.Revision+1, in.Title, in.Slug, in.Body, strings.TrimSpace(in.Note), u.ID, u.Username); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM docs_drafts WHERE tenant_id=$1 AND page_id=$2 AND user_id=$3`, t, p.ID, u.ID); err != nil {
			return err
		}
		return refreshLinks(ctx, tx, t, wd.space.ID, p.ID, in.Body)
	})
	if uniqueViolation(err) {
		platform.Error(w, 409, slugTaken)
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
	wd2, p, err := m.pageWorld(ctx, v, p.ID, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	m.pageEdited(ctx, wd2, p.ID, p.Title, v.UserID, platform.CurrentUser(r).Username)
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
	if err := wd.checkTarget(p.ID, in.ParentID); err != nil {
		fail(w, err, "Parent page")
		return
	}
	moved := in.ParentID != p.ParentID
	if moved {
		if err := wd.checkPlace(p.ID, p.ParentID, in.ParentID); err != nil {
			fail(w, err, "Page")
			return
		}
		if wd.depth(in.ParentID)+wd.height(p.ID) > maxDepth {
			platform.Error(w, 400, fmt.Sprintf("Pages nest at most %d deep; choose a place higher up", maxDepth))
			return
		}
		if wd.slugTaken(in.ParentID, p.Slug, p.ID) {
			platform.Error(w, 409, slugTakenThere)
			return
		}
	}
	// The new order of the destination's live pages.
	var siblings []*node
	for _, id := range wd.children()[in.ParentID] {
		if n := wd.nodes[id]; !n.Deleted && id != p.ID {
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
		// Moves, new pages, deletes and restores of a space take turns, and
		// check again here what they decided on before: two moves at once
		// could otherwise hang two pages under each other.
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		var curParent string
		var live bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE(parent_id::text,''),deleted_at IS NULL FROM docs_pages WHERE tenant_id=$1 AND id=$2`, t, p.ID).Scan(&curParent, &live); err != nil {
			return err
		}
		if !live || curParent != p.ParentID {
			return refuse(409, "The page was moved or deleted meanwhile; reload and try again")
		}
		if moved {
			height, _, err := liveSubtree(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			above := 0
			if in.ParentID != "" {
				up, live, err := ancestry(ctx, tx, in.ParentID)
				if err != nil {
					return err
				}
				if !live {
					return refuse(409, "The new place was moved to the trash meanwhile; reload and try again")
				}
				for _, id := range up {
					if id == p.ID {
						return refuse(400, "A page cannot move under itself")
					}
				}
				above = len(up)
			}
			if above+height > maxDepth {
				return refuse(400, fmt.Sprintf("Pages nest at most %d deep; choose a place higher up", maxDepth))
			}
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
		platform.Error(w, 409, slugTakenThere)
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

// checkTarget decides whether the caller may put pages under parent ("" for
// the top of the space), and that page id is not parent or above it.
func (w *world) checkTarget(id, parent string) error {
	if parent == "" {
		if w.spaceLevel() < Edit {
			return refuse(403, "You may not add pages at the top of this space")
		}
		return nil
	}
	n := w.nodes[parent]
	if n == nil || n.Deleted || w.level(parent) < View {
		return errNotFound
	}
	if w.level(parent) < Edit {
		return refuse(403, "You may not add pages under that page")
	}
	for _, c := range w.chain(parent) {
		if c == id {
			return refuse(400, "A page cannot move under itself")
		}
	}
	return nil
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
				platform.Error(w, 403, "You may not delete this page with everything under it; ask the space's administrators")
				return
			}
			ids = append(ids, id)
		}
	}
	batch := platform.ID()
	t := tenantOf(ctx)
	u := platform.CurrentUser(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		// A page added or moved under it meanwhile was not checked above.
		_, live, err := liveSubtree(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if !sameIDs(live, ids) {
			return refuse(409, "The pages under this one changed meanwhile; reload and try again")
		}
		_, err = tx.Exec(ctx, `UPDATE docs_pages SET deleted_at=now(),deleted_by=$3,deleted_batch=$4,deleted_root=(id=$5::uuid) WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL`, t, ids, u.Username, batch, p.ID)
		return err
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.delete", p.ID, "success")
	platform.JSON(w, 200, map[string]any{"pageId": p.ID, "pages": len(ids)})
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]bool{}
	for _, x := range a {
		set[x] = true
	}
	for _, x := range b {
		if !set[x] {
			return false
		}
	}
	return true
}

// PageRestoreInput says where a page comes back from the trash. Empty, it
// returns where it was; that is refused while the page above it is in the
// trash too, since the page would leave that page's rights.
type PageRestoreInput struct {
	// WithParents brings back the pages above it from the trash as well.
	WithParents bool `json:"withParents"`
	// ParentID, when given, is a new place for it ("" for the top of the
	// space). Moving it out from under its old page follows the rules of a
	// move.
	ParentID *string `json:"parentId"`
}

// batchOf is the pages deleted together with a deleted page, as the trash
// keeps them.
func (m *Module) batchOf(ctx context.Context, q querier, batch string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT id::text FROM docs_pages WHERE tenant_id=$1 AND deleted_batch::text=$2`, tenantOf(ctx), batch)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// mayRestore is the right to bring a batch back: Edit on every page of it,
// as deleting it needed. The trash lists exactly what this allows.
func (w *world) mayRestore(ids []string) bool {
	for _, id := range ids {
		if w.level(id) < Edit {
			return false
		}
	}
	return len(ids) > 0
}

// restorePage brings a page back from the trash with the pages deleted
// with it, where it was, or with the pages above it, or at a new place.
// Its slug may be taken: then it gets a free one.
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
	own, err := m.batchOf(ctx, m.DB, batch)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if !wd.mayRestore(own) {
		platform.Error(w, 403, "You may not restore this page with everything deleted with it; ask the space's administrators")
		return
	}
	var in PageRestoreInput
	if !decodeOptional(w, r, &in) {
		return
	}
	parentGone := false
	if p.ParentID != "" {
		n := wd.nodes[p.ParentID]
		parentGone = n == nil || n.Deleted
	}
	// place is the page that returns under target: this one, or with its
	// parents the highest page above it that was in the trash.
	place, target := p.ID, p.ParentID
	batches := []string{batch}
	restored := own
	switch {
	case in.ParentID != nil:
		target = *in.ParentID
		if err := wd.checkTarget(p.ID, target); err != nil {
			fail(w, err, "Parent page")
			return
		}
		if target != p.ParentID {
			if err := wd.checkPlace(p.ID, p.ParentID, target); err != nil {
				fail(w, err, "Page")
				return
			}
		}
		after := wd.moved(p.ID, target)
		for _, id := range own {
			if after.depth(id) > maxDepth {
				platform.Error(w, 400, fmt.Sprintf("Pages nest at most %d deep; choose a place higher up", maxDepth))
				return
			}
		}
	case parentGone && in.WithParents:
		var above []string
		for cur := p.ParentID; cur != ""; {
			n := wd.nodes[cur]
			if n == nil || !n.Deleted {
				break
			}
			above = append(above, cur)
			place, target = cur, n.ParentID
			cur = n.ParentID
		}
		if len(above) == 0 {
			platform.Error(w, 409, "The page above it cannot be restored; choose a new place for this page")
			return
		}
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT deleted_batch::text FROM docs_pages WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND deleted_batch IS NOT NULL`, t, above)
		if err != nil {
			fail(w, err, "Page")
			return
		}
		more, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			fail(w, err, "Page")
			return
		}
		for _, b := range more {
			ids, err := m.batchOf(ctx, m.DB, b)
			if err != nil {
				fail(w, err, "Page")
				return
			}
			if !wd.mayRestore(ids) {
				platform.Error(w, 403, "You may not restore the pages above it; ask the space's administrators")
				return
			}
			batches = append(batches, b)
			restored = append(restored, ids...)
		}
		if target != "" && wd.nodes[target] == nil {
			target = ""
		}
	case parentGone:
		platform.JSON(w, 409, map[string]string{"error": "The page above it is in the trash too. Restore it with the pages above it, or choose a new place for it.", "code": "parent_in_trash"})
		return
	}
	if in.ParentID == nil {
		for _, id := range restored {
			if wd.depth(id) > maxDepth {
				platform.Error(w, 400, fmt.Sprintf("Pages nest at most %d deep; choose a place higher up for this page", maxDepth))
				return
			}
		}
	}
	slug := wd.freeSlug(target, wd.nodes[place].Slug, place)
	var parentArg any
	if target != "" {
		parentArg = target
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		var still bool
		if err := tx.QueryRow(ctx, `SELECT deleted_batch::text=$3 AND deleted_root FROM docs_pages WHERE tenant_id=$1 AND id=$2`, t, p.ID, batch).Scan(&still); err != nil || !still {
			return refuse(409, "The page was restored or changed meanwhile; reload and try again")
		}
		if target != "" {
			up, live, err := ancestry(ctx, tx, target)
			if err != nil {
				return err
			}
			if !live {
				return refuse(409, "The place it returns to was moved to the trash meanwhile; reload and try again")
			}
			for _, id := range up {
				if id == p.ID {
					return refuse(400, "A page cannot move under itself")
				}
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE docs_pages SET parent_id=$3,slug=$4,position=(SELECT COALESCE(max(position)+1,0) FROM docs_pages WHERE tenant_id=$1 AND space_id=$5 AND parent_id IS NOT DISTINCT FROM $3::uuid AND deleted_at IS NULL) WHERE tenant_id=$1 AND id=$2`, t, place, parentArg, slug, wd.space.ID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE docs_pages SET deleted_at=NULL,deleted_by='',deleted_batch=NULL,deleted_root=false WHERE tenant_id=$1 AND deleted_batch::text=ANY($2) RETURNING id::text`, t, batches)
		if err != nil {
			return err
		}
		back, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		// The pages are back: their links count again as they are now
		// written (read one page at a time).
		for _, id := range back {
			var body string
			if err := tx.QueryRow(ctx, `SELECT body FROM docs_pages WHERE tenant_id=$1 AND id=$2`, t, id).Scan(&body); err != nil {
				return err
			}
			if err := refreshLinks(ctx, tx, t, wd.space.ID, id, body); err != nil {
				return err
			}
		}
		return nil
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

// lockSpace makes the space's tree changes take turns until the
// transaction ends.
func lockSpace(ctx context.Context, tx pgx.Tx, space string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('wmi.docs.space:'||$1::text,0))`, space)
	return err
}

// ancestry reads a page and the pages above it, nearest first, and whether
// all of them are live, as the transaction sees them.
func ancestry(ctx context.Context, tx pgx.Tx, id string) ([]string, bool, error) {
	rows, err := tx.Query(ctx, `WITH RECURSIVE up(id,parent_id,live,n) AS (
 SELECT id,parent_id,deleted_at IS NULL,1 FROM docs_pages WHERE tenant_id=$1 AND id=$2
 UNION ALL SELECT p.id,p.parent_id,p.deleted_at IS NULL,up.n+1 FROM docs_pages p JOIN up ON p.id=up.parent_id WHERE p.tenant_id=$1 AND up.n<100)
 SELECT id::text,live FROM up ORDER BY n`, tenantOf(ctx), id)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var ids []string
	all := true
	for rows.Next() {
		var x string
		var live bool
		if err := rows.Scan(&x, &live); err != nil {
			return nil, false, err
		}
		ids = append(ids, x)
		all = all && live
	}
	return ids, all && len(ids) > 0, rows.Err()
}

// liveSubtree reads a live page and the live pages under it, and how many
// levels they are, as the transaction sees them.
func liveSubtree(ctx context.Context, tx pgx.Tx, id string) (int, []string, error) {
	rows, err := tx.Query(ctx, `WITH RECURSIVE down(id,n) AS (
 SELECT id,1 FROM docs_pages WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL
 UNION ALL SELECT p.id,down.n+1 FROM docs_pages p JOIN down ON p.parent_id=down.id WHERE p.tenant_id=$1 AND p.deleted_at IS NULL AND down.n<100)
 SELECT id::text,n FROM down`, tenantOf(ctx), id)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	height := 0
	var ids []string
	for rows.Next() {
		var x string
		var n int
		if err := rows.Scan(&x, &n); err != nil {
			return 0, nil, err
		}
		ids = append(ids, x)
		height = max(height, n)
	}
	return height, ids, rows.Err()
}

const (
	slugTaken      = "That slug is not available here; choose another"
	slugTakenThere = "The page's slug is not available there; rename the page first"
)

// decodePage reads a body that carries a page, which may be as large as
// the page limit allows even after JSON escaping, with the same rules as
// platform.Decode.
func (m *Module) decodePage(w http.ResponseWriter, r *http.Request, v any) bool {
	kb := m.settingsOrDefault(r.Context()).MaxPageKB
	buf, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(kb)*1024*6+64<<10))
	if err != nil {
		platform.Error(w, 413, fmt.Sprintf("The page is larger than %d KB, the limit set in Docs settings", kb))
		return false
	}
	if platform.DuplicateKeys(buf) {
		platform.Error(w, 400, "Request body names a field more than once")
		return false
	}
	d := json.NewDecoder(bytes.NewReader(buf))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		platform.Error(w, 400, "Invalid request body")
		return false
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		platform.Error(w, 400, "Expected one JSON object")
		return false
	}
	return true
}

// decodeOptional reads a small JSON body that may be left out.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	buf, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		platform.Error(w, 400, "Invalid request body")
		return false
	}
	if len(bytes.TrimSpace(buf)) == 0 {
		return true
	}
	r.Body = io.NopCloser(bytes.NewReader(buf))
	return platform.Decode(w, r, v)
}

// exportPage downloads a page as a Markdown file.
func (m *Module) exportPage(w http.ResponseWriter, r *http.Request) {
	wd, p, err := m.pageWorld(r.Context(), m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if f := r.URL.Query().Get("format"); f != "" && f != "markdown" {
		if p.DeletedAt != nil {
			platform.Error(w, 409, "The page is in the trash; restore it first")
			return
		}
		m.exportPageAs(w, r, wd, p, f)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+p.Slug+".md\"; filename*=UTF-8''"+url.PathEscape(p.Slug)+".md")
	_, _ = w.Write([]byte("# " + p.Title + "\n\n" + p.Body))
}
