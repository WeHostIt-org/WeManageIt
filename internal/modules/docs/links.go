package docs

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// Links between pages. Every save records the page links a page's text
// holds, as written (docs_links), and they are resolved when asked, from
// where the pages are then, the way the page view resolves them: a plain
// or ../ link from the page's folder, ./ from the page itself, / from the
// top of the space, and #docs/<space>/<path> to a page of any space.
// Backlinks and the broken-link check list only pages the caller may read,
// and treat a page they may not read as no page, so neither tells them
// anything about pages hidden from them.

const (
	// maxLinksPerPage is how many links of a page are recorded.
	maxLinksPerPage = 500
	// maxCandidates bounds the links read to find a page's backlinks.
	maxCandidates = 5000
	// maxReported bounds the broken links reported for a space.
	maxReported = 1000
)

var (
	fencePattern = regexp.MustCompile("^\\s{0,3}(```|~~~)")
	codeSpan     = regexp.MustCompile("`+[^`]*`+")
	schemePrefix = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// pageLinks reads the page links in a page's Markdown: inline links (not
// images) outside code, other than to the web, to headings on the same
// page or to attachments.
func pageLinks(body string) []string {
	seen := map[string]bool{}
	out := []string{}
	fence := ""
	for _, line := range strings.Split(body, "\n") {
		if m := fencePattern.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case fence == m[1]:
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		line = codeSpan.ReplaceAllString(line, "")
		// open is the last "[" seen: the link text's opening bracket, which
		// decides whether it is an image. Kept as the line is read, so a
		// line costs time in proportion to its length.
		open := -1
		for i := 0; i+1 < len(line) && len(out) < maxLinksPerPage; i++ {
			if line[i] == '[' {
				open = i
			}
			if line[i] != ']' || line[i+1] != '(' {
				continue
			}
			if open > 0 && line[open-1] == '!' {
				continue
			}
			href, end := linkDest(line, i+2)
			i = end
			if !isPageLink(href) || seen[href] {
				continue
			}
			seen[href] = true
			out = append(out, href)
		}
	}
	return out
}

// linkDest reads a link's destination from s at i (after "("): <...> or up
// to the first space or the closing parenthesis, parentheses balanced.
func linkDest(s string, i int) (string, int) {
	for i < len(s) && s[i] == ' ' {
		i++
	}
	if i < len(s) && s[i] == '<' {
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			return "", i
		}
		return s[i+1 : i+j], i + j
	}
	depth, start := 0, i
	for ; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return s[start:i], i
			}
			depth--
		case ' ':
			if depth == 0 {
				return s[start:i], i
			}
		}
	}
	return s[start:i], i
}

func isPageLink(h string) bool {
	switch {
	case h == "" || len(h) > 2000 || strings.ContainsAny(h, "\x00\\"):
		return false
	case strings.HasPrefix(h, "#docs/"):
		// A space's own address is not a page.
		rest, _, _ := strings.Cut(strings.TrimPrefix(h, "#docs/"), "?")
		return strings.Trim(rest[strings.IndexByte(rest+"/", '/'):], "/") != ""
	case strings.HasPrefix(h, "#"), strings.HasPrefix(h, "//"), strings.HasPrefix(h, "/api/"):
		return false
	case schemePrefix.MatchString(h):
		return false
	}
	return true
}

// linkPath splits a link into the space it names ("" for the page's own)
// and its path part, without the heading.
func linkPath(h string) (space, p string) {
	if rest, ok := strings.CutPrefix(h, "#docs/"); ok {
		rest, _, _ = strings.Cut(rest, "?")
		segs := strings.Split(rest, "/")
		for i, s := range segs {
			if u, err := url.PathUnescape(s); err == nil {
				segs[i] = u
			}
		}
		return segs[0], "/" + strings.Join(segs[1:], "/")
	}
	p, _, _ = strings.Cut(h, "#")
	return "", p
}

