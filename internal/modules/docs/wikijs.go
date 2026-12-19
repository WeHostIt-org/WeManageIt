package docs

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"gopkg.in/yaml.v3"
	"wemanageit/internal/secretscan"
)

// Reading a Wiki.js wiki. Its Git storage, its disk storage and its
// backups hold one file per page: path/to/page.md (Markdown) or .html (the
// visual editor), each starting with the page's details (title,
// description, published, tags, dates) in a YAML block or an HTML comment,
// and uploads as plain files at their folder paths. With several languages
// each one is a top folder (en/path.md). The API gives the same pages,
// with authors and who may read them.

// sourcePage is one page of the source, ready to import.
type sourcePage struct {
	// Path is the page's Wiki.js path, without language or extension.
	Path        string
	Title       string
	Description string
	Tags        []string
	Author      string
	Created     string
	Updated     string
	Published   bool
	// Format is markdown or html (converted to Markdown).
	Format string
	Body   string
	// Public says guests may read it in the source. When the source does
	// not say (files, or rules too complex to read), it is false and the
	// page imports as private.
	Public bool
	// Notes are what could not be carried over as it was.
	Notes []string
	// History is its earlier versions, oldest first, when asked for.
	History []oldVersion
}

var pageExt = map[string]string{".md": "markdown", ".markdown": "markdown", ".html": "html", ".htm": "html"}

// wikiFiles sorts files into pages and uploads. root narrows to a folder;
// locale, when set, is the language folder to read (other language
// folders are left and named in a note).
func wikiFiles(files []srcFile, root, locale string) (pages []sourcePage, assets []srcFile, notes []string) {
	s := newWikiSorter(root, locale)
	for _, f := range files {
		page, asset := s.sort(f)
		if page != nil {
			pages = append(pages, *page)
		}
		if asset != nil {
			assets = append(assets, *asset)
		}
	}
	return pages, assets, s.notes()
}

// wikiSorter sorts a source's files one at a time, as they are read.
type wikiSorter struct {
	root, locale string
	hidden       int
	otherLocales map[string]int
}

func newWikiSorter(root, locale string) *wikiSorter {
	return &wikiSorter{root: strings.Trim(root, "/"), locale: locale, otherLocales: map[string]int{}}
}

// sort makes f a page or an upload; both are nil when f is left.
func (s *wikiSorter) sort(f srcFile) (*sourcePage, *srcFile) {
	p := f.Path
	if s.root != "" {
		if !strings.HasPrefix(p, s.root+"/") {
			return nil, nil
		}
		p = strings.TrimPrefix(p, s.root+"/")
	}
	if hiddenPath(p) {
		s.hidden++
		return nil, nil
	}
	if s.locale != "" {
		first, rest, ok := strings.Cut(p, "/")
		switch {
		case ok && first == s.locale:
			p = rest
		case ok && localeFolder.MatchString(first):
			s.otherLocales[first]++
			return nil, nil
		}
	}
	ext := strings.ToLower(path.Ext(p))
	format, isPage := pageExt[ext]
	if !isPage {
		return nil, &srcFile{Path: p, Data: f.Data}
	}
	page := parseWikiPage(strings.TrimSuffix(p, path.Ext(p)), format, string(f.Data))
	return &page, nil
}

// notes say what was left.
func (s *wikiSorter) notes() []string {
	var notes []string
	if s.hidden > 0 {
		notes = append(notes, fmt.Sprintf("Left %d hidden files and folders (names starting with a dot, such as .git), which are not pages or uploads", s.hidden))
	}
	var langs []string
	for l, n := range s.otherLocales {
		langs = append(langs, fmt.Sprintf("%s (%s)", l, plural(n, "file", "files")))
	}
	sort.Strings(langs)
	if len(langs) > 0 {
		notes = append(notes, "Left other languages, which import separately (one language per import): "+strings.Join(langs, ", "))
	}
	return notes
}

var localeFolder = regexp.MustCompile(`^[a-z]{2}(-[a-z]{2,4})?$`)

func hiddenPath(p string) bool {
	for _, s := range strings.Split(p, "/") {
		if strings.HasPrefix(s, ".") {
			return true
		}
	}
	return false
}

