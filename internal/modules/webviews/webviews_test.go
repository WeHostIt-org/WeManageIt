package webviews

import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

func row(name, state, status string, labels map[string]any, ports ...map[string]any) map[string]any {
	p := []any{}
	for _, x := range ports {
		p = append(p, x)
	}
	return map[string]any{"Id": strings.Repeat("a", 64), "Names": []any{"/" + name}, "Image": "img/" + name, "State": state, "Status": status, "Labels": labels, "Ports": p}
}

func port(ip string, public, private float64) map[string]any {
	return map[string]any{"IP": ip, "PublicPort": public, "PrivatePort": private, "Type": "tcp"}
}

func TestDiscover(t *testing.T) {
	rows := []map[string]any{
		row("grafana", "running", "Up 3 hours (healthy)", map[string]any{
			"com.docker.compose.project": "monitoring", "com.docker.compose.service": "grafana",
			"traefik.http.routers.grafana.rule":             "Host(`Grafana.example.com`) && PathPrefix(`/dash`)",
			"traefik.http.routers.grafana.tls.certresolver": "le",
			"traefik.http.routers.api.rule":                 "HostRegexp(`{sub:.+}.example.com`)",
		}, port("0.0.0.0", 3000, 3000), port("::", 3000, 3000)),
		row("postgres", "running", "Up 3 hours", nil, port("0.0.0.0", 5432, 5432)),
		row("proxmox-ui", "exited", "Exited (0) 2 days ago", map[string]any{"homepage.name": "Proxmox", "homepage.href": "https://pve.lan:8006"}),
		row("local-only", "running", "Up 1 minute (unhealthy)", nil, port("127.0.0.1", 8080, 80)),
		row("site", "running", "Up 1 minute", map[string]any{"caddy": "http://a.example.com, b.example.com *.wild.example.com", "caddy.reverse_proxy": "{{upstreams 80}}"}, port("10.0.0.9", 8443, 443)),
		row("odd", "running", "Up 1 minute (health: starting)", map[string]any{"traefik.enable": "false", "traefik.http.routers.odd.rule": "Host(`odd.example.com`)"}, port("0.0.0.0", 7001, 7001)),
		row("tunnel", "running", "Up", nil),
	}
	apps := discover(rows, "nas.lan", map[string]string{"tunnel": "tunnel.example.com"})
	byName := map[string]App{}
	for _, a := range apps {
		byName[a.Container] = a
	}
	if _, ok := byName["postgres"]; ok {
		t.Fatal("a database port was offered as a web interface")
	}
	if _, ok := byName["local-only"]; ok {
		t.Fatal("a loopback-only port was offered")
	}
	g := byName["grafana"]
	if g.Name != "grafana" || g.Health != "healthy" || g.Project != "monitoring" || len(g.URLs) != 2 {
		t.Fatalf("grafana %+v", g)
	}
	if g.URLs[0].URL != "https://grafana.example.com/dash/" || g.URLs[0].Source != "traefik" || g.URLs[1].URL != "http://nas.lan:3000/" || g.URLs[1].Detail != "Port 3000" {
		t.Fatalf("grafana links %+v", g.URLs)
	}
	if p := byName["proxmox-ui"]; p.Name != "Proxmox" || p.URLs[0].Source != "homepage" || p.State != "exited" {
		t.Fatalf("proxmox %+v", p)
	}
	s := byName["site"]
	got := []string{}
	for _, l := range s.URLs {
		got = append(got, l.URL)
	}
	if strings.Join(got, " ") != "http://a.example.com/ https://b.example.com/ https://10.0.0.9:8443/" {
		t.Fatalf("site links %v", got)
	}
	if o := byName["odd"]; o.Health != "starting" || len(o.URLs) != 1 || o.URLs[0].Likely || o.URLs[0].Source != "port" {
		t.Fatalf("odd %+v", o)
	}
	if tu := byName["tunnel"]; len(tu.URLs) != 1 || tu.URLs[0].URL != "https://tunnel.example.com" || tu.URLs[0].Source != "pangolin" {
		t.Fatalf("tunnel %+v", tu)
	}
	if apps[len(apps)-1].Container != "proxmox-ui" {
		t.Fatalf("stopped containers come last: %+v", apps)
	}
	// Without an address, published ports wait for one.
	none := discover([]map[string]any{row("app", "running", "Up", nil, port("0.0.0.0", 8080, 80))}, "", nil)
	if len(none) != 1 || len(none[0].URLs) != 0 || len(none[0].Unaddressed) != 1 || none[0].Unaddressed[0] != 8080 {
		t.Fatalf("unaddressed %+v", none)
	}
	// Lists are arrays in JSON, never null: "urls": null blanked the web app.
	b, _ := json.Marshal(none[0])
	if !strings.Contains(string(b), `"urls":[]`) || !strings.Contains(string(b), `"unaddressed":[8080]`) {
		t.Fatalf("JSON %s", b)
	}
	b, _ = json.Marshal(discover([]map[string]any{row("web", "running", "Up", map[string]any{"caddy": "web.example.com"})}, "", nil)[0])
	if !strings.Contains(string(b), `"unaddressed":[]`) {
		t.Fatalf("JSON %s", b)
	}
	v6 := discover([]map[string]any{row("app", "running", "Up", nil, port("0.0.0.0", 80, 80))}, "fd00::5", nil)
	if v6[0].URLs[0].URL != "http://[fd00::5]/" {
		t.Fatalf("ipv6 %+v", v6[0].URLs)
	}
}

