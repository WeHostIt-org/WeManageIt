package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestStatusPages covers public status pages: the HTML and its security
// headers, unpublished pages, files, feeds, Uptime Kuma's JSON and badges,
// and that none of it opens the signed-in API.
func TestStatusPages(t *testing.T) {
	f := newInfraFixture(t, "statuspages", nil)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer target.Close()

	var api, hostile, hidden uptimeMonitor
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "API", "type": "http", "spec": map[string]any{"url": target.URL + "/health"}}, 200), &api)
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "<script>alert(1)</script>", "type": "manual"}, 200), &hostile)
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Hidden", "type": "manual"}, 200), &hidden)
	if err := f.app.Uptime.CheckOnce(f.ctx, api.ID); err != nil {
		t.Fatal(err)
	}
	f.call(f.admin, "POST", "/api/uptime/monitors/"+hostile.ID+"/status", map[string]string{"status": "down", "message": "Broken"}, 200)
	f.call(f.admin, "POST", "/api/uptime/monitors/"+hidden.ID+"/status", map[string]string{"status": "up"}, 200)

	type page struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	groups := []map[string]any{{"name": "Core", "monitors": []map[string]any{{"monitorId": api.ID, "showUrl": true}, {"monitorId": hostile.ID}}}}
	var acme, draft page
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages", map[string]any{"title": "Acme status", "slug": "acme", "published": true,
		"description": "All **our** services", "options": map[string]any{"noindex": true, "showPoweredBy": true}, "groups": groups}, 200), &acme)
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages", map[string]any{"title": "Draft", "slug": "draft", "groups": []map[string]any{
		{"name": "Hidden", "monitors": []map[string]any{{"monitorId": hidden.ID}}}}}, 200), &draft)

	// Files: an image for the logo and the CSS, and a clean SVG.
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	var logo, svg, draftFile struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages/"+acme.ID+"/assets", map[string]string{"name": "logo.png", "data": base64.StdEncoding.EncodeToString(png)}, 200), &logo)
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages/"+acme.ID+"/assets", map[string]string{"name": "mark.svg",
		"data": base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`))}, 200), &svg)
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages/"+draft.ID+"/assets", map[string]string{"name": "x.png", "data": base64.StdEncoding.EncodeToString(png)}, 200), &draftFile)
	f.call(f.admin, "PUT", "/api/uptime/pages/"+acme.ID, map[string]any{"title": "Acme status", "slug": "acme", "published": true, "version": acme.Version,
		"css": "@import url(https://evil.example/x.css);", "groups": groups}, 400)
	f.decode(f.call(f.admin, "PUT", "/api/uptime/pages/"+acme.ID, map[string]any{"title": "Acme status", "slug": "acme", "published": true, "version": acme.Version,
		"description": "All **our** services", "logo": logo.ID, "css": ".st-title{color:#f331c5}.st-header{background:url(assets/" + logo.ID + ")}",
		"options": map[string]any{"noindex": true, "showPoweredBy": true}, "groups": groups}, 200), &acme)

	// An incident and an upcoming maintenance window.
	f.call(f.admin, "POST", "/api/uptime/incidents", map[string]any{"title": "Slow <API>", "style": "danger", "pageIds": []string{acme.ID},
		"monitorIds": []string{api.ID}, "body": "We are looking. [status](javascript:alert(1)) **soon**"}, 200)
	starts := time.Now().Add(24 * time.Hour).UTC()
	f.call(f.admin, "POST", "/api/uptime/maintenance", map[string]any{"title": "Database upgrade", "strategy": "single", "active": true,
		"starts": starts, "ends": starts.Add(time.Hour), "monitorIds": []string{api.ID}}, 200)

	anon := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string, want int) (*http.Response, string) {
		t.Helper()
		res, err := anon.Get(f.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("GET %s: %d %s", path, res.StatusCode, b)
		}
		if c := res.Header.Values("Set-Cookie"); len(c) > 0 {
			t.Fatalf("GET %s sets cookies %v", path, c)
		}
		return res, string(b)
	}

	// The page.
	res, body := get("/status/acme", 200)
	for _, want := range []string{"Acme status", "&lt;script&gt;alert(1)&lt;/script&gt;", "<strong>our</strong>", "Partial outage", "Slow &lt;API&gt;",
		"<strong>soon</strong>", "Database upgrade", "Scheduled", `href="` + target.URL + `/health"`, "/status/acme/assets/" + logo.ID, "Powered by WeManageIt",
		`url("/status/acme/assets/` + logo.ID + `")`, `<meta name="robots" content="noindex">`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script") || strings.Contains(body, `href="javascript`) {
		t.Fatal("the page carries script")
	}
	h := res.Header
	csp := h.Get("Content-Security-Policy")
	for _, part := range []string{"default-src 'none'", "img-src 'self' data:;", "font-src 'self' data:", "script-src 'none'", "connect-src 'none'",
		"base-uri 'none'", "form-action 'none'", "frame-ancestors 'none'", "sandbox allow-popups allow-popups-to-escape-sandbox"} {
		if !strings.Contains(csp, part) {
			t.Errorf("the policy lacks %q: %s", part, csp)
		}
	}
	if strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "allow-scripts") || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("the policy is too open: %s", csp)
	}
	styles := regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindAllStringSubmatch(body, -1)
	if len(styles) != 2 {
		t.Fatalf("%d style elements", len(styles))
	}
	for _, s := range styles {
		sum := sha256.Sum256([]byte(s[1]))
		if !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") {
			t.Errorf("the policy lacks a style's hash")
		}
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("Cache-Control") != "public, max-age=10" ||
		h.Get("X-Robots-Tag") != "noindex" || !strings.HasPrefix(h.Get("Content-Type"), "text/html") || h.Get("X-Frame-Options") != "DENY" {
		t.Errorf("headers %v", h)
	}

	// A change shows at once: the page's cached rendering is dropped.
	f.decode(f.call(f.admin, "PUT", "/api/uptime/pages/"+acme.ID, map[string]any{"title": "Acme services", "slug": "acme", "published": true, "version": acme.Version,
		"logo": logo.ID, "options": map[string]any{"embed": true, "refreshSeconds": 30}, "groups": groups}, 200), &acme)
	res, body = get("/status/acme", 200)
	if !strings.Contains(body, "Acme services") || !strings.Contains(body, `<meta http-equiv="refresh" content="30">`) {
		t.Fatal("the page was not rendered again after a change")
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors *") || res.Header.Get("X-Frame-Options") != "" || res.Header.Get("X-Robots-Tag") != "" {
		t.Errorf("embeddable page headers %v", res.Header)
	}

	// Unpublished and unknown pages are not found.
	res, body = get("/status/draft", 404)
	if !strings.Contains(body, "There is no status page here") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("404 page %v", res.Header)
	}
	get("/status/nope", 404)
	get("/status/Bad_Slug", 404)

	// Files: the page's own, with their type; never another page's or an unpublished page's.
	res, _ = get("/status/acme/assets/"+logo.ID, 200)
	if res.Header.Get("Content-Type") != "image/png" || res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("file headers %v", res.Header)
	}
	res, _ = get("/status/acme/assets/"+svg.ID, 200)
	if res.Header.Get("Content-Type") != "image/svg+xml" || res.Header.Get("Content-Security-Policy") != "default-src 'none'; style-src 'unsafe-inline'; sandbox" {
		t.Errorf("SVG headers %v", res.Header)
	}
	get("/status/acme/assets/"+draftFile.ID, 404)
	get("/status/draft/assets/"+draftFile.ID, 404)
	get("/status/acme/assets/not-an-id", 404)

	// Feeds.
	res, body = get("/status/acme/feed.rss", 200)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/rss+xml") || !strings.Contains(body, "<rss version=\"2.0\"") ||
		!strings.Contains(body, "Slow &lt;API&gt; (Investigating)") || !strings.Contains(body, "&lt;strong&gt;soon&lt;/strong&gt;") || !strings.Contains(body, "/status/acme</link>") {
		t.Errorf("RSS %s", body)
	}
	res, body = get("/status/acme/feed.atom", 200)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/atom+xml") || !strings.Contains(body, `<feed xmlns="http://www.w3.org/2005/Atom">`) || !strings.Contains(body, "<entry>") {
		t.Errorf("Atom %s", body)
	}
	get("/status/draft/feed.rss", 404)

	// Uptime Kuma's JSON.
	_, body = get("/api/status-page/acme", 200)
	var kuma struct {
		Config struct {
			Slug, Title string
		} `json:"config"`
		Incident *struct {
			Title, Style, Content string
		} `json:"incident"`
		PublicGroupList []struct {
			Name        string `json:"name"`
			MonitorList []struct {
				ID, Name, URL string
				SendURL       bool `json:"sendUrl"`
			} `json:"monitorList"`
		} `json:"publicGroupList"`
		MaintenanceList []struct{ Title, Status string } `json:"maintenanceList"`
	}
	f.decode([]byte(body), &kuma)
	if kuma.Config.Slug != "acme" || kuma.Config.Title != "Acme services" || kuma.Incident == nil || kuma.Incident.Style != "danger" || len(kuma.PublicGroupList) != 1 ||
		len(kuma.PublicGroupList[0].MonitorList) != 2 || kuma.PublicGroupList[0].MonitorList[0].ID != api.ID || !kuma.PublicGroupList[0].MonitorList[0].SendURL ||
		len(kuma.MaintenanceList) != 1 || kuma.MaintenanceList[0].Status != "scheduled" {
		t.Errorf("status page JSON %s", body)
	}
	_, body = get("/api/status-page/heartbeat/acme", 200)
	var beats struct {
		HeartbeatList map[string][]struct {
			Status int    `json:"status"`
			Time   string `json:"time"`
			Msg    string `json:"msg"`
			Ping   *int   `json:"ping"`
		} `json:"heartbeatList"`
		UptimeList map[string]float64 `json:"uptimeList"`
	}
	f.decode([]byte(body), &beats)
	if len(beats.HeartbeatList[api.ID]) != 1 || beats.HeartbeatList[api.ID][0].Status != 1 || beats.HeartbeatList[api.ID][0].Ping == nil ||
		len(beats.HeartbeatList[hostile.ID]) == 0 || beats.HeartbeatList[hostile.ID][len(beats.HeartbeatList[hostile.ID])-1].Status != 0 {
		t.Errorf("heartbeats %s", body)
	}
	if _, ok := beats.UptimeList[api.ID+"_24"]; !ok {
		t.Errorf("uptime list %s", body)
	}
	if _, ok := beats.HeartbeatList[hidden.ID]; ok {
		t.Error("a monitor of an unpublished page is listed")
	}
	_, body = get("/api/status-page/draft", 404)
	var miss map[string]any
	_ = json.Unmarshal([]byte(body), &miss)
	if miss["ok"] != false {
		t.Errorf("unpublished JSON %s", body)
	}
	get("/api/status-page/heartbeat/draft", 404)

	// Badges, only for monitors on a published page.
	res, body = get("/api/badge/"+api.ID+"/status", 200)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "image/svg+xml") || !strings.Contains(body, ">Up</text>") || !strings.Contains(body, "#66c20a") ||
		res.Header.Get("Cross-Origin-Resource-Policy") != "cross-origin" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("status badge %v %s", res.Header, body)
	}
	_, body = get("/api/badge/"+hostile.ID+"/status?style=for-the-badge&downLabel=Broken&label=<b>", 200)
	if !strings.Contains(body, ">BROKEN</text>") || !strings.Contains(body, "&lt;B&gt;") || strings.Contains(body, "<b>") {
		t.Errorf("down badge %s", body)
	}
	_, body = get("/api/badge/"+api.ID+"/uptime/720?labelPrefix=API+", 200)
	if !strings.Contains(body, "API Uptime (720h)") || !strings.Contains(body, "100.0%") {
		t.Errorf("uptime badge %s", body)
	}
	_, body = get("/api/badge/"+api.ID+"/ping", 200)
	if !strings.Contains(body, "Avg. Ping (24h)") || !strings.Contains(body, "ms</text>") {
		t.Errorf("ping badge %s", body)
	}
	_, body = get("/api/badge/"+api.ID+"/response?style=social", 200)
	if !strings.Contains(body, "Response") {
		t.Errorf("response badge %s", body)
	}
	_, body = get("/api/badge/"+api.ID+"/cert-exp", 200)
	if !strings.Contains(body, "No/Bad Cert") {
		t.Errorf("certificate badge %s", body)
	}
	for _, id := range []string{hidden.ID, "not-a-monitor"} {
		_, body = get("/api/badge/"+id+"/status", 200)
		if !strings.Contains(body, ">N/A</text>") || strings.Contains(body, "Up<") {
			t.Errorf("badge of a monitor on no published page %s", body)
		}
	}
	get("/api/badge/"+api.ID+"/nonsense", 404)
	get("/api/badge/"+api.ID+"/uptime/0", 400)

	// The signed-in API stays closed.
	for _, path := range []string{"/api/uptime/pages", "/api/uptime/pages/" + acme.ID, "/api/uptime/monitors", "/api/uptime/monitors/" + api.ID,
		"/api/uptime/incidents", "/api/uptime/overview", "/api/uptime/settings", "/api/status-page", "/api/badge/" + api.ID} {
		res, err := anon.Get(f.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 401 && res.StatusCode != 404 {
			t.Errorf("GET %s without signing in: %d", path, res.StatusCode)
		}
	}
	req, _ := http.NewRequest("DELETE", f.srv.URL+"/api/uptime/pages/"+acme.ID, nil)
	req.Header.Set("X-WMI-Request", "1")
	if res, err := anon.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatalf("DELETE without signing in: %v %v", res.StatusCode, err)
	}
	get("/status/acme", 200)
}
