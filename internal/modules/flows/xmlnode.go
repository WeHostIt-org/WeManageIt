package flows

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

func init() { registerNode(xmlNode{}) }

// xmlNode turns XML in a field into JSON and JSON into XML, for SOAP and
// older appliance APIs. It reads XML the way xml2js does (n8n's XML node):
// attributes under $, text under _ when an element has both, and repeated
// elements as lists. It never fetches or expands entities: a document that
// declares any is refused, so XXE and entity expansion cannot happen, and
// Go's decoder knows only the five predefined entities.
type xmlNode struct{}

var xmlModes = []string{"toJson", "toXml"}

const (
	maxXMLBytes    = 8 << 20
	maxXMLDepth    = 256
	maxXMLElements = 200_000
)

func (xmlNode) Spec() NodeSpec {
	toJSON, toXML := show("mode", "toJson"), show("mode", "toXml")
	return NodeSpec{Type: "core.xml", Version: 1, Title: "XML", Group: "data", Mode: "once", Icon: "file-code", Docs: "flow-nodes/xml.md",
		Description: "Turns XML into JSON, or JSON into XML. Entities and DTDs are refused.",
		Parameters: []ParamSpec{
			{Name: "mode", Label: "Mode", Type: "options", Options: xmlModes, Default: "toJson", Required: true,
				Choices: []Choice{{Value: "toJson", Label: "XML to JSON"}, {Value: "toXml", Label: "JSON to XML"}}},
			{Name: "field", Label: "XML field", Type: "string", Default: "data", ShowWhen: toJSON, Description: "The field that holds the XML."},
			{Name: "outputField", Label: "Put the JSON in", Type: "string", ShowWhen: toJSON,
				Description: "Empty makes the parsed JSON the item, as n8n does; a name puts it in that field and keeps the rest."},
			{Name: "explicitArray", Label: "Always use lists", Type: "boolean", Default: false, ShowWhen: toJSON,
				Description: "Put every child element in a list, even when there is one."},
			{Name: "explicitRoot", Label: "Keep the root element", Type: "boolean", Default: true, ShowWhen: toJSON},
			{Name: "mergeAttrs", Label: "Merge attributes", Type: "boolean", Default: false, ShowWhen: toJSON,
				Description: "Put attributes beside child elements instead of under $."},
			{Name: "ignoreAttrs", Label: "Ignore attributes", Type: "boolean", Default: false, ShowWhen: toJSON},
			{Name: "trim", Label: "Trim text", Type: "boolean", Default: true, ShowWhen: toJSON},
			{Name: "sourceField", Label: "JSON field", Type: "string", ShowWhen: toXML,
				Description: "The field to turn into XML; empty uses the whole item."},
			{Name: "rootName", Label: "Root element", Type: "string", Default: "root", ShowWhen: toXML,
				Description: "Used when the JSON is not one object of one key, which becomes the root."},
			{Name: "headless", Label: "Leave out the XML declaration", Type: "boolean", Default: false, ShowWhen: toXML},
			{Name: "pretty", Label: "Indent", Type: "boolean", Default: true, ShowWhen: toXML},
			{Name: "xmlField", Label: "Put the XML in", Type: "string", Default: "data", ShowWhen: toXML},
			{Name: "attrKey", Label: "Attributes key", Type: "string", Default: "$"},
			{Name: "charKey", Label: "Text key", Type: "string", Default: "_"},
		}}
}
func (xmlNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }
func (xmlNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "mode", xmlModes, problem)
	if v := paramString(n, "rootName"); v != "" && !strings.Contains(v, "{{") && !xmlName.MatchString(v) {
		problem("the root element %q is not an XML name", v)
	}
	if optionOr(n, "attrKey", "$") == optionOr(n, "charKey", "_") {
		problem("the attributes key and text key must differ")
	}
}