// parseWikiPage reads one page file.
func parseWikiPage(p, format, text string) sourcePage {
	text = strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff")
	meta, body := splitMeta(text)
	sp := sourcePage{Path: p, Format: format, Published: true}
	sp.Title = strings.TrimSpace(meta["title"])
	sp.Description = strings.TrimSpace(meta["description"])
	sp.Created = strings.TrimSpace(meta["datecreated"])
	sp.Updated = strings.TrimSpace(meta["date"])
	if v := strings.ToLower(strings.TrimSpace(meta["published"])); v == "false" || v == "no" {
		sp.Published = false
	}
	if t := meta["tags"]; t != "" {
		for _, tag := range strings.Split(t, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				sp.Tags = append(sp.Tags, tag)
			}
		}
	}
	if format == "html" {
		var notes []string
		body, notes = htmlToMarkdown(body)
		sp.Notes = append(sp.Notes, notes...)
	}
	sp.Body = strings.TrimLeft(body, "\n")
	if sp.Title == "" {
		sp.Title = titleFromPath(p)
	}
	return sp
}

// splitMeta takes a page file's details from its start: a YAML block
// between --- lines, or an HTML comment of "key: value" lines. Keys are
// lowercased; tags in a YAML list are joined with commas.
func splitMeta(text string) (map[string]string, string) {
	meta := map[string]string{}
	switch {
	case strings.HasPrefix(text, "---\n"):
		end := strings.Index(text[4:], "\n---")
		if end < 0 {
			return meta, text
		}
		block, rest := text[4:4+end], text[4+end+4:]
		rest = strings.TrimPrefix(rest, "\n")
		var raw map[string]any
		if yaml.Unmarshal([]byte(block), &raw) != nil {
			return meta, text
		}
		for k, v := range raw {
			switch t := v.(type) {
			case []any:
				var parts []string
				for _, x := range t {
					parts = append(parts, fmt.Sprint(x))
				}
				meta[strings.ToLower(k)] = strings.Join(parts, ",")
			case time.Time:
				meta[strings.ToLower(k)] = t.UTC().Format(time.RFC3339)
			case nil:
			default:
				meta[strings.ToLower(k)] = fmt.Sprint(t)
			}
		}
		return meta, rest
	case strings.HasPrefix(text, "<!--"):
		end := strings.Index(text, "-->")
		if end < 0 {
			return meta, text
		}
		for _, line := range strings.Split(text[4:end], "\n") {
			k, v, ok := strings.Cut(line, ":")
			if ok && strings.TrimSpace(k) != "" {
				meta[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			}
		}
		return meta, strings.TrimPrefix(text[end+3:], "\n")
	}
	return meta, text
}

// titleFromPath makes a title of a path's last part.
func titleFromPath(p string) string {
	last := path.Base(p)
	if last == "." || last == "/" || last == "" {
		return "Home"
	}
	last = strings.NewReplacer("-", " ", "_", " ").Replace(last)
	r := []rune(strings.TrimSpace(last))
	if len(r) == 0 {
		return "Untitled"
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// droppedTags are HTML elements whose content never reaches a page.
var droppedTags = map[atom.Atom]string{
	atom.Script: "scripts", atom.Style: "style sheets", atom.Iframe: "embedded frames", atom.Object: "embedded objects",
	atom.Embed: "embedded objects", atom.Form: "forms", atom.Input: "forms", atom.Button: "forms", atom.Select: "forms",
	atom.Textarea: "forms", atom.Noscript: "scripts", atom.Template: "templates", atom.Svg: "inline drawings", atom.Math: "formulas",
	atom.Video: "videos", atom.Audio: "audio", atom.Canvas: "drawings",
}

// htmlToMarkdown turns a page of the visual editor into Markdown: text,
// headings, emphasis, links, images, lists, quotes, code and tables.
// Scripts, styles, frames, forms and event handlers are dropped, and
// named in the notes; links other than to the web, mail or the wiki too.
func htmlToMarkdown(src string) (string, []string) {
	doc, err := html.Parse(strings.NewReader(src))
	notes := map[string]bool{"Converted from the visual editor's HTML to Markdown; check the layout": true}
	if err != nil {
		return src, []string{"The HTML could not be read; its text is kept as it was"}
	}
	c := &htmlConv{notes: notes}
	c.block(doc, "")
	out := strings.TrimSpace(collapseBlank(c.b.String())) + "\n"
	var list []string
	for n := range notes {
		list = append(list, n)
	}
	sort.Strings(list)
	return out, list
}

type htmlConv struct {
	b     strings.Builder
	notes map[string]bool
}

var blankRuns = regexp.MustCompile(`\n{3,}`)

func collapseBlank(s string) string { return blankRuns.ReplaceAllString(s, "\n\n") }

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// safeHref keeps links to the web, mail, the wiki's own pages and anchors.
func safeHref(h string) bool {
	h = strings.TrimSpace(h)
	if h == "" {
		return false
	}
	if schemePrefix.MatchString(h) {
		l := strings.ToLower(h)
		return strings.HasPrefix(l, "http:") || strings.HasPrefix(l, "https:") || strings.HasPrefix(l, "mailto:")
	}
	return true
}

func escapeLinkText(s string) string {
	return strings.NewReplacer("[", "\\[", "]", "\\]").Replace(s)
}

func escapeDest(s string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(strings.TrimSpace(s))
}

// inline renders a node's text with emphasis, code, links and images.
func (c *htmlConv) inline(n *html.Node) string {
	var b strings.Builder
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		b.WriteString(c.inlineNode(k))
	}
	return b.String()
}

func (c *htmlConv) inlineNode(n *html.Node) string {
	switch n.Type {
	case html.TextNode:
		return strings.Join(strings.Fields(n.Data), " ") + trailingSpace(n.Data)
	case html.ElementNode:
	default:
		return ""
	}
	if what, ok := droppedTags[n.DataAtom]; ok {
		c.notes["Removed "+what+", which pages do not hold"] = true
		return ""
	}
	inner := strings.TrimSpace(c.inline(n))
	switch n.DataAtom {
	case atom.Br:
		return "  \n"
	case atom.Strong, atom.B:
		if inner == "" {
			return ""
		}
		return "**" + inner + "**"
	case atom.Em, atom.I:
		if inner == "" {
			return ""
		}
		return "*" + inner + "*"
	case atom.S, atom.Del, atom.Strike:
		return "~~" + inner + "~~"
	case atom.Code, atom.Kbd, atom.Samp:
		t := textOf(n)
		fence := "`"
		if strings.Contains(t, "`") {
			fence = "`` "
			return fence + t + " ``"
		}
		return fence + t + fence
	case atom.A:
		h := attr(n, "href")
		if !safeHref(h) {
			if h != "" {
				c.notes["Removed links that were not to the web, mail or the wiki"] = true
			}
			return inner
		}
		if inner == "" {
			inner = h
		}
		return "[" + escapeLinkText(inner) + "](" + escapeDest(h) + ")"
	case atom.Img:
		src := attr(n, "src")
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(src)), "data:") {
			c.notes["Left images held inside the page's HTML (data: addresses); upload them again"] = true
			return ""
		}
		if !safeHref(src) {
			return ""
		}
		return "![" + escapeLinkText(attr(n, "alt")) + "](" + escapeDest(src) + ")"
	}
	return c.inline(n)
}