func TestEndpointAndIngress(t *testing.T) {
	for endpoint, want := range map[string][2]string{
		"unix:///var/run/docker.sock": {"", "core"},
		"https://docker.lan:2376":     {"docker.lan", "endpoint"},
		"tcp://10.0.0.4:2375":         {"10.0.0.4", "endpoint"},
		"tcp://127.0.0.1:2375":        {"", "core"},
		"agent://4f1c":                {"", ""},
	} {
		if h, s := endpointHost(endpoint); h != want[0] || s != want[1] {
			t.Errorf("%s: %q %q", endpoint, h, s)
		}
	}
	got := ingressHosts("env1", map[string]string{
		"env1/web":    "Web (web.example.com) behind SSO",
		"env1/mc":     "Minecraft (play.example.com:25565), raw TCP with no Pangolin authentication",
		"env1/#host":  "Host (host.example.com) open to anyone",
		"env2/other":  "Other (other.example.com) open to anyone",
		"env1/noaddr": "No address here",
	})
	if len(got) != 1 || got["web"] != "web.example.com" {
		t.Fatalf("ingress %v", got)
	}
}

func TestCheckURL(t *testing.T) {
	for _, bad := range []string{"", "javascript:alert(1)", "data:text/html,x", "ftp://example.com", "https://user:pw@example.com", "https://exa mple.com", "https://example.com:99999", "//example.com", "https://"} {
		if _, err := checkURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"https://grafana.example.com/d/abc?orgId=1#x", "http://10.0.0.5:8080/", "http://[fd00::1]:3000"} {
		if _, err := checkURL(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestFraming(t *testing.T) {
	page, _ := url.Parse("https://app.example.com/")
	origin := "https://manage.example.com"
	cases := []struct {
		headers map[string]string
		verdict string
	}{
		{nil, "allowed"},
		{map[string]string{"X-Frame-Options": "DENY"}, "refused"},
		{map[string]string{"X-Frame-Options": "sameorigin"}, "refused"},
		{map[string]string{"X-Frame-Options": "ALLOW-FROM https://manage.example.com"}, "allowed"},
		{map[string]string{"Content-Security-Policy": "default-src 'self'; frame-ancestors 'none'"}, "refused"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors 'self'"}, "refused"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors https://*.example.com", "X-Frame-Options": "DENY"}, "allowed"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors manage.example.com"}, "allowed"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors https://manage.example.com:8443"}, "refused"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors https:"}, "allowed"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors *"}, "allowed"},
		{map[string]string{"Content-Security-Policy": "frame-ancestors https://other.org"}, "refused"},
	}
	for _, c := range cases {
		h := http.Header{}
		for k, v := range c.headers {
			h.Set(k, v)
		}
		if v, reason := framing(h, page, origin); v != c.verdict || reason == "" {
			t.Errorf("%v: %s (%s)", c.headers, v, reason)
		}
	}
	same, _ := url.Parse("https://manage.example.com/r/docs/")
	h := http.Header{}
	h.Set("X-Frame-Options", "SAMEORIGIN")
	if v, _ := framing(h, same, origin); v != "allowed" {
		t.Errorf("same origin: %s", v)
	}
}

