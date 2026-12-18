package docs

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"wemanageit/internal/platform"
)

// Exports hold only what the person may read: pages they may read (not in
// the trash), and the files on them they may download (never one the
// malware scanner found something in, and an unchecked one only as the
// download rules say). A space exports as a zip of Markdown files with
// front matter, or as static HTML; a space or a page also opens as one
// page laid out for printing, which the browser saves as a PDF. HTML is
// made by Core with the page's raw HTML left out and dangerous link
// addresses blanked, so an export never runs a script.

const (
	// maxExportPages and maxExportBytes bound one export.
	maxExportPages = 5000
	maxExportBytes = 256 << 20
	// maxTenantExports is how many exports a tenant makes at once; a person
	// makes one at a time.
	maxTenantExports = 3
)

// exporting counts the exports being made, per person and per tenant.
var exporting = struct {
	sync.Mutex
	people  map[string]bool
	tenants map[int64]int
}{people: map[string]bool{}, tenants: map[int64]int{}}

// startExport claims a person's export; done gives it back.
func startExport(t int64, user string) (func(), error) {
	exporting.Lock()
	defer exporting.Unlock()
	key := fmt.Sprintf("%d|%s", t, user)
	switch {
	case exporting.people[key]:
		return nil, refuse(429, "Your last export is still being made; wait for it to finish")
	case exporting.tenants[t] >= maxTenantExports:
		return nil, refuse(429, "Several exports are being made already; try again shortly")
	}
	exporting.people[key] = true
	exporting.tenants[t]++
	return func() {
		exporting.Lock()
		delete(exporting.people, key)
		if exporting.tenants[t]--; exporting.tenants[t] <= 0 {
			delete(exporting.tenants, t)
		}
		exporting.Unlock()
	}, nil
}

// exportPage is a readable page as an export holds it.
type exportPage struct {
	id, path, title, body string
	tags                  []string
	updated               time.Time
	depth                 int
}

// exportFile is a file of a page the person may download; its bytes are
// read one file at a time as the export is written.
type exportFile struct {
	id, name, page string
	data           []byte
}

// exportPath is a page's place in an export, from the pages above it that
// the person may read: a hidden page's address never shows. Two pages
// that would share a place keep apart by their IDs.
func exportPath(wd *world, id string, taken map[string]bool) string {
	var segs []string
	for _, c := range wd.chain(id) {
		if n := wd.nodes[c]; n != nil && (c == id || wd.level(c) >= View) {
			segs = append(segs, n.Slug)
		}
	}
	p := strings.Join(segs, "/")
	if p == "" || taken[p] {
		p += "-" + id[:8]
	}
	taken[p] = true
	return p
}

// readableTree is the space's pages the person may read, parents first,
// in the order the tree shows them, from top (a page ID) down.
func (m *Module) readableTree(ctx context.Context, wd *world, top string) ([]exportPage, error) {
	kids := wd.children()
	for _, list := range kids {
		sort.SliceStable(list, func(a, b int) bool {
			na, nb := wd.nodes[list[a]], wd.nodes[list[b]]
			if na.Position != nb.Position {
				return na.Position < nb.Position
			}
			return na.Title < nb.Title
		})
	}
	var ids []string
	var walk func(id string, depth int)
	depths := map[string]int{}
	walk = func(id string, depth int) {
		for _, k := range kids[id] {
			n := wd.nodes[k]
			if n == nil || n.Deleted {
				continue
			}
			if wd.level(k) >= View {
				ids = append(ids, k)
				depths[k] = depth
			}
			walk(k, depth+1)
		}
	}
	if top != "" {
		ids = append(ids, top)
		depths[top] = 0
		walk(top, 1)
	} else {
		walk("", 0)
	}
	if len(ids) > maxExportPages {
		return nil, refuse(413, fmt.Sprintf("An export holds at most %d pages; export a part of the space", maxExportPages))
	}
	out := make([]exportPage, 0, len(ids))
	rows, err := m.DB.Query(ctx, `SELECT id::text,title,body,tags,updated_at FROM docs_pages WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND deleted_at IS NULL`, tenantOf(ctx), ids)
	if err != nil {
		return nil, err
	}
	byID := map[string]exportPage{}
	total := 0
	for rows.Next() {
		var p exportPage
		if err := rows.Scan(&p.id, &p.title, &p.body, &p.tags, &p.updated); err != nil {
			rows.Close()
			return nil, err
		}
		total += len(p.body)
		byID[p.id] = p
	}
	rows.Close()
	if total > maxExportBytes {
		return nil, refuse(413, "The export would be larger than 256 MB; export a part of the space")
	}
	taken := map[string]bool{}
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			p.path, p.depth = exportPath(wd, id, taken), depths[id]
			out = append(out, p)
		}
	}
	return out, nil
}