func trailingSpace(s string) string {
	if s != "" && unicode.IsSpace(rune(s[len(s)-1])) && strings.TrimSpace(s) != "" {
		return " "
	}
	return ""
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode {
			if _, ok := droppedTags[n.DataAtom]; ok {
				return
			}
		}
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			walk(k)
		}
	}
	walk(n)
	return b.String()
}

var blockAtoms = map[atom.Atom]bool{
	atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Main: true, atom.Header: true, atom.Footer: true,
	atom.Aside: true, atom.Nav: true, atom.Figure: true, atom.Figcaption: true, atom.Body: true, atom.Html: true, atom.Center: true,
	atom.Details: true, atom.Summary: true, atom.Dl: true, atom.Dt: true, atom.Dd: true,
}

// block renders block elements, each line prefixed (quotes and lists).
func (c *htmlConv) block(n *html.Node, prefix string) {
	c.mixed(n, prefix)
}

// isBlock says a child is laid out as a block of its own.
func isBlock(k *html.Node) bool {
	if k.Type != html.ElementNode {
		return k.Type == html.DocumentNode
	}
	if _, ok := droppedTags[k.DataAtom]; ok {
		return true
	}
	switch k.DataAtom {
	case atom.Ul, atom.Ol, atom.Table, atom.Pre, atom.Blockquote, atom.Hr, atom.Head,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		return true
	}
	return blockAtoms[k.DataAtom]
}

