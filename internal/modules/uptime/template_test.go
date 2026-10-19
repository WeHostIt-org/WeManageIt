package uptime

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

const testAsset = "4f0c7a8e-0000-4000-8000-0000000000aa"

// checkSanitized parses a sanitizer's output as a browser would and checks,
// independently of the sanitizer's walk, that it holds only allowed
// elements and attributes, no handler, no style and no script-able URL.
func checkSanitized(out string, o tmplOptions) error {
	root, err := parseBody(out)
	if err != nil {
		return err
	}
	var problem error
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil && problem == nil; c = c.NextSibling {
			switch c.Type {
			case html.TextNode:
			case html.ElementNode:
				ok := c.Namespace == "" && (htmlElements[c.Data] || slotElement.MatchString(c.Data)) || c.Namespace == "svg" && svgElements[c.Data]
				if !ok {
					problem = fmt.Errorf("element %s:%s", c.Namespace, c.Data)
					return
				}
				for _, a := range c.Attr {
					low := strings.ToLower(a.Key)
					if strings.HasPrefix(low, "on") || low == "style" || low == "formaction" || low == posAttr || !allowedAttrFor(c, a) {
						problem = fmt.Errorf("attribute %s:%s on <%s>", a.Namespace, a.Key, c.Data)
						return
					}
					if err := checkURLAttr(c, a, o); err != nil {
						problem = err
						return
					}
				}
				walk(c)
			default:
				problem = fmt.Errorf("node type %d", c.Type)
				return
			}
		}
	}
	walk(root)
	return problem
}

var scriptable = regexp.MustCompile(`(?i)^\s*(javascript|vbscript|data|file|blob|about|filesystem)\s*:`)

func checkURLAttr(n *html.Node, a html.Attribute, o tmplOptions) error {
	v := strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, a.Val)
	switch a.Key {
	case "href":
		if n.Namespace == "svg" {
			if !strings.HasPrefix(v, "#") {
				return fmt.Errorf("svg href %q", a.Val)
			}
			return nil
		}
		if scriptable.MatchString(v) {
			return fmt.Errorf("href %q", a.Val)
		}
		if m := schemePrefix.FindStringSubmatch(v); m != nil && !regexp.MustCompile(`(?i)^(https?|mailto)$`).MatchString(m[1]) {
			return fmt.Errorf("href scheme %q", a.Val)
		}
	case "src", "srcset":
		for _, part := range strings.Split(v, ", ") {
			u := strings.Fields(part)
			if len(u) == 0 {
				return fmt.Errorf("%s %q", a.Key, a.Val)
			}
			ok := cssAssetRel.MatchString(u[0]) || cssAssetPath.MatchString(u[0]) || srcDataURL.MatchString(u[0]) || o.external && strings.HasPrefix(u[0], "https:")
			if !ok {
				return fmt.Errorf("%s %q", a.Key, a.Val)
			}
		}
	default:
		if n.Namespace == "svg" && strings.Contains(strings.ToLower(v), "url(") && !svgURLValue.MatchString(a.Val) {
			return fmt.Errorf("svg %s %q", a.Key, a.Val)
		}
	}
	return nil
}

