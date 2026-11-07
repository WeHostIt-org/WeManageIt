package flows

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func init() { registerNode(markdownNode{}) }

// markdownNode turns Markdown into HTML (CommonMark with GitHub's tables,
// strikethrough, task lists and links) and HTML back into Markdown. Raw
// HTML in Markdown is left out unless the node allows it.
type markdownNode struct{}

var markdownModes = []string{"toHtml", "toMarkdown"}

func (markdownNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.markdown", Version: 1, Title: "Markdown", Group: "data", Mode: "once", Icon: "file-text", Docs: "flow-nodes/markdown.md",
		Description: "Turns Markdown into HTML, or HTML into Markdown.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Mode", Type: "options", Options: markdownModes, Default: "toHtml", Required: true,
				Choices: []Choice{{Value: "toHtml", Label: "Markdown to HTML"}, {Value: "toMarkdown", Label: "HTML to Markdown"}}},
			{Name: "text", Label: "Markdown or HTML", Type: "string", Default: "{{ $json.data }}", Description: "The text to turn, usually an expression such as {{ $json.body }}."},
			{Name: "outputField", Label: "Put the result in", Type: "string", Default: "data"},
			{Name: "allowHtml", Label: "Keep raw HTML", Type: "boolean", Default: false, ShowWhen: show("mode", "toHtml"),
				Description: "Pass HTML written in the Markdown through. Leave off for text from people you do not trust."},
			{Name: "hardBreaks", Label: "Line breaks as <br>", Type: "boolean", Default: false, ShowWhen: show("mode", "toHtml")},
		}}
}
func (markdownNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (markdownNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "mode", markdownModes, problem)
}

func (markdownNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	mode := optionOr(c.Node, "mode", "toHtml")
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		raw := p["text"]
		if _, set := c.Node.Parameters["text"]; !set {
			raw, _ = getField(it.JSON, "data", false)
		}
		text, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("item %d: the text is %s, not text", i, jsonTypeName(raw))
		}
		var v string
		if mode == "toMarkdown" {
			if v, err = htmlToMarkdown(text); err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
		} else if v, err = markdownToHTML(text, boolOf(p["allowHtml"], false), boolOf(p["hardBreaks"], false)); err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		o := cloneItem(it)
		setField(o.JSON, orName(str(p["outputField"]), "data"), v, true)
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}

func markdownToHTML(src string, allowHTML, hardBreaks bool) (string, error) {
	var ro []renderer.Option
	if allowHTML {
		ro = append(ro, html.WithUnsafe())
	}
	if hardBreaks {
		ro = append(ro, html.WithHardWraps())
	}
	md := goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithRendererOptions(ro...))
	var b bytes.Buffer
	if err := md.Convert([]byte(src), &b); err != nil {
		return "", err
	}
	return b.String(), nil
}

// --- HTML to Markdown ----------------------------------------------------

// htmlToMarkdown writes HTML as CommonMark with GitHub's tables: headings,
// paragraphs, emphasis, code, links, images, lists, quotes, rules and
// tables. Scripts and styles are left out; other elements give their
// text.
func htmlToMarkdown(src string) (string, error) {
	doc, err := xhtml.Parse(strings.NewReader(src))
	if err != nil {
		return "", fmt.Errorf("the HTML does not parse: %w", err)
	}
	w := &mdWriter{}
	w.children(doc)
	return strings.TrimSpace(collapseBlank(w.b.String())) + "\n", nil
}

type mdWriter struct {
	b     textBuf
	lists []mdList
	quote int
	pre   bool
}

type mdList struct {
	ordered bool
	n       int
}

// block starts a block on a line of its own after a blank line; inside a
// list item, blocks run on in the item.
func (w *mdWriter) block() {
	if w.b.last == 0 || len(w.lists) > 0 {
		return
	}
	if w.b.last != '\n' {
		w.b.WriteString("\n")
	}
	w.b.WriteString(w.prefix() + "\n")
	w.b.WriteString(w.prefix())
}

// line starts a new line within a block.
func (w *mdWriter) line() {
	if w.b.last != 0 && w.b.last != '\n' {
		w.b.WriteString("\n")
	}
	w.b.WriteString(w.prefix())
}

// prefix is the quote markers a line starts with.
func (w *mdWriter) prefix() string { return strings.Repeat("> ", w.quote) }

func (w *mdWriter) children(n *xhtml.Node) {
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		w.node(k)
	}
}

