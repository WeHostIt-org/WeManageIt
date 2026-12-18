package docs

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Page properties (owner, review-by date and tags) and aliases.

// PropertiesInput sets a page's properties. Tags replace the page's tags;
// ownerId empty clears the owner, reviewBy empty clears the date.
type PropertiesInput struct {
	Tags     []string `json:"tags"`
	OwnerID  string   `json:"ownerId"`
	ReviewBy string   `json:"reviewBy"`
}

const maxTags = 20

var tagPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// cleanTags lowercases tags, turns spaces into hyphens, drops repeats and
// checks each.
func cleanTags(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.Trim(strings.Join(strings.Fields(strings.ToLower(t)), "-"), "-")
		if t == "" || seen[t] {
			continue
		}
		if !tagPattern.MatchString(t) {
			return nil, refuse(400, "A tag is up to 40 lowercase letters, digits and hyphens")
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > maxTags {
		return nil, refuse(400, fmt.Sprintf("A page has at most %d tags", maxTags))
	}
	sort.Strings(out)
	return out, nil
}

// putProperties sets a page's properties (Edit on the page).
func (m *Module) putProperties(w http.ResponseWriter, r *http.Request) {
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
	var in PropertiesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// People who do not administer the page make only themselves its owner
	// (or keep the owner it has).
	if in.OwnerID != "" && in.OwnerID != v.UserID && in.OwnerID != p.OwnerID && wd.level(p.ID) < Admin {
		platform.Error(w, 403, "Only administrators make someone else the owner; you may choose yourself")
		return
	}
	tags, err := cleanTags(in.Tags)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	ownerName := ""
	if in.OwnerID != "" {
		if ownerName, err = m.principalName(ctx, "user", in.OwnerID); err != nil {
			fail(w, err, "Page")
			return
		}
	}
	var review any
	if in.ReviewBy != "" {
		d, err := time.Parse("2006-01-02", in.ReviewBy)
		if err != nil || d.Year() < 2000 || d.Year() > 2100 {
			platform.Error(w, 400, "reviewBy is a date (YYYY-MM-DD) between 2000 and 2100")
			return
		}
		review = in.ReviewBy
	}
	var changed int64
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE docs_pages SET tags=$3,owner_id=$4,owner_name=$5,review_by=$6::date WHERE tenant_id=$1 AND id=$2 AND deleted_at IS NULL`, tenantOf(ctx), p.ID, tags, in.OwnerID, ownerName, review)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		changed = tag.RowsAffected()
		return indexPage(ctx, tx, tenantOf(ctx), p.ID)
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	if changed == 0 {
		platform.Error(w, 409, "The page was moved to the trash meanwhile")
		return
	}
	platform.Audit(m.DB, r, "docs.page.properties", p.ID, "success")
	_, p, err = m.pageWorld(ctx, v, p.ID, View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.JSON(w, 200, p)
}

// TagCount is a tag and how many pages the caller may read carry it.
type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// spaceTags lists the tags of the pages of a space the caller may read.
func (m *Module) spaceTags(w http.ResponseWriter, r *http.Request) {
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
	rows, err := m.DB.Query(ctx, `SELECT id::text,tags FROM docs_pages WHERE tenant_id=$1 AND space_id=$2 AND deleted_at IS NULL AND cardinality(tags)>0`, tenantOf(ctx), wd.space.ID)
	if err != nil {
		fail(w, err, "Tags")
		return
	}
	counts := map[string]int{}
	for rows.Next() {
		var id string
		var tags []string
		if rows.Scan(&id, &tags) != nil || wd.level(id) < View {
			continue
		}
		for _, t := range tags {
			counts[t]++
		}
	}
	rows.Close()
	out := []TagCount{}
	for t, n := range counts {
		out = append(out, TagCount{t, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Tag < out[j].Tag
	})
	platform.JSON(w, 200, out)
}

// Alias is another address of a page, chosen by people, which leads to it
// like an old address does.
//
// Whether an address may be an alias depends only on what its author can
// see, so adding one tells nothing about pages they cannot: several pages
// may hold an alias at the same address, and a page living there that the
// author cannot see does not stop it. Readers who may read the page living
// at the address reach that page; others follow the alias. People who can
// see both are told of the clash: Clash, on a page's own alias, is the page
// living at that address or another page's alias there; Of marks another
// page's alias at this page's own address (listed to its editors).
type Alias struct {
	Path  string      `json:"path"`
	Clash *LinkedPage `json:"clash,omitempty"`
	Of    *LinkedPage `json:"of,omitempty"`
}

// AliasInput names an alias.
type AliasInput struct {
	Path string `json:"path"`
}

const maxAliases = 20

// cleanAliasPath lowercases a path and checks it is slugs joined by "/",
// at most 10 deep.
func cleanAliasPath(p string) (string, error) {
	segs := strings.Split(strings.Trim(strings.ToLower(strings.TrimSpace(p)), "/"), "/")
	if len(segs) > 10 {
		return "", refuse(400, "An alias is at most 10 parts deep")
	}
	for _, s := range segs {
		if !slugPattern.MatchString(s) {
			return "", refuse(400, "An alias is lowercase letters, digits and hyphens, with parts joined by /")
		}
	}
	return strings.Join(segs, "/"), nil
}

func (m *Module) aliases(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wd, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	t := tenantOf(ctx)
	rows, err := m.DB.Query(ctx, `SELECT path FROM docs_redirects WHERE tenant_id=$1 AND page_id=$2 AND alias ORDER BY path`, t, p.ID)
	if err != nil {
		fail(w, err, "Aliases")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Alias, error) {
		var a Alias
		return a, row.Scan(&a.Path)
	})
	if err != nil {
		fail(w, err, "Aliases")
		return
	}
	// Clashes the caller can see: a page they may read living at one of
	// this page's aliases, or another page's alias they may read there.
	for i := range out {
		if at := livePageAt(wd, out[i].Path); at != "" && at != p.ID && wd.level(at) >= View {
			lp := linkedPage(wd, at)
			out[i].Clash = &lp
			continue
		}
		var others []string
		if rows, err := m.DB.Query(ctx, `SELECT page_id::text FROM docs_redirects WHERE tenant_id=$1 AND space_id=$2 AND path=$3 AND alias AND page_id<>$4 ORDER BY page_id LIMIT 20`, t, wd.space.ID, out[i].Path, p.ID); err == nil {
			others, _ = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		for _, o := range others {
			if n := wd.nodes[o]; n != nil && !n.Deleted && wd.level(o) >= View {
				lp := linkedPage(wd, o)
				out[i].Clash = &lp
				break
			}
		}
	}
	// Other pages' aliases at this page's own address, for its editors.
	if wd.level(p.ID) >= Edit {
		if rows, err := m.DB.Query(ctx, `SELECT page_id::text FROM docs_redirects WHERE tenant_id=$1 AND space_id=$2 AND path=$3 AND alias AND page_id<>$4 ORDER BY page_id LIMIT 20`, t, wd.space.ID, wd.path(p.ID), p.ID); err == nil {
			others, _ := pgx.CollectRows(rows, pgx.RowTo[string])
			for _, o := range others {
				if n := wd.nodes[o]; n != nil && !n.Deleted && wd.level(o) >= View {
					lp := linkedPage(wd, o)
					out = append(out, Alias{Path: wd.path(p.ID), Of: &lp})
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

// livePageAt is the live page at a path of a space, whoever may read it.
func livePageAt(wd *world, path string) string {
	children := wd.children()
	parent, found := "", ""
	for _, seg := range strings.Split(path, "/") {
		found = ""
		for _, id := range children[parent] {
			if n := wd.nodes[id]; !n.Deleted && n.Slug == seg {
				found = id
				break
			}
		}
		if found == "" {
			return ""
		}
		parent = found
	}
	return found
}

func linkedPage(wd *world, id string) LinkedPage {
	return LinkedPage{PageID: id, SpaceKey: wd.space.Key, SpaceName: wd.space.Name, Title: wd.nodes[id].Title, Path: wd.shownPath(id)}
}

// aliasTaken is the one answer for every address that cannot be an alias,
// so it tells nothing about pages the caller may not see.
const aliasTaken = "That address is not available; choose another"

func (m *Module) addAlias(w http.ResponseWriter, r *http.Request) {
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
	var in AliasInput
	if !platform.Decode(w, r, &in) {
		return
	}
	path, err := cleanAliasPath(in.Path)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	t := tenantOf(ctx)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := lockSpace(ctx, tx, wd.space.ID); err != nil {
			return err
		}
		// Read the tree again under the lock, with the caller's own rights:
		// an alias may not be an address that already leads somewhere for
		// them (a page they may read living there, or an alias or old
		// address of one). What they cannot see does not count.
		fresh, err := m.loadWorldWith(ctx, tx, v, wd.space.ID, false)
		if err != nil {
			return err
		}
		lw := m.newLinkWorlds(ctx, v)
		if lw.find(fresh, path) != "" {
			return refuse(409, aliasTaken)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM docs_redirects WHERE tenant_id=$1 AND page_id=$2 AND alias`, t, p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxAliases {
			return refuse(400, fmt.Sprintf("A page has at most %d aliases", maxAliases))
		}
		tag, err := tx.Exec(ctx, `INSERT INTO docs_redirects(space_id,tenant_id,path,page_id,alias) VALUES($1,$2,$3,$4,true) ON CONFLICT(space_id,path,page_id) DO UPDATE SET alias=true,created_at=now() WHERE NOT docs_redirects.alias`, wd.space.ID, t, path, p.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return refuse(409, aliasTaken)
		}
		return nil
	})
	if err != nil {
		fail(w, err, "Page")
		return
	}
	platform.Audit(m.DB, r, "docs.page.alias.create", p.ID, "success")
	platform.JSON(w, 201, Alias{Path: path})
}

func (m *Module) removeAlias(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, p, err := m.pageWorld(ctx, m.viewer(r), r.PathValue("id"), Edit)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	path, err := cleanAliasPath(r.URL.Query().Get("path"))
	if err != nil {
		fail(w, err, "Alias")
		return
	}
	tag, err := m.DB.Exec(ctx, `DELETE FROM docs_redirects WHERE tenant_id=$1 AND page_id=$2 AND path=$3 AND alias`, tenantOf(ctx), p.ID, path)
	if err != nil {
		fail(w, err, "Alias")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Alias not found")
		return
	}
	platform.Audit(m.DB, r, "docs.page.alias.delete", p.ID, "success")
	w.WriteHeader(204)
}
