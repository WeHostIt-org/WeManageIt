package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"wemanageit/internal/modules/uptime"
	"wemanageit/internal/platform/tenant"
)

const statusPath = "/api/tenant/status-page"

func (f tenancyFixture) statusPage(c *http.Client) (out uptime.TenantStatusPage) {
	f.t.Helper()
	f.decode(f.expect(c, "GET", statusPath, nil, nil, 200, ""), &out)
	return out
}

func (f tenancyFixture) visit(path string, header map[string]string, status int) string {
	f.t.Helper()
	return string(f.expect(anonymous(), "GET", path, nil, header, status, ""))
}

// tenantStatus tries the status page's routes in alpha with bravo's page
// beside it.
func (f tenancyFixture) tenantStatus(cover func(...string), clean func(string, string, []byte), ann, otto, vera, ben *http.Client) {
	t := f.t
	cover("GET "+statusPath, "PUT "+statusPath, "POST "+statusPath+"/services", "PUT "+statusPath+"/services/{id}", "DELETE "+statusPath+"/services/{id}",
		"POST "+statusPath+"/updates", "PUT "+statusPath+"/updates/{id}", "DELETE "+statusPath+"/updates/{id}",
		"POST "+statusPath+"/domains", "POST "+statusPath+"/domains/{id}/check", "DELETE "+statusPath+"/domains/{id}")
	var theirs uptime.TenantStatusPage
	f.expect(ben, "POST", statusPath+"/services", map[string]any{"name": "bravo-secret shop", "address": "https://bravo-secret.example.org"}, nil, 200, "")
	f.expect(ben, "POST", statusPath+"/updates", map[string]any{"title": "bravo-secret outage", "state": "investigating", "body": "bravo-secret words"}, nil, 200, "")
	f.decode(f.expect(ben, "POST", statusPath+"/domains", map[string]any{"hostname": "status.bravo-secret.example.org"}, nil, 200, ""), &theirs)
	if len(theirs.Services) != 1 || len(theirs.Updates) != 1 || len(theirs.Domains) != 1 {
		t.Fatalf("bravo's page %+v", theirs)
	}
	service := map[string]any{"name": "Shop", "address": "https://shop.example.org/health#x", "keyword": "ok", "showAddress": true}
	for who, c := range map[string]*http.Client{"ann": ann, "otto": otto, "vera": vera} {
		clean(who, "the status page", f.expect(c, "GET", statusPath, nil, nil, 200, ""))
		for _, x := range [][2]string{{"PUT", "/services/" + theirs.Services[0].ID}, {"DELETE", "/services/" + theirs.Services[0].ID},
			{"PUT", "/updates/" + theirs.Updates[0].ID}, {"DELETE", "/updates/" + theirs.Updates[0].ID},
			{"POST", "/domains/" + theirs.Domains[0].ID + "/check"}, {"DELETE", "/domains/" + theirs.Domains[0].ID}} {
			var body any
			if x[0] == "PUT" {
				body = map[string]any{"name": "Mine", "address": "https://x.example.org", "version": theirs.Services[0].Version}
				if strings.HasPrefix(x[1], "/updates") {
					body = map[string]any{"title": "Mine", "state": "resolved", "version": theirs.Updates[0].Version}
				}
			}
			code, got := f.do(c, x[0], statusPath+x[1], body, nil)
			if code != 404 && code != 409 && (code != 403 || who == "ann") {
				t.Errorf("%s %s %s: %d %s", who, x[0], x[1], code, got)
			}
			clean(who, x[1], got)
		}
	}
	if now := f.statusPage(ben); len(now.Services) != 1 || now.Updates[0].State != "investigating" || len(now.Domains) != 1 {
		t.Errorf("alpha changed bravo's page: %+v", now)
	}
	f.expect(vera, "POST", statusPath+"/services", service, nil, 403, "")
	f.expect(vera, "POST", statusPath+"/updates", map[string]any{"title": "x", "state": "investigating", "body": "x"}, nil, 403, "")
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "PUT", statusPath, map[string]any{"title": "x", "version": 0}, nil, 403, "")
		f.expect(c, "POST", statusPath+"/domains", map[string]any{"hostname": "status.example.org"}, nil, 403, "")
	}
	// An Operator adds services and posts updates; another tenant's service
	// is not one of theirs.
	var own uptime.TenantStatusPage
	f.decode(f.expect(otto, "POST", statusPath+"/services", service, nil, 200, ""), &own)
	if s := own.Services[0]; s.Address != "https://shop.example.org/health" || s.Keyword != "ok" || !s.ShowAddress || s.Status != "unknown" {
		t.Errorf("service %+v", s)
	}
	f.expect(otto, "POST", statusPath+"/updates", map[string]any{"title": "x", "state": "investigating", "body": "x", "services": []string{theirs.Services[0].ID}}, nil, 400, "")
	f.expect(otto, "DELETE", statusPath+"/services/"+own.Services[0].ID, nil, nil, 200, "")
	f.expect(f.admin, "GET", statusPath, nil, nil, 404, "")
}