// downloadable are the files of pages the person may download.
func (m *Module) downloadable(ctx context.Context, wd *world, pages []exportPage, budget int64) ([]exportFile, error) {
	if len(pages) == 0 {
		return nil, nil
	}
	ids := make([]string, len(pages))
	for i, p := range pages {
		ids[i] = p.id
	}
	readers := m.settingsOrDefault(ctx).UnscannedDownload == "readers"
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.name,a.page_id::text,a.scan,a.created_by,a.size FROM docs_attachments a WHERE a.tenant_id=$1 AND a.page_id=ANY($2::uuid[]) ORDER BY a.created_at,a.id`, tenantOf(ctx), ids)
	if err != nil {
		return nil, err
	}
	var keep []exportFile
	var total int64
	for rows.Next() {
		var f exportFile
		var scan, by string
		var size int64
		if err := rows.Scan(&f.id, &f.name, &f.page, &scan, &by, &size); err != nil {
			rows.Close()
			return nil, err
		}
		if !mayDownload(scan, by, wd.v.UserID, wd.level(f.page), readers) {
			continue
		}
		total += size
		if total > budget {
			rows.Close()
			return nil, refuse(413, "The export would be larger than 256 MB; export a part of the space")
		}
		keep = append(keep, f)
	}
	rows.Close()
	return keep, nil
}

// fileData reads one file's bytes as the export writes it, so an export
// holds one file in memory at a time.
func (m *Module) fileData(ctx context.Context) func(exportFile) []byte {
	return func(f exportFile) []byte {
		if f.data != nil {
			return f.data
		}
		var data []byte
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(a.data,b.data) FROM docs_attachments a LEFT JOIN docs_blobs b ON b.tenant_id=a.tenant_id AND b.sha256=a.sha256 WHERE a.tenant_id=$1 AND a.id=$2`, tenantOf(ctx), f.id).Scan(&data)
		return data
	}
}

// fileName is where a file goes in an export.
func (f exportFile) fileName() string {
	return "_files/" + f.id + "-" + safeFileName(f.name)
}

func safeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, cleanName(s))
	if s == "" || s == "." || s == ".." {
		return "file"
	}
	return s
}

// relTo is the relative address from a file at from to one at to, both
// paths inside the export.
func relTo(from, to string) string {
	up := strings.Count(from, "/")
	return strings.Repeat("../", up) + to
}

// pointLinks rewrites a page's links for an export: files to their place
// in it, pages of the space to their files (ext .md or .html); links to
// pages not exported stay as they were.
func pointLinks(p exportPage, ext string, pagePaths map[string]bool, files map[string]string) string {
	self := p.path + ext
	return rewriteAll(p.body, func(dest string) (string, bool) {
		if id, ok := strings.CutPrefix(dest, "/api/docs/attachments/"); ok {
			id, _, _ = strings.Cut(id, "?")
			if name, ok := files[id]; ok {
				return relTo(self, name), true
			}
			return "", false
		}
		if !isPageLink(dest) || strings.HasPrefix(dest, "#docs/") {
			return "", false
		}
		target, frag, _ := strings.Cut(dest, "#")
		resolved, ok := resolveRel(p.path, target)
		if !ok || !pagePaths[resolved] {
			return "", false
		}
		out := relTo(self, resolved+ext)
		if frag != "" {
			out += "#" + frag
		}
		return out, true
	})
}