func TestPageParsing(t *testing.T) {
	doc := `<html><head><TITLE>
  Grafana &amp; friends </TITLE>
<link rel="mask-icon" href="/mask.svg"><link rel="apple-touch-icon" href="/apple.png"><link href='/fav.png' rel="shortcut icon"></head>`
	if got := pageTitle(doc); got != "Grafana & friends" {
		t.Fatalf("title %q", got)
	}
	if got := iconHref(doc); got != "/fav.png" {
		t.Fatalf("icon %q", got)
	}
	if !validIcon("") || !validIcon("data:image/png;base64,iVBORw0KGgo=") || validIcon("data:text/html;base64,PGI+") || validIcon("https://x/icon.png") || validIcon("data:image/png;base64,***") {
		t.Fatal("icon validation")
	}
}

func TestGuardAndPolicy(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "169.254.169.254", "fe80::1", "0.0.0.0", "fd00:ec2::254", "224.0.0.1"} {
		if !blockedIP(net.ParseIP(ip)) {
			t.Errorf("%s allowed", ip)
		}
	}
	for _, ip := range []string{"10.0.0.5", "192.168.1.2", "93.184.216.34", "fd12::5"} {
		if blockedIP(net.ParseIP(ip)) {
			t.Errorf("%s blocked", ip)
		}
	}
	p := policy{Settings: Settings{AnyURLRole: "admin", AllowedHosts: []string{"*.example.com", "status.example.org"}, AllowHTTP: false}, user: platform.User{Role: "viewer"}, known: map[string]bool{"nas.lan": true}}
	check := func(raw string) string {
		u, _ := url.Parse(raw)
		return p.allows(u)
	}
	if check("https://grafana.example.com") != "" || check("https://status.example.org") != "" || check("https://nas.lan:8080") != "" {
		t.Fatal("allowed hosts refused")
	}
	if check("https://example.com") == "" || check("https://evil.org") == "" || check("http://grafana.example.com") == "" {
		t.Fatal("policy let through an address it should refuse")
	}
	p.user.Role = "admin"
	if check("https://evil.org") != "" || check("http://evil.org") == "" {
		t.Fatal("administrators may embed any https address, and http stays off")
	}
}

func TestValidateBoard(t *testing.T) {
	p := policy{Settings: Settings{AnyURLRole: "operator", AllowHTTP: true}, user: platform.User{Role: "viewer"}, known: map[string]bool{"core.lan": true}, core: "core.lan"}
	in := boardInput{Name: " Ops ", Items: []Item{{ID: "a", URL: "http://core.lan/r/docs/"}}}
	if err := p.validate(&in, nil); err != nil {
		t.Fatal(err)
	}
	it := in.Items[0]
	if in.Name != "Ops" || in.Layout != "grid" || it.Sandbox != "isolated" || it.W != 6 || it.H != 8 || it.Zoom != 100 || it.Title != "core.lan" {
		t.Fatalf("defaults %+v %+v", in, it)
	}
	// An address the policy refuses is kept when it was already there.
	kept := boardInput{Name: "Ops", Items: []Item{{ID: "b", URL: "https://elsewhere.org/"}}}
	if err := p.validate(&kept, nil); err == nil {
		t.Fatal("new address outside the policy accepted")
	}
	if err := p.validate(&kept, []Item{{ID: "b", URL: "https://elsewhere.org/"}}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []boardInput{
		{Name: ""},
		{Name: "x", Layout: "carousel"},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/"}, {ID: "a", URL: "http://core.lan/"}}},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/", W: 13}}},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/", Zoom: 30}}},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/", Refresh: 5}}},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/", Sandbox: "none"}}},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/", Icon: "data:text/html;base64,PGI+"}}},
		{Name: "x", Items: []Item{{ID: "a", URL: "http://core.lan/", Source: &Source{EnvironmentID: "nope", Via: "port"}}}},
	} {
		if err := p.validate(&bad, nil); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