// lastSegment is the last page slug a link names, which narrows the links
// that may lead to a page ("" when it ends in . or ..).
func lastSegment(h string) string {
	_, p := linkPath(h)
	segs := strings.Split(strings.Trim(p, "/"), "/")
	s := strings.TrimSuffix(strings.ToLower(segs[len(segs)-1]), ".md")
	if s == "." || s == ".." {
		return ""
	}
	return s
}

// resolveRel resolves a link written on the page at from, as the web's
// resolvePath does; ok is false when it climbs above the space.
func resolveRel(from, link string) (string, bool) {
	absolute := strings.HasPrefix(link, "/")
	base := []string{}
	if !absolute {
		for _, s := range strings.Split(from, "/") {
			if s != "" {
				base = append(base, s)
			}
		}
		if !strings.HasPrefix(link, "./") && len(base) > 0 {
			base = base[:len(base)-1]
		}
	}
	out := base
	for _, seg := range strings.Split(link, "/") {
		switch seg {
		case "", ".":
		case "..":
			if len(out) == 0 {
				return "", false
			}
			out = out[:len(out)-1]
		default:
			if len(seg) > 3 && strings.EqualFold(seg[len(seg)-3:], ".md") {
				seg = seg[:len(seg)-3]
			}
			out = append(out, seg)
		}
	}
	return strings.Join(out, "/"), true
}