// rewriteAll applies to to every Markdown link and image address outside
// code; to answers false to leave one as it is.
func rewriteAll(body string, to func(dest string) (string, bool)) string {
	lines := strings.Split(body, "\n")
	fence := ""
	for i, line := range lines {
		if f := fenceOf(line); f != "" {
			switch {
			case fence == "":
				fence = f
			case strings.HasPrefix(strings.TrimSpace(line), fence):
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		lines[i] = mdDest.ReplaceAllStringFunc(line, func(m string) string {
			g := mdDest.FindStringSubmatch(m)
			if out, ok := to(g[2]); ok {
				return g[1] + strings.ReplaceAll(url.PathEscape(out), "%2F", "/") + g[3]
			}
			return m
		})
	}
	return strings.Join(lines, "\n")
}

var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

// renderHTML turns a page's Markdown into HTML: raw HTML in it is left out
// and dangerous addresses blanked (goldmark without its unsafe option).
func renderHTML(body string) string {
	var b bytes.Buffer
	if err := markdown.Convert([]byte(body), &b); err != nil {
		return "<pre>" + html.EscapeString(body) + "</pre>"
	}
	return b.String()
}

const exportCSS = `body{font:16px/1.6 system-ui,sans-serif;color:#1b1f24;max-width:52rem;margin:2rem auto;padding:0 1rem}
a{color:#0b57d0}pre,code{font-family:ui-monospace,monospace;background:#f3f4f6;border-radius:4px}pre{padding:.75rem;overflow:auto}
table{border-collapse:collapse}td,th{border:1px solid #c9ced6;padding:.25rem .5rem}img{max-width:100%}nav ul{list-style:none;padding-left:1rem}
.meta{color:#57606a;font-size:.875rem}@media print{.no-print{display:none}section{break-before:page}section:first-of-type{break-before:auto}a{color:inherit}}`

func htmlDoc(title, body string) string {
	return "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">" +
		"<title>" + html.EscapeString(title) + "</title><style>" + exportCSS + "</style></head><body>\n" + body + "\n</body></html>\n"
}

// exportSpace downloads a space: format markdown (default) or html as a
// zip, or print as one page to print or save as a PDF.
func (m *Module) exportSpace(w http.ResponseWriter, r *http.Request) {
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
	done, err := startExport(tenantOf(ctx), wd.v.UserID)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	defer done()
	pages, err := m.readableTree(ctx, wd, "")
	if err != nil {
		fail(w, err, "Space")
		return
	}
	format := r.URL.Query().Get("format")
	if format == "print" {
		platform.Audit(m.DB, r, "docs.space.export", wd.space.ID, "success")
		writePrint(w, wd.space.Name, pages)
		return
	}
	if format != "" && format != "markdown" && format != "html" {
		platform.Error(w, 400, "format is markdown, html or print")
		return
	}
	var size int64
	for _, p := range pages {
		size += int64(len(p.body))
	}
	files, err := m.downloadable(ctx, wd, pages, maxExportBytes-size)
	if err != nil {
		fail(w, err, "Space")
		return
	}
	platform.Audit(m.DB, r, "docs.space.export", wd.space.ID, "success")
	name := wd.space.Key + "-" + map[bool]string{true: "html", false: "markdown"}[format == "html"] + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	zw := zip.NewWriter(w)
	defer zw.Close()
	writeExport(zw, wd.space.Name, format == "html", pages, files, m.fileData(ctx))
}

// writeExport fills a zip with pages and files.
func writeExport(zw *zip.Writer, spaceName string, asHTML bool, pages []exportPage, files []exportFile, read func(exportFile) []byte) {
	fileAt := map[string]string{}
	for _, f := range files {
		fileAt[f.id] = f.fileName()
		if fw, err := zw.Create(f.fileName()); err == nil {
			_, _ = fw.Write(read(f))
		}
	}
	paths := map[string]bool{}
	for _, p := range pages {
		paths[p.path] = true
	}
	ext := ".md"
	if asHTML {
		ext = ".html"
	}
	var toc strings.Builder
	for _, p := range pages {
		body := pointLinks(p, ext, paths, fileAt)
		var content []byte
		if asHTML {
			meta := "<p class=\"meta\">Updated " + p.updated.UTC().Format("2 January 2006") + "</p>"
			content = []byte(htmlDoc(p.title, "<p class=\"no-print\"><a href=\""+relTo(p.path+ext, "index.html")+"\">Contents</a></p><h1>"+html.EscapeString(p.title)+"</h1>"+meta+renderHTML(body)))
		} else {
			content = pageFile(p.id, p.title, p.tags, body)
		}
		if fw, err := zw.Create(p.path + ext); err == nil {
			_, _ = fw.Write(content)
		}
		fmt.Fprintf(&toc, "%s<li><a href=\"%s\">%s</a></li>\n", strings.Repeat("  ", p.depth), html.EscapeString(p.path+ext), html.EscapeString(p.title))
	}
	if asHTML {
		if fw, err := zw.Create("index.html"); err == nil {
			_, _ = fw.Write([]byte(htmlDoc(spaceName, "<h1>"+html.EscapeString(spaceName)+"</h1><nav aria-label=\"Contents\"><ul>\n"+toc.String()+"</ul></nav>")))
		}
	}
}

// writePrint serves pages as one document laid out for printing.
func writePrint(w http.ResponseWriter, title string, pages []exportPage) {
	var b strings.Builder
	b.WriteString("<p class=\"no-print\">Use your browser's Print command to print this or save it as a PDF.</p>\n")
	for _, p := range pages {
		fmt.Fprintf(&b, "<section aria-label=\"%s\"><h1>%s</h1>\n%s</section>\n", html.EscapeString(p.title), html.EscapeString(p.title), renderHTML(p.body))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Images of the pages come from Docs itself, as the reader; nothing
	// else loads and nothing runs.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_, _ = w.Write([]byte(htmlDoc(title, b.String())))
}

// exportPageAs serves one page (with the pages under it for print when
// asked) as Markdown, HTML or print.
func (m *Module) exportPageAs(w http.ResponseWriter, r *http.Request, wd *world, p Page, format string) {
	switch format {
	case "print":
		done, err := startExport(tenantOf(r.Context()), wd.v.UserID)
		if err != nil {
			fail(w, err, "Page")
			return
		}
		defer done()
		top := p.ID
		pages, err := m.readableTree(r.Context(), wd, top)
		if err != nil {
			fail(w, err, "Page")
			return
		}
		if r.URL.Query().Get("children") != "1" && len(pages) > 0 {
			pages = pages[:1]
		}
		writePrint(w, p.Title, pages)
	case "html":
		body := renderHTML(rewriteAll(p.Body, func(dest string) (string, bool) { return "", false }))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Content-Disposition", "attachment; filename=\""+p.Slug+".html\"; filename*=UTF-8''"+url.PathEscape(p.Slug)+".html")
		_, _ = w.Write([]byte(htmlDoc(p.Title, "<h1>"+html.EscapeString(p.Title)+"</h1>"+body)))
	default:
		platform.Error(w, 400, "format is markdown, html or print")
	}
}
