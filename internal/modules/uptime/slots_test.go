package uptime

import (
	"crypto/sha256"
	"encoding/base64"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

const dbID = "2f0c7a8e-0000-4000-8000-0000000000db"

// slotFixture is pageFixture with the database monitor under a real ID and
// a chart's data.
func slotFixture(tmpl string) *pageData {
	d := pageFixture()
	db := d.monitors["m2"]
	db.ID = dbID
	delete(d.monitors, "m2")
	d.monitors[dbID] = db
	d.page.Groups[0].Monitors[1].MonitorID = dbID
	d.page.Template = tmpl
	points := make([]chartPoint, 24)
	for i := range points {
		points[i] = chartPoint{At: d.now.Add(time.Duration(i-23) * time.Hour), Avg: float64(100 + i*10), OK: i != 5}
	}
	d.charts = map[string][]chartPoint{chartKey("m1", "24h"): points}
	return d
}

func renderTemplate(t *testing.T, d *pageData) (string, *rendered) {
	t.Helper()
	out, err := (&Module{}).renderPage(d)
	if err != nil {
		t.Fatal(err)
	}
	return string(out.body), out
}

// bodyOf is the document's body, as a browser parses it.
func bodyOf(t *testing.T, doc string) *html.Node {
	t.Helper()
	n, err := html.Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatal(err)
	}
	var find func(*html.Node) *html.Node
	find = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && n.Data == "body" {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if b := find(c); b != nil {
				return b
			}
		}
		return nil
	}
	return find(n)
}

// assertInert checks a rendered page: no script, handler, base, meta,
// form, frame or script-able URL in its body, and every style hashed.
func assertInert(t *testing.T, doc string, r *rendered, label string) {
	t.Helper()
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "base", "meta", "form", "iframe", "frame", "object", "embed", "link", "style", "input", "button", "template", "noscript":
				t.Errorf("%s: the body holds <%s>", label, n.Data)
			}
			for _, a := range n.Attr {
				low := strings.ToLower(a.Key)
				v := strings.ToLower(strings.Join(strings.Fields(a.Val), ""))
				if strings.HasPrefix(low, "on") || low == "style" || low == "formaction" || strings.Contains(v, "javascript:") || strings.Contains(v, "vbscript:") ||
					(low == "href" || low == "src") && strings.HasPrefix(v, "data:text") {
					t.Errorf("%s: <%s %s=%q>", label, n.Data, a.Key, a.Val)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(bodyOf(t, doc))
	if strings.Contains(strings.ToLower(doc), "<script") {
		t.Errorf("%s: the page holds <script", label)
	}
	csp := r.header["Content-Security-Policy"]
	if !strings.Contains(csp, "script-src 'none'") || !strings.Contains(csp, "base-uri 'none'") || !strings.Contains(csp, "form-action 'none'") {
		t.Errorf("%s: policy %s", label, csp)
	}
	for _, s := range regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindAllStringSubmatch(doc, -1) {
		sum := sha256.Sum256([]byte(s[1]))
		if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Errorf("%s: the policy lacks a style's hash", label)
		}
	}
}

