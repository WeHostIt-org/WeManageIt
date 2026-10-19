package uptime

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The template sanitizer reads a status page's template with x/net/html,
// as a browser would read it inside <body>, and keeps only the elements and
// attributes on its allowlist (design §5.3). Removed elements go with their
// content. The kept tree is written back with html.Render, so what the
// browser parses is what was checked, and it is sanitized again until the
// output no longer changes, so sanitizing is idempotent.
//
// Each removal is a Finding with the line and column of the element's start
// tag. The parser keeps no positions, so before parsing every start tag
// gets a marker attribute (posAttr) holding its position, which the walk
// reads and strips.

// Limits for a template.
const (
	MaxTemplate      = 128 << 10
	maxTemplateDepth = 64
	maxTemplateNodes = 10000
)

// Finding is one thing the sanitizer or the slots changed, in plain words.
type Finding struct {
	// Kind is removed-element, removed-attribute, removed-url, css, slot
	// or limit.
	Kind    string `json:"kind"`
	Message string `json:"message"`
	// Line and Column are 1-based; 0 when unknown.
	Line   int `json:"line"`
	Column int `json:"column"`
}

// tmplOptions are a page's settings that change what a template may load.
type tmplOptions struct {
	// external allows https: images.
	external bool
	// slug, when set, limits /status/<slug>/assets/ URLs to this page and
	// rewrites relative assets/<id> URLs to that absolute path, unless
	// keepRelative (for saving: pages can change their slug).
	slug         string
	keepRelative bool
}

// errTemplate is a template that cannot be read at all.
type errTemplate struct {
	msg      string
	findings []Finding
}

func (e *errTemplate) Error() string { return e.msg }

const posAttr = "wmi-src-pos"

