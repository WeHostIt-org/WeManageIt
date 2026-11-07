package flows

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/andybalholm/cascadia"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func init() { registerNode(htmlNode{}) }

// htmlNode reads HTML: it extracts values by CSS selector into fields,
// turns HTML into plain text, or turns items into an HTML table. It parses
// HTML as a browser would and never runs or fetches anything in it.
type htmlNode struct{}

var (
	htmlOperations = []string{"extract", "toText", "toTable"}
	htmlReturns    = []string{"text", "attribute", "html", "outerHtml", "value"}
)

func (htmlNode) Spec() NodeSpec {
	extract, toText := show("operation", "extract"), show("operation", []string{"extract", "toText"})
	return NodeSpec{Type: "core.html", Version: 1, Title: "HTML", Group: "data", Mode: "once", Icon: "code-xml", Docs: "flow-nodes/html.md",
		Description: "Extracts values from HTML by CSS selector, turns HTML into text, or turns items into an HTML table.",
		Parameters: []ParamSpec{
			{Name: "operation", Label: "Operation", Type: "options", Options: htmlOperations, Default: "extract", Required: true, Choices: []Choice{
				{Value: "extract", Label: "Extract by CSS selector"}, {Value: "toText", Label: "HTML to text"}, {Value: "toTable", Label: "Items to HTML table"}}},
			{Name: "source", Label: "HTML from", Type: "options", Options: []string{"json", "binary"}, Default: "json", ShowWhen: toText,
				Choices: []Choice{{Value: "json", Label: "A field"}, {Value: "binary", Label: "A file"}}},
			{Name: "field", Label: "HTML field", Type: "string", Default: "data", ShowWhen: toText,
				Description: "The field that holds the HTML, or for a file the binary property."},
			{Name: "extractions", Label: "Values to extract", Type: "list", ShowWhen: extract,
				Description: "Each value has a field to put it in and a CSS selector, such as table.hosts td:nth-child(2) or a[href].",
				Fields: []ParamSpec{
					{Name: "key", Label: "Field", Type: "string", Required: true},
					{Name: "selector", Label: "CSS selector", Type: "string", Required: true},
					{Name: "return", Label: "Return", Type: "options", Options: htmlReturns, Default: "text"},
					{Name: "attribute", Label: "Attribute", Type: "string", Description: "For Return attribute, such as href."},
					{Name: "all", Label: "Every match, as a list", Type: "boolean", Default: false},
				}},
			{Name: "trim", Label: "Trim and collapse spaces", Type: "boolean", Default: true, ShowWhen: extract},
			{Name: "keepFields", Label: "Keep the item's other fields", Type: "boolean", Default: false, ShowWhen: extract},
			{Name: "outputField", Label: "Put the text in", Type: "string", Default: "text", ShowWhen: show("operation", "toText")},
			{Name: "skipSelectors", Label: "Leave out", Type: "string", Default: "script, style, noscript, template, head", ShowWhen: show("operation", "toText"),
				Description: "CSS selectors of elements to leave out of the text."},
			{Name: "keepLinks", Label: "Keep link addresses", Type: "boolean", Default: false, ShowWhen: show("operation", "toText"),
				Description: "Write links as text (address)."},
			{Name: "tableFields", Label: "Columns", Type: "fieldList", ShowWhen: show("operation", "toTable"),
				Description: "Empty uses the first item's fields."},
			{Name: "tableField", Label: "Put the table in", Type: "string", Default: "table", ShowWhen: show("operation", "toTable")},
		}}
}
func (htmlNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (htmlNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "operation", htmlOperations, problem)
	checkOption(n, "source", []string{"json", "binary"}, problem)
	if optionOr(n, "operation", "extract") == "extract" {
		rows, _ := n.Parameters["extractions"].([]any)
		if n.Parameters["extractions"] != nil && len(rows) == 0 {
			problem("add a value to extract")
		}
		for _, r := range rows {
			row, _ := r.(map[string]any)
			sel := str(row["selector"])
			if strings.TrimSpace(str(row["key"])) == "" {
				problem("give each value a field")
			}
			if sel == "" {
				problem("give each value a CSS selector")
			} else if !strings.Contains(sel, "{{") {
				if _, err := cascadia.ParseGroup(sel); err != nil {
					problem("the CSS selector %q does not parse: %v", sel, err)
				}
			}
			if ret := str(row["return"]); ret != "" && !containsStr(htmlReturns, ret) {
				problem("return text, attribute, html, outerHtml or value")
			} else if ret == "attribute" && str(row["attribute"]) == "" {
				problem("name the attribute to return for %s", sel)
			}
		}
	}
}