func TestSlots(t *testing.T) {
	tmpl := `<header class="hero"><wmi-logo></wmi-logo><h1><wmi-text field="title"></wmi-text></h1><wmi-text field="description"></wmi-text></header>
<wmi-overall></wmi-overall>
<wmi-incidents limit="1" state="all"></wmi-incidents>
<wmi-maintenance></wmi-maintenance>
<section class="services"><wmi-groups bars="30" days="30" uptime="30d"></wmi-groups></section>
<div class="one"><wmi-group name="core &lt;services&gt;" bars="0" days="0"></wmi-group></div>
<div class="card"><wmi-monitor name="Database"></wmi-monitor><wmi-monitor id="` + dbID + `" uptime="7d"></wmi-monitor></div>
<p>API <wmi-status monitor="Database"></wmi-status> <wmi-uptime monitor="` + dbID + `" range="90d"></wmi-uptime> <wmi-response monitor="database"></wmi-response></p>
<wmi-chart monitor="&lt;script&gt;alert(1)&lt;/script&gt;" range="24h"></wmi-chart>
<footer><wmi-text field="footer"></wmi-text><wmi-updated></wmi-updated><wmi-feed-links></wmi-feed-links><wmi-powered-by></wmi-powered-by></footer>`
	d := slotFixture(tmpl)
	doc, r := renderTemplate(t, d)
	for _, f := range d.findings {
		t.Errorf("finding %+v", f)
	}
	for _, want := range []string{
		`<header class="hero"><img class="st-logo" src="/status/acme/assets/4f0c7a8e-0000-4000-8000-000000000001" alt="">`,
		`<h1>Acme &lt;status&gt;</h1>`, `<strong>things</strong>`,
		`<section class="st-overall" data-state="partial"`, "Partial outage",
		`<section class="st-section st-incidents"`, "Slow &lt;API&gt;", "Resolved in the last 14 days (1)",
		"Database upgrade",
		`<section class="services"><section class="st-group"`, `24 h:`, `30 days: 100.00 %`, "30 days ago", `<ul class="st-days-key"`, `<details class="st-days-text">`, `: no data</li>`,
		`<div class="one"><section class="st-group" data-state="partial" aria-label="Core &lt;services&gt;">`,
		`<ul class="st-monitors st-monitors-single">`, `7 days: no data`,
		`<span class="st-state" data-state="down" data-monitor="` + dbID + `">`, `<span class="st-uptime" data-range="90d" data-monitor="` + dbID + `">no data</span>`,
		`<span class="st-response" data-monitor="` + dbID + `">No data</span>`,
		`<figure class="st-chart" data-monitor="m1" data-range="24h">`, `<path class="st-chart-line" d="M0 `, "Average ",
		`&lt;script&gt;alert(1)&lt;/script&gt;`,
		`<div class="st-footer-text st-prose">`, `<p class="st-updated">Page updated <time`, `href="/status/acme/feed.rss"`, "Powered by WeManageIt",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	body := doc[strings.Index(doc, "<body"):]
	if strings.Contains(body, "<wmi-") || strings.Contains(body, `class="st-shell"`) || strings.Contains(body, "Skip to services") {
		t.Error("slots left in, or the built-in layout used")
	}
	// The group slot with bars="0" days="0" draws neither.
	one := doc[strings.Index(doc, `<div class="one">`):strings.Index(doc, `<div class="card">`)]
	if strings.Contains(one, "st-beats") || strings.Contains(one, "st-days") {
		t.Error("bars=0 days=0 still draws")
	}
	// Each group with strips, and each monitor on its own, has one key.
	if n := strings.Count(doc, "class=\"st-days-key\""); n != 3 {
		t.Errorf("%d keys", n)
	}
	// A chart's gap breaks its line.
	if strings.Count(doc[strings.Index(doc, `class="st-chart-line"`):], "M") < 2 {
		t.Error("the chart's gap does not break its line")
	}
	assertInert(t, doc, r, "slots")
}

func TestSlotFindings(t *testing.T) {
	cases := []struct{ tmpl, finding string }{
		{`<wmi-nope></wmi-nope>`, "Unknown slot <wmi-nope> (line 1) renders nothing"},
		{`<wmi-groups bars="500"></wmi-groups>`, `bars="500" is not allowed (0–100 (default 60))`},
		{`<wmi-groups uptime="2w"></wmi-groups>`, `uptime="2w" is not allowed`},
		{`<wmi-chart monitor="Database" range="1y"></wmi-chart>`, `range="1y" is not allowed`},
		{`<wmi-incidents limit="0"></wmi-incidents>`, `limit="0" is not allowed`},
		{`<wmi-text field="name"></wmi-text>`, `field="name" is not allowed`},
		{`<wmi-text></wmi-text>`, "it needs field"},
		{`<wmi-monitor></wmi-monitor>`, "it needs id or name"},
		{`<wmi-status monitor="Hidden"></wmi-status>`, `no monitor "Hidden" is on this page`},
		{`<wmi-status monitor="9f0c7a8e-0000-4000-8000-0000000000ff"></wmi-status>`, "is on this page"},
		{`<wmi-group name="Nope"></wmi-group>`, `no group "Nope" is on this page`},
		{`<wmi-overall field="title"></wmi-overall>`, "it does not take field"},
		{"<p>x</p>\n\n<wmi-overall bars=\"1\"></wmi-overall>", "<wmi-overall> (line 3) renders nothing"},
	}
	for _, c := range cases {
		d := slotFixture(c.tmpl)
		doc, _ := renderTemplate(t, d)
		if len(d.findings) != 1 || d.findings[0].Kind != "slot" || !strings.Contains(d.findings[0].Message, c.finding) {
			t.Errorf("%s: findings %+v, want %q", c.tmpl, d.findings, c.finding)
			continue
		}
		if d.findings[0].Line == 0 {
			t.Errorf("%s: no line", c.tmpl)
		}
		body := doc[strings.Index(doc, "<body"):]
		if strings.Contains(body, "<wmi-") || strings.Contains(body, "st-overall") || strings.Contains(body, "st-group") || strings.Contains(body, "st-state") {
			t.Errorf("%s: a bad slot rendered something", c.tmpl)
		}
	}
	// What follows a slot written as self-closing stays.
	d := slotFixture(`<wmi-logo/><h1>After</h1>`)
	doc, _ := renderTemplate(t, d)
	if !strings.Contains(doc, `alt="">`+"\n"+`<h1>After</h1>`) || len(d.findings) != 0 {
		t.Errorf("self-closing slot: %v %s", d.findings, doc[strings.Index(doc, "<body"):])
	}
	// An empty template (or one that sanitizes to nothing) is the built-in layout.
	for _, tmpl := range []string{"", "  \n", "<script>x</script>"} {
		d := slotFixture(tmpl)
		doc, _ := renderTemplate(t, d)
		if !strings.Contains(doc, `<div class="st-shell">`) {
			t.Errorf("%q does not use the built-in layout", tmpl)
		}
	}
}

// TestTemplateCannotScript renders every XSS vector as a page's template:
// whatever the template, the public page carries no script, handler,
// <base>, <meta>, <form>, <iframe> or javascript: URL from it.
func TestTemplateCannotScript(t *testing.T) {
	for _, v := range xssVectors {
		for _, wrap := range []string{"%s", "<div>%s</div>", "<svg>%s</svg>", "<table>%s", "<p><wmi-groups>%s</wmi-groups></p>"} {
			d := slotFixture(strings.Replace(wrap, "%s", v, 1))
			doc, r := renderTemplate(t, d)
			assertInert(t, doc, r, v)
		}
	}
}

func TestStarters(t *testing.T) {
	if len(starters) != 5 {
		t.Fatalf("%d starters", len(starters))
	}
	want := []string{"graphite", "graphite-light", "minimal", "classic", "terminal"}
	for i, s := range starters {
		if s.ID != want[i] || s.Name == "" || s.Description == "" {
			t.Errorf("starter %d: %+v", i, s.ID)
		}
		out, findings, err := sanitizeTemplate(s.Template, tmplOptions{})
		if err != nil || len(findings) != 0 {
			t.Errorf("%s: the template has findings %+v %v", s.ID, findings, err)
		}
		if _, problems := cssFindings(s.CSS, cssOptions{}); len(problems) != 0 {
			t.Errorf("%s: the CSS has findings %+v", s.ID, problems)
		}
		if strings.Contains(out, "<!--") {
			t.Errorf("%s: comments", s.ID)
		}
		d := slotFixture(s.Template)
		d.page.CSS = s.CSS
		doc, r := renderTemplate(t, d)
		if len(d.findings) != 0 {
			t.Errorf("%s: rendering has findings %+v", s.ID, d.findings)
		}
		if !strings.Contains(doc, "Acme &lt;status&gt;") || !strings.Contains(doc, "Partial outage") || !strings.Contains(doc, "Database") {
			t.Errorf("%s: the page lacks its parts", s.ID)
		}
		if strings.Count(doc, "<style>") != 2 {
			t.Errorf("%s: the starter's CSS is not on the page", s.ID)
		}
		assertInert(t, doc, r, s.ID)
		if s.ID == "minimal" && (strings.Contains(doc, `class="st-days"`) || strings.Contains(doc, `class="st-beats"`)) {
			t.Error("minimal draws bars or the daily strip")
		}
	}
	// Graphite reproduces the built-in layout's parts.
	builtIn, _ := renderTemplate(t, slotFixture(""))
	graphite, _ := renderTemplate(t, slotFixture(starters[0].Template))
	for _, part := range []string{`<div class="st-shell">`, `<header class="st-header">`, `<h1 class="st-title">`, `<main id="st-services" class="st-services">`,
		`<footer class="st-footer">`, `<section class="st-past-incidents"`, `class="st-group"`} {
		if strings.Contains(builtIn, part) != strings.Contains(graphite, part) {
			t.Errorf("graphite and the built-in layout differ on %q", part)
		}
	}
}

func TestDesignReference(t *testing.T) {
	css, _ := os.ReadFile("statuspage/base.css")
	page, _ := os.ReadFile("statuspage/page.html")
	both := string(css) + string(page)
	listed := map[string]bool{}
	for _, c := range classTable {
		for _, m := range regexp.MustCompile(`\.(st-[a-z0-9-]+|wmi-status)`).FindAllStringSubmatch(c.Selector, -1) {
			listed[m[1]] = true
			if !strings.Contains(both, m[1]) {
				t.Errorf("%s is listed but not in base.css or page.html", m[1])
			}
		}
		if c.Description == "" {
			t.Errorf("%s has no description", c.Selector)
		}
	}
	block := string(css)[:strings.Index(string(css), "*/")]
	for _, m := range regexp.MustCompile(`\.(st-[a-z0-9-]+)`).FindAllStringSubmatch(block, -1) {
		if !listed[m[1]] {
			t.Errorf("base.css names .%s, which the Reference does not list", m[1])
		}
	}
	vars := map[string]bool{}
	for _, v := range variableTable {
		vars[v.Name] = true
		if !strings.Contains(string(css), v.Name+":") {
			t.Errorf("%s is not set in base.css", v.Name)
		}
	}
	for _, m := range regexp.MustCompile(`--st-[a-z-]+`).FindAllString(block, -1) {
		if !vars[m] {
			t.Errorf("base.css names %s, which the Reference does not list", m)
		}
	}
	ref := designReference()
	if len(ref.Slots) != len(slotTable) {
		t.Fatal("slots")
	}
	names := map[string]bool{}
	for _, s := range ref.Slots {
		names[s.Name] = true
		if s.Attributes == nil || s.Description == "" || !strings.Contains(s.Example, "<"+s.Name) {
			t.Errorf("slot %s: %+v", s.Name, s)
		}
		// Every example is a valid use of its slot.
		d := slotFixture(strings.ReplaceAll(strings.ReplaceAll(s.Example, `"API"`, `"Database"`), `"Websites"`, `"Core &lt;services&gt;"`))
		renderTemplate(t, d)
		if len(d.findings) != 0 {
			t.Errorf("slot %s: its example has findings %+v", s.Name, d.findings)
		}
	}
	for _, n := range []string{"wmi-overall", "wmi-groups", "wmi-group", "wmi-monitor", "wmi-uptime", "wmi-status", "wmi-response", "wmi-chart",
		"wmi-incidents", "wmi-maintenance", "wmi-text", "wmi-logo", "wmi-updated", "wmi-powered-by", "wmi-feed-links"} {
		if !names[n] {
			t.Errorf("no slot %s", n)
		}
	}
}

func TestDrawChart(t *testing.T) {
	v := drawChart("m", "API", "7d", make([]chartPoint, 168))
	if v.Line != "" || !strings.Contains(v.Summary, "No response times in the last 7 days") {
		t.Errorf("empty chart %+v", v)
	}
	// A lone sample between gaps is drawn as a dot, not an invisible line.
	v = drawChart("m", "API", "24h", []chartPoint{{}, {Avg: 10, OK: true}, {}, {Avg: 20, OK: true}, {Avg: 30, OK: true}})
	if len(v.Dots) != 1 || v.Dots[0].X != "150" {
		t.Fatalf("dots %+v", v.Dots)
	}
	v = drawChart("m", "API", "24h", []chartPoint{{Avg: 10, OK: true}, {Avg: 30, OK: true}})
	if !strings.HasPrefix(v.Line, "M0 ") || !strings.Contains(v.Line, "L600 ") || !strings.Contains(v.Summary, "Average 20 ms, highest 30 ms over 24 hours") || !strings.HasSuffix(v.Area, "Z") {
		t.Errorf("chart %+v", v)
	}
}
