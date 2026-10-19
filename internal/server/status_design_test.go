package server

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

type statusDesign struct {
	Version   *int      `json:"version"`
	Template  string    `json:"template"`
	CSS       string    `json:"css"`
	Theme     string    `json:"theme"`
	Author    string    `json:"author"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type designFinding struct {
	Kind, Message string
	Line, Column  int
}

// TestStatusDesign covers the design editor's API: drafts with findings,
// previews that save nothing, publishing to the public page, versions and
// restoring, discarding, and who may do it.
func TestStatusDesign(t *testing.T) {
	f := newInfraFixture(t, "statusdesign", nil)
	var api uptimeMonitor
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "API", "type": "manual"}, 200), &api)
	f.call(f.admin, "POST", "/api/uptime/monitors/"+api.ID+"/status", map[string]string{"status": "up"}, 200)
	var page struct{ ID string }
	groups := []map[string]any{{"name": "Core", "monitors": []map[string]any{{"monitorId": api.ID}}}}
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages", map[string]any{"title": "Design status", "slug": "design", "published": true,
		"options": map[string]any{"showPoweredBy": true}, "groups": groups}, 200), &page)
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	var logo struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages/"+page.ID+"/assets", map[string]string{"name": "logo.png", "data": base64.StdEncoding.EncodeToString(png)}, 200), &logo)
	base := "/api/uptime/pages/" + page.ID + "/design"

	// Who may: viewers not, a write permission on the page raises them.
	viewer := f.user("design-viewer", "viewer")
	editor := f.user("design-editor", "viewer")
	f.call(viewer, "GET", base, nil, 403)
	f.call(viewer, "PUT", base+"/draft", map[string]any{"template": "<p>x</p>"}, 403)
	f.call(viewer, "POST", base+"/preview", map[string]any{"template": "<p>x</p>"}, 403)
	f.call(viewer, "GET", base+"/versions", nil, 403)
	ids := map[string]string{}
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	for _, u := range users {
		ids[u.Username] = u.ID
	}
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + ids["design-editor"], "kind": "status-page", "target": page.ID, "level": "read"}, 200)
	f.call(editor, "GET", base, nil, 403)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + ids["design-editor"], "kind": "status-page", "target": page.ID, "level": "write"}, 200)
	f.call(editor, "GET", base, nil, 200)

	// Nothing designed yet: starters and the reference.
	var design struct {
		Published *statusDesign
		Draft     *statusDesign
		Starters  []struct{ ID, Name, Description, Template, CSS string }
		Reference struct {
			Slots []struct {
				Name       string
				Attributes []struct{ Name, Values, Description string }
				Example    string
			}
			Classes   []struct{ Selector, Description string }
			Variables []struct{ Name, Description string }
		}
	}
	f.decode(f.call(f.admin, "GET", base, nil, 200), &design)
	if design.Published != nil || design.Draft != nil || len(design.Starters) != 5 || design.Starters[0].ID != "graphite" || len(design.Reference.Slots) != 15 ||
		len(design.Reference.Classes) < 50 || len(design.Reference.Variables) < 15 || design.Reference.Slots[0].Attributes == nil {
		t.Fatalf("empty design %+v", design)
	}

	// A draft: sanitized, with findings in plain words.
	hostile := "<header><wmi-logo></wmi-logo><h1><wmi-text field=\"title\"></wmi-text></h1></header>\n<script>alert(1)</script>\n" +
		"<p onclick=\"x()\">API is <wmi-status monitor=\"API\"></wmi-status> <a href=\"javascript:alert(1)\">x</a></p>\n" +
		"<img src=\"assets/" + logo.ID + "\" alt=\"\">\n<wmi-nope></wmi-nope>\n<wmi-groups bars=\"20\"></wmi-groups>"
	var draft struct {
		Draft    statusDesign
		Findings []designFinding
	}
	f.decode(f.call(editor, "PUT", base+"/draft", map[string]any{"template": hostile, "css": "@import url(https://evil.example/x.css);\n.hero{color:red}", "theme": "light"}, 200), &draft)
	kinds := map[string]int{}
	for _, fd := range draft.Findings {
		kinds[fd.Kind]++
		if fd.Message == "" {
			t.Errorf("finding without words %+v", fd)
		}
	}
	if kinds["removed-element"] != 1 || kinds["removed-attribute"] != 1 || kinds["removed-url"] != 1 || kinds["slot"] != 1 || kinds["css"] == 0 {
		t.Errorf("findings %+v", draft.Findings)
	}
	for _, fd := range draft.Findings {
		if fd.Kind == "removed-element" && (fd.Line != 2 || !strings.Contains(fd.Message, "Removed <script> (line 2): status pages run no script")) {
			t.Errorf("script finding %+v", fd)
		}
		if fd.Kind == "slot" && fd.Line != 5 {
			t.Errorf("slot finding %+v", fd)
		}
	}
	if strings.Contains(draft.Draft.Template, "script") || strings.Contains(draft.Draft.Template, "onclick") || !strings.Contains(draft.Draft.Template, `<wmi-status monitor="API">`) ||
		!strings.Contains(draft.Draft.Template, `src="assets/`+logo.ID+`"`) || draft.Draft.Theme != "light" || draft.Draft.Author != "design-editor" || draft.Draft.Version != nil ||
		!strings.Contains(draft.Draft.CSS, "@import") {
		t.Errorf("draft %+v", draft.Draft)
	}
	f.call(f.admin, "PUT", base+"/draft", map[string]any{"template": strings.Repeat("x", 129<<10)}, 400)
	f.call(f.admin, "PUT", base+"/draft", map[string]any{"template": "<p>x</p>", "theme": "nope"}, 400)
	var problem struct {
		Error    string
		Findings []designFinding
	}
	f.decode(f.call(f.admin, "PUT", base+"/draft", map[string]any{"template": strings.Repeat("x", 129<<10)}, 400), &problem)
	if len(problem.Findings) != 1 || problem.Findings[0].Kind != "limit" || problem.Error == "" {
		t.Errorf("limit %+v", problem)
	}

	// A preview renders the whole page with live data and saves nothing.
	var preview struct {
		HTML     string
		Findings []designFinding
	}
	f.decode(f.call(editor, "POST", base+"/preview", map[string]any{"template": hostile + "<p>preview-only</p>", "css": ".hero{color:#f331c5}", "theme": "dark"}, 200), &preview)
	if !strings.Contains(preview.HTML, `data-theme="dark"`) {
		t.Error("the preview is not drawn in the design's theme")
	}
	for _, want := range []string{"<!doctype html>", "<h1>Design status</h1>", `data-monitor="` + api.ID + `"`, "Operational",
		// The page's files are inlined (it is not published yet, and the
		// frame is an opaque origin), and its policy travels in a <meta>.
		`src="data:image/png;base64,` + base64.StdEncoding.EncodeToString(png) + `"`, `<meta http-equiv="Content-Security-Policy" content="default-src &#39;none&#39;; style-src &#39;sha256-`,
		"preview-only", ".hero{color:#f331c5}", `<section class="st-group"`} {
		if !strings.Contains(preview.HTML, want) {
			t.Errorf("the preview lacks %q", want)
		}
	}
	if strings.Contains(preview.HTML, "/status/design/assets/") || strings.Contains(preview.HTML, "frame-ancestors") || strings.Contains(preview.HTML, "sandbox allow") {
		t.Error("the preview links the page's files or carries header-only directives")
	}
	if strings.Contains(preview.HTML, "<script") || strings.Contains(preview.HTML, "alert(1)") || strings.Contains(preview.HTML, "onclick") || len(preview.Findings) != 4 {
		t.Errorf("preview findings %+v", preview.Findings)
	}
	f.decode(f.call(f.admin, "GET", base, nil, 200), &design)
	if design.Draft == nil || strings.Contains(design.Draft.Template, "preview-only") || design.Published != nil {
		t.Fatalf("the preview saved something: %+v", design.Draft)
	}
	anon := &http.Client{}
	public := func() string {
		t.Helper()
		res, err := anon.Get(f.srv.URL + "/status/design")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 {
			t.Fatalf("public page %d", res.StatusCode)
		}
		body := string(b)
		csp := res.Header.Get("Content-Security-Policy")
		for _, s := range regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindAllStringSubmatch(body, -1) {
			sum := sha256.Sum256([]byte(s[1]))
			if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
				t.Errorf("the policy lacks a style's hash")
			}
		}
		return body
	}
	if body := public(); strings.Contains(body, "preview-only") || !strings.Contains(body, `<div class="st-shell">`) {
		t.Fatal("the public page changed before publishing")
	}

	// Publishing: only the draft the editor saw, and only clean CSS.
	f.call(editor, "POST", base+"/publish", map[string]any{"expectedDraftUpdatedAt": draft.Draft.UpdatedAt.Add(-time.Second)}, 409)
	f.decode(f.call(editor, "POST", base+"/publish", map[string]any{"expectedDraftUpdatedAt": draft.Draft.UpdatedAt}, 400), &problem)
	if len(problem.Findings) == 0 || problem.Findings[0].Kind != "css" {
		t.Errorf("CSS refusal %+v", problem)
	}
	f.decode(f.call(editor, "PUT", base+"/draft", map[string]any{"template": hostile, "css": ".hero{color:#f331c5}", "theme": "light"}, 200), &draft)
	var published struct{ Published statusDesign }
	f.decode(f.call(editor, "POST", base+"/publish", map[string]any{"expectedDraftUpdatedAt": draft.Draft.UpdatedAt}, 200), &published)
	if published.Published.Version == nil || *published.Published.Version != 1 || published.Published.Author != "design-editor" {
		t.Fatalf("published %+v", published.Published)
	}
	body := public()
	// Publishing sets the page's colour theme to the design's.
	for _, want := range []string{`data-theme="light"`, "<header><h1>Design status</h1></header>", "<h1>Design status</h1>", `<span class="st-state" data-state="up" data-monitor="` + api.ID + `">`,
		`<img src="/status/design/assets/` + logo.ID + `" alt=""/>`, ".hero{color:#f331c5}", `class="st-group"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the public page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(body, "alert(1)") || strings.Contains(body, `class="st-shell"`) {
		t.Error("the public page holds script or the built-in layout")
	}
	f.decode(f.call(f.admin, "GET", base, nil, 200), &design)
	if design.Draft != nil || design.Published == nil || *design.Published.Version != 1 || design.Published.Theme != "light" || design.Published.CSS != ".hero{color:#f331c5}" {
		t.Fatalf("after publishing %+v %+v", design.Published, design.Draft)
	}
	f.call(editor, "POST", base+"/publish", map[string]any{"expectedDraftUpdatedAt": draft.Draft.UpdatedAt}, 409)
	// The page's own CSS is the published CSS.
	var p struct {
		CSS     string
		Version int
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/pages/"+page.ID, nil, 200), &p)
	if p.CSS != ".hero{color:#f331c5}" {
		t.Errorf("page CSS %q", p.CSS)
	}

	// A hostile template cannot reach the public page with anything active.
	hostile2 := `<p>version two</p><base href="https://evil.example/"><meta http-equiv="refresh" content="0;url=javascript:alert(1)"><form action="https://evil.example"><input name=q></form>` +
		`<iframe src="javascript:alert(1)"></iframe><svg><script>alert(1)</script><a xlink:href="javascript:alert(1)"><text>x</text></a></svg>` +
		`<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>` + `<a href="java&#x09;script:alert(1)">y</a>`
	f.decode(f.call(f.admin, "PUT", base+"/draft", map[string]any{"template": hostile2}, 200), &draft)
	f.decode(f.call(f.admin, "POST", base+"/publish", map[string]any{"expectedDraftUpdatedAt": draft.Draft.UpdatedAt}, 200), &published)
	body = public()
	page2 := body[strings.Index(body, "<body"):]
	for _, bad := range []string{"<script", "onerror", "<base", "<meta", "<form", "<input", "<iframe", "javascript", "<math", "<style"} {
		if strings.Contains(strings.ToLower(page2), bad) {
			t.Errorf("the public page's body holds %q", bad)
		}
	}
	if !strings.Contains(page2, "version two") || strings.Count(body, "<base") != 0 || strings.Count(body, `http-equiv`) != 0 {
		t.Error("the second version is not live, or carries a <base> or <meta http-equiv>")
	}

	// Versions, newest first; restoring loads the draft but changes nothing live.
	var versions []struct {
		Version   int
		Author    string
		CreatedAt time.Time
		Theme     string
	}
	f.decode(f.call(f.admin, "GET", base+"/versions", nil, 200), &versions)
	if len(versions) != 2 || versions[0].Version != 2 || versions[1].Version != 1 || versions[1].Author != "design-editor" || versions[1].Theme != "light" {
		t.Fatalf("versions %+v", versions)
	}
	f.decode(f.call(f.admin, "POST", base+"/versions/1/restore", nil, 200), &draft)
	if !strings.Contains(draft.Draft.Template, `<wmi-status monitor="API">`) || draft.Draft.CSS != ".hero{color:#f331c5}" || draft.Draft.Theme != "light" {
		t.Errorf("restored draft %+v", draft.Draft)
	}
	f.call(f.admin, "POST", base+"/versions/9/restore", nil, 404)
	if body := public(); !strings.Contains(body, "version two") {
		t.Error("restoring changed the live page")
	}

	// Discarding.
	f.call(f.admin, "DELETE", base+"/draft", nil, 200)
	f.decode(f.call(f.admin, "GET", base, nil, 200), &design)
	if design.Draft != nil || *design.Published.Version != 2 {
		t.Fatalf("after discarding %+v", design.Draft)
	}

	// Publishing an empty template brings the built-in layout back.
	f.decode(f.call(f.admin, "PUT", base+"/draft", map[string]any{"template": "", "css": ""}, 200), &draft)
	f.call(f.admin, "POST", base+"/publish", map[string]any{"expectedDraftUpdatedAt": draft.Draft.UpdatedAt}, 200)
	if body := public(); !strings.Contains(body, `<div class="st-shell">`) {
		t.Error("an empty template does not use the built-in layout")
	}

	// Every change is audited.
	var audited int
	if err := f.app.Uptime.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE resource=$1 AND action LIKE 'uptime.page.design.%'`, "status-page:"+page.ID).Scan(&audited); err != nil || audited < 9 {
		t.Errorf("%d design audit entries (%v)", audited, err)
	}

	// Previews are limited per user.
	limited := false
	for i := 0; i < 25 && !limited; i++ {
		req, _ := http.NewRequest("POST", f.srv.URL+base+"/preview", strings.NewReader(`{"template":"<p>x</p>"}`))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := editor.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		limited = res.StatusCode == 429
	}
	if !limited {
		t.Error("previews are not limited")
	}
	f.call(f.admin, "GET", "/api/uptime/pages/00000000-0000-4000-8000-000000000000/design", nil, 404)
}
