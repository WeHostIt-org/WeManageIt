package uptime

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"wemanageit/internal/probe"
)

func TestMarkdown(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Hello **world**, *calm* and `x<y`", `<p>Hello <strong>world</strong>, <em>calm</em> and <code>x&lt;y</code></p>`},
		{"line one\nline two\n\nnext", "<p>line one<br>\nline two</p>\n<p>next</p>"},
		{"- a\n- b", "<ul>\n<li>a</li>\n<li>b</li>\n</ul>"},
		{"3. c\n4. d", "<ol start=\"3\">\n<li>c</li>\n<li>d</li>\n</ol>"},
		{"```\n<b>raw</b>\n```", "<pre><code>&lt;b&gt;raw&lt;/b&gt;</code></pre>"},
		{"[docs](https://example.com/a?b=1&c=2)", `<p><a href="https://example.com/a?b=1&amp;c=2" rel="noopener noreferrer nofollow">docs</a></p>`},
		{"[mail](mailto:ops@example.com)", `<p><a href="mailto:ops@example.com" rel="noopener noreferrer nofollow">mail</a></p>`},
		{"[x](javascript:alert(1))", `<p>[x](javascript:alert(1))</p>`},
		{"[x](data:text/html,hi)", `<p>[x](data:text/html,hi)</p>`},
		{`[x](https://a.example/"onmouseover="alert(1))`, `<p>[x](https://a.example/&#34;onmouseover=&#34;alert(1))</p>`},
		{"<script>alert(1)</script>", `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>`},
		{"<img src=x onerror=alert(1)>", `<p>&lt;img src=x onerror=alert(1)&gt;</p>`},
		{"snake_case_name", `<p>snake_case_name</p>`},
		{`\*not em\*`, `<p>*not em*</p>`},
		{"", ""},
	}
	for _, c := range cases {
		if got := string(Markdown(c.in)); got != c.want {
			t.Errorf("Markdown(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
	// Whatever the input, only the subset's elements and safe attributes come out.
	allowed := map[string]bool{"p": true, "br": true, "strong": true, "em": true, "code": true, "pre": true, "a": true, "ul": true, "ol": true, "li": true}
	for _, in := range []string{"<svg/onload=alert(1)>", "**<b>**", "[<a href=x>](https://x.example)", "`</code><script>`", "*[a](https://b.example/*)*",
		"1. [a](http://x.example)\n  <iframe>", "```\n</pre><script>\n", "**[x](javascript:1)**"} {
		nodes, err := html.ParseFragment(strings.NewReader(string(Markdown(in))), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
		if err != nil {
			t.Fatal(err)
		}
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode {
				if !allowed[n.Data] {
					t.Errorf("Markdown(%q) made <%s>", in, n.Data)
				}
				for _, a := range n.Attr {
					if a.Key != "href" && a.Key != "rel" && a.Key != "start" || a.Key == "href" && SafeLink(a.Val) == "" {
						t.Errorf("Markdown(%q) made %s=%q", in, a.Key, a.Val)
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		for _, n := range nodes {
			walk(n)
		}
	}
}

func TestVerdict(t *testing.T) {
	cases := []struct {
		states []string
		want   string
	}{
		{nil, "empty"},
		{[]string{"paused"}, "empty"},
		{[]string{"up", "up", "paused"}, "operational"},
		{[]string{"up", "down"}, "partial"},
		{[]string{"up", "pending"}, "partial"},
		{[]string{"down", "down", "paused"}, "major"},
		{[]string{"up", "maintenance"}, "maintenance"},
		{[]string{"up", "unknown"}, "unchecked"},
		{[]string{"maintenance", "down"}, "partial"},
	}
	words := map[string]string{"operational": "All systems operational", "partial": "Partial outage", "major": "Major outage",
		"maintenance": "Under maintenance", "unchecked": "Some systems not checked yet"}
	for _, c := range cases {
		v := overallVerdict(c.states)
		if v.State != c.want || words[c.want] != "" && v.Words != words[c.want] {
			t.Errorf("verdict %v = %+v, want %s", c.states, v, c.want)
		}
	}
}

func intp(v int) *int { return &v }

func TestBeatMarks(t *testing.T) {
	now := at("2026-10-18T12:00:00Z")
	beats := []Beat{{At: now, Status: Up, LatencyMs: intp(12)}, {At: now, Status: Down, Message: "503"}, {At: now, Status: Pending}, {At: now, Status: Maintenance}}
	marks := beatMarks(beats)
	if len(marks) != beatSlots {
		t.Fatalf("%d marks", len(marks))
	}
	for i := 0; i < beatSlots-4; i++ {
		if marks[i].State != "empty" {
			t.Fatalf("slot %d is %s, want empty", i, marks[i].State)
		}
	}
	got := []string{}
	for _, m := range marks[beatSlots-4:] {
		got = append(got, m.State)
	}
	if strings.Join(got, ",") != "up,down,pending,maintenance" || !strings.Contains(marks[beatSlots-3].Title, "503") || !strings.Contains(marks[beatSlots-4].Title, "12 ms") {
		t.Fatalf("marks %v %+v", got, marks[beatSlots-4:])
	}
	// More beats than slots keeps the newest.
	many := make([]Beat, 100)
	for i := range many {
		many[i] = Beat{At: now, Status: Up}
	}
	many[99].Status = Down
	if m := beatMarks(many); len(m) != beatSlots || m[beatSlots-1].State != "down" || m[0].State != "up" {
		t.Fatal("overflow")
	}
	if l := beatsLabel("API", beats); l != "API: last 4 checks, 1 up, 1 down, 1 pending, 1 maintenance" {
		t.Fatal(l)
	}
}

func TestDayMarks(t *testing.T) {
	today := at("2026-10-18T00:00:00Z")
	days := []dayStat{
		{Day: today, Up: 100},
		{Day: today.AddDate(0, 0, -1), Up: 99, Down: 1},
		{Day: today.AddDate(0, 0, -2), Up: 50, Down: 50},
		{Day: today.AddDate(0, 0, -3), Maintenance: 10},
		{Day: today.AddDate(0, 0, -200), Up: 1},
	}
	marks, uptime := dayMarks(days, today)
	if len(marks) != daySlots {
		t.Fatal(len(marks))
	}
	want := map[int]string{daySlots - 1: "up", daySlots - 2: "degraded", daySlots - 3: "down", daySlots - 4: "maintenance", 0: "empty"}
	for i, s := range want {
		if marks[i].State != s {
			t.Errorf("day %d is %s, want %s", i, marks[i].State, s)
		}
	}
	for i, s := range map[int]string{daySlots - 1: "18 Oct 2026: up, 100.00 % uptime", daySlots - 2: "17 Oct 2026: degraded, 99.00 % uptime",
		daySlots - 3: "16 Oct 2026: down, 50.00 % uptime", daySlots - 4: "15 Oct 2026: maintenance", daySlots - 5: "14 Oct 2026: no data"} {
		if marks[i].Title != s {
			t.Errorf("day %d reads %q, want %q", i, marks[i].Title, s)
		}
	}
	if uptime != "83.00 % uptime" {
		t.Errorf("uptime %q", uptime)
	}
	if percent(0.99999) != "99.99 %" || percent(1) != "100.00 %" {
		t.Error("percent rounds a failure up")
	}
}

// pageFixture is a page with every part, and a hostile monitor name.
func pageFixture() *pageData {
	now := at("2026-10-18T12:00:00Z")
	resolved := now.Add(-48 * time.Hour)
	from, to := now.Add(-time.Hour), now.Add(time.Hour)
	later := now.Add(24 * time.Hour)
	up24 := 0.9995
	logo := "4f0c7a8e-0000-4000-8000-000000000001"
	p := Page{ID: "1f0c7a8e-0000-4000-8000-000000000000", Slug: "acme", Title: "Acme <status>", Theme: "auto", Published: true, Logo: &logo,
		Description: "We run **things**. <script>alert(1)</script>", Footer: "Ask [support](https://help.example.com)",
		Options: PageOptions{ShowTags: true, ShowPoweredBy: true, ShowCertExpiry: true, RefreshSeconds: 60, NoIndex: true, IncidentDays: 14},
		CSS:     `.st-title{color:#f331c5}.st-logo{background:url(assets/` + assetID + `)}`,
		Groups: []PageGroup{{ID: "g1", Name: "Core <services>", Monitors: []PageMonitor{
			{MonitorID: "m1", ShowURL: true}, {MonitorID: "m2", DisplayName: "Database"}, {MonitorID: "gone"}}}, {ID: "g2", Name: "Empty"}}}
	return &pageData{page: p, now: now,
		monitors: map[string]Monitor{
			"m1": {ID: "m1", Name: "<script>alert(1)</script>", Type: "http", Spec: json.RawMessage(`{"url":"https://user:pw@api.example.com/health"}`),
				Tags: []Tagged{{ID: "t1", Name: "prod", Color: "#ff0000", Value: "eu"}, {ID: "t2", Name: "x", Color: `red" onload="x`}},
				State: State{Status: "up", Uptime24h: &up24, LatencyMs: intp(42), Cert: &probe.Cert{NotAfter: now.Add(10 * 24 * time.Hour), Valid: true},
					Recent: []Beat{{At: now, Status: Up}, {At: now, Status: Down}}}},
			"m2": {ID: "m2", Name: "db", Type: "postgres", State: State{Status: "down"}},
		},
		days: map[string][]dayStat{"m1": {{Day: at("2026-10-18T00:00:00Z"), Up: 10}}},
		incidents: []Incident{
			{ID: "i1", Title: "Slow <API>", Style: "danger", State: "identified", Pinned: true, MonitorIDs: []string{"m1"}, StartedAt: now.Add(-time.Hour), UpdatedAt: now,
				Updates: []IncidentUpdate{{State: "identified", Body: "Found it: [log](javascript:alert(1)) **bad** disk", At: now}, {State: "investigating", Body: "Looking", At: now.Add(-time.Hour)}}},
			{ID: "i2", Title: "Old one", Style: "info", State: "resolved", StartedAt: resolved.Add(-time.Hour), ResolvedAt: &resolved,
				Updates: []IncidentUpdate{{State: "resolved", Body: "Fixed", At: resolved}}},
		},
		windows: []WindowStatus{
			{Window: Window{ID: "w1", Title: "Database upgrade", Description: "Short *pause*", Strategy: "single", Active: true}, On: true, From: &from, To: &to},
			{Window: Window{ID: "w2", Title: "Network work", Strategy: "single", Active: true}, From: &later, To: &later},
		},
	}
}

func TestRenderPage(t *testing.T) {
	m := &Module{}
	out, err := m.renderPage(pageFixture())
	if err != nil {
		t.Fatal(err)
	}
	body := string(out.body)
	for _, bad := range []string{"<script>alert(1)</script>", `href="javascript:`, "user:pw", `onload="x`, "<script"} {
		if strings.Contains(body, bad) {
			t.Errorf("the page contains %q", bad)
		}
	}
	for _, want := range []string{
		"&lt;script&gt;alert(1)&lt;/script&gt;",         // the monitor's name, escaped
		`<h1 class="st-title">Acme &lt;status&gt;</h1>`, // the title
		`data-state="partial"`, "Partial outage",
		`<strong>things</strong>`, `href="https://help.example.com" rel="noopener noreferrer nofollow"`,
		`href="https://api.example.com/health"`, // show URL, without credentials
		`<meta http-equiv="refresh" content="60">`, `<meta name="robots" content="noindex">`,
		"Slow &lt;API&gt;", "Affects &lt;script&gt;alert(1)&lt;/script&gt;", "Resolved in the last 14 days (1)",
		"Database upgrade", "In progress", "Network work", "Scheduled",
		"Database", ">Down<", "No services in this group.", "Powered by WeManageIt",
		"Certificate: 10 days left", `data-state="warn"`, "24 h: 99.95 %", "prod: eu", `fill="#ff0000"`,
		`/status/acme/assets/4f0c7a8e-0000-4000-8000-000000000001`, `url("/status/acme/assets/` + assetID + `")`,
		`href="/status/acme/feed.rss"`, `href="/status/acme/feed.atom"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// The beat bar shapes: filled, crossed.
	if !regexp.MustCompile(`<g class="st-beat" data-state="down">.*?<rect [^>]*/><path class="st-beat-cross"`).MatchString(body) {
		t.Error("no crossed down beat")
	}
	if strings.Count(body, `class="st-beat-empty"`) < beatSlots-2 {
		t.Error("empty beats are not dots")
	}
	// Every inline style is listed by hash; no script, no style attribute.
	csp := out.header["Content-Security-Policy"]
	styles := regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindAllStringSubmatch(body, -1)
	if len(styles) != 2 {
		t.Fatalf("%d style elements", len(styles))
	}
	for _, s := range styles {
		sum := sha256.Sum256([]byte(s[1]))
		if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Errorf("the policy lacks a style's hash: %s", csp)
		}
	}
	if strings.Contains(body, " style=") {
		t.Error("a style attribute")
	}
	for _, part := range []string{"default-src 'none'", "script-src 'none'", "connect-src 'none'", "img-src 'self' data:;", "base-uri 'none'",
		"form-action 'none'", "frame-ancestors 'none'", "sandbox allow-popups allow-popups-to-escape-sandbox"} {
		if !strings.Contains(csp, part) {
			t.Errorf("the policy lacks %q: %s", part, csp)
		}
	}
	if out.header["X-Robots-Tag"] != "noindex" || out.header["Cache-Control"] != "public, max-age=10" || out.header["X-Frame-Options"] != "DENY" {
		t.Errorf("headers %v", out.header)
	}
	// The document parses with every part where it belongs.
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var scripts int
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "script" {
			scripts++
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if scripts != 0 {
		t.Errorf("%d scripts", scripts)
	}
}

func TestRenderAnalytics(t *testing.T) {
	m := &Module{}
	sri := "sha384-oqVuAfXRKap7fdgcCY5uykM6+R9GqQ8K/uxy9rx7HNQlGYl1kPzQho1wx4JwY8wC"
	cases := []struct {
		a            Analytics
		script       string
		origin       string
		inlineScript bool
	}{
		{Analytics{Provider: "google", ID: "G-ABC123"}, `src="https://www.googletagmanager.com/gtag/js?id=G-ABC123"`, "https://www.googletagmanager.com", true},
		{Analytics{Provider: "umami", ID: "94db1cb1-74f4-4a40-ad6c-962362670409", URL: "https://umami.example.com", Integrity: sri},
			`src="https://umami.example.com/script.js" data-website-id="94db1cb1-74f4-4a40-ad6c-962362670409" integrity="` + sri + `" crossorigin="anonymous"`, "https://umami.example.com", false},
		{Analytics{Provider: "umami", ID: "94db1cb1-74f4-4a40-ad6c-962362670409", URL: "https://cloud.umami.is"}, `src="https://cloud.umami.is/script.js"`, "https://cloud.umami.is", false},
		{Analytics{Provider: "plausible", ID: "status.example.com"}, `src="https://plausible.io/js/script.js"`, "https://plausible.io", false},
		{Analytics{Provider: "matomo", ID: "7", URL: "https://matomo.example.com/", Integrity: sri}, `g.integrity="` + sri + `"`, "https://matomo.example.com", true},
	}
	for _, c := range cases {
		d := pageFixture()
		d.page.Options.Analytics = &c.a
		d.page.Options.Embed = true
		d.page.Options.RefreshSeconds = 0
		out, err := m.renderPage(d)
		if err != nil {
			t.Fatal(err)
		}
		body, csp := string(out.body), out.header["Content-Security-Policy"]
		if !strings.Contains(body, c.script) {
			t.Errorf("%s: no snippet %q", c.a.Provider, c.script)
		}
		if !strings.Contains(csp, "script-src ") || !strings.Contains(csp, c.origin) || !strings.Contains(csp, "connect-src "+c.origin) && c.a.Provider != "google" ||
			!strings.Contains(csp, "allow-scripts") || !strings.Contains(csp, "frame-ancestors *") || strings.Contains(csp, "allow-popups-to-escape-sandbox") {
			t.Errorf("%s: policy %s", c.a.Provider, csp)
		}
		if _, framed := out.header["X-Frame-Options"]; framed {
			t.Errorf("%s: embeddable pages may be framed", c.a.Provider)
		}
		inline := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindStringSubmatch(body)
		if (inline != nil) != c.inlineScript {
			t.Fatalf("%s: inline script %v", c.a.Provider, inline)
		}
		if inline != nil {
			sum := sha256.Sum256([]byte(inline[1]))
			if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
				t.Errorf("%s: the inline snippet's hash is missing: %s", c.a.Provider, csp)
			}
		}
	}
	// Without analytics or refresh, the sandbox allows no script at all.
	d := pageFixture()
	d.page.Options.RefreshSeconds = 0
	out, _ := m.renderPage(d)
	if strings.Contains(out.header["Content-Security-Policy"], "allow-scripts") {
		t.Error("allow-scripts without analytics or refresh")
	}
	// A self-hosted script without its integrity hash (saved before it was
	// required) is not loaded.
	for _, a := range []Analytics{{Provider: "umami", ID: "x", URL: "https://umami.example.com"}, {Provider: "matomo", ID: "7", URL: "https://evil.matomo.cloud.example"},
		{Provider: "plausible", ID: "x", URL: "https://plausible.example.com", Integrity: "sha384-short"}} {
		d := pageFixture()
		d.page.Options.Analytics = &a
		d.page.Options.RefreshSeconds = 0
		out, _ := m.renderPage(d)
		if strings.Contains(string(out.body), "<script") || strings.Contains(out.header["Content-Security-Policy"], "allow-scripts") {
			t.Errorf("%+v: an unchecked self-hosted script runs", a)
		}
	}
	// Saving asks for the hash; the providers' own hosts need none.
	for _, c := range []struct {
		a  Analytics
		ok bool
	}{
		{Analytics{Provider: "umami", ID: "x", URL: "https://umami.example.com"}, false},
		{Analytics{Provider: "umami", ID: "x", URL: "https://umami.example.com", Integrity: sri}, true},
		{Analytics{Provider: "umami", ID: "x", URL: "https://cloud.umami.is"}, true},
		{Analytics{Provider: "matomo", ID: "7", URL: "https://acme.matomo.cloud"}, true},
		{Analytics{Provider: "plausible", ID: "x"}, true},
		{Analytics{Provider: "plausible", ID: "x", URL: "https://plausible.example.com"}, false},
		{Analytics{Provider: "google", ID: "G-1"}, true},
	} {
		o := PageOptions{Analytics: &c.a}
		if err := o.clean(); (err == nil) != c.ok {
			t.Errorf("%+v: clean() = %v", c.a, err)
		}
	}
}

// TestPublicMessages shows generic words for failures, never the probe's
// text, unless the page shows check details; up beats carry no message.
func TestPublicMessages(t *testing.T) {
	m := &Module{}
	raw := "dial tcp 10.20.30.40:5432: connect: connection refused (verified by 2 of 3 vantage points: agent-db-1, agent-db-2)"
	d := pageFixture()
	mon := d.monitors["m1"]
	mon.State.Recent = []Beat{{At: d.now, Status: Up, Message: "200 OK from 10.20.30.40"}, {At: d.now, Status: Down, Message: raw},
		{At: d.now, Status: Down, Message: "HTTP 503 Service Unavailable"}, {At: d.now, Status: Down, Message: "pq: password authentication failed for user \"svc_admin\""}}
	d.monitors["m1"] = mon
	out, err := m.renderPage(d)
	if err != nil {
		t.Fatal(err)
	}
	body := string(out.body)
	for _, bad := range []string{"10.20.30.40", "agent-db", "svc_admin", "200 OK from"} {
		if strings.Contains(body, bad) {
			t.Errorf("the page shows %q", bad)
		}
	}
	for _, want := range []string{"connection refused", "unexpected status 503", "check failed"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	b, _ := json.Marshal(kumaBeats(d))
	if s := string(b); strings.Contains(s, "10.20.30.40") || strings.Contains(s, "svc_admin") || !strings.Contains(s, `"msg":"connection refused"`) ||
		!strings.Contains(s, `"msg":""`) {
		t.Errorf("heartbeats %s", s)
	}
	// Check details on: the messages themselves, still none for up.
	d.page.Options.ShowDetails = true
	b, _ = json.Marshal(kumaBeats(d))
	if s := string(b); !strings.Contains(s, "svc_admin") || strings.Contains(s, "200 OK from") {
		t.Errorf("heartbeats with details %s", s)
	}
	// A group lists only the members on the same page.
	g := Monitor{ID: "g", Name: "All", Type: "group", State: State{Status: "down",
		Recent: []Beat{{At: d.now, Status: Down, Message: "Down: <script>alert(1)</script>, secret-billing-db"}}}}
	words := beatWords(d, g)
	if got := words(g.State.Recent[0]); got != "Down: <script>alert(1)</script>" {
		t.Errorf("group message %q", got)
	}
	if got := words(Beat{Status: Down, Message: "Down: secret-billing-db"}); got != "Down" {
		t.Errorf("group message %q", got)
	}
	for msg, want := range map[string]string{
		"timed out after 48s: connection reset": "timed out", "certificate error: x509: certificate signed by unknown authority": "certificate error",
		"host db.internal.example not found": "name not found", "keyword \"ok\" not found": "unexpected content",
		"redirect from a public address to a private one blocked": "check failed", "something odd": "check failed",
	} {
		if got := genericMessage(msg, Down); got != want {
			t.Errorf("genericMessage(%q) = %q, want %q", msg, got, want)
		}
	}
	if genericMessage("x", Pending) != "check failing" || genericMessage("x", Maintenance) != "under maintenance" {
		t.Error("pending or maintenance words")
	}
}

func TestKumaShapes(t *testing.T) {
	d := pageFixture()
	b, _ := json.Marshal(kumaView(d))
	var page map[string]any
	_ = json.Unmarshal(b, &page)
	cfg := page["config"].(map[string]any)
	for _, k := range []string{"slug", "title", "description", "icon", "autoRefreshInterval", "theme", "published", "showTags", "customCSS", "footerText", "showPoweredBy", "showCertificateExpiry"} {
		if _, ok := cfg[k]; !ok {
			t.Errorf("config lacks %s", k)
		}
	}
	inc := page["incident"].(map[string]any)
	if inc["id"] != "i1" || inc["style"] != "danger" || inc["pin"] != true || !strings.HasPrefix(inc["content"].(string), "Found it") || inc["createdDate"] != "2026-10-18 11:00:00.000" {
		t.Errorf("incident %v", inc)
	}
	groups := page["publicGroupList"].([]any)
	g := groups[0].(map[string]any)
	list := g["monitorList"].([]any)
	if g["name"] != "Core <services>" || len(list) != 2 {
		t.Fatalf("group %v", g)
	}
	m1 := list[0].(map[string]any)
	if m1["id"] != "m1" || m1["sendUrl"] != true || m1["url"] != "https://api.example.com/health" || m1["certExpiryDaysRemaining"] != 10.0 || m1["validCert"] != true || len(m1["tags"].([]any)) != 2 {
		t.Errorf("monitor %v", m1)
	}
	if m2 := list[1].(map[string]any); m2["name"] != "Database" || m2["url"] != nil {
		t.Errorf("monitor %v", m2)
	}
	maint := page["maintenanceList"].([]any)
	if len(maint) != 2 || maint[0].(map[string]any)["status"] != "under-maintenance" || maint[1].(map[string]any)["status"] != "scheduled" {
		t.Errorf("maintenance %v", maint)
	}
	b, _ = json.Marshal(kumaBeats(d))
	var beats struct {
		HeartbeatList map[string][]map[string]any `json:"heartbeatList"`
		UptimeList    map[string]float64          `json:"uptimeList"`
	}
	_ = json.Unmarshal(b, &beats)
	if len(beats.HeartbeatList["m1"]) != 2 || beats.HeartbeatList["m1"][1]["status"] != 0.0 || beats.HeartbeatList["m1"][0]["time"] != "2026-10-18 12:00:00.000" ||
		beats.UptimeList["m1_24"] != 0.9995 {
		t.Errorf("heartbeats %s", b)
	}
	for _, k := range []string{"status", "time", "msg", "ping"} {
		if _, ok := beats.HeartbeatList["m1"][0][k]; !ok {
			t.Errorf("a beat lacks %s", k)
		}
	}
}

func TestBadges(t *testing.T) {
	for _, style := range []string{"flat", "flat-square", "plastic", "for-the-badge", "social"} {
		svg := RenderBadge(Badge{Label: `<script>x</script>`, Message: `"up" & running`, Color: "#66c20a", Style: style})
		if strings.Contains(svg, "<script") || !strings.Contains(svg, "&lt;script&gt;") && style != "for-the-badge" || !strings.Contains(svg, "&amp;") {
			t.Errorf("%s: %s", style, svg)
		}
		if _, err := html.Parse(strings.NewReader(svg)); err != nil || !strings.HasPrefix(svg, "<svg ") || !strings.HasSuffix(svg, "</svg>") {
			t.Errorf("%s: %v", style, err)
		}
	}
	if badgeColor(`red;"><script>`, "#999") != "#999" || badgeColor("ff0000", "") != "#ff0000" || badgeColor("Blue", "") != "#007ec6" || badgeColor("#ABC", "") != "#abc" {
		t.Error("colours")
	}
	if c := percentageToColor(1); c != "#66c20a" {
		t.Errorf("100 %% is %s", c)
	}
	if toPrecision(99.98765, 4) != "99.99" || toPrecision(100, 4) != "100.0" || toPrecision(5.5, 4) != "5.500" {
		t.Error("toPrecision")
	}
	suffix := "h"
	if d, label, ok := badgeDuration("720", &suffix); !ok || d != 720*time.Hour || label != "720h" {
		t.Error("720", d, label)
	}
	if d, label, ok := badgeDuration("30d", &suffix); !ok || d != 30*24*time.Hour || label != "30d" {
		t.Error("30d", d, label)
	}
	for _, bad := range []string{"0", "-1", "x", "99999999"} {
		if _, _, ok := badgeDuration(bad, &suffix); ok {
			t.Error(bad)
		}
	}
	if textWidth("Status") < 30 || textWidth("Status") > 40 {
		t.Error(textWidth("Status"))
	}
}

func TestSafeLink(t *testing.T) {
	for _, u := range []string{"https://a.example", "http://a.example/x?y=1", "mailto:a@b.example"} {
		if SafeLink(u) == "" {
			t.Error(u)
		}
	}
	for _, u := range []string{"javascript:alert(1)", "JaVaScRiPt:alert(1)", "data:text/html,x", "vbscript:x", "//evil.example", "/relative", "https://", "https://a.example/\"x"} {
		if SafeLink(u) != "" {
			t.Error(u)
		}
	}
	if monitorURL(json.RawMessage(`{"url":"javascript:alert(1)"}`)) != "" || monitorURL(json.RawMessage(`{"hostname":"x"}`)) != "" {
		t.Error("monitorURL")
	}
	// No credentials, query string or fragment, which often carry tokens.
	if got := monitorURL(json.RawMessage(`{"url":"https://u:p@api.example.com/health?token=s3cret#frag"}`)); got != "https://api.example.com/health" {
		t.Errorf("monitorURL = %q", got)
	}
	if got := redactURL("https://u:p@api.example.com/x?key=1#y"); got != "https://api.example.com/x" {
		t.Errorf("redactURL = %q", got)
	}
}
