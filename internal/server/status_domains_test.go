package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"wemanageit/internal/modules/uptime"
)

// noDNS answers every name with nothing, so domain checks never leave the
// machine.
type noDNS struct{}

func (noDNS) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}
func (noDNS) LookupCNAME(context.Context, string) (string, error) {
	return "", errors.New("no such host")
}
func (noDNS) LookupTXT(context.Context, string) ([]string, error) {
	return nil, errors.New("no such host")
}

// ownedDNS is noDNS, except that it answers the ownership TXT record for
// one name with that domain's token, once it is known.
type ownedDNS struct {
	noDNS
	name  string
	token *string
}

func (o ownedDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	if *o.token != "" && strings.TrimSuffix(name, ".") == "_wemanageit-status."+o.name {
		return []string{*o.token}, nil
	}
	return nil, errors.New("no such host")
}

// TestStatusDomains covers a status page's custom domain: adding it,
// the routing proof that verifies it, its certificate name, the page on
// its own host with nothing else reachable there, the base domain, and
// removing it.
func TestStatusDomains(t *testing.T) {
	f := newInfraFixture(t, "statusdomains", nil)
	m := f.app.Uptime
	// The proof reaches this test's server whatever the name.
	addr := f.srv.Listener.Addr().String()
	m.ProofDial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	// Routing alone does not verify a name: its TXT record holds the token.
	var token string
	m.Resolver = func(string) uptime.DNSResolver { return ownedDNS{name: "status.example.test", token: &token} }

	var page, other struct {
		ID string `json:"id"`
	}
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages", map[string]any{"title": "Acme status", "slug": "acme", "published": true}, 200), &page)
	f.decode(f.call(f.admin, "POST", "/api/uptime/pages", map[string]any{"title": "Other", "slug": "other", "published": true}, 200), &other)
	base := "/api/uptime/pages/" + page.ID + "/domains"

	for _, bad := range []string{"localhost", "192.0.2.1", "*.example.test", "https://status.example.test/"} {
		f.call(f.admin, "POST", base, map[string]any{"hostname": bad}, 400)
	}
	f.call(f.admin, "POST", base, map[string]any{"hostname": "x.example.test", "tls": "letsencrypt"}, 400)
	var d uptime.Domain
	f.decode(f.call(f.admin, "POST", base, map[string]any{"hostname": "Status.Example.TEST."}, 200), &d)
	if d.Hostname != "status.example.test" || d.State != "pending" || d.TLS != "internal" || len(d.Token) != 32 || d.Auto || d.Certificate != nil {
		t.Fatalf("added %+v", d)
	}
	token = d.Token
	f.call(f.admin, "POST", "/api/uptime/pages/"+other.ID+"/domains", map[string]any{"hostname": "status.example.test"}, 409)
	viewer := f.user("status-viewer", "viewer")
	f.call(viewer, "POST", base, map[string]any{"hostname": "v.example.test"}, 403)

	// onHost requests path with the status host, as the admin (whose
	// session cookie goes along).
	onHost := func(method, path string) (int, string, http.Header) {
		t.Helper()
		req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, nil)
		req.Host = "status.example.test"
		req.Header.Set("X-WMI-Request", "1")
		res, err := f.admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header
	}

	// Pending: the proof answers, the page does not.
	if code, body, _ := onHost("GET", "/.well-known/wemanageit-status/"+d.Token); code != 200 || body != d.Token {
		t.Fatalf("proof while pending: %d %q", code, body)
	}
	if code, body, _ := onHost("GET", "/"); code != 404 || !strings.Contains(body, "There is no status page here") {
		t.Fatalf("page while pending: %d %.200s", code, body)
	}

	// The check verifies it through the routing proof and the TXT record, and the
	// certificates module learns the name (proxy: this Core serves plain
	// HTTP).
	f.decode(f.call(f.admin, "POST", base+"/"+d.ID+"/check", nil, 200), &d)
	if d.State != "verified" || !d.Check.Routing.OK || d.Check.Routing.Via != "http" || d.VerifiedAt == nil || d.CheckedAt == nil ||
		d.Check.DNS.System.Error != "No such name" || d.Check.DNS.Cloudflare.A == nil {
		t.Fatalf("checked %+v", d)
	}
	if d.Certificate == nil || d.Certificate.Mode != "proxy" || d.Certificate.State != "proxy" {
		t.Fatalf("certificate %+v", d.Certificate)
	}
	if st := f.app.Certificates.NameState("status.example.test"); st.Mode != "proxy" || st.State != "proxy" {
		t.Fatalf("certificates know %+v", st)
	}

	// The page on its own host, and nothing else there.
	code, body, h := onHost("GET", "/")
	if code != 200 || !strings.Contains(body, "Acme status") || !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("page on its domain: %d %.300s", code, body)
	}
	if code, _, _ := onHost("GET", "/api/status-page/acme"); code != 200 {
		t.Errorf("Kuma JSON on its domain: %d", code)
	}
	if code, body, _ := onHost("GET", "/robots.txt"); code != 200 || !strings.Contains(body, "Allow: /") {
		t.Errorf("robots.txt: %d %q", code, body)
	}
	for _, p := range []string{"/api/uptime/monitors", "/api/auth/status", "/api/auth/me", "/agent/v1/poll", "/index.html", "/status/other",
		"/api/status-page/other", "/api/uptime/pages/" + page.ID + "/domains"} {
		if code, body, _ := onHost("GET", p); code != 404 || !strings.Contains(body, "There is no status page here") {
			t.Errorf("GET %s on the status host: %d %.200s", p, code, body)
		}
	}
	if code, _, _ := onHost("DELETE", "/api/uptime/pages/"+page.ID); code != 404 {
		t.Errorf("DELETE on the status host: %d", code)
	}
	// Core's own host is unchanged.
	f.call(f.admin, "GET", "/api/uptime/monitors", nil, 200)

	var list []uptime.Domain
	f.decode(f.call(f.admin, "GET", base, nil, 200), &list)
	if len(list) != 1 || list[0].State != "verified" || list[0].Certificate == nil {
		t.Fatalf("list %+v", list)
	}
	f.decode(f.call(f.admin, "PUT", base+"/"+d.ID, map[string]any{"tls": "acme"}, 200), &d)
	if d.TLS != "acme" {
		t.Fatalf("updated %+v", d)
	}

	// The base domain adds <slug>.<base> for each published page.
	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/uptime/settings", nil, 200), &settings)
	settings["baseDomain"], settings["baseTls"] = "pages.example.test", "proxy"
	f.decode(f.call(f.admin, "PUT", "/api/uptime/settings", settings, 200), &settings)
	if settings["baseDomain"] != "pages.example.test" {
		t.Fatalf("settings %v", settings)
	}
	f.decode(f.call(f.admin, "GET", base, nil, 200), &list)
	if len(list) != 2 || list[0].Hostname != "acme.pages.example.test" || !list[0].Auto || list[0].TLS != "proxy" || list[0].State != "pending" {
		b, _ := json.Marshal(list)
		t.Fatalf("with a base domain %s", b)
	}
	f.call(f.admin, "DELETE", base+"/"+list[0].ID, nil, 400)
	f.call(f.admin, "PUT", base+"/"+list[0].ID, map[string]any{"tls": "acme"}, 400)
	settings["baseDomain"] = ""
	f.call(f.admin, "PUT", "/api/uptime/settings", settings, 200)
	f.decode(f.call(f.admin, "GET", base, nil, 200), &list)
	if len(list) != 1 {
		t.Fatalf("base domain cleared: %+v", list)
	}

	// Removing the domain gives the host back to the app.
	f.call(f.admin, "DELETE", base+"/"+d.ID, nil, 200)
	f.call(f.admin, "DELETE", base+"/"+d.ID, nil, 404)
	if st := f.app.Certificates.NameState("status.example.test"); st.State != "unavailable" {
		t.Fatalf("after removal the certificates know %+v", st)
	}
	if code, body, _ := onHost("GET", "/api/auth/status"); code == 404 && strings.Contains(body, "There is no status page here") {
		t.Fatalf("the removed domain still routes to status pages")
	}
}
