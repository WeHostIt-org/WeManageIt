package uptime

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const assetID = "0b6c3a52-1d9e-4f3a-9a52-6f0e2b9c4d11"

func TestSanitizeCSSKeeps(t *testing.T) {
	cases := []struct{ in, want string }{
		{`body{color:red}`, `body{color:red}`},
		{`:root{--brand:#00cbea;--pad: 1rem 2px}`, `:root{--brand:#00cbea;--pad: 1rem 2px}`},
		{"@media (max-width: 40rem) {\n  .a { margin: 0 }\n}", "@media (max-width: 40rem) {\n.a { margin: 0 }\n}"},
		{`@media (400px <= width <= 700px){a{b:c}}`, `@media (400px <= width <= 700px){a{b:c}}`},
		{`@supports (display:grid){.g{display:grid}}`, `@supports (display:grid){.g{display:grid}}`},
		{`@keyframes spin{from{transform:rotate(0)}to{transform:rotate(360deg)}}`, `@keyframes spin{from{transform:rotate(0)}to{transform:rotate(360deg)}}`},
		{`@layer base{a{color:blue}}`, `@layer base{a{color:blue}}`},
		{`.card{&:hover{color:red} .x &{color:blue}}`, `.card{&:hover{color:red} .x &{color:blue}}`},
		{`@font-face{font-family:X;src:url(assets/` + assetID + `) format("woff2")}`, `@font-face{font-family:X;src:url("assets/` + assetID + `") format("woff2")}`},
		{`.l{background:url('/status/acme/assets/` + assetID + `')}`, `.l{background:url("/status/acme/assets/` + assetID + `")}`},
		{`.d{background:url(data:image/png;base64,iVBORw0KGgo=)}`, `.d{background:url("data:image/png;base64,iVBORw0KGgo=")}`},
		{`.f{filter:url(#blur)}`, `.f{filter:url("#blur")}`},
		{`a::after{content:"\"</style>"}`, `a::after{content:"\"\3c /style\3e "}`},
		{`a{width:calc(100% - 2*1.5em)}`, `a{width:calc(100% - 2*1.5em)}`},
		{`/* note */a{b:c}`, `a{b:c}`},
		{`a/**/b{c:d}`, `a/**/b{c:d}`},
		{`.x{color:#123}`, `.x{color:#123}`},
		{`@font-face{unicode-range:U+0025-00FF}`, `@font-face{unicode-range:U+0025-00FF}`},
		{`.unclosed{color:red`, `.unclosed{color:red}`},
		{`a{color:red !important}`, `a{color:red !important}`},
	}
	for _, c := range cases {
		got, err := SanitizeCSS(c.in, false)
		if err != nil || got != c.want {
			t.Errorf("SanitizeCSS(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	// https: images only when external images are on, never for fonts.
	if _, err := SanitizeCSS(`a{background:url(https://example.com/a.png)}`, false); err == nil {
		t.Error("an https image was allowed with external images off")
	}
	if got, err := SanitizeCSS(`a{background:url(https://example.com/a.png)}`, true); err != nil || got != `a{background:url("https://example.com/a.png")}` {
		t.Errorf("external image: %q %v", got, err)
	}
	if _, err := SanitizeCSS(`@font-face{src:url(https://example.com/f.woff2)}`, true); err == nil {
		t.Error("an external font was allowed")
	}
	// On render, relative files point at the page and other pages' files are refused.
	if got, err := sanitizeCSS(`a{background:url(assets/`+assetID+`)}`, cssOptions{slug: "acme"}); err != nil || got != `a{background:url("/status/acme/assets/`+assetID+`")}` {
		t.Errorf("rewrite: %q %v", got, err)
	}
	if _, err := sanitizeCSS(`a{background:url(/status/other/assets/`+assetID+`)}`, cssOptions{slug: "acme"}); err == nil {
		t.Error("another page's file was allowed")
	}
}

func TestSanitizeCSSRefuses(t *testing.T) {
	cases := []struct{ in, want string }{
		{`@import url(https://evil.example/x.css);`, "line 1: @import is not allowed"},
		{`@IMPORT "x.css";`, "@IMPORT is not allowed"},
		{`@\69mport "x.css";`, "@import is not allowed"},
		{`@charset "utf-8";`, "@charset"},
		{`@namespace svg url(http://www.w3.org/2000/svg);`, "@namespace"},
		{`@-moz-document url-prefix(){a{b:c}}`, "@-moz-document is not a supported at-rule"},
		{"a{\n width: expression(alert(1))}", "line 2: expression() is not allowed"},
		{`a{width:expr\65 ssion(alert(1))}`, "expression() is not allowed"},
		{`a{behavior:url(x.htc)}`, "behavior is not allowed"},
		{`a{-moz-binding:url(x.xml#a)}`, "-moz-binding is not allowed"},
		{`a{background:url(javascript:alert(1))}`, "url() is malformed"},
		{`a{background:url(javascript:alert)}`, "url(javascript:alert)"},
		{`a{background:url("java\73 cript:alert(1)")}`, "url(javascript:alert(1))"},
		{`a{background:url(http://evil.example/x.png)}`, "only the page's files"},
		{`a{background:url(//evil.example/x.png)}`, "only the page's files"},
		{`a{background:url(../../api/uptime/monitors)}`, "only the page's files"},
		{`a{background:url("data:text/html,<script>alert(1)</script>")}`, "data: URLs may only hold"},
		{`a{background:url("data:image/svg+xml,<svg onload=alert(1)>")}`, "data: URLs may only hold"},
		{`a{background:image-set("https://evil.example/a.png" 1x)}`, "external images are off"},
		{`a{--u:"https://evil.example/";background:image-set(var(--u) 1x)}`, "var() inside image-set()"},
		{`a{content:"javascript:alert(1)"}`, "javascript: is not allowed"},
		{"a{content:\"open\n}", "line 1: a string is not closed"},
		{`a{background:url(a b)}`, "url() is malformed"},
	}
	for _, c := range cases {
		got, err := SanitizeCSS(c.in, false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("SanitizeCSS(%q) = %q, %v; want an error with %q", c.in, got, err, c.want)
		}
	}
	if _, err := SanitizeCSS(strings.Repeat("a{b:c}", MaxCSS/6+1), false); err == nil || !strings.Contains(err.Error(), "256 KiB") {
		t.Errorf("size limit: %v", err)
	}
}

// cssVectors are known ways to break out of a stylesheet or load script.
var cssVectors = []string{
	`</style><script>alert(1)</script>`,
	`a{b:"</style><script>alert(1)</script>"}`,
	`a{b:'</StYlE><img src=x onerror=alert(1)>'}`,
	`<!--</style><script>alert(1)</script>-->`,
	`a</style>{}`,
	`a{content:"\3c /style\3e"}`,
	`a<\/style>{}`,
	`a{b:c}</style ><svg onload=alert(1)>`,
	`@import'//evil/x.css';`,
	`@\000069mport url(x)`,
	`a{b:url(java&#115;cript:alert(1))}`,
	`a{b:url("\6a avascript:alert(1)")}`,
	`a{b:u\72l(javascript:alert(1))}`,
	`a{b:u\rl(x)}`,
	`a{x:expression(alert(1))}`,
	`a{x:ex/**/pression(alert(1))}`,
	`a{-o-link:'javascript:alert(1)';-o-link-source:current}`,
	`a{behavio\72:url(#default#time2)}`,
	`a{background:url("data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==")}`,
	`@font-face{src:url(http://evil/f.woff)}`,
	`a{b:c}<!--`,
	`a{b:c}-->`,
	"\x00</style>",
	`\</style>`,
	`a{b:</style>}`,
	"a{b:<\n/style>}",
	`*{x:url(assets/0b6c3a52-1d9e-4f3a-9a52-6f0e2b9c4d11)}`,
	`@media screen{a{b:c}`,
	`a{b:"\"}`,
	`a{b:"\` + "\n" + `"}`,
}

// checkCSSOutput asserts that sanitized CSS inside <style> cannot end the
// element, start an HTML comment or import anything, and that it is
// stable when sanitized again.
func checkCSSOutput(t *testing.T, in, out string) {
	t.Helper()
	low := strings.ToLower(out)
	if strings.Contains(low, "</style") || strings.Contains(low, "<!--") || strings.Contains(low, "<!") {
		t.Fatalf("output can close the style element: %q → %q", in, out)
	}
	doc, err := html.Parse(strings.NewReader("<!doctype html><html><head><style>" + out + "</style></head><body></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	var styles, others int
	var text string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "style":
				styles++
				if n.FirstChild != nil {
					text = n.FirstChild.Data
				}
			case "html", "head", "body":
			default:
				others++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if styles != 1 || others != 0 || text != out {
		t.Fatalf("parsed as %d styles and %d other elements (text %q): %q → %q", styles, others, text, in, out)
	}
	again, err := SanitizeCSS(out, false)
	if err != nil {
		t.Fatalf("sanitized output is refused: %q → %q: %v", in, out, err)
	}
	tok := newCSSTokenizer(again)
	fn := ""
	for k := tok.next(); k.kind != tkEOF; k = tok.next() {
		if k.kind == tkAt && strings.EqualFold(k.value, "import") {
			t.Fatalf("output imports: %q → %q", in, out)
		}
		switch k.kind {
		case tkFunction:
			fn = strings.ToLower(k.value)
		case tkCloseParen, tkSemicolon, tkOpenCurly, tkCloseCurly:
			fn = ""
		}
		if k.kind == tkURL || k.kind == tkString && slices.Contains(urlFunctions, fn) {
			v := strings.ToLower(k.value)
			if strings.Contains(v, "javascript:") || strings.HasPrefix(v, "http:") || strings.HasPrefix(v, "//") {
				t.Fatalf("output loads %q: %q → %q", k.value, in, out)
			}
		}
	}
}

func TestSanitizeCSSVectors(t *testing.T) {
	for _, v := range cssVectors {
		out, err := SanitizeCSS(v, false)
		if err != nil {
			continue
		}
		checkCSSOutput(t, v, out)
	}
}

func FuzzSanitizeCSS(f *testing.F) {
	for _, v := range cssVectors {
		f.Add(v)
	}
	f.Add(`body{color:red}@media (width<600px){a{b:c}}`)
	f.Add(`.a::before{content:"\201C";font:12px/1 "Inter"}`)
	f.Fuzz(func(t *testing.T, in string) {
		out, err := SanitizeCSS(in, false)
		if err != nil {
			return
		}
		checkCSSOutput(t, in, out)
	})
}