// mixed renders children: runs of text and inline elements become one
// paragraph each, block elements their own blocks.
func (c *htmlConv) mixed(n *html.Node, prefix string) {
	var run strings.Builder
	flush := func() {
		c.para(run.String(), prefix)
		run.Reset()
	}
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		if isBlock(k) {
			flush()
			c.blockNode(k, prefix)
			continue
		}
		run.WriteString(c.inlineNode(k))
	}
	flush()
}
func (c *htmlConv) para(text, prefix string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	for _, line := range strings.Split(text, "\n") {
		c.b.WriteString(prefix + line + "\n")
	}
	c.b.WriteString(strings.TrimRight(prefix, " ") + "\n")
}

func (c *htmlConv) blockNode(n *html.Node, prefix string) {
	switch n.Type {
	case html.TextNode:
		c.para(c.inlineNode(n), prefix)
		return
	case html.DocumentNode:
		c.block(n, prefix)
		return
	case html.ElementNode:
	default:
		return
	}
	if what, ok := droppedTags[n.DataAtom]; ok {
		c.notes["Removed "+what+", which pages do not hold"] = true
		return
	}
	switch n.DataAtom {
	case atom.Head:
		return
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		level := int(n.Data[1] - '0')
		c.para(strings.Repeat("#", level)+" "+strings.TrimSpace(strings.ReplaceAll(c.inline(n), "\n", " ")), prefix)
	case atom.Pre:
		t := strings.TrimRight(textOf(n), "\n")
		fence := "```"
		for strings.Contains(t, fence) {
			fence += "`"
		}
		lang := ""
		if code := n.FirstChild; code != nil && code.DataAtom == atom.Code {
			for _, cls := range strings.Fields(attr(code, "class")) {
				if l, ok := strings.CutPrefix(cls, "language-"); ok && infoWord.MatchString(l) {
					lang = l
				}
			}
		}
		c.para(fence+lang+"\n"+t+"\n"+fence, prefix)
	case atom.Blockquote:
		c.block(n, prefix+"> ")
	case atom.Ul, atom.Ol:
		i := 1
		for li := n.FirstChild; li != nil; li = li.NextSibling {
			if li.Type != html.ElementNode || li.DataAtom != atom.Li {
				continue
			}
			marker := "- "
			if n.DataAtom == atom.Ol {
				marker = fmt.Sprintf("%d. ", i)
				i++
			}
			c.listItem(li, prefix, marker)
		}
		c.b.WriteString(strings.TrimRight(prefix, " ") + "\n")
	case atom.Table:
		c.table(n, prefix)
	case atom.Hr:
		c.para("---", prefix)
	case atom.Img:
		c.para(c.inlineNode(n), prefix)
	default:
		if blockAtoms[n.DataAtom] || hasBlock(n) {
			c.mixed(n, prefix)
			return
		}
		c.para(c.inline(n), prefix)
	}
}

var infoWord = regexp.MustCompile(`^[A-Za-z0-9_+.-]{1,30}$`)

// hasBlock says an element holds block elements, so it is read as blocks.
func hasBlock(n *html.Node) bool {
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		if k.Type == html.ElementNode && (blockAtoms[k.DataAtom] || k.DataAtom == atom.Ul || k.DataAtom == atom.Ol || k.DataAtom == atom.Table || k.DataAtom == atom.Pre || k.DataAtom == atom.Blockquote || (k.Data != "" && k.Data[0] == 'h' && len(k.Data) == 2)) {
			return true
		}
	}
	return false
}