func attrOf(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// mdEscape escapes the characters Markdown would read as markup.
var mdEscape = strings.NewReplacer(`\`, `\\`, "*", `\*`, "_", `\_`, "`", "\\`", "[", `\[`, "]", `\]`, "<", `\<`, "#", `\#`)

func (w *mdWriter) node(n *xhtml.Node) {
	switch n.Type {
	case xhtml.TextNode:
		if w.pre {
			w.b.WriteString(strings.ReplaceAll(n.Data, "\n", "\n"+w.prefix()))
			return
		}
		t := spaces.ReplaceAllString(n.Data, " ")
		if w.b.last == 0 || w.b.last == '\n' || w.b.last == ' ' {
			t = strings.TrimLeft(t, " ")
		}
		w.b.WriteString(mdEscape.Replace(t))
		return
	case xhtml.ElementNode:
	default:
		w.children(n)
		return
	}
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Noscript, atom.Template, atom.Head:
		return
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		w.block()
		w.b.WriteString(strings.Repeat("#", int(n.Data[1]-'0')) + " ")
		w.inline(n)
		w.block()
	case atom.P, atom.Div, atom.Section, atom.Article, atom.Main, atom.Header, atom.Footer:
		w.block()
		w.children(n)
		w.block()
	case atom.Br:
		w.b.WriteString("  \n" + w.prefix())
	case atom.Hr:
		w.block()
		w.b.WriteString("---")
		w.block()
	case atom.Strong, atom.B:
		w.wrap(n, "**")
	case atom.Em, atom.I:
		w.wrap(n, "_")
	case atom.Del, atom.S, atom.Strike:
		w.wrap(n, "~~")
	case atom.Code:
		if w.pre {
			w.children(n)
			return
		}
		t := textContent(n)
		fence := "`"
		if strings.Contains(t, "`") {
			fence = "`` "
			w.b.WriteString(fence + t + " ``")
			return
		}
		w.b.WriteString(fence + t + fence)
	case atom.Pre:
		w.block()
		lang := ""
		if c := n.FirstChild; c != nil && c.DataAtom == atom.Code {
			for _, cls := range strings.Fields(attrOf(c, "class")) {
				if l, ok := strings.CutPrefix(cls, "language-"); ok {
					lang = l
				}
			}
		}
		w.b.WriteString("```" + lang + "\n" + w.prefix())
		w.pre = true
		w.children(n)
		w.pre = false
		w.line()
		w.b.WriteString("```")
		w.block()
	case atom.A:
		href := attrOf(n, "href")
		if href == "" {
			w.children(n)
			return
		}
		w.b.WriteString("[")
		w.inline(n)
		w.b.WriteString("](" + mdURL(href) + ")")
	case atom.Img:
		w.b.WriteString("![" + mdEscape.Replace(attrOf(n, "alt")) + "](" + mdURL(attrOf(n, "src")) + ")")
	case atom.Ul, atom.Ol:
		if len(w.lists) == 0 {
			w.block()
		}
		w.lists = append(w.lists, mdList{ordered: n.DataAtom == atom.Ol})
		w.children(n)
		w.lists = w.lists[:len(w.lists)-1]
		if len(w.lists) == 0 {
			w.block()
		}
	case atom.Li:
		depth := len(w.lists)
		if depth == 0 {
			w.lists = append(w.lists, mdList{})
			depth = 1
		}
		l := &w.lists[depth-1]
		l.n++
		marker := "- "
		if l.ordered {
			marker = fmt.Sprintf("%d. ", l.n)
		}
		if w.b.last != 0 && w.b.last != '\n' {
			w.b.WriteString("\n")
		}
		w.b.WriteString(strings.Repeat("   ", depth-1) + strings.Repeat("> ", w.quote) + marker)
		w.children(n)
	case atom.Blockquote:
		w.block()
		w.quote++
		w.b.WriteString("> ")
		w.children(n)
		w.quote--
		w.block()
	case atom.Table:
		w.block()
		w.table(n)
		w.block()
	default:
		w.children(n)
	}
}

func (w *mdWriter) inline(n *xhtml.Node) { w.children(n) }

func (w *mdWriter) wrap(n *xhtml.Node, mark string) {
	t := strings.TrimSpace(textContent(n))
	if t == "" {
		return
	}
	w.b.WriteString(mark)
	w.children(n)
	w.b.WriteString(mark)
}

func mdURL(u string) string {
	if strings.ContainsAny(u, " ()") {
		return "<" + strings.ReplaceAll(u, ">", "%3E") + ">"
	}
	return u
}

// table writes a GitHub table: the first row is the header.
func (w *mdWriter) table(n *xhtml.Node) {
	var rows [][]string
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		for k := x.FirstChild; k != nil; k = k.NextSibling {
			if k.Type != xhtml.ElementNode {
				continue
			}
			if k.DataAtom == atom.Tr {
				var cells []string
				for c := k.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == xhtml.ElementNode && (c.DataAtom == atom.Td || c.DataAtom == atom.Th) {
						cw := &mdWriter{}
						cw.children(c)
						cells = append(cells, strings.ReplaceAll(strings.TrimSpace(strings.ReplaceAll(cw.b.String(), "\n", " ")), "|", `\|`))
					}
				}
				rows = append(rows, cells)
				continue
			}
			if k.DataAtom != atom.Table {
				walk(k)
			}
		}
	}
	walk(n)
	if len(rows) == 0 {
		return
	}
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	row := func(cells []string) {
		for len(cells) < cols {
			cells = append(cells, "")
		}
		w.b.WriteString("| " + strings.Join(cells, " | ") + " |")
	}
	row(rows[0])
	w.line()
	w.b.WriteString("|" + strings.Repeat(" --- |", cols))
	for _, r := range rows[1:] {
		w.line()
		row(r)
	}
}

// collapseBlank leaves at most one blank line in a row (a quote's blank
// lines included), and no spaces at the ends of lines other than
// Markdown's two-space breaks.
func collapseBlank(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		empty := strings.TrimSpace(strings.ReplaceAll(l, ">", "")) == ""
		if empty || !strings.HasSuffix(l, "  ") {
			l = strings.TrimRight(l, " ")
		}
		if empty {
			if blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