// TestTenantStatusPage: a tenant's page is public only once published and
// only while the tenant is there, its checks stay on public addresses and
// allowed hosts, its results, notes and domains are its own, and the
// platform's Status pages do not list any of it.
func TestTenantStatusPage(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantstatus")
	otto, vera := f.join(ann, "operator", "otto"), f.join(ann, "viewer", "vera")
	um := f.app.Uptime
	f.tenantStatus(func(...string) {}, func(who, what string, body []byte) {
		if strings.Contains(string(body), "bravo") {
			t.Errorf("%s reads bravo's rows in %s: %s", who, what, body)
		}
	}, ann, otto, vera, ben)

	// Addresses Core must not be asked to reach.
	for _, bad := range []string{"http://127.0.0.1", "http://10.0.0.5:8080", "http://169.254.169.254/latest", "http://localhost:5432", "http://[::1]/", "http://postgres/",
		"tcp://192.168.1.1:22", "tcp://mail.example.org", "ftp://example.org", "https://ann:pw@example.org", "file:///etc/passwd", "javascript:alert(1)", ""} {
		f.expect(ann, "POST", statusPath+"/services", map[string]any{"name": "x", "address": bad}, nil, 400, "")
	}
	f.limits(alpha, map[string]any{"egressHosts": []string{"*.alpha.example"}})
	f.expect(ann, "POST", statusPath+"/services", map[string]any{"name": "x", "address": "https://shop.example.org"}, nil, 400, "This host is not among the outgoing addresses your provider allows")

	var page uptime.TenantStatusPage
	f.decode(f.expect(ann, "POST", statusPath+"/services", map[string]any{"name": "Shop <b>", "address": "https://shop.alpha.example", "showAddress": true}, nil, 200, ""), &page)
	id := page.Services[0].ID
	check := func(want, problem string) uptime.TenantService {
		t.Helper()
		if err := um.CheckOnce(f.ctx, id); err != nil {
			t.Fatal(err)
		}
		s := f.statusPage(ann).Services[0]
		if s.Status != want || problem != "" && !strings.Contains(s.Problem, problem) {
			t.Errorf("status %s (%s), want %s (%s)", s.Status, s.Problem, want, problem)
		}
		return s
	}
	db := f.app.Auth.DB
	set := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
		um.Reload(id)
	}
	// The service moves to this test's server behind the address check, as a
	// name that starts to point at a private address would.
	var hits, broken atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if broken.Load() == 1 {
			w.WriteHeader(503)
		}
	}))
	defer site.Close()
	f.limits(alpha, map[string]any{"egressHosts": []string{}})
	set(`UPDATE uptime_monitors SET spec=jsonb_set(spec,'{url}',to_jsonb($2::text)),max_retries=0 WHERE id=$1`, id, site.URL)
	check("down", "check failed")
	if hits.Load() != 0 {
		t.Error("a tenant's check reached a private address")
	}
	um.Tenants.AllowPrivate = true
	defer func() { um.Tenants.AllowPrivate = false }()
	if s := check("up", ""); s.Uptime90 == nil || *s.Uptime90 != 0.5 || len(s.Days) != 1 {
		t.Errorf("90 days: %+v", s)
	}
	f.limits(alpha, map[string]any{"egressHosts": []string{"*.alpha.example"}})
	before := hits.Load()
	check("down", "")
	if hits.Load() != before {
		t.Error("a check left the allowed hosts")
	}
	f.limits(alpha, map[string]any{"egressHosts": []string{}})
	check("up", "")
	broken.Store(1)
	check("down", "unexpected status 503")

	// Every row the checks wrote is alpha's.
	for _, table := range []string{"uptime_state", "uptime_beats", "uptime_stats"} {
		var others, mine int
		if err := db.QueryRow(f.ctx, `SELECT count(*) FILTER (WHERE tenant_id<>$2),count(*) FILTER (WHERE tenant_id=$2) FROM `+table+` WHERE monitor_id=$1`, id, alpha).Scan(&others, &mine); err != nil || others != 0 || mine == 0 {
			t.Errorf("%s: %d rows of others, %d of alpha (%v)", table, others, mine, err)
		}
	}
	// ann is told; the platform's alerts, ben and the Viewer are not.
	if got := string(f.expect(ann, "GET", "/api/notifications", nil, nil, 200, "")); !strings.Contains(got, "is down") || !strings.Contains(got, "is up again") || !strings.Contains(got, "#tenant/status-page") {
		t.Errorf("ann's inbox: %s", got)
	}
	for who, c := range map[string]*http.Client{"ben": ben, "vera": vera} {
		if got := string(f.expect(c, "GET", "/api/notifications", nil, nil, 200, "")); strings.Contains(got, "is down") {
			t.Errorf("%s's inbox: %s", who, got)
		}
	}
	for _, p := range []string{"/api/alerts", "/api/uptime/monitors", "/api/uptime/pages", "/api/uptime/incidents", "/api/uptime/overview", "/api/uptime/metrics"} {
		if code, got := f.do(f.admin, "GET", p, nil, nil); strings.Contains(string(got), "Shop") || strings.Contains(string(got), "bravo-secret") {
			t.Errorf("%s names a tenant's service: %d %s", p, code, got)
		}
	}

	// Public only once published, with the tenant's look and nothing raw.
	f.visit("/status/alpha", nil, 404)
	f.expect(ann, "PUT", "/api/tenant/branding", map[string]any{"accentLight": "#0b5cad", "accentDark": "#7cc4ff", "version": 0}, nil, 200, "")
	f.decode(f.expect(ann, "PUT", statusPath, map[string]any{"title": "Alpha Status", "description": "Hello <script>x</script>", "published": true, "version": page.Version}, nil, 200, ""), &page)
	f.expect(ann, "PUT", statusPath, map[string]any{"title": "Old", "version": 0}, nil, 409, "")
	if page.Address != "https://core.invalid/status/alpha" {
		t.Errorf("address %s", page.Address)
	}
	f.expect(otto, "POST", statusPath+"/updates", map[string]any{"title": "Slow checkout", "state": "identified", "body": "We are **on it**.", "services": []string{id}}, nil, 200, "")
	html := f.visit("/status/alpha", nil, 200)
	for _, want := range []string{"Alpha Status", "Shop &lt;b&gt;", "Slow checkout", "<strong>on it</strong>", "--st-accent:#0b5cad", "--st-accent:#7cc4ff", "Affects Shop"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page has no %q", want)
		}
	}
	for _, not := range []string{"<script>x", ">otto", "by otto", "bravo", "brand-logo"} {
		if strings.Contains(html, not) {
			t.Errorf("the page shows %q", not)
		}
	}
	f.expect(ann, "PUT", "/api/tenant/branding/logo", map[string]any{"data": testPNG(64, 32)}, nil, 200, "")
	um.Forget(f.statusID(alpha))
	html = f.visit("/status/alpha", nil, 200)
	_, rest, ok := strings.Cut(html, `src="/status/alpha/assets/`)
	name, _, _ := strings.Cut(rest, `"`)
	if !ok || !strings.HasPrefix(f.visit("/status/alpha/assets/"+name, nil, 200), "\x89PNG") {
		t.Errorf("no logo on the page (%q)", name)
	}
	f.visit("/status/bravo/assets/"+name, nil, 404)
	if strings.Contains(f.visit("/api/badge/"+id+"/status", nil, 200), ">N/A<") {
		t.Error("no badge for a service on the page")
	}

	// A domain is served once its TXT record and a request for it say so;
	// DNS pointing here is not enough.
	const host = "status.alpha.example"
	txt := map[string][]string{}
	um.Resolver = func(string) uptime.DNSResolver { return fakeDNS{txt} }
	um.ProofDial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, f.srv.Listener.Addr().String())
	}
	defer func() { um.Resolver, um.ProofDial = nil, nil }()
	for _, bad := range []string{"core.invalid", "status.core.invalid", "nodot", "10.0.0.1", "status.bravo-secret.example.org"} {
		if code, _ := f.do(ann, "POST", statusPath+"/domains", map[string]any{"hostname": bad}, nil); code != 400 && code != 409 {
			t.Errorf("%s was taken: %d", bad, code)
		}
	}
	f.decode(f.expect(ann, "POST", statusPath+"/domains", map[string]any{"hostname": host}, nil, 200, ""), &page)
	d := page.Domains[0]
	again := func() uptime.TenantDomain {
		t.Helper()
		if _, err := db.Exec(f.ctx, `UPDATE uptime_domains SET checked_at=now()-interval '1 minute' WHERE id=$1`, d.ID); err != nil {
			t.Fatal(err)
		}
		f.decode(f.expect(ann, "POST", statusPath+"/domains/"+d.ID+"/check", nil, nil, 200, ""), &page)
		return page.Domains[0]
	}
	if got := again(); got.State != "pending" || got.Proved || !got.Reached {
		t.Errorf("without the TXT record: %+v", got)
	}
	f.visit("/", map[string]string{"Host": host}, 404)
	txt[d.Record] = []string{d.Token}
	if got := again(); got.State != "verified" || page.Address != "https://"+host {
		t.Errorf("with it: %+v at %s", got, page.Address)
	}
	if !strings.Contains(f.visit("/", map[string]string{"Host": host}, 200), "Alpha Status") {
		t.Error("the domain does not serve the page")
	}
	f.visit("/api/me", map[string]string{"Host": host}, 404)
	// A name nobody proved goes to the next one after a day.
	if _, err := db.Exec(f.ctx, `UPDATE uptime_domains SET created_at=now()-interval '2 days' WHERE tenant_id=$1`, bravo); err != nil {
		t.Fatal(err)
	}
	f.expect(ann, "POST", statusPath+"/domains", map[string]any{"hostname": "status.bravo-secret.example.org"}, nil, 200, "")

	// The platform's own page, and a tenant whose slug it already took.
	f.expect(f.admin, "POST", "/api/uptime/pages", map[string]any{"name": "Main", "slug": "charlie", "title": "Platform Page", "published": true}, nil, 200, "")
	c := f.createTenant("charlie")
	f.accept(c.Invitation.Token, "cleo")
	cleo := f.login("cleo", "charlie", 200)
	f.decode(f.expect(cleo, "PUT", statusPath, map[string]any{"title": "Charlie", "published": true, "version": 0}, nil, 200, ""), &page)
	if !strings.HasSuffix(page.Address, "/status/charlie-status") || !strings.Contains(f.visit("/status/charlie", nil, 200), "Platform Page") {
		t.Errorf("charlie's address %s", page.Address)
	}
	if got := string(f.expect(f.admin, "GET", "/api/uptime/pages", nil, nil, 200, "")); !strings.Contains(got, "Platform Page") || strings.Contains(got, "Alpha Status") {
		t.Errorf("the platform's pages: %s", got)
	}

	// The quota, and what the platform withholds or archives, end it.
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/quota", alpha), map[string]any{"overrides": map[string]any{"status_services": map[string]any{"hard": 1}}, "version": 0}, nil, 200, "")
	f.expect(ann, "POST", statusPath+"/services", map[string]any{"name": "Two", "address": "https://two.example.org"}, nil, 409, "")
	withhold := func(list ...string) {
		t.Helper()
		f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", alpha), map[string]any{"withheld": append([]string{}, list...)}, nil, 200, "")
		um.Forget(f.statusID(alpha))
	}
	withhold("tenant/status-page")
	f.visit("/status/alpha", nil, 404)
	if !strings.Contains(f.visit("/api/badge/"+id+"/status", nil, 200), ">N/A<") {
		t.Error("the badge outlives the page")
	}
	f.expect(ann, "GET", statusPath, nil, nil, 404, "")
	withhold()
	f.visit("/status/alpha", nil, 200)
	if _, err := db.Exec(f.ctx, `UPDATE tenants SET status='archived',archived_at=now() WHERE id=$1`, alpha); err != nil {
		t.Fatal(err)
	}
	um.Forget(f.statusID(alpha))
	f.visit("/status/alpha", nil, 404)
	before = hits.Load()
	if err := um.CheckOnce(tenant.AsPlatform(f.ctx), id); err != nil || hits.Load() != before {
		t.Errorf("an archived tenant's service was checked (%v)", err)
	}
}

// statusID is the ID of a tenant's page.
func (f tenancyFixture) statusID(id int64) (out string) {
	f.t.Helper()
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text FROM uptime_pages WHERE tenant_id=$1`, id).Scan(&out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// fakeDNS answers every name with one address and the TXT records given.
type fakeDNS struct{ txt map[string][]string }

func (d fakeDNS) LookupNetIP(_ context.Context, network, _ string) ([]netip.Addr, error) {
	if network == "ip6" {
		return nil, nil
	}
	return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
}
func (d fakeDNS) LookupCNAME(_ context.Context, host string) (string, error) { return host, nil }
func (d fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) { return d.txt[name], nil }

// testPNG is an empty picture as base64.
func testPNG(w, h int) string {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return base64.StdEncoding.EncodeToString(b.Bytes())
}