func containsStr(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

func (htmlNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	op := optionOr(c.Node, "operation", "extract")
	in := c.input0()
	if op == "toTable" {
		p, err := c.Params()
		if err != nil {
			return nil, err
		}
		t, err := htmlTable(in, fieldNames(p["tableFields"]))
		if err != nil {
			return nil, err
		}
		return one([]Item{{JSON: map[string]any{orName(str(p["tableField"]), "table"): t}}}), nil
	}
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		src, err := c.htmlSource(ctx, it, p)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		doc, err := xhtml.Parse(strings.NewReader(src))
		if err != nil {
			return nil, fmt.Errorf("item %d: the HTML does not parse: %w", i, err)
		}
		var o Item
		if op == "toText" {
			skip, err := cascadia.ParseGroup(orName(str(p["skipSelectors"]), "script, style, noscript, template, head"))
			if err != nil {
				return nil, fmt.Errorf("leave out: %w", err)
			}
			o = cloneItem(it)
			setField(o.JSON, orName(str(p["outputField"]), "text"), htmlToText(doc, skip, boolOf(p["keepLinks"], false)), true)
		} else {
			o = Item{JSON: map[string]any{}, Binary: it.Binary}
			if boolOf(p["keepFields"], false) {
				o = cloneItem(it)
			}
			rows, _ := p["extractions"].([]any)
			for _, r := range rows {
				row, _ := r.(map[string]any)
				v, err := htmlExtract(doc, row, boolOf(p["trim"], true))
				if err != nil {
					return nil, fmt.Errorf("item %d: %w", i, err)
				}
				setField(o.JSON, str(row["key"]), v, true)
			}
		}
		o.PairedItem = []Pair{{Item: i}}
		out = append(out, o)
	}
	return one(out), nil
}

// htmlSource is an item's HTML, from a field or a file.
func (c *NodeCall) htmlSource(ctx context.Context, it Item, p map[string]any) (string, error) {
	field := orName(str(p["field"]), "data")
	if str(p["source"]) == "binary" {
		ref, ok := it.Binary[field]
		if !ok {
			return "", fmt.Errorf("the item has no file %s", field)
		}
		b, err := c.ReadFile(ctx, ref, maxXMLBytes)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	v, ok := getField(it.JSON, field, true)
	if !ok {
		return "", fmt.Errorf("the item has no field %s", field)
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s is %s, not HTML text", field, jsonTypeName(v))
	}
	return s, nil
}

var spaces = regexp.MustCompile(`\s+`)

// htmlExtract is one extraction's value: the first match's, or every
// match's as a list.
func htmlExtract(doc *xhtml.Node, row map[string]any, trim bool) (any, error) {
	sel, err := cascadia.ParseGroup(str(row["selector"]))
	if err != nil {
		return nil, fmt.Errorf("the CSS selector %q does not parse: %v", str(row["selector"]), err)
	}
	ret := orName(str(row["return"]), "text")
	attr := str(row["attribute"])
	value := func(n *xhtml.Node) any {
		var s string
		switch ret {
		case "attribute":
			found := false
			for _, a := range n.Attr {
				if strings.EqualFold(a.Key, attr) {
					s, found = a.Val, true
					break
				}
			}
			if !found {
				return nil
			}
		case "html":
			var b bytes.Buffer
			for k := n.FirstChild; k != nil; k = k.NextSibling {
				_ = xhtml.Render(&b, k)
			}
			s = b.String()
		case "outerHtml":
			var b bytes.Buffer
			_ = xhtml.Render(&b, n)
			s = b.String()
		case "value":
			s = htmlFormValue(n)
		default:
			s = textContent(n)
		}
		if trim && ret != "html" && ret != "outerHtml" {
			s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
		}
		return s
	}
	if all, _ := row["all"].(bool); all {
		matches := cascadia.QueryAll(doc, sel)
		out := make([]any, 0, len(matches))
		for _, m := range matches {
			if v := value(m); v != nil {
				out = append(out, v)
			}
		}
		return out, nil
	}
	m := cascadia.Query(doc, sel)
	if m == nil {
		return nil, nil
	}
	return value(m), nil
}

// htmlFormValue is a form control's value.
func htmlFormValue(n *xhtml.Node) string {
	attr := func(k string) (string, bool) {
		for _, a := range n.Attr {
			if a.Key == k {
				return a.Val, true
			}
		}
		return "", false
	}
	switch n.DataAtom {
	case atom.Textarea:
		return textContent(n)
	case atom.Select:
		var first, chosen *xhtml.Node
		var walk func(*xhtml.Node)
		walk = func(x *xhtml.Node) {
			for k := x.FirstChild; k != nil; k = k.NextSibling {
				if k.Type == xhtml.ElementNode && k.DataAtom == atom.Option {
					if first == nil {
						first = k
					}
					for _, a := range k.Attr {
						if a.Key == "selected" && chosen == nil {
							chosen = k
						}
					}
				}
				walk(k)
			}
		}
		walk(n)
		if chosen == nil {
			chosen = first
		}
		if chosen == nil {
			return ""
		}
		for _, a := range chosen.Attr {
			if a.Key == "value" {
				return a.Val
			}
		}
		return textContent(chosen)
	}
	v, _ := attr("value")
	return v
}

// textContent is all the text under a node.
func textContent(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		if x.Type == xhtml.TextNode {
			b.WriteString(x.Data)
		}
		for k := x.FirstChild; k != nil; k = k.NextSibling {
			walk(k)
		}
	}
	walk(n)
	return b.String()
}

