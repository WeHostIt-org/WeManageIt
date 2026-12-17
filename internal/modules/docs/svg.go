package docs

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// SVG pictures (drawings exported from diagram tools, among others) are
// kept only as what cleanSVG writes back: shapes, text, gradients and
// styles from a fixed list, with nothing that runs (scripts, event
// handlers, foreignObject), nothing that loads (links other than to a part
// of the same picture, url() other than to one or to inline data) and no
// DOCTYPE. They are served sandboxed and shown in <img>, where a browser
// runs nothing anyway; cleaning keeps them safe when opened on their own.

const (
	svgNS   = "http://www.w3.org/2000/svg"
	xlinkNS = "http://www.w3.org/1999/xlink"
	// maxSVGDepth and maxSVGElements bound the work a picture costs.
	maxSVGDepth    = 64
	maxSVGElements = 100000
)

var svgElements = map[string]bool{}

func init() {
	for _, e := range strings.Fields(`svg g defs title desc symbol use switch path rect circle ellipse line polyline polygon
 text tspan textPath linearGradient radialGradient stop clipPath mask pattern marker filter style
 feBlend feColorMatrix feComponentTransfer feComposite feDropShadow feFlood feFuncA feFuncB feFuncG feFuncR
 feGaussianBlur feMerge feMergeNode feMorphology feOffset`) {
		svgElements[e] = true
	}
}

// safeRef says an href or url() target stays inside the picture or is
// inline image or font data.
func safeRef(v string) bool {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "#") {
		return true
	}
	l := strings.ToLower(v)
	for _, p := range []string{"data:image/png;", "data:image/jpeg;", "data:image/gif;", "data:image/webp;", "data:font/", "data:application/font-woff", "data:application/x-font-woff"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}

// safeCSS says a style keeps to the picture: no imports, no scripts in
// expressions or bindings, and every url() safe.
func safeCSS(s string) bool {
	l := strings.ToLower(s)
	for _, bad := range []string{"@import", "expression(", "javascript:", "-moz-binding", "behavior:", "\\"} {
		if strings.Contains(l, bad) {
			return false
		}
	}
	for rest := l; ; {
		i := strings.Index(rest, "url(")
		if i < 0 {
			return true
		}
		rest = rest[i+4:]
		target := strings.Trim(strings.TrimSpace(rest), `'"`)
		if !safeRef(target) {
			return false
		}
	}
}

// cleanSVG reads an SVG picture and writes back only what is safe, or
// answers why it could not.
func cleanSVG(data []byte) ([]byte, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	var out bytes.Buffer
	// skip counts the levels of an element being left out with its content.
	depth, skip, elements := 0, 0, 0
	inStyle := false
	root := true
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("it is not well-formed XML")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			elements++
			if depth > maxSVGDepth || elements > maxSVGElements {
				return nil, errors.New("it is nested too deeply or too large")
			}
			if skip > 0 {
				skip++
				continue
			}
			if root {
				if t.Name.Local != "svg" || (t.Name.Space != "" && t.Name.Space != svgNS) {
					return nil, errors.New("it is not an SVG picture")
				}
			}
			if (t.Name.Space != "" && t.Name.Space != svgNS) || !svgElements[t.Name.Local] {
				skip = 1
				continue
			}
			out.WriteString("<" + t.Name.Local)
			if root {
				out.WriteString(` xmlns="` + svgNS + `" xmlns:xlink="` + xlinkNS + `"`)
				root = false
			}
			for _, a := range t.Attr {
				name, ok := svgAttr(a)
				if !ok {
					continue
				}
				out.WriteString(" " + name + `="`)
				xml.EscapeText(&out, []byte(a.Value))
				out.WriteString(`"`)
			}
			out.WriteString(">")
			inStyle = t.Name.Local == "style"
		case xml.EndElement:
			depth--
			if skip > 0 {
				skip--
				continue
			}
			inStyle = false
			out.WriteString("</" + t.Name.Local + ">")
		case xml.CharData:
			if skip > 0 || root {
				continue
			}
			if inStyle && !safeCSS(string(t)) {
				return nil, errors.New("its styles load from elsewhere")
			}
			xml.EscapeText(&out, t)
		case xml.Directive:
			// DOCTYPE and entity declarations are dropped.
		}
	}
	if root {
		return nil, errors.New("it is not an SVG picture")
	}
	return out.Bytes(), nil
}

// svgAttr decides whether an attribute is kept, and under what name.
func svgAttr(a xml.Attr) (string, bool) {
	local, space := a.Name.Local, a.Name.Space
	l := strings.ToLower(local)
	switch {
	case space == "xmlns" || (space == "" && local == "xmlns"):
		// The namespaces are written once, on the root.
		return "", false
	case strings.HasPrefix(l, "on"):
		return "", false
	case l == "href" && (space == xlinkNS || space == "xlink"):
		return "xlink:href", safeRef(a.Value)
	case l == "href":
		return "href", safeRef(a.Value) && space == ""
	case space != "" && space != svgNS:
		// Other namespaces (editor data) are left out.
		return "", false
	case l == "style":
		return local, safeCSS(a.Value)
	}
	if strings.Contains(strings.ToLower(a.Value), "url(") && !safeCSS(a.Value) {
		return "", false
	}
	for _, r := range local {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
			return "", false
		}
	}
	return local, true
}