func TestSanitizeTemplate(t *testing.T) {
	cases := []struct {
		in        string
		want      []string
		not       []string
		findings  []string // kinds, in order
		external  bool
		noChanges bool
	}{
		{in: `<header class="hero"><h1 id="t" data-x="1" aria-label="Title">Hi</h1></header>`,
			want: []string{`<header class="hero"><h1 id="t" data-x="1" aria-label="Title">Hi</h1></header>`}, noChanges: true},
		{in: `<p>a</p><script>alert(1)</script><p>b</p>`, want: []string{"<p>a</p><p>b</p>"}, not: []string{"alert"}, findings: []string{"removed-element"}},
		{in: `<div onclick="x()" style="color:red" class="ok">t</div>`, want: []string{`<div class="ok">t</div>`}, findings: []string{"removed-attribute", "removed-attribute"}},
		{in: `<a href="javascript:alert(1)">x</a>`, want: []string{`<a>x</a>`}, findings: []string{"removed-url"}},
		{in: `<a href="java&#x09;script:alert(1)">x</a>`, want: []string{`<a>x</a>`}, findings: []string{"removed-url"}},
		{in: `<a href=" &#14; javascript:alert(1)">x</a>`, want: []string{`<a>x</a>`}, findings: []string{"removed-url"}},
		{in: `<a href="JaVaScRiPt&colon;alert(1)">x</a>`, want: []string{`<a>x</a>`}, findings: []string{"removed-url"}},
		{in: `<a href="https://example.com/a?b=1&amp;c=2" target="_blank" rel="opener">x</a>`,
			want: []string{`<a href="https://example.com/a?b=1&amp;c=2" rel="noopener noreferrer nofollow">x</a>`}, findings: []string{"removed-attribute"}},
		{in: `<a href="mailto:ops@example.com">m</a><a href="#top">t</a><a href="/status/acme">r</a>`,
			want: []string{`href="mailto:ops@example.com"`, `href="#top"`, `href="/status/acme"`}},
		{in: `<a href="evil:x">e</a>`, findings: []string{"removed-url"}},
		{in: `<img src=x onerror=alert(1)>`, want: []string{`<img/>`}, findings: []string{"removed-url", "removed-attribute"}},
		{in: `<img src="assets/` + testAsset + `" alt="logo">`, want: []string{`<img src="assets/` + testAsset + `" alt="logo"/>`}, noChanges: true},
		{in: `<img src="data:image/png;base64,AAAA">`, want: []string{`src="data:image/png;base64,AAAA"`}},
		{in: `<img src="data:image/svg+xml;base64,AAAA">`, findings: []string{"removed-url"}},
		{in: `<img src="https://cdn.example.com/a.png">`, findings: []string{"removed-url"}},
		{in: `<img src="https://cdn.example.com/a.png">`, external: true, want: []string{`src="https://cdn.example.com/a.png"`}},
		{in: `<img srcset="assets/` + testAsset + ` 1x, data:image/png;base64,AAAA 2x">`, want: []string{`srcset="assets/` + testAsset + ` 1x, data:image/png;base64,AAAA 2x"`}},
		{in: `<img srcset="assets/` + testAsset + ` 1x, javascript:x 2x">`, findings: []string{"removed-url"}},
		{in: `<svg viewBox="0 0 10 10"><script>alert(1)</script><circle cx="5" cy="5" r="4" fill="url(#g)" onload="x"/></svg>`,
			want: []string{`<svg viewBox="0 0 10 10"><circle cx="5" cy="5" r="4" fill="url(#g)"></circle></svg>`}, findings: []string{"removed-element", "removed-attribute"}},
		{in: `<svg><a xlink:href="javascript:alert(1)"><text>x</text></a></svg>`, not: []string{"javascript"}, findings: []string{"removed-element"}},
		{in: `<svg><use xlink:href="#icon"></use><use href="https://evil.example/s.svg#x"></use></svg>`, want: []string{`<use xlink:href="#icon">`}, findings: []string{"removed-url"}},
		{in: `<svg><rect fill="url(https://evil.example/x)"/></svg>`, findings: []string{"removed-url"}},
		{in: `<svg><foreignObject><div>x</div></foreignObject></svg>`, not: []string{"foreignObject", "<div>"}, findings: []string{"removed-element"}},
		{in: `<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`, not: []string{"onerror", "<img", "math"}, findings: []string{"removed-element"}},
		{in: `<noscript><p title="</noscript><img src=x onerror=alert(1)>"></noscript>`, not: []string{"onerror"}},
		{in: `<template><script>alert(1)</script></template><p>ok</p>`, want: []string{"<p>ok</p>"}, not: []string{"script"}, findings: []string{"removed-element"}},
		{in: `<!-- <script>alert(1)</script> --><p>a</p><!--><script>x</script>-->`, not: []string{"<script", "<!--"}},
		{in: `<svg><![CDATA[><script>alert(1)</script>]]></svg>`, not: []string{"<script"}},
		{in: `<form action="https://evil.example"><input name="q"><button formaction="x">go</button></form>`, not: []string{"form", "input", "button"}},
		{in: `<base href="https://evil.example/"><meta http-equiv="refresh" content="0;url=https://evil.example"><link rel=stylesheet href=x>`,
			not: []string{"base", "meta", "link"}, findings: []string{"removed-element", "removed-element", "removed-element"}},
		{in: `<iframe src="https://evil.example"></iframe><object data=x></object><embed src=x>`, not: []string{"iframe", "object", "embed"}},
		{in: `<style>body{background:red}</style><p>x</p>`, want: []string{"<p>x</p>"}, findings: []string{"removed-element"}},
		{in: `<wmi-groups bars="30" onclick="x" class="c"></wmi-groups>`, want: []string{`<wmi-groups bars="30"></wmi-groups>`}, findings: []string{"removed-attribute", "removed-attribute"}},
		{in: `<p>a<b>bold<i>both</b>italic</i></p>`, want: []string{"<p>a<b>bold<i>both</i></b><i>italic</i></p>"}},
		{in: `<table><tr><td>a</td></tr>x</table>`, want: []string{"<tbody><tr><td>a</td></tr></tbody>"}},
		{in: `<a href="x"><a href="y">nested</a></a>`, not: []string{"<a href=\"x\"><a"}},
		{in: `<div data-a"b="x" "onclick="y">t</div>`, not: []string{"onclick", `a"b`}},
	}
	for _, c := range cases {
		o := tmplOptions{external: c.external}
		out, findings, err := sanitizeTemplate(c.in, o)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(out, w) {
				t.Errorf("%q\n got %q\nwant %q", c.in, out, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(out, n) {
				t.Errorf("%q\n got %q, which holds %q", c.in, out, n)
			}
		}
		if c.findings != nil || c.noChanges {
			kinds := []string{}
			for _, f := range findings {
				kinds = append(kinds, f.Kind)
			}
			if strings.Join(kinds, ",") != strings.Join(c.findings, ",") {
				t.Errorf("%q: findings %v, want %v (%+v)", c.in, kinds, c.findings, findings)
			}
		}
		for _, f := range findings {
			if f.Message == "" || f.Line == 0 {
				t.Errorf("%q: finding without words or line: %+v", c.in, f)
			}
		}
		if err := checkSanitized(out, o); err != nil {
			t.Errorf("%q: output %q: %v", c.in, out, err)
		}
		if again, _, _ := sanitizeTemplate(out, o); again != out {
			t.Errorf("%q: not idempotent:\n%q\n%q", c.in, out, again)
		}
	}
}

func TestSanitizeTemplateFindings(t *testing.T) {
	src := "<p>ok</p>\n<div>\n  <script>alert(1)</script>\n  <a href=\"javascript:x\" onclick=\"y\">l</a>\n</div>"
	_, findings, err := sanitizeTemplate(src, tmplOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Finding{
		{Kind: "removed-element", Message: "Removed <script> (line 3): status pages run no script", Line: 3, Column: 3},
		{Kind: "removed-url", Message: `Removed the link "javascript:x" from <a> (line 4): links may be http, https, mailto, #fragment or relative`, Line: 4, Column: 3},
		{Kind: "removed-attribute", Message: "Removed onclick from <a> (line 4): status pages run no script", Line: 4, Column: 3},
	}
	if fmt.Sprint(findings) != fmt.Sprint(want) {
		t.Errorf("findings\n got %+v\nwant %+v", findings, want)
	}
	// Positions survive the marker: text and attributes are unchanged.
	out, _, _ := sanitizeTemplate("<p title=\"a b\">x\ny</p><br/><svg><path d=\"M0 0\"/><circle r=\"1\"/></svg>", tmplOptions{})
	if out != "<p title=\"a b\">x\ny</p><br/><svg><path d=\"M0 0\"></path><circle r=\"1\"></circle></svg>" {
		t.Errorf("round trip %q", out)
	}
	// Limits.
	if _, _, err := sanitizeTemplate(strings.Repeat("a", MaxTemplate+1), tmplOptions{}); err == nil {
		t.Error("an oversized template was accepted")
	}
	deep := strings.Repeat("<div>", 80) + "x" + strings.Repeat("</div>", 80)
	out, findings, err = sanitizeTemplate(deep, tmplOptions{})
	if err != nil || strings.Count(out, "<div>") != maxTemplateDepth || len(findings) != 1 || findings[0].Kind != "limit" {
		t.Errorf("depth: %d divs, %+v, %v", strings.Count(out, "<div>"), findings, err)
	}
	many := strings.Repeat("<span>x</span>", 6000)
	out, findings, err = sanitizeTemplate(many, tmplOptions{})
	if err != nil || strings.Count(out, "<span>") > maxTemplateNodes/2 || len(findings) != 1 || findings[0].Kind != "limit" {
		t.Errorf("nodes: %d spans, %+v, %v", strings.Count(out, "<span>"), findings, err)
	}
	if _, _, err := sanitizeTemplate("\xff\xfe", tmplOptions{}); err == nil {
		t.Error("invalid UTF-8 was accepted")
	}
	// The page's slug: relative files become absolute, other pages' are refused.
	out, findings, _ = sanitizeTemplate(`<img src="assets/`+testAsset+`"><img src="/status/other/assets/`+testAsset+`">`, tmplOptions{slug: "acme"})
	if out != `<img src="/status/acme/assets/`+testAsset+`"/><img/>` || len(findings) != 1 {
		t.Errorf("slug: %q %+v", out, findings)
	}
}

// xssVectors are known filter-evasion and mutation XSS vectors (OWASP's
// XSS filter evasion cheat sheet, html5sec.org and published mXSS cases).
var xssVectors = []string{
	`<script>alert(1)</script>`,
	`<SCRIPT SRC=https://xss.example/xss.js></SCRIPT>`,
	`<IMG SRC="javascript:alert('XSS');">`,
	`<IMG SRC=JaVaScRiPt:alert('XSS')>`,
	"<IMG SRC=`javascript:alert(\"RSnake says, 'XSS'\")`>",
	`<a onmouseover="alert(document.cookie)">xxs link</a>`,
	`<IMG """><SCRIPT>alert("XSS")</SCRIPT>"\>`,
	`<IMG SRC=/ onerror="alert(String.fromCharCode(88,83,83))"></img>`,
	`<img src=x onerror="&#0000106&#0000097&#0000118&#0000097&#0000115&#0000099&#0000114&#0000105&#0000112&#0000116&#0000058&#0000097">`,
	`<IMG SRC=&#106;&#97;&#118;&#97;&#115;&#99;&#114;&#105;&#112;&#116;&#58;&#97;&#108;&#101;&#114;&#116;&#40;&#39;&#88;&#83;&#83;&#39;&#41;>`,
	`<IMG SRC=&#x6A&#x61&#x76&#x61&#x73&#x63&#x72&#x69&#x70&#x74&#x3A&#x61&#x6C&#x65&#x72&#x74&#x28&#x27&#x58&#x53&#x53&#x27&#x29>`,
	`<IMG SRC="jav	ascript:alert('XSS');">`,
	`<IMG SRC="jav&#x09;ascript:alert('XSS');">`,
	`<IMG SRC="jav&#x0A;ascript:alert('XSS');">`,
	`<IMG SRC=" &#14;  javascript:alert('XSS');">`,
	`<a href="java&#x09;script:alert(1)">x</a>`,
	`<a href="&#x6A;avascript:alert(1)">x</a>`,
	`<a href="javascript&colon;alert(1)">x</a>`,
	`<a href="  javascript:alert(1)">x</a>`,
	"<a href=\"java\x00script:alert(1)\">x</a>",
	`<a href="vbscript:msgbox(1)">x</a>`,
	`<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>`,
	`<SCRIPT/XSS SRC="https://xss.example/xss.js"></SCRIPT>`,
	`<BODY onload!#$%&()*~+-_.,:;?@[/|\]^` + "`" + `=alert("XSS")>`,
	`<<SCRIPT>alert("XSS");//\<</SCRIPT>`,
	`<SCRIPT SRC=//xss.example/.j>`,
	`<IMG SRC="https://xss.example/a.png`,
	`<iframe src=https://xss.example/scriptlet.html <`,
	`\";alert('XSS');//`,
	`</TITLE><SCRIPT>alert("XSS");</SCRIPT>`,
	`<INPUT TYPE="IMAGE" SRC="javascript:alert('XSS');">`,
	`<BODY BACKGROUND="javascript:alert('XSS')">`,
	`<IMG DYNSRC="javascript:alert('XSS')">`,
	`<STYLE>li {list-style-image: url("javascript:alert('XSS')");}</STYLE><UL><LI>XSS</br>`,
	`<svg/onload=alert('XSS')>`,
	`<svg><script>alert(1)</script></svg>`,
	`<svg><script xlink:href="data:,alert(1)"></script></svg>`,
	`<svg><a xlink:href="javascript:alert(1)"><rect width="100" height="100"/></a></svg>`,
	`<svg><animate attributeName="href" values="javascript:alert(1)"/></svg>`,
	`<svg><set attributeName="onmouseover" to="alert(1)"/></svg>`,
	`<svg><foreignObject><iframe src="javascript:alert(1)"></iframe></foreignObject></svg>`,
	`<svg><style><img src=x onerror=alert(1)></style></svg>`,
	`<svg><title><img src=x onerror=alert(1)></title></svg>`,
	`<svg><desc><style><img src=x onerror=alert(1)></style></desc></svg>`,
	`<svg><p><style><img src=x onerror=alert(1)></style></p></svg>`,
	`<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`,
	`<math><mtext><table><mglyph><svg><mtext><textarea><path id="</textarea><img onerror=alert(1) src=1>">`,
	`<math><mi><mglyph><svg><mtext><textarea><a title="</textarea><img src onerror=alert(1)>">`,
	`<math><annotation-xml encoding="text/html"><style><img src=x onerror=alert(1)></style></annotation-xml></math>`,
	`<form><math><mtext></form><form><mglyph><style></math><img src onerror=alert(1)>`,
	`<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
	`<noembed><img title="</noembed><img src onerror=alert(1)>"></noembed>`,
	`<noframes><img title="</noframes><img src onerror=alert(1)>"></noframes>`,
	`<template><script>alert(1)</script></template>`,
	`<template><s><template><script>alert(1)</script>`,
	`<textarea><script>alert(1)</script></textarea>`,
	`<title><img src=x onerror=alert(1)></title>`,
	`<xmp><img src=x onerror=alert(1)></xmp>`,
	`<plaintext><img src=x onerror=alert(1)>`,
	`<!--><img src=x onerror=alert(1)>-->`,
	`<!-- --!><img src=x onerror=alert(1)> -->`,
	`<!--[if gte IE 4]><SCRIPT>alert('XSS');</SCRIPT><![endif]-->`,
	`<![CDATA[><img src=x onerror=alert(1)>]]>`,
	`<svg><![CDATA[><img src=x onerror=alert(1)>]]></svg>`,
	`<?xml version="1.0"?><img src=x onerror=alert(1)>`,
	`<a href="#" style="background:url(javascript:alert(1))">x</a>`,
	`<div style="width: expression(alert('XSS'));">`,
	`<base href="javascript:alert('XSS');//">`,
	`<META HTTP-EQUIV="refresh" CONTENT="0;url=javascript:alert('XSS');">`,
	`<META HTTP-EQUIV="refresh" CONTENT="0; URL=http://;URL=javascript:alert('XSS');">`,
	`<LINK REL="stylesheet" HREF="javascript:alert('XSS');">`,
	`<OBJECT TYPE="text/x-scriptlet" DATA="https://xss.example/scriptlet.html"></OBJECT>`,
	`<EMBED SRC="data:image/svg+xml;base64,PHN2ZyB4bWxuczpzdmc9Imh0dH A6Ly93d3cudzMub3JnLzIwMDAvc3ZnIiB4bWxucz0iaHR0cDovL3d3dy53My5vcmcv">`,
	`<FRAMESET><FRAME SRC="javascript:alert('XSS');"></FRAMESET>`,
	`<TABLE BACKGROUND="javascript:alert('XSS')">`,
	`<TABLE><TD BACKGROUND="javascript:alert('XSS')">`,
	`<DIV STYLE="background-image: url(javascript:alert('XSS'))">`,
	`<button formaction="javascript:alert(1)">x</button>`,
	`<input autofocus onfocus=alert(1)>`,
	`<details open ontoggle=alert(1)>`,
	`<video><source onerror="alert(1)">`,
	`<picture><source srcset="javascript:alert(1)"><img src="x"></picture>`,
	`<img srcset="data:image/png;base64,AAAA 1x, javascript:alert(1) 2x">`,
	`<a href="&#106&#97&#118&#97&#115&#99&#114&#105&#112&#116&#58alert(1)">x</a>`,
	`<a href="javascript:alert(1)">x</a>`,
	`<a href="javascript://%0Aalert(1)">x</a>`,
	`<a href=javascript&#58;alert(1)>x</a>`,
	`<wmi-groups onclick=alert(1) bars="30"><script>alert(1)</script></wmi-groups>`,
	`<wmi-x><img src=x onerror=alert(1)></wmi-x>`,
	`<div id="x" class="a" data-state="up" aria-hidden="true" title="t" lang="en" dir="rtl" role="img">ok</div>`,
	`<p>Text <strong>bold</strong> <em>em</em> <code>c</code></p><table><tr><td colspan=2>x</td></tr></table>`,
	`<svg viewBox="0 0 10 10"><defs><linearGradient id="g"><stop offset="0" stop-color="#fff"/></linearGradient></defs><rect fill="url(#g)" width="10" height="10"/></svg>`,
	`<a/href="javascript:alert(1)">x</a>`,
	`<img/src="x"/onerror="alert(1)">`,
	`<a href=x/>y</a><br/><p/>`,
	"<div wmi-src-pos=\"9:9\" class=x>forged</div>",
}

func FuzzSanitizeTemplate(f *testing.F) {
	for _, v := range xssVectors {
		f.Add(v, false)
	}
	for _, s := range starters {
		f.Add(s.Template, true)
	}
	f.Fuzz(func(t *testing.T, src string, external bool) {
		o := tmplOptions{external: external, slug: "acme"}
		out, findings, err := sanitizeTemplate(src, o)
		if err != nil {
			var te *errTemplate
			if !(strings.HasPrefix(err.Error(), "The template") && errors.As(err, &te)) {
				t.Fatalf("%q: unexpected error %v", src, err)
			}
			return
		}
		if err := checkSanitized(out, o); err != nil {
			t.Fatalf("%q: output %q: %v", src, out, err)
		}
		again, more, err := sanitizeTemplate(out, o)
		if err != nil || again != out {
			t.Fatalf("%q: not idempotent:\n%q\n%q (%v)", src, out, again, err)
		}
		if len(more) != 0 {
			t.Fatalf("%q: sanitized output still has findings %+v", src, more)
		}
		for _, f := range findings {
			if f.Message == "" {
				t.Fatalf("%q: a finding without words", src)
			}
		}
	})
}