// xmlName is an XML element or attribute name, with an optional prefix.
var xmlName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.\-]*(:[A-Za-z_][A-Za-z0-9_.\-]*)?$`)

// xmlOptions are how XML reads as JSON.
type xmlOptions struct {
	attrKey, charKey                                           string
	explicitArray, explicitRoot, mergeAttrs, ignoreAttrs, trim bool
}

func xmlOptionsOf(p map[string]any) xmlOptions {
	b := func(k string, def bool) bool {
		if v, ok := p[k].(bool); ok {
			return v
		}
		return def
	}
	return xmlOptions{attrKey: orName(str(p["attrKey"]), "$"), charKey: orName(str(p["charKey"]), "_"),
		explicitArray: b("explicitArray", false), explicitRoot: b("explicitRoot", true),
		mergeAttrs: b("mergeAttrs", false), ignoreAttrs: b("ignoreAttrs", false), trim: b("trim", true)}
}

func (xmlNode) Run(_ context.Context, c *NodeCall) ([][]Item, error) {
	mode := optionOr(c.Node, "mode", "toJson")
	in := c.input0()
	out := make([]Item, 0, len(in))
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		o := cloneItem(it)
		o.PairedItem = []Pair{{Item: i}}
		if mode == "toXml" {
			var v any = it.JSON
			if f := str(p["sourceField"]); f != "" {
				var ok bool
				if v, ok = getField(it.JSON, f, true); !ok {
					return nil, fmt.Errorf("item %d has no field %s", i, f)
				}
			}
			s, err := buildXML(v, xmlOptionsOf(p), str(p["rootName"]), boolOf(p["headless"], false), boolOf(p["pretty"], true))
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			setField(o.JSON, orName(str(p["xmlField"]), "data"), s, true)
			out = append(out, o)
			continue
		}
		field := orName(str(p["field"]), "data")
		raw, ok := getField(it.JSON, field, true)
		if !ok {
			return nil, fmt.Errorf("item %d has no field %s", i, field)
		}
		text, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("item %d: %s is %s, not XML text", i, field, jsonTypeName(raw))
		}
		v, err := parseXML(text, xmlOptionsOf(p))
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		if f := str(p["outputField"]); f != "" {
			setField(o.JSON, f, v, true)
		} else if obj, isObj := v.(map[string]any); isObj {
			o.JSON = obj
		} else {
			o.JSON = map[string]any{"data": v}
		}
		out = append(out, o)
	}
	return one(out), nil
}

func boolOf(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// errXMLEntities refuses documents that declare entities.
var errXMLEntities = errors.New("the XML declares entities or a DTD subset, which the XML node refuses: they allow XXE and entity expansion attacks")

// xmlElem is an element while it is read.
type xmlElem struct {
	name     string
	attrs    map[string]any
	children []string // child names, in order of first appearance
	kids     map[string][]any
	text     strings.Builder
}

// parseXML reads XML as JSON.
func parseXML(text string, o xmlOptions) (any, error) {
	if len(text) > maxXMLBytes {
		return nil, fmt.Errorf("the XML is %d bytes; the XML node reads at most 8 MiB", len(text))
	}
	d := xml.NewDecoder(strings.NewReader(text))
	d.Strict = true
	d.CharsetReader = xmlCharset
	var stack []*xmlElem
	var root any
	rootName := ""
	elements := 0
	for {
		tok, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("the XML is not well formed: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			if dtdSubset(string(t)) {
				return nil, errXMLEntities
			}
		case xml.StartElement:
			elements++
			if elements > maxXMLElements {
				return nil, fmt.Errorf("the XML has over %d elements", maxXMLElements)
			}
			if len(stack) >= maxXMLDepth {
				return nil, fmt.Errorf("the XML is nested over %d levels deep", maxXMLDepth)
			}
			if len(stack) == 0 && root != nil {
				return nil, errors.New("the XML is not well formed: it has more than one root element")
			}
			e := &xmlElem{name: rawName(t.Name), kids: map[string][]any{}}
			if !o.ignoreAttrs && len(t.Attr) > 0 {
				e.attrs = map[string]any{}
				for _, a := range t.Attr {
					e.attrs[rawName(a.Name)] = a.Value
				}
			}
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].name != rawName(t.Name) {
				return nil, fmt.Errorf("the XML is not well formed: </%s> does not close the open element", rawName(t.Name))
			}
			e := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			v := e.value(o)
			if len(stack) == 0 {
				root, rootName = v, e.name
				continue
			}
			parent := stack[len(stack)-1]
			if _, seen := parent.kids[e.name]; !seen {
				parent.children = append(parent.children, e.name)
			}
			parent.kids[e.name] = append(parent.kids[e.name], v)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text.Write(t)
			} else if strings.TrimSpace(string(t)) != "" {
				return nil, errors.New("the XML is not well formed: text outside the root element")
			}
		}
	}
	if len(stack) > 0 {
		return nil, fmt.Errorf("the XML is not well formed: <%s> is never closed", stack[len(stack)-1].name)
	}
	if rootName == "" {
		return nil, errors.New("the XML has no root element")
	}
	if !o.explicitRoot {
		return root, nil
	}
	if o.explicitArray {
		return map[string]any{rootName: []any{root}}, nil
	}
	return map[string]any{rootName: root}, nil
}

// value is an element as JSON: its text alone when it has nothing else.
func (e *xmlElem) value(o xmlOptions) any {
	text := e.text.String()
	if o.trim {
		text = strings.TrimSpace(text)
	}
	if len(e.attrs) == 0 && len(e.children) == 0 {
		return text
	}
	obj := map[string]any{}
	if len(e.attrs) > 0 {
		if o.mergeAttrs {
			for k, v := range e.attrs {
				obj[k] = v
			}
		} else {
			obj[o.attrKey] = e.attrs
		}
	}
	for _, name := range e.children {
		vals := e.kids[name]
		if len(vals) == 1 && !o.explicitArray {
			obj[name] = vals[0]
		} else {
			obj[name] = vals
		}
	}
	if strings.TrimSpace(text) != "" {
		obj[o.charKey] = text
	}
	return obj
}

// rawName keeps a name's prefix, as soap:Envelope.
func rawName(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// dtdSubset says a directive is a DOCTYPE with an internal subset or an
// entity declaration, or declares entities itself.
func dtdSubset(d string) bool {
	u := strings.ToUpper(d)
	return strings.Contains(u, "ENTITY") || (strings.HasPrefix(strings.TrimSpace(u), "DOCTYPE") && strings.Contains(u, "["))
}

// xmlCharset reads UTF-8, US-ASCII and Latin-1 documents.
func xmlCharset(label string, r io.Reader) (io.Reader, error) {
	switch strings.ToLower(label) {
	case "utf-8", "utf8", "us-ascii", "ascii":
		return r, nil
	case "iso-8859-1", "latin1", "latin-1", "iso8859-1":
		return latin1Reader{bufio.NewReader(r)}, nil
	}
	return nil, fmt.Errorf("the XML is in %s; the XML node reads UTF-8, US-ASCII and ISO-8859-1", label)
}

type latin1Reader struct{ r *bufio.Reader }

func (l latin1Reader) Read(p []byte) (int, error) {
	n := 0
	for n+utf8.UTFMax <= len(p) {
		b, err := l.r.ReadByte()
		if err != nil {
			if n > 0 && err == io.EOF {
				return n, nil
			}
			return n, err
		}
		n += utf8.EncodeRune(p[n:], rune(b))
	}
	return n, nil
}

// buildXML writes JSON as XML: an object of one key is the root element,
// anything else goes under rootName. attrKey holds attributes and charKey
// text; lists repeat their element.
func buildXML(v any, o xmlOptions, rootName string, headless, pretty bool) (string, error) {
	if rootName == "" {
		rootName = "root"
	}
	if obj, ok := v.(map[string]any); ok && len(obj) == 1 {
		for k, inner := range obj {
			if k != o.attrKey && k != o.charKey {
				if _, isList := inner.([]any); !isList {
					rootName, v = k, inner
				}
			}
		}
	}
	var buf bytes.Buffer
	if !headless {
		buf.WriteString(xml.Header)
	}
	enc := xml.NewEncoder(&buf)
	if pretty {
		enc.Indent("", "  ")
	}
	if err := writeXMLElem(enc, rootName, v, o, 0); err != nil {
		return "", err
	}
	if err := enc.Flush(); err != nil {
		return "", err
	}
	if buf.Len() > maxItemBytes {
		return "", errors.New("the XML is over 1 MiB, the most an item can hold")
	}
	return buf.String(), nil
}

func writeXMLElem(enc *xml.Encoder, name string, v any, o xmlOptions, depth int) error {
	if depth > maxXMLDepth {
		return fmt.Errorf("the JSON is nested over %d levels deep", maxXMLDepth)
	}
	if !xmlName.MatchString(name) {
		return fmt.Errorf("%q is not an XML element name", name)
	}
	if list, ok := v.([]any); ok {
		for _, e := range list {
			if err := writeXMLElem(enc, name, e, o, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	start := xml.StartElement{Name: xml.Name{Local: name}}
	obj, isObj := v.(map[string]any)
	if isObj {
		if attrs, ok := obj[o.attrKey].(map[string]any); ok {
			keys := sortedKeys(attrs)
			for _, k := range keys {
				if !xmlName.MatchString(k) {
					return fmt.Errorf("%q is not an XML attribute name", k)
				}
				start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: k}, Value: scalarText(attrs[k])})
			}
		}
	}
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	switch {
	case isObj:
		if t, ok := obj[o.charKey]; ok {
			if err := enc.EncodeToken(xml.CharData(scalarText(t))); err != nil {
				return err
			}
		}
		for _, k := range sortedKeys(obj) {
			if k == o.attrKey || k == o.charKey {
				continue
			}
			if err := writeXMLElem(enc, k, obj[k], o, depth+1); err != nil {
				return err
			}
		}
	case v != nil:
		if err := enc.EncodeToken(xml.CharData(scalarText(v))); err != nil {
			return err
		}
	}
	return enc.EncodeToken(start.End())
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// scalarText is a JSON value as text: strings as they are, others as
// JSON.
func scalarText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	b, _ := json.Marshal(v)
	return string(b)
}
