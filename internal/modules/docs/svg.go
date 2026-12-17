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
	// maxSVGStyle bounds one style element's text.
	maxSVGStyle = 256 << 10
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

// CSS in a picture (style elements and attributes, and attribute values
// that take functions) is read with a small tokenizer and kept only when
// everything in it is on a short list: the at-rules in cssAtRules, the
// functions in cssFunctions, and url() only to a part of the same picture
// or inline data (safeRef). Escapes (a backslash anywhere), unterminated
// strings or comments, and any other at-rule or function (@import,
// image-set(), expression() and the like) refuse the whole style, so
// nothing can be spelt in a way the check does not read.

var cssAtRules = map[string]bool{"media": true, "keyframes": true, "-webkit-keyframes": true, "font-face": true, "supports": true}

var cssFunctions = map[string]bool{}

func init() {
	for _, f := range strings.Fields(`url rgb rgba hsl hsla calc var min max clamp translate translatex translatey scale scalex scaley
 rotate skew skewx skewy matrix cubic-bezier steps`) {
		cssFunctions[f] = true
	}
}

// errCSS is any style the check refuses.
var errCSS = errors.New("its styles load from elsewhere or use what pictures may not")

func cssIdentByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
}

// checkCSS reads a style sheet (atRules) or declarations and answers
// errCSS unless everything in it is allowed.
func checkCSS(s string, atRules bool) error {
	// Comments are read as a space.
	var b strings.Builder
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		j := strings.Index(s[i+2:], "*/")
		if j < 0 {
			return errCSS
		}
		b.WriteByte(' ')
		s = s[i+2+j+2:]
	}
	t := b.String()
	if strings.ContainsAny(t, "\\<\x00") {
		return errCSS
	}
	for i := 0; i < len(t); {
		c := t[i]
		switch {
		case c == '"' || c == '\'':
			j := strings.IndexByte(t[i+1:], c)
			if j < 0 || strings.ContainsAny(t[i+1:i+1+j], "\r\n\f") {
				return errCSS
			}
			i += j + 2
		case c == '@':
			j := i + 1
			for j < len(t) && cssIdentByte(t[j]) {
				j++
			}
			if !atRules || !cssAtRules[strings.ToLower(t[i+1:j])] {
				return errCSS
			}
			i = j
		case cssIdentByte(c) && !(c >= '0' && c <= '9'):
			j := i
			for j < len(t) && cssIdentByte(t[j]) {
				j++
			}
			if j < len(t) && t[j] == '(' {
				name := strings.ToLower(t[i:j])
				if !cssFunctions[name] {
					return errCSS
				}
				if name == "url" {
					end, ok := cssURL(t, j+1)
					if !ok {
						return errCSS
					}
					j = end
				}
			}
			i = j
		default:
			i++
		}
	}
	return nil
}

// cssURL reads the argument of url( starting at i and answers where it
// ends (after the closing parenthesis), and whether its target is safe.
func cssURL(t string, i int) (int, bool) {
	for i < len(t) && strings.IndexByte(" \t\r\n\f", t[i]) >= 0 {
		i++
	}
	if i >= len(t) {
		return 0, false
	}
	var target string
	if q := t[i]; q == '"' || q == '\'' {
		j := strings.IndexByte(t[i+1:], q)
		if j < 0 {
			return 0, false
		}
		target = t[i+1 : i+1+j]
		i += j + 2
	} else {
		j := strings.IndexByte(t[i:], ')')
		if j < 0 {
			return 0, false
		}
		target = strings.TrimRight(t[i:i+j], " \t\r\n\f")
		if strings.ContainsAny(target, "\"'( \t\r\n\f") {
			return 0, false
		}
		i += j
	}
	for i < len(t) && strings.IndexByte(" \t\r\n\f", t[i]) >= 0 {
		i++
	}
	if i >= len(t) || t[i] != ')' || !safeRef(target) {
		return 0, false
	}
	return i + 1, true
}

// cleanSVG reads an SVG picture and writes back only what is safe, or
// answers why it could not.
func cleanSVG(data []byte) ([]byte, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	var out bytes.Buffer
	// skip counts the levels of an element being left out with its content.
	depth, skip, elements := 0, 0, 0
	// A style element's text is collected whole (CDATA sections and all)
	// and checked as one style sheet when it ends.
	inStyle := false
	var style strings.Builder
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
			if inStyle {
				return nil, errors.New("its styles hold elements")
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
			style.Reset()
		case xml.EndElement:
			depth--
			if skip > 0 {
				skip--
				continue
			}
			if inStyle {
				if style.Len() > maxSVGStyle {
					return nil, errors.New("its styles are too long")
				}
				if err := checkCSS(style.String(), true); err != nil {
					return nil, err
				}
				xml.EscapeText(&out, []byte(style.String()))
				inStyle = false
			}
			out.WriteString("</" + t.Name.Local + ">")
		case xml.CharData:
			if skip > 0 || root {
				continue
			}
			if inStyle {
				if style.Len()+len(t) > maxSVGStyle {
					return nil, errors.New("its styles are too long")
				}
				style.Write(t)
				continue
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
		return local, checkCSS(a.Value, false) == nil
	}
	// Any value that calls a function (fill="url(#g)", transform) is read
	// as CSS.
	if strings.ContainsAny(a.Value, "(\\") && checkCSS(a.Value, false) != nil {
		return "", false
	}
	for _, r := range local {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
			return "", false
		}
	}
	return local, true
}