var (
	htmlElements = set("div", "section", "header", "footer", "main", "nav", "article", "aside", "h1", "h2", "h3", "h4", "h5", "h6", "p", "span",
		"a", "ul", "ol", "li", "dl", "dt", "dd", "table", "caption", "thead", "tbody", "tfoot", "tr", "th", "td", "col", "colgroup", "img", "figure",
		"figcaption", "picture", "source", "details", "summary", "strong", "em", "b", "i", "u", "s", "small", "code", "pre", "blockquote", "hr",
		"br", "wbr", "time", "abbr", "mark", "sub", "sup", "kbd", "q", "cite", "del", "ins", "address", "svg")
	svgElements = set("svg", "g", "path", "circle", "rect", "line", "polyline", "polygon", "ellipse", "text", "tspan", "title", "desc", "defs",
		"linearGradient", "radialGradient", "stop", "use")
	globalAttrs = set("class", "id", "title", "lang", "dir", "role", "hidden")
	htmlAttrs   = map[string]map[string]bool{
		"a":        set("href"),
		"img":      set("src", "srcset", "alt", "width", "height", "loading", "decoding", "sizes"),
		"source":   set("src", "srcset", "type", "media", "sizes", "width", "height"),
		"time":     set("datetime"),
		"del":      set("datetime"),
		"ins":      set("datetime"),
		"details":  set("open"),
		"td":       set("colspan", "rowspan", "headers"),
		"th":       set("colspan", "rowspan", "headers", "scope", "abbr"),
		"col":      set("span"),
		"colgroup": set("span"),
		"ol":       set("start", "reversed", "type"),
		"li":       set("value"),
	}
	// Presentation attributes of the SVG subset; no event handlers, no
	// external references.
	svgAttrs = set("viewBox", "preserveAspectRatio", "width", "height", "x", "y", "x1", "y1", "x2", "y2", "cx", "cy", "r", "rx", "ry", "fx", "fy",
		"fr", "d", "points", "pathLength", "transform", "fill", "fill-opacity", "fill-rule", "stroke", "stroke-width", "stroke-opacity",
		"stroke-linecap", "stroke-linejoin", "stroke-dasharray", "stroke-dashoffset", "stroke-miterlimit", "opacity", "offset", "stop-color",
		"stop-opacity", "gradientUnits", "gradientTransform", "spreadMethod", "font-family", "font-size", "font-weight", "font-style",
		"text-anchor", "dominant-baseline", "alignment-baseline", "dx", "dy", "rotate", "textLength", "lengthAdjust", "letter-spacing",
		"clip-rule", "vector-effect", "visibility", "display", "color", "shape-rendering", "focusable")
	ariaAttr     = regexp.MustCompile(`^aria-[a-z]{1,40}$`)
	dataAttr     = regexp.MustCompile(`^data-[a-z0-9][a-z0-9_.-]{0,60}$`)
	slotElement  = regexp.MustCompile(`^wmi-[a-z][a-z0-9-]{0,40}$`)
	svgURLValue  = regexp.MustCompile(`^\s*url\(\s*#[A-Za-z_][A-Za-z0-9_.-]{0,100}\s*\)\s*(?:[a-z]+|#[0-9a-fA-F]{3,8})?\s*$`)
	fragmentHref = regexp.MustCompile(`^#[A-Za-z_][A-Za-z0-9_.:-]{0,100}$`)
	srcDataURL   = regexp.MustCompile(`^data:image/(?:png|jpeg|gif|webp)(?:;base64)?,[A-Za-z0-9+/=%._~-]*$`)
	srcDescr     = regexp.MustCompile(`^[0-9]{1,5}(?:\.[0-9]{1,3})?[wx]$`)
	schemePrefix = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*):`)
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// slotAttrNames are the attributes any slot takes; which slot takes which
// is checked when slots are expanded.
func slotAttrNames() map[string]bool {
	out := map[string]bool{}
	for _, s := range slotTable {
		for _, a := range s.Attributes {
			out[a.Name] = true
		}
	}
	return out
}

var slotAttrs = slotAttrNames()

// Why an element is refused, for the editor.
func elementReason(n *html.Node) string {
	if n.Namespace == "math" {
		return "MathML is not supported on status pages"
	}
	if n.Namespace == "svg" {
		return "it is not in the SVG subset status pages allow (shapes, text, gradients and use)"
	}
	switch n.Data {
	case "script":
		return "status pages run no script"
	case "style":
		return "styles belong in the page's CSS"
	case "link", "meta", "base", "title", "head", "html", "body":
		return "Core writes the page's head"
	case "iframe", "frame", "frameset", "object", "embed", "applet", "portal", "fencedframe":
		return "status pages embed no other documents"
	case "form", "input", "button", "textarea", "select", "option", "optgroup", "datalist", "output", "label", "fieldset", "legend":
		return "status pages take no input"
	case "template", "slot":
		return "templates are not supported; use the wmi-* slots"
	case "noscript", "noembed", "noframes":
		return "status pages run no script, so there is nothing to fall back from"
	case "audio", "video", "track", "canvas", "map", "area", "dialog":
		return "it is not on the list of allowed elements"
	}
	return "it is not on the list of allowed elements"
}

// tagName is how a finding names an element.
func tagName(n *html.Node) string {
	name := n.Data
	if utf8.RuneCountInString(name) > 40 {
		name = string([]rune(name)[:40]) + "…"
	}
	return "<" + name + ">"
}

func lineText(p position) string {
	if p.line == 0 {
		return ""
	}
	return fmt.Sprintf(" (line %d)", p.line)
}

type position struct{ line, col int }

// markPositions gives every start tag a posAttr with its line and column.
func markPositions(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	b.Grow(len(src) + len(src)/4)
	off, copied := 0, 0
	line, col := 1, 1
	foreign := 0
	advance := func(s string) {
		for _, r := range s {
			if r == '\n' {
				line, col = line+1, 1
			} else {
				col++
			}
		}
	}
	for {
		z.AllowCDATA(foreign > 0)
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		n := len(z.Raw())
		if off+n > len(src) {
			// The tokenizer and the source disagree: give up on positions.
			return src
		}
		raw := src[off : off+n]
		if (tt == html.StartTagToken || tt == html.SelfClosingTagToken) && len(raw) > 1 && raw[0] == '<' {
			end := 1
			for end < len(raw) && !strings.ContainsRune(" \t\n\f\r/>", rune(raw[end])) {
				end++
			}
			name := strings.ToLower(raw[1:end])
			b.WriteString(src[copied : off+end])
			fmt.Fprintf(&b, ` %s="%d:%d"`, posAttr, line, col)
			copied = off + end
			if tt == html.StartTagToken && (name == "svg" || name == "math") {
				foreign++
			}
			if tt == html.StartTagToken && foreign > 0 {
				z.NextIsNotRawText()
			}
		} else if tt == html.EndTagToken && foreign > 0 {
			name := strings.ToLower(strings.TrimRight(strings.TrimPrefix(raw, "</"), " \t\n\f\r>"))
			if name == "svg" || name == "math" {
				foreign--
			}
		}
		advance(raw)
		off += n
	}
	b.WriteString(src[copied:])
	return b.String()
}

// takePosition removes the marker attributes from n and returns the first.
func takePosition(n *html.Node) (position, bool) {
	var p position
	found := false
	kept := n.Attr[:0]
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == posAttr {
			if !found {
				if l, c, ok := strings.Cut(a.Val, ":"); ok {
					p.line, _ = strconv.Atoi(l)
					p.col, _ = strconv.Atoi(c)
					found = p.line > 0
				}
			}
			continue
		}
		kept = append(kept, a)
	}
	n.Attr = kept
	return p, found
}

type sanitizer struct {
	o        tmplOptions
	findings []Finding
	nodes    int
	depthHit bool
	nodesHit bool
	// slots are the positions of the kept slots, in document order.
	slots []position
}

func (s *sanitizer) add(kind string, p position, format string, args ...any) {
	if len(s.findings) >= 200 {
		return
	}
	s.findings = append(s.findings, Finding{Kind: kind, Message: fmt.Sprintf(format, args...), Line: p.line, Column: p.col})
}

// sanitizeTemplate cleans a template and returns it with what was changed.
// The error is an *errTemplate when the template cannot be read at all.
func sanitizeTemplate(src string, o tmplOptions) (string, []Finding, error) {
	s, err := sanitizeTemplateFull(src, o)
	if err != nil {
		return "", nil, err
	}
	return s.html, s.findings, nil
}

// sanitized is a cleaned template with its findings and the positions of
// its slots in the source.
type sanitized struct {
	html     string
	findings []Finding
	slots    []position
}

func sanitizeTemplateFull(src string, o tmplOptions) (sanitized, error) {
	fail := func(msg string) (sanitized, error) {
		return sanitized{}, &errTemplate{msg: msg, findings: []Finding{{Kind: "limit", Message: msg}}}
	}
	if len(src) > MaxTemplate {
		return fail(fmt.Sprintf("The template is %d KiB; the limit is %d KiB", len(src)>>10, MaxTemplate>>10))
	}
	if !utf8.ValidString(src) {
		return fail("The template is not valid UTF-8 text")
	}
	first, err := sanitizePass(markPositions(src), o)
	if err != nil {
		return sanitized{}, err
	}
	// Parsing what was written can still move things (the parser fixes
	// nesting once more); repeat until it settles.
	out := first.html
	for i := 0; i < 4; i++ {
		again, err := sanitizePass(out, o)
		if err != nil {
			return sanitized{}, err
		}
		if again.html == out {
			first.html = out
			return first, nil
		}
		out = again.html
	}
	return fail("The template's structure does not settle when it is read; simplify its nesting")
}

// parseBody parses HTML as the content of <body>.
func parseBody(src string) (*html.Node, error) {
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
	if err != nil {
		return nil, err
	}
	root := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	for _, n := range nodes {
		if n.Parent != nil {
			n.Parent.RemoveChild(n)
		}
		root.AppendChild(n)
	}
	return root, nil
}

func sanitizePass(src string, o tmplOptions) (sanitized, error) {
	root, err := parseBody(src)
	if err != nil {
		msg := "The template could not be read: " + err.Error()
		return sanitized{}, &errTemplate{msg: msg, findings: []Finding{{Kind: "limit", Message: msg}}}
	}
	s := &sanitizer{o: o}
	s.clean(root, 0, position{})
	var b strings.Builder
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if err := html.Render(&b, c); err != nil {
			return sanitized{}, &errTemplate{msg: "The template could not be written back: " + err.Error()}
		}
	}
	return sanitized{html: b.String(), findings: s.findings, slots: s.slots}, nil
}

// clean sanitizes n's children.
func (s *sanitizer) clean(n *html.Node, depth int, at position) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.TextNode:
			s.nodes++
			if s.nodes > maxTemplateNodes {
				s.limitNodes(n, c, at)
				return
			}
		case html.ElementNode:
			p, ok := takePosition(c)
			if !ok {
				p = at
			}
			s.nodes++
			switch {
			case s.nodes > maxTemplateNodes:
				s.limitNodes(n, c, p)
				return
			case depth+1 > maxTemplateDepth:
				if !s.depthHit {
					s.depthHit = true
					s.add("limit", p, "Removed %s and what it holds%s: elements nest at most %d deep", tagName(c), lineText(p), maxTemplateDepth)
				}
				n.RemoveChild(c)
			case !s.allowedElement(c):
				s.add("removed-element", p, "Removed %s%s: %s", tagName(c), lineText(p), elementReason(c))
				n.RemoveChild(c)
			default:
				if isSlot(c) {
					s.slots = append(s.slots, p)
				}
				s.cleanAttrs(c, p)
				s.clean(c, depth+1, p)
			}
		default:
			// Comments, doctypes and anything else go silently: comments
			// are a classic way to confuse sanitizers and browsers alike.
			n.RemoveChild(c)
		}
		c = next
	}
}

// limitNodes removes c and everything after it under n.
func (s *sanitizer) limitNodes(n, c *html.Node, p position) {
	if !s.nodesHit {
		s.nodesHit = true
		s.add("limit", p, "Removed everything from %s on%s: a template holds at most %d elements and texts", tagName(c), lineText(p), maxTemplateNodes)
	}
	for c != nil {
		next := c.NextSibling
		n.RemoveChild(c)
		c = next
	}
}

func (s *sanitizer) allowedElement(n *html.Node) bool {
	switch n.Namespace {
	case "":
		return htmlElements[n.Data] || slotElement.MatchString(n.Data)
	case "svg":
		return svgElements[n.Data]
	}
	return false
}

// cleanAttrs keeps n's allowed attributes, checking URLs.
func (s *sanitizer) cleanAttrs(n *html.Node, p position) {
	kept := make([]html.Attribute, 0, len(n.Attr))
	slot := n.Namespace == "" && slotElement.MatchString(n.Data)
	hasHref := false
	for _, a := range n.Attr {
		key := a.Key
		if a.Namespace != "" {
			key = a.Namespace + ":" + a.Key
		}
		low := strings.ToLower(key)
		switch {
		case a.Namespace == "" && (key == "xmlns" || strings.HasPrefix(key, "xmlns:")),
			a.Namespace == "xmlns":
			// Namespace declarations mean nothing in HTML.
			continue
		case n.Data == "a" && n.Namespace == "" && key == "rel":
			// Links get Core's rel below.
			continue
		case strings.HasPrefix(low, "on"):
			s.add("removed-attribute", p, "Removed %s from %s%s: status pages run no script", clipAttr(key), tagName(n), lineText(p))
			continue
		case low == "style":
			s.add("removed-attribute", p, "Removed the style attribute from %s%s: styles belong in the page's CSS", tagName(n), lineText(p))
			continue
		case slot:
			if a.Namespace == "" && slotAttrs[key] {
				kept = append(kept, a)
			} else {
				s.add("removed-attribute", p, "Removed %s from %s%s: the slot does not take it", clipAttr(key), tagName(n), lineText(p))
			}
			continue
		}
		if n.Namespace == "svg" {
			if v, ok := s.svgAttr(n, a, p); ok {
				a.Val = v
				kept = append(kept, a)
			}
			continue
		}
		if a.Namespace != "" {
			s.add("removed-attribute", p, "Removed %s from %s%s: it is not on the list of allowed attributes", clipAttr(key), tagName(n), lineText(p))
			continue
		}
		switch {
		case globalAttrs[key] || ariaAttr.MatchString(key) || dataAttr.MatchString(key):
		case htmlAttrs[n.Data][key]:
		default:
			reason := "it is not on the list of allowed attributes"
			if key == "formaction" || key == "action" {
				reason = "status pages take no input"
			} else if key == "target" {
				reason = "links open where the visitor chooses"
			}
			s.add("removed-attribute", p, "Removed %s from %s%s: %s", clipAttr(key), tagName(n), lineText(p), reason)
			continue
		}
		switch key {
		case "href":
			v, ok := checkHref(a.Val)
			if !ok {
				s.add("removed-url", p, "Removed the link %s from %s%s: links may be http, https, mailto, #fragment or relative", clipURL(a.Val), tagName(n), lineText(p))
				continue
			}
			a.Val = v
			hasHref = true
		case "src":
			v, err := s.o.checkSrc(a.Val)
			if err != nil {
				s.add("removed-url", p, "Removed src %s from %s%s: %v", clipURL(a.Val), tagName(n), lineText(p), err)
				continue
			}
			a.Val = v
		case "srcset":
			v, err := s.o.checkSrcset(a.Val)
			if err != nil {
				s.add("removed-url", p, "Removed srcset from %s%s: %v", tagName(n), lineText(p), err)
				continue
			}
			a.Val = v
		}
		kept = append(kept, a)
	}
	if n.Namespace == "" && n.Data == "a" && hasHref {
		kept = append(kept, html.Attribute{Key: "rel", Val: "noopener noreferrer nofollow"})
	}
	n.Attr = kept
}

// svgAttr checks one attribute of an SVG element.
func (s *sanitizer) svgAttr(n *html.Node, a html.Attribute, p position) (string, bool) {
	key := a.Key
	if a.Namespace != "" {
		key = a.Namespace + ":" + a.Key
	}
	if a.Namespace == "xlink" && a.Key == "href" || a.Namespace == "" && a.Key == "href" {
		if n.Data == "use" && fragmentHref.MatchString(strings.TrimSpace(a.Val)) {
			return strings.TrimSpace(a.Val), true
		}
		s.add("removed-url", p, "Removed %s %s from %s%s: SVG may only refer to its own #fragments, from <use>", key, clipURL(a.Val), tagName(n), lineText(p))
		return "", false
	}
	if a.Namespace != "" || !(globalAttrs[key] && key != "hidden" || svgAttrs[key] || ariaAttr.MatchString(key) || dataAttr.MatchString(key)) {
		s.add("removed-attribute", p, "Removed %s from %s%s: it is not one of the SVG presentation attributes allowed", clipAttr(key), tagName(n), lineText(p))
		return "", false
	}
	low := strings.ToLower(a.Val)
	if strings.Contains(low, "url(") && !svgURLValue.MatchString(a.Val) || strings.Contains(low, "javascript:") || strings.Contains(low, "expression(") {
		s.add("removed-url", p, "Removed %s=%s from %s%s: SVG may only refer to its own #fragments", key, clipURL(a.Val), tagName(n), lineText(p))
		return "", false
	}
	return a.Val, true
}

func clipAttr(s string) string {
	if utf8.RuneCountInString(s) > 40 {
		return string([]rune(s)[:40]) + "…"
	}
	return s
}

func clipURL(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > 60 {
		s = string([]rune(s)[:57]) + "…"
	}
	return `"` + s + `"`
}

// cleanURL removes what browsers ignore in a URL (tab and newline anywhere,
// controls and spaces around it) and refuses other control characters.
func cleanURL(v string) (string, bool) {
	v = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, v)
	v = strings.TrimFunc(v, func(r rune) bool { return r <= ' ' })
	if strings.IndexFunc(v, func(r rune) bool { return r < ' ' || r == 0x7f }) >= 0 || len(v) > 2048 {
		return "", false
	}
	return v, true
}

// checkHref allows http, https, mailto, #fragment and relative links.
func checkHref(v string) (string, bool) {
	v, ok := cleanURL(v)
	if !ok || v == "" {
		return "", false
	}
	if m := schemePrefix.FindStringSubmatch(v); m != nil {
		switch strings.ToLower(m[1]) {
		case "http", "https":
			u, err := url.Parse(v)
			if err != nil || u.Host == "" {
				return "", false
			}
			return v, true
		case "mailto":
			return v, true
		}
		return "", false
	}
	// A relative link: a colon before any /, ? or # would be a scheme.
	head := v
	if i := strings.IndexAny(v, "/?#"); i >= 0 {
		head = v[:i]
	}
	if strings.Contains(head, ":") {
		return "", false
	}
	return v, true
}

// checkSrc allows the page's own files, data: images and, when external,
// https: images.
func (o tmplOptions) checkSrc(v string) (string, error) {
	v, ok := cleanURL(v)
	if !ok || v == "" {
		return "", errors.New("it is empty or holds control characters")
	}
	switch {
	case cssAssetRel.MatchString(v):
		if o.slug != "" && !o.keepRelative {
			return "/status/" + o.slug + "/assets/" + cssAssetRel.FindStringSubmatch(v)[1], nil
		}
		return v, nil
	case cssAssetPath.MatchString(v):
		if o.slug != "" && cssAssetPath.FindStringSubmatch(v)[1] != o.slug {
			return "", errors.New("it is another page's file")
		}
		return v, nil
	case len(v) > 5 && strings.EqualFold(v[:5], "data:"):
		if i := strings.IndexByte(v, ','); i > 0 {
			if clean := strings.ToLower(v[:i]) + v[i:]; srcDataURL.MatchString(clean) {
				return clean, nil
			}
		}
		return "", errors.New("data: images may only be PNG, JPEG, GIF or WebP")
	case len(v) > 6 && strings.EqualFold(v[:6], "https:"):
		if !o.external {
			return "", errors.New("external images are off for this page (upload the file or turn on external images)")
		}
		u, err := url.Parse(v)
		if err != nil || u.Host == "" || u.User != nil {
			return "", errors.New("it is not a valid https address")
		}
		return "https:" + v[6:], nil
	}
	if o.external {
		return "", errors.New("images may be the page's files (assets/<id>), data: images or https: images")
	}
	return "", errors.New("images may be the page's files (assets/<id>) or data: images")
}

// checkSrcset checks each candidate of a srcset and writes it back.
func (o tmplOptions) checkSrcset(v string) (string, error) {
	var out []string
	rest := strings.TrimSpace(v)
	for rest != "" {
		rest = strings.TrimLeft(rest, " \t\n\f\r,")
		if rest == "" {
			break
		}
		end := strings.IndexAny(rest, " \t\n\f\r")
		if end < 0 {
			end = len(rest)
		}
		u := rest[:end]
		rest = rest[end:]
		descr := ""
		if strings.HasSuffix(u, ",") {
			u = strings.TrimRight(u, ",")
		} else {
			i := strings.IndexByte(rest, ',')
			if i < 0 {
				i = len(rest)
			}
			descr = strings.TrimSpace(rest[:i])
			rest = rest[i:]
		}
		clean, err := o.checkSrc(u)
		if err != nil {
			return "", fmt.Errorf("%s: %v", clipURL(u), err)
		}
		if descr != "" && !srcDescr.MatchString(descr) {
			return "", fmt.Errorf("%q is not a width (480w) or density (2x)", clipAttr(descr))
		}
		if descr != "" {
			clean += " " + descr
		}
		out = append(out, clean)
		if len(out) > 20 {
			return "", errors.New("it lists more than 20 images")
		}
	}
	if len(out) == 0 {
		return "", errors.New("it is empty")
	}
	return strings.Join(out, ", "), nil
}

// allowedAttrFor reports whether a sanitized tree may hold the attribute;
// tests use it to check output independently of the walk.
func allowedAttrFor(n *html.Node, a html.Attribute) bool {
	key := a.Key
	if n.Namespace == "" && slotElement.MatchString(n.Data) {
		return a.Namespace == "" && slotAttrs[key]
	}
	if n.Namespace == "svg" {
		if a.Key == "href" && (a.Namespace == "" || a.Namespace == "xlink") {
			return n.Data == "use" && fragmentHref.MatchString(a.Val)
		}
		return a.Namespace == "" && (globalAttrs[key] && key != "hidden" || svgAttrs[key] || ariaAttr.MatchString(key) || dataAttr.MatchString(key))
	}
	if a.Namespace != "" {
		return false
	}
	return globalAttrs[key] || ariaAttr.MatchString(key) || dataAttr.MatchString(key) || htmlAttrs[n.Data][key] || n.Data == "a" && key == "rel"
}