func (c *htmlConv) listItem(li *html.Node, prefix, marker string) {
	var text strings.Builder
	var nested []*html.Node
	for k := li.FirstChild; k != nil; k = k.NextSibling {
		if k.Type == html.ElementNode && (k.DataAtom == atom.Ul || k.DataAtom == atom.Ol) {
			nested = append(nested, k)
			continue
		}
		if k.Type == html.ElementNode && blockAtoms[k.DataAtom] {
			text.WriteString(c.inline(k) + " ")
			continue
		}
		text.WriteString(c.inlineNode(k))
	}
	line := strings.TrimSpace(strings.ReplaceAll(text.String(), "\n", " "))
	c.b.WriteString(prefix + marker + line + "\n")
	for _, n := range nested {
		sub := &htmlConv{notes: c.notes}
		sub.blockNode(n, prefix+strings.Repeat(" ", len(marker)))
		c.b.WriteString(strings.TrimRight(sub.b.String(), "\n") + "\n")
	}
}

func (c *htmlConv) table(n *html.Node, prefix string) {
	var rows [][]string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			if k.Type != html.ElementNode {
				continue
			}
			if k.DataAtom == atom.Tr {
				var cells []string
				for td := k.FirstChild; td != nil; td = td.NextSibling {
					if td.Type == html.ElementNode && (td.DataAtom == atom.Td || td.DataAtom == atom.Th) {
						cell := strings.TrimSpace(strings.ReplaceAll(c.inline(td), "\n", " "))
						cells = append(cells, strings.ReplaceAll(cell, "|", "\\|"))
					}
				}
				rows = append(rows, cells)
				continue
			}
			walk(k)
		}
	}
	walk(n)
	if len(rows) == 0 {
		return
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r))
	}
	var b strings.Builder
	for i, r := range rows {
		for len(r) < width {
			r = append(r, "")
		}
		b.WriteString("| " + strings.Join(r, " | ") + " |\n")
		if i == 0 {
			b.WriteString("|" + strings.Repeat(" --- |", width) + "\n")
		}
	}
	c.para(b.String(), prefix)
}

// secretKinds are the findings an import reports. Long random-looking
// strings are left out: pages hold many checksums and IDs.
func secretFindings(body string) []string {
	var out []string
	for i, line := range strings.Split(body, "\n") {
		if len(out) >= 20 {
			out = append(out, "and more")
			break
		}
		for _, m := range secretscan.Find(line) {
			if m.Kind == secretscan.HighEntropy {
				continue
			}
			out = append(out, fmt.Sprintf("%s on line %d", secretscan.Label(m.Kind), i+1))
			break
		}
	}
	return out
}

// mdDest finds Markdown link and image destinations and HTML src and href
// values, to point them at imported pages and uploads.
var (
	mdDest   = regexp.MustCompile(`(\]\()([^)\s]+)((?:\s+"[^"]*")?\))`)
	htmlDest = regexp.MustCompile(`((?:src|href)=")([^"]+)(")`)
)

// rewriteLinks points a page's links at where their targets now are: an
// address of the wiki (with or without the language) that is an imported
// page becomes the page's Docs path, and one that is an imported upload
// becomes the attachment's address. Code blocks are left as they are.
func rewriteLinks(body, locale string, target func(p string) (string, bool)) string {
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
		swap := func(re *regexp.Regexp) {
			line = re.ReplaceAllStringFunc(line, func(m string) string {
				g := re.FindStringSubmatch(m)
				dest := g[2]
				p, frag, _ := strings.Cut(dest, "#")
				p, _, _ = strings.Cut(p, "?")
				if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
					return m
				}
				if u, err := url.PathUnescape(p); err == nil {
					p = u
				}
				p = strings.Trim(p, "/")
				if locale != "" {
					if rest, ok := strings.CutPrefix(p, locale+"/"); ok {
						p = rest
					} else if p == locale {
						p = ""
					}
				}
				to, ok := target(p)
				if !ok {
					return m
				}
				if frag != "" {
					to += "#" + frag
				}
				return g[1] + to + g[3]
			})
		}
		swap(mdDest)
		swap(htmlDest)
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// docsSegments turns a Wiki.js path into Docs slugs, one per part.
func docsSegments(p string) []string {
	var out []string
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		if s == "" {
			continue
		}
		slug := Slugify(s, 80)
		if slug == "" {
			slug = "page"
		}
		out = append(out, slug)
	}
	return out
}