// htmlBlocks are elements that start a new line in text.
var htmlBlocks = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Section: true, atom.Article: true, atom.Header: true, atom.Footer: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true, atom.Ul: true, atom.Ol: true, atom.Li: true,
	atom.Table: true, atom.Tr: true, atom.Blockquote: true, atom.Pre: true, atom.Hr: true, atom.Main: true, atom.Nav: true, atom.Aside: true,
	atom.Dl: true, atom.Dt: true, atom.Dd: true, atom.Form: true, atom.Fieldset: true, atom.Figure: true, atom.Figcaption: true}

// htmlToText turns a document into readable text: blocks on lines of their
// own, list items with a dash, table cells separated by tabs, and the
// elements skip matches left out.
func htmlToText(doc *xhtml.Node, skip cascadia.Matcher, links bool) string {
	var b textBuf
	newline := func() {
		if b.last != 0 && b.last != '\n' {
			b.WriteString("\n")
		}
	}
	var walk func(*xhtml.Node, bool)
	walk = func(n *xhtml.Node, pre bool) {
		switch n.Type {
		case xhtml.TextNode:
			t := n.Data
			if !pre {
				t = spaces.ReplaceAllString(t, " ")
				if b.last == 0 || b.last == '\n' || b.last == ' ' || b.last == '\t' {
					t = strings.TrimLeft(t, " ")
				}
			}
			b.WriteString(t)
			return
		case xhtml.ElementNode:
			if skip != nil && skip.Match(n) {
				return
			}
			switch n.DataAtom {
			case atom.Br:
				b.WriteString("\n")
				return
			case atom.Td, atom.Th:
				if n.PrevSibling != nil {
					b.WriteString("\t")
				}
			case atom.Li:
				newline()
				b.WriteString("- ")
			case atom.Pre:
				newline()
				pre = true
			default:
				if htmlBlocks[n.DataAtom] {
					newline()
				}
			}
		}
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			walk(k, pre)
		}
		if n.Type == xhtml.ElementNode {
			if n.DataAtom == atom.A && links {
				for _, a := range n.Attr {
					if a.Key == "href" && a.Val != "" && !strings.HasPrefix(a.Val, "#") {
						b.WriteString(" (" + a.Val + ")")
					}
				}
			}
			if htmlBlocks[n.DataAtom] && n.DataAtom != atom.Li {
				newline()
				// Paragraphs, headings, lists and tables end with a blank
				// line.
				switch n.DataAtom {
				case atom.P, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Ul, atom.Ol, atom.Table, atom.Pre, atom.Blockquote:
					b.WriteString("\n")
				}
			}
		}
	}
	walk(doc, false)
	lines := strings.Split(b.String(), "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// htmlTable writes items as an HTML table, with the text escaped.
func htmlTable(items []Item, cols []string) (string, error) {
	if len(cols) == 0 && len(items) > 0 {
		cols = sortedKeys(items[0].JSON)
	}
	var b strings.Builder
	b.WriteString("<table>\n<thead><tr>")
	for _, c := range cols {
		b.WriteString("<th>" + html.EscapeString(c) + "</th>")
	}
	b.WriteString("</tr></thead>\n<tbody>\n")
	for _, it := range items {
		b.WriteString("<tr>")
		for _, c := range cols {
			v, _ := getField(it.JSON, c, true)
			b.WriteString("<td>" + html.EscapeString(scalarText(v)) + "</td>")
		}
		b.WriteString("</tr>\n")
		if b.Len() > maxItemBytes {
			return "", fmt.Errorf("the table is over 1 MiB, the most an item can hold; make fewer items or columns")
		}
	}
	b.WriteString("</tbody>\n</table>")
	return b.String(), nil
}

// textBuf is text being written, with its last byte.
type textBuf struct {
	strings.Builder
	last byte
}

func (t *textBuf) WriteString(s string) {
	if s != "" {
		t.Builder.WriteString(s)
		t.last = s[len(s)-1]
	}
}