// refreshLinks records a page's links after its text changed.
func refreshLinks(ctx context.Context, tx pgx.Tx, t int64, space, page, body string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM docs_links WHERE tenant_id=$1 AND page_id=$2`, t, page); err != nil {
		return err
	}
	links := pageLinks(body)
	if len(links) == 0 {
		return nil
	}
	segs := make([]string, len(links))
	for i, h := range links {
		segs[i] = lastSegment(h)
	}
	_, err := tx.Exec(ctx, `INSERT INTO docs_links(tenant_id,page_id,space_id,href,last_seg) SELECT $1,$2,$3,h,s FROM unnest($4::text[],$5::text[]) AS x(h,s)`, t, page, space, links, segs)
	return err
}

// linkWorlds resolves links across spaces for one request: each space's
// rights, tree and old addresses are loaded once.
type linkWorlds struct {
	m      *Module
	ctx    context.Context
	v      Viewer
	worlds map[string]*world
	// redirs are each space's aliases and old addresses: the pages each
	// path leads to, aliases first, then the newest.
	redirs map[string]map[string][]string
	// slugs indexes each space's live pages by parent and slug, so a link
	// is resolved in time proportional to its length.
	slugs map[string]map[string]string
	// loads counts the spaces loaded; links naming more spaces than
	// maxLinkSpaces lead nowhere, so a page of made-up space keys costs
	// little.
	loads int
}

const (
	maxLinkSpaces = 50
	// maxLinkRows bounds the links one check reads.
	maxLinkRows = 20000
)

func (m *Module) newLinkWorlds(ctx context.Context, v Viewer) *linkWorlds {
	return &linkWorlds{m: m, ctx: ctx, v: v, worlds: map[string]*world{}, redirs: map[string]map[string][]string{}, slugs: map[string]map[string]string{}}
}

// world is a space the caller can see into (nil otherwise), by ID or key.
func (l *linkWorlds) world(ref string) *world {
	if wd, ok := l.worlds[ref]; ok {
		return wd
	}
	if l.loads >= maxLinkSpaces {
		return nil
	}
	l.loads++
	wd, err := l.m.loadWorld(l.ctx, l.v, ref, false)
	if err != nil || !wd.reach {
		wd = nil
	}
	l.worlds[ref] = wd
	if wd != nil {
		l.worlds[wd.space.ID], l.worlds[wd.space.Key] = wd, wd
	}
	return wd
}

// find is the page a path of a space leads to for the caller: the live page
// there when they may read it; otherwise the first page they may read that
// an alias or old address there leads to (aliases first, then the newest).
// "" when none. Pages they cannot see never change the answer.
func (l *linkWorlds) find(wd *world, p string) string {
	idx, ok := l.slugs[wd.space.ID]
	if !ok {
		idx = make(map[string]string, len(wd.nodes))
		for id, n := range wd.nodes {
			if !n.Deleted {
				idx[n.ParentID+"/"+n.Slug] = id
			}
		}
		l.slugs[wd.space.ID] = idx
	}
	parent, found := "", ""
	for _, seg := range strings.Split(p, "/") {
		found = idx[parent+"/"+strings.ToLower(seg)]
		if found == "" {
			break
		}
		parent = found
	}
	if found != "" && wd.level(found) >= View {
		return found
	}
	red, ok := l.redirs[wd.space.ID]
	if !ok {
		red = map[string][]string{}
		if rows, err := l.m.DB.Query(l.ctx, `SELECT path,page_id::text FROM docs_redirects WHERE tenant_id=$1 AND space_id=$2 ORDER BY path,alias DESC,created_at DESC,page_id LIMIT $3`, tenantOf(l.ctx), wd.space.ID, maxLinkRows); err == nil {
			for rows.Next() {
				var k, v string
				if rows.Scan(&k, &v) == nil {
					red[k] = append(red[k], v)
				}
			}
			rows.Close()
		}
		l.redirs[wd.space.ID] = red
	}
	for _, to := range red[p] {
		if n := wd.nodes[to]; n != nil && !n.Deleted && wd.level(to) >= View {
			return to
		}
	}
	return ""
}

// target is where a link on a page leads, for the caller: the space and
// page, or "" when it leads to no page they may read.
func (l *linkWorlds) target(from *world, page, href string) (*world, string) {
	space, p := linkPath(href)
	wd := from
	if space != "" {
		wd = l.world(space)
		if wd == nil {
			return nil, ""
		}
	}
	resolved, ok := resolveRel(from.path(page), p)
	if !ok || resolved == "" {
		return nil, ""
	}
	id := l.find(wd, resolved)
	if id == "" || wd.level(id) < View {
		return nil, ""
	}
	return wd, id
}

// LinkedPage is a page in a list of links.
type LinkedPage struct {
	PageID    string `json:"pageId"`
	SpaceKey  string `json:"spaceKey"`
	SpaceName string `json:"spaceName"`
	Title     string `json:"title"`
	Path      string `json:"path"`
}

// backlinks lists the pages the caller may read that link to a page.
func (m *Module) backlinks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, p, err := m.pageWorld(ctx, v, r.PathValue("id"), View)
	if err != nil {
		fail(w, err, "Page")
		return
	}
	t := tenantOf(ctx)
	// The names links to it may end in: its slug, and the last part of its
	// old addresses and aliases.
	names := []string{p.Slug}
	if rows, err := m.DB.Query(ctx, `SELECT path FROM docs_redirects WHERE tenant_id=$1 AND page_id=$2`, t, p.ID); err == nil {
		for rows.Next() {
			var old string
			if rows.Scan(&old) == nil {
				names = append(names, old[strings.LastIndexByte(old, '/')+1:])
			}
		}
		rows.Close()
	}
	// Only links on pages the caller may read are candidates, decided in
	// the query, so the limit counts those, in a stable order.
	spaceRows, err := m.DB.Query(ctx, `SELECT DISTINCT l.space_id::text FROM docs_links l WHERE l.tenant_id=$1 AND l.last_seg=ANY($2) AND l.page_id<>$3 ORDER BY 1 LIMIT $4`, t, names, p.ID, maxLinkSpaces)
	if err != nil {
		fail(w, err, "Backlinks")
		return
	}
	spaceIDs, err := pgx.CollectRows(spaceRows, pgx.RowTo[string])
	if err != nil {
		fail(w, err, "Backlinks")
		return
	}
	rd := readable{worlds: map[string]*world{}, spaces: []string{}, pages: []string{}}
	rd.add(wd)
	for _, id := range spaceIDs {
		if id != wd.space.ID {
			if from, err := m.loadWorld(ctx, v, id, false); err == nil && from.reach {
				rd.add(from)
			}
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT l.page_id::text,l.space_id::text,l.href FROM docs_links l JOIN docs_pages s ON s.tenant_id=l.tenant_id AND s.id=l.page_id
 WHERE l.tenant_id=$1 AND l.last_seg=ANY($2) AND l.page_id<>$3 AND s.deleted_at IS NULL AND (l.space_id=ANY($5::uuid[]) OR l.page_id=ANY($6::uuid[]))
 ORDER BY l.page_id,l.href LIMIT $4`, t, names, p.ID, maxCandidates, rd.spaces, rd.pages)
	if err != nil {
		fail(w, err, "Backlinks")
		return
	}
	type cand struct{ page, space, href string }
	var cands []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.page, &c.space, &c.href) == nil {
			cands = append(cands, c)
		}
	}
	rows.Close()
	lw := m.newLinkWorlds(ctx, v)
	for _, from := range rd.worlds {
		lw.worlds[from.space.ID], lw.worlds[from.space.Key] = from, from
	}
	seen := map[string]bool{}
	out := []LinkedPage{}
	for _, c := range cands {
		if seen[c.page] {
			continue
		}
		from := lw.world(c.space)
		if from == nil || from.level(c.page) < View {
			continue
		}
		if tw, id := lw.target(from, c.page, c.href); tw != nil && id == p.ID {
			seen[c.page] = true
			out = append(out, LinkedPage{PageID: c.page, SpaceKey: from.space.Key, SpaceName: from.space.Name, Title: from.nodes[c.page].Title, Path: from.shownPath(c.page)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	platform.JSON(w, 200, out)
}

// BrokenLink is a link on a page that leads to no page.
type BrokenLink struct {
	PageID    string `json:"pageId"`
	SpaceKey  string `json:"spaceKey"`
	SpaceName string `json:"spaceName"`
	Title     string `json:"title"`
	Path      string `json:"path"`
	Href      string `json:"href"`
}

// brokenLinks lists the links on the pages of a space the caller may read
// that lead to no page they may open.
func (m *Module) brokenLinks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	wd, err := m.loadWorld(ctx, v, r.PathValue("space"), false)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	if _, err := wd.view(); err != nil {
		fail(w, err, "Space")
		return
	}
	// Only links on pages the caller may read, decided in the query, so the
	// limit counts those, in a stable order.
	rd := readable{worlds: map[string]*world{}, spaces: []string{}, pages: []string{}}
	rd.add(wd)
	rows, err := m.DB.Query(ctx, `SELECT l.page_id::text,l.href FROM docs_links l JOIN docs_pages s ON s.tenant_id=l.tenant_id AND s.id=l.page_id
 WHERE l.tenant_id=$1 AND l.space_id=$2 AND s.deleted_at IS NULL AND (l.space_id=ANY($4::uuid[]) OR l.page_id=ANY($5::uuid[]))
 ORDER BY s.title,s.id,l.href LIMIT $3`, tenantOf(ctx), wd.space.ID, maxLinkRows, rd.spaces, rd.pages)
	if err != nil {
		fail(w, err, "Links")
		return
	}
	type link struct{ page, href string }
	var links []link
	for rows.Next() {
		var l link
		if rows.Scan(&l.page, &l.href) == nil {
			links = append(links, l)
		}
	}
	rows.Close()
	lw := m.newLinkWorlds(ctx, v)
	lw.worlds[wd.space.ID], lw.worlds[wd.space.Key] = wd, wd
	out := []BrokenLink{}
	for _, l := range links {
		if len(out) >= maxReported {
			break
		}
		if n := wd.nodes[l.page]; n == nil || n.Deleted || wd.level(l.page) < View {
			continue
		}
		if tw, _ := lw.target(wd, l.page, l.href); tw == nil {
			out = append(out, BrokenLink{PageID: l.page, SpaceKey: wd.space.Key, SpaceName: wd.space.Name, Title: wd.nodes[l.page].Title, Path: wd.shownPath(l.page), Href: l.href})
		}
	}
	platform.JSON(w, 200, out)
}
