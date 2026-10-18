package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
)

// TestWebViews covers boards of embedded pages: privacy and versions,
// discovery of containers' web interfaces with server permissions, the
// embed policy, the page check and the app's frame policy.
func TestWebViews(t *testing.T) {
	engine := newFakeEngine()
	engine.Extra = func(w http.ResponseWriter, r *http.Request, path string, body []byte) bool {
		if path != "/containers/json" {
			return false
		}
		io.WriteString(w, `[
 {"Id":"`+strings.Repeat("a", 64)+`","Names":["/grafana"],"Image":"grafana/grafana","State":"running","Status":"Up 2 hours (healthy)",
  "Labels":{"com.docker.compose.project":"monitoring","com.docker.compose.service":"grafana","traefik.http.routers.g.rule":"Host(`+"`grafana.example.com`"+`)","traefik.http.routers.g.tls":"true"},
  "Ports":[{"IP":"0.0.0.0","PrivatePort":3000,"PublicPort":3000,"Type":"tcp"}]},
 {"Id":"`+strings.Repeat("b", 64)+`","Names":["/db"],"Image":"postgres:18","State":"running","Status":"Up 2 hours",
  "Ports":[{"IP":"0.0.0.0","PrivatePort":5432,"PublicPort":5432,"Type":"tcp"}]},
 {"Id":"`+strings.Repeat("c", 64)+`","Names":["/tunnel"],"Image":"nginx","State":"exited","Status":"Exited (0) 1 minute ago","Labels":{}}
]`)
		return true
	}
	f := newInfraFixture(t, "webviews", engine)
	f.app.WebViews.Ingress = func(ctx context.Context) (map[string]string, error) {
		return map[string]string{f.env + "/tunnel": "Tunnel (tunnel.example.com) open to anyone"}, nil
	}
	newUser := func(name, role string) (*http.Client, string) {
		var u struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-long-password", "role": role}, 201), &u)
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar}
		f.call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-long-password"}, 200)
		return c, u.ID
	}
	viewer, viewerID := newUser("wv-viewer", "viewer")
	other, _ := newUser("wv-other", "viewer")

	// The app may frame other sites; nothing may frame the app.
	res, err := http.Get(f.srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-src 'self' https: http:") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP %q", csp)
	}

	// Discovery: published web ports at Core's host for this endpoint,
	// proxy labels and Pangolin routes; databases are left out.
	type link struct {
		URL, Source, Blocked string
		Allowed              bool
	}
	type discovery struct {
		Address, AddressSource string
		States                 map[string]struct{ State, Health string }
		Apps                   []struct {
			Container, Name, Health, State string
			URLs                           []link
			Unaddressed                    []int
		}
	}
	var d discovery
	f.decode(f.call(viewer, "GET", "/api/environments/"+f.env+"/web-apps", nil, 200), &d)
	if d.AddressSource != "core" || d.Address != "127.0.0.1" || len(d.Apps) != 2 {
		t.Fatalf("discovery %+v", d)
	}
	// Every container's state is reported, apps or not.
	if len(d.States) != 3 || d.States["db"].State != "running" || d.States["grafana"].Health != "healthy" || d.States["tunnel"].State != "exited" {
		t.Fatalf("states %+v", d.States)
	}
	g := d.Apps[0]
	if g.Container != "grafana" || g.Health != "healthy" || len(g.URLs) != 2 || g.URLs[0].URL != "https://grafana.example.com/" || g.URLs[1].URL != "http://127.0.0.1:3000/" || !g.URLs[1].Allowed {
		t.Fatalf("grafana %+v", g)
	}
	if tu := d.Apps[1]; tu.Container != "tunnel" || tu.State != "exited" || tu.URLs[0].Source != "pangolin" || tu.URLs[0].URL != "https://tunnel.example.com" {
		t.Fatalf("tunnel %+v", tu)
	}

	// Administrators (and server writers) set the address browsers use.
	f.call(viewer, "PUT", "/api/environments/"+f.env+"/web-address", map[string]string{"address": "nas.lan"}, 403)
	f.call(f.admin, "PUT", "/api/environments/"+f.env+"/web-address", map[string]string{"address": "http://nas.lan:80"}, 400)
	f.call(f.admin, "PUT", "/api/environments/"+f.env+"/web-address", map[string]string{"address": "NAS.lan"}, 200)
	d = discovery{}
	f.decode(f.call(viewer, "GET", "/api/environments/"+f.env+"/web-apps", nil, 200), &d)
	if d.AddressSource != "saved" || d.Apps[0].URLs[1].URL != "http://nas.lan:3000/" {
		t.Fatalf("saved address %+v", d)
	}

	// Boards are private and versioned.
	board := map[string]any{"name": "Ops", "layout": "grid", "items": []map[string]any{
		{"id": "g1", "url": "http://nas.lan:3000/", "title": "Grafana", "source": map[string]string{"environmentId": f.env, "container": "grafana", "via": "port"}, "w": 8, "h": 10},
		{"id": "doc", "url": "https://docs.example.org/"},
	}}
	f.call(viewer, "POST", "/api/web-views/boards", map[string]any{"name": "Bad", "items": []map[string]any{{"id": "x", "url": "javascript:alert(1)"}}}, 400)
	var created struct {
		ID      string
		Version int
	}
	f.decode(f.call(viewer, "POST", "/api/web-views/boards", board, 200), &created)
	second := map[string]any{"name": "Second"}
	var two struct{ ID string }
	f.decode(f.call(viewer, "POST", "/api/web-views/boards", second, 200), &two)
	type boardView struct {
		ID, Name, Layout string
		Version          int
		Items            []struct {
			ID, URL, Title, Sandbox, Blocked string
			W, H, Zoom                       int
		}
	}
	var list []boardView
	f.decode(f.call(viewer, "GET", "/api/web-views/boards", nil, 200), &list)
	if len(list) != 2 || list[0].Name != "Ops" || len(list[0].Items) != 2 || list[0].Items[0].W != 8 || list[0].Items[1].W != 6 || list[0].Items[1].Title != "docs.example.org" || list[0].Items[1].Zoom != 100 {
		t.Fatalf("boards %+v", list)
	}
	f.call(other, "GET", "/api/web-views/boards/"+created.ID, nil, 404)
	f.call(f.admin, "GET", "/api/web-views/boards/"+created.ID, nil, 404)
	f.call(other, "PUT", "/api/web-views/boards/"+created.ID, map[string]any{"name": "Mine", "version": 1}, 404)
	f.call(other, "DELETE", "/api/web-views/boards/"+created.ID, nil, 404)
	var others []boardView
	f.decode(f.call(other, "GET", "/api/web-views/boards", nil, 200), &others)
	if len(others) != 0 {
		t.Fatalf("another person's boards %+v", others)
	}
	board["name"], board["layout"], board["version"] = "Ops room", "tabs", 1
	f.call(viewer, "PUT", "/api/web-views/boards/"+created.ID, board, 200)
	f.call(viewer, "PUT", "/api/web-views/boards/"+created.ID, board, 409)
	f.call(viewer, "PUT", "/api/web-views/board-order", map[string]any{"ids": []string{two.ID, created.ID}}, 200)
	f.call(other, "PUT", "/api/web-views/board-order", map[string]any{"ids": []string{created.ID}}, 404)
	list = nil
	f.decode(f.call(viewer, "GET", "/api/web-views/boards", nil, 200), &list)
	if list[0].ID != two.ID || list[1].Name != "Ops room" || list[1].Layout != "tabs" || list[1].Version != 2 {
		t.Fatalf("order %+v", list)
	}

	// The embed policy: viewers keep to allowed hosts and the servers'
	// addresses; pages already on a board stay, shown as blocked.
	var s map[string]any
	f.decode(f.call(viewer, "GET", "/api/web-views/settings", nil, 200), &s)
	// Lists are arrays, never null, so the web app can read them as such.
	if hosts, ok := s["allowedHosts"].([]any); !ok || len(hosts) != 0 {
		t.Fatalf("allowedHosts %v", s["allowedHosts"])
	}
	if s["anyUrlRole"] != "viewer" || s["allowHttp"] != true || s["probe"] != true {
		t.Fatalf("default policy %v", s)
	}
	s["anyUrlRole"], s["allowedHosts"] = "admin", []string{"*.Example.com", "bad host"}
	f.call(viewer, "PUT", "/api/web-views/settings", s, 403)
	f.call(f.admin, "PUT", "/api/web-views/settings", s, 400)
	s["allowedHosts"] = []string{"*.Example.com"}
	f.call(f.admin, "PUT", "/api/web-views/settings", s, 200)
	f.call(f.admin, "PUT", "/api/web-views/settings", s, 409)
	var view boardView
	f.decode(f.call(viewer, "GET", "/api/web-views/boards/"+created.ID, nil, 200), &view)
	if view.Items[0].Blocked != "" || !strings.Contains(view.Items[1].Blocked, "administrators") {
		t.Fatalf("blocked %+v", view.Items)
	}
	board["version"] = 2
	board["items"] = append(board["items"].([]map[string]any), map[string]any{"id": "new", "url": "https://elsewhere.org/"})
	f.call(viewer, "PUT", "/api/web-views/boards/"+created.ID, board, 400)
	board["items"] = append(board["items"].([]map[string]any)[:2], map[string]any{"id": "new", "url": "https://status.example.com/"})
	f.call(viewer, "PUT", "/api/web-views/boards/"+created.ID, board, 200)
	d = discovery{}
	f.decode(f.call(viewer, "GET", "/api/environments/"+f.env+"/web-apps", nil, 200), &d)
	if !d.Apps[0].URLs[0].Allowed || !d.Apps[0].URLs[1].Allowed {
		t.Fatalf("allowed links %+v", d.Apps[0].URLs)
	}
	f.call(viewer, "POST", "/api/web-views/probe", map[string]string{"url": "https://elsewhere.org/"}, 403)

	// The page check: framing, title and icon as Core sees them. Core
	// refuses loopback addresses unless the guard is replaced.
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/favicon.png":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("\x89PNG\r\n\x1a\n0000"))
		case "/open":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<title>Open</title>")
		default:
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<html><head><title>Status &amp; uptime</title><link rel="icon" href="/favicon.png"></head><body>`)
		}
	}))
	defer page.Close()
	type probe struct {
		Reachable                    bool
		Status                       int
		Title, Icon, Framing, Reason string
		Error                        string
	}
	var p probe
	f.decode(f.call(f.admin, "POST", "/api/web-views/probe", map[string]string{"url": page.URL + "/"}, 200), &p)
	if p.Reachable || p.Framing != "unknown" || !strings.Contains(p.Error, "loopback") {
		t.Fatalf("loopback probe %+v", p)
	}
	f.app.WebViews.Guard = func(string, string, syscall.RawConn) error { return nil }
	p = probe{}
	f.decode(f.call(f.admin, "POST", "/api/web-views/probe", map[string]string{"url": page.URL + "/", "origin": "https://manage.example.com"}, 200), &p)
	if !p.Reachable || p.Status != 200 || p.Title != "Status & uptime" || p.Framing != "refused" || !strings.Contains(p.Reason, "DENY") || !strings.HasPrefix(p.Icon, "data:image/png;base64,") {
		t.Fatalf("probe %+v", p)
	}
	p = probe{}
	f.decode(f.call(f.admin, "POST", "/api/web-views/probe", map[string]string{"url": page.URL + "/open"}, 200), &p)
	if p.Framing != "allowed" || p.Title != "Open" || p.Icon != "" {
		t.Fatalf("open probe %+v", p)
	}
	s["probe"], s["version"] = false, s["version"].(float64)+1
	f.call(f.admin, "PUT", "/api/web-views/settings", s, 200)
	p = probe{}
	f.decode(f.call(f.admin, "POST", "/api/web-views/probe", map[string]string{"url": page.URL + "/"}, 200), &p)
	if p.Reachable || p.Framing != "unknown" || !strings.Contains(p.Reason, "turns") {
		t.Fatalf("probe off %+v", p)
	}

	// Resource mode: discovery needs read access to the server.
	var access map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &access)
	access["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", access, 200)
	f.call(viewer, "GET", "/api/environments/"+f.env+"/web-apps", nil, 403)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewerID, "kind": "server", "target": f.env, "level": "read"}, 200)
	f.call(viewer, "GET", "/api/environments/"+f.env+"/web-apps", nil, 200)
	f.call(viewer, "PUT", "/api/environments/"+f.env+"/web-address", map[string]string{"address": "nas2.lan"}, 403)
	f.call(viewer, "GET", "/api/web-views/boards", nil, 200)

	f.call(viewer, "DELETE", "/api/web-views/boards/"+two.ID, nil, 200)
	f.call(viewer, "DELETE", "/api/web-views/boards/"+two.ID, nil, 404)
	var b json.RawMessage
	f.decode(f.call(viewer, "GET", "/api/web-views/boards", nil, 200), &b)
	if strings.Count(string(b), `"name"`) != 1 {
		t.Fatalf("after delete %s", b)
	}
}
