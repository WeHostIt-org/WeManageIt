package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// domainCannot is the one answer for a domain another tenant or the
// installation uses (internal/tenancy/domains.go).
const domainCannot = "This domain cannot be connected. Ask your provider."

// On a tenant's own domain (stage 8).
const (
	staffOnDomain    = "Platform staff do not sign in at a tenant's own address. Use your provider's main address."
	securityOnDomain = "Change your password and second factors at your provider's main address, not at a tenant's own address."
	severalOnDomain  = "You are in several tenants, so signing in at a tenant's own address needs a second factor. Set one up at your provider's main address, then sign in here again."
)

// tenantBrandDomains is the part of TestTenancyOpenModules for TN6: a
// tenant's branding, its own domains and the getting started list. A
// hostile Tenant Owner tries colours that fail contrast, files that are not
// images and domains that are not theirs; every route is tried from the
// other tenant, by every role, with API keys, while suspended and through
// support access; and a request to a tenant's domain acts in that tenant
// whatever its session, key or headers name.
func (f tenancyFixture) tenantBrandDomains(cover func(...string), clean func(string, string, []byte), alphaID, bravoID int64, ann, otto, vera, ben, duo *http.Client, annKey, bravoKey string) {
	t := f.t
	cover("GET /api/tenant/branding", "PUT /api/tenant/branding", "GET /api/tenant/branding/{asset}", "PUT /api/tenant/branding/{asset}", "DELETE /api/tenant/branding/{asset}",
		"GET /api/tenant/domains", "POST /api/tenant/domains", "POST /api/tenant/domains/{id}/verify", "DELETE /api/tenant/domains/{id}",
		"GET /api/tenant/onboarding", "PUT /api/tenant/onboarding")
	bearer := func(key string, extra ...string) map[string]string {
		h := map[string]string{"Authorization": "Bearer " + key}
		for i := 0; i+1 < len(extra); i += 2 {
			h[extra[i]] = extra[i+1]
		}
		return h
	}
	// DNS is a map the test fills.
	var dnsMu sync.Mutex
	dns := map[string][]string{}
	tm := f.app.Tenancy
	tm.LookupTXT = func(_ context.Context, name string) ([]string, error) {
		dnsMu.Lock()
		defer dnsMu.Unlock()
		if v, ok := dns[name]; ok {
			return v, nil
		}
		return nil, fmt.Errorf("no such host")
	}
	coreNames := tm.CoreNames
	tm.CoreNames = func() []string {
		var out []string
		if coreNames != nil {
			out = coreNames()
		}
		return append(out, "core.example.net")
	}
	t.Cleanup(func() { tm.LookupTXT, tm.CoreNames = nil, coreNames })
	publish := func(d struct{ RecordName, RecordValue string }) {
		dnsMu.Lock()
		dns[d.RecordName] = append(dns[d.RecordName], d.RecordValue)
		dnsMu.Unlock()
	}

	// Defaults: nothing set, lists are [], and only Owners and Admins read.
	var brand struct {
		AccentLight, AccentDark, SignInText string
		Logo, Icon                          bool
		Version                             int
	}
	f.decode(f.expect(ann, "GET", "/api/tenant/branding", nil, nil, 200, ""), &brand)
	if brand.Version != 0 || brand.Logo || brand.AccentLight != "" {
		t.Fatalf("a new tenant's branding %+v", brand)
	}
	if body := strings.TrimSpace(string(f.expect(ann, "GET", "/api/tenant/domains", nil, nil, 200, ""))); body != "[]" {
		t.Fatalf("an empty domain list is %s", body)
	}
	for _, c := range []*http.Client{otto, vera} {
		for _, p := range []string{"/api/tenant/branding", "/api/tenant/domains", "/api/tenant/onboarding"} {
			f.expect(c, "GET", p, nil, nil, 403, "")
		}
		f.expect(c, "PUT", "/api/tenant/branding", map[string]any{"accentLight": "#0b5cad", "version": 0}, nil, 403, "")
		f.expect(c, "POST", "/api/tenant/domains", map[string]any{"domain": "x.example.org"}, nil, 403, "")
		f.expect(c, "PUT", "/api/tenant/onboarding", map[string]any{"dismissed": true}, nil, 403, "")
	}
	// API keys: an operator key reads none of it and changes nothing, and
	// keys never pass the recent sign-in the writes need.
	f.expect(anonymous(), "GET", "/api/tenant/branding", nil, bearer(annKey), 403, "")
	f.expect(anonymous(), "PUT", "/api/tenant/branding", map[string]any{"accentLight": "#0b5cad", "version": 0}, bearer(annKey), 403, "")
	f.expect(anonymous(), "POST", "/api/tenant/domains", map[string]any{"domain": "x.example.org"}, bearer(annKey), 403, "")

	// A hostile owner's colours, text and files.
	for _, in := range []map[string]any{
		{"accentLight": "#ffff00", "version": 0},
		{"accentDark": "#00788c", "version": 0},
		{"accentLight": "red", "version": 0},
		{"accentLight": "#0b5cad;}body{display:none", "version": 0},
		{"signInText": strings.Repeat("x", 501), "version": 0},
		{"signInText": "bell\x07", "version": 0},
	} {
		f.expect(ann, "PUT", "/api/tenant/branding", in, nil, 400, "")
	}
	if code, _ := f.do(ann, "PUT", "/api/tenant/branding", map[string]any{"signInText": strings.Repeat("x", 20<<10), "version": 0}, nil); code < 400 {
		t.Fatalf("a 20 KB body was taken: %d", code)
	}
	f.decode(f.expect(ann, "PUT", "/api/tenant/branding", map[string]any{"accentLight": "#0B5CAD", "accentDark": "#7cc4ff", "signInText": "Welcome to Alpha's panel.\n<b>Not bold</b>", "version": 0}, nil, 200, ""), &brand)
	if brand.AccentLight != "#0b5cad" || brand.Version != 1 {
		t.Fatalf("saved branding %+v", brand)
	}
	f.expect(ann, "PUT", "/api/tenant/branding", map[string]any{"accentLight": "#0b5cad", "version": 0}, nil, 409, "")
	f.expect(ben, "PUT", "/api/tenant/branding", map[string]any{"signInText": "bravo-secret welcome", "version": 0}, nil, 200, "")
	pngOf := func(w, h int) string {
		var b bytes.Buffer
		_ = png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
		return base64.StdEncoding.EncodeToString(b.Bytes())
	}
	for _, data := range []string{
		base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)),
		base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script>")),
		"not base64!",
		pngOf(4000, 100),
	} {
		f.expect(ann, "PUT", "/api/tenant/branding/logo", map[string]any{"data": data}, nil, 400, "")
	}
	f.expect(ann, "PUT", "/api/tenant/branding/icon", map[string]any{"data": pngOf(64, 32)}, nil, 400, "")
	f.expect(ann, "PUT", "/api/tenant/branding/banner", map[string]any{"data": pngOf(64, 64)}, nil, 404, "")
	f.expect(ann, "PUT", "/api/tenant/branding/logo", map[string]any{"data": pngOf(240, 60)}, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/branding/icon", map[string]any{"data": pngOf(64, 64)}, nil, 200, "")
	f.expect(ann, "DELETE", "/api/tenant/branding/icon", nil, nil, 200, "")
	f.expect(vera, "DELETE", "/api/tenant/branding/logo", nil, nil, 403, "")
	// Every member reads the logo; it is always PNG, never sniffed.
	req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/api/tenant/branding/logo", nil)
	req.Header.Set("X-WMI-Request", "1")
	res, err := vera.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("the logo: %d %v", res.StatusCode, res.Header)
	}
	f.expect(vera, "GET", "/api/tenant/branding/icon", nil, nil, 404, "")
	// Bravo sees only its own: no logo, and alpha's colours nowhere.
	f.expect(ben, "GET", "/api/tenant/branding/logo", nil, nil, 404, "")
	f.expect(ben, "GET", "/api/tenant/branding/logo", nil, map[string]string{"X-WMI-Tenant": "alpha"}, 403, "")
	if body := f.expect(ben, "GET", "/api/tenant", nil, nil, 200, ""); strings.Contains(string(body), "#0b5cad") {
		t.Fatalf("bravo's view shows alpha's colour: %s", body)
	}
	var view struct {
		Brand *struct{ AccentLight string }
	}
	f.decode(f.expect(vera, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if view.Brand == nil || view.Brand.AccentLight != "#0b5cad" {
		t.Fatalf("alpha's view brand %+v", view.Brand)
	}
	for _, p := range []string{"/api/tenant/branding", "/api/tenant", "/api/tenant/onboarding"} {
		clean("alpha", "GET "+p, f.expect(ann, "GET", p, nil, nil, 200, ""))
	}

	// The platform withholds Branding (a takedown): it shows nowhere.
	sections := fmt.Sprintf("/api/tenants/%d/sections", alphaID)
	f.expect(f.admin, "PUT", sections, map[string]any{"withheld": []string{"tenant/branding"}}, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/branding", nil, nil, 404, "")
	f.expect(vera, "GET", "/api/tenant/branding/logo", nil, nil, 404, "")
	f.expect(ann, "PUT", "/api/tenant/branding", map[string]any{"version": 1}, nil, 404, "")
	view.Brand = nil
	f.decode(f.expect(vera, "GET", "/api/tenant", nil, nil, 200, ""), &view)
	if view.Brand != nil {
		t.Fatalf("withheld branding still shows: %+v", view.Brand)
	}
	f.expect(f.admin, "PUT", sections, map[string]any{"withheld": []string{}}, nil, 200, "")

	// Domains. A hostile owner tries names that are not domains, Core's own
	// name, and more than five.
	for _, d := range []string{"localhost", "10.0.0.1", "*.alpha.example", "https://alpha.example/x", "alpha", "panel.localhost"} {
		f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": d}, nil, 400, "")
	}
	f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "Core.Example.NET."}, nil, 409, domainCannot)
	// Names under Core's or above it are the installation's too, and a
	// public or shared hosting suffix is nobody's.
	f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "alpha.core.example.net"}, nil, 409, domainCannot)
	f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "example.net"}, nil, 409, domainCannot)
	for _, d := range []string{"co.uk", "github.io"} {
		f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": d}, nil, 400, "")
	}
	type domain struct {
		ID, Domain, Status, RecordName, RecordValue, CheckError string
	}
	var alphaDomain domain
	f.decode(f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "Panel.Alpha.Example."}, nil, 201, ""), &alphaDomain)
	if alphaDomain.Domain != "panel.alpha.example" || alphaDomain.Status != "pending" || alphaDomain.RecordName != "_wemanageit-tenant.panel.alpha.example" || !strings.HasPrefix(alphaDomain.RecordValue, "wmi-tenant=") {
		t.Fatalf("added domain %+v", alphaDomain)
	}
	f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "panel.alpha.example"}, nil, 409, "")
	verify := "/api/tenant/domains/" + alphaDomain.ID + "/verify"
	if body := f.expect(ann, "POST", verify, nil, nil, 400, ""); !strings.Contains(string(body), "No TXT record") {
		t.Fatalf("verify without a record: %s", body)
	}
	dnsMu.Lock()
	dns[alphaDomain.RecordName] = []string{"wmi-tenant=wrong"}
	dnsMu.Unlock()
	f.expect(ann, "POST", verify, nil, nil, 400, "")
	publish(struct{ RecordName, RecordValue string }{alphaDomain.RecordName, alphaDomain.RecordValue})
	f.decode(f.expect(ann, "POST", verify, nil, nil, 200, ""), &alphaDomain)
	if alphaDomain.Status != "verified" {
		t.Fatalf("verified domain %+v", alphaDomain)
	}
	// Bravo claims alpha's verified domain with its own proof published: the
	// one answer, naming no tenant.
	var bravoClaim domain
	f.decode(f.expect(ben, "POST", "/api/tenant/domains", map[string]any{"domain": "panel.alpha.example"}, nil, 201, ""), &bravoClaim)
	publish(struct{ RecordName, RecordValue string }{bravoClaim.RecordName, bravoClaim.RecordValue})
	f.expect(ben, "POST", "/api/tenant/domains/"+bravoClaim.ID+"/verify", nil, nil, 409, domainCannot)
	// Guessed IDs answer like missing ones, word for word.
	missing := f.expect(ben, "POST", "/api/tenant/domains/00000000-0000-0000-0000-000000000000/verify", nil, nil, 404, "Domain not found")
	for _, p := range []string{verify, "/api/tenant/domains/not-a-uuid/verify"} {
		if got := f.expect(ben, "POST", p, nil, nil, 404, "Domain not found"); !bytes.Equal(trimID(got), trimID(missing)) {
			t.Fatalf("%s answers %s, a missing ID %s", p, got, missing)
		}
	}
	f.expect(ben, "DELETE", "/api/tenant/domains/"+alphaDomain.ID, nil, nil, 404, "Domain not found")
	f.expect(duo, "DELETE", "/api/tenant/domains/"+alphaDomain.ID, nil, map[string]string{"X-WMI-Tenant": "bravo"}, 403, "")
	if body := f.expect(ben, "GET", "/api/tenant/domains", nil, nil, 200, ""); strings.Contains(string(body), alphaDomain.ID) {
		t.Fatalf("bravo lists alpha's domain: %s", body)
	}
	clean("alpha", "GET /api/tenant/domains", f.expect(ann, "GET", "/api/tenant/domains", nil, nil, 200, ""))
	for i := 2; i <= 5; i++ {
		f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": fmt.Sprintf("p%d.alpha.example", i)}, nil, 201, "")
	}
	f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "p6.alpha.example"}, nil, 409, "")

	// On alpha's domain every request acts in alpha, or is refused.
	host := map[string]string{"Host": "panel.alpha.example"}
	with := func(extra ...string) map[string]string {
		h := map[string]string{"Host": "panel.alpha.example"}
		for i := 0; i+1 < len(extra); i += 2 {
			h[extra[i]] = extra[i+1]
		}
		return h
	}
	var own struct{ Tenant struct{ Slug string } }
	f.decode(f.expect(ann, "GET", "/api/tenant", nil, host, 200, ""), &own)
	if own.Tenant.Slug != "alpha" {
		t.Fatalf("ann on alpha's domain is in %q", own.Tenant.Slug)
	}
	// duo chooses bravo on the shared address; on alpha's domain duo is in
	// alpha, may not name bravo, and may not switch to it. duo is in two
	// tenants, so on a tenant's domain duo needs a second factor (stage 8):
	// without one only duo's own account is read there.
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "bravo"}, nil, 200, "")
	if body := f.expect(duo, "GET", "/api/tenant", nil, host, 403, severalOnDomain); !strings.Contains(string(body), `"secondFactorRequired":true`) {
		t.Fatalf("duo without a second factor on alpha's domain: %s", body)
	}
	f.expect(duo, "GET", "/api/tenant", nil, with("X-WMI-Tenant", "bravo"), 403, noTenantAccess)
	f.expect(duo, "GET", "/api/notifications", nil, with("X-WMI-Tenant", fmt.Sprint(bravoID)), 403, noTenantAccess)
	if code, _ := f.do(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "bravo"}, host); code == 200 {
		t.Fatal("duo switched to bravo on alpha's domain")
	}
	var me struct {
		Domain  bool
		Staff   bool
		Tenants []struct{ Slug string }
	}
	f.decode(f.expect(duo, "GET", "/api/tenancy/me", nil, host, 200, ""), &me)
	if !me.Domain || len(me.Tenants) != 1 || me.Tenants[0].Slug != "alpha" {
		t.Fatalf("duo's tenants on alpha's domain %+v", me)
	}
	f.expect(duo, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	// bravo's people, keys and the platform's staff act in nothing there.
	f.expect(ben, "GET", "/api/tenant", nil, host, 403, noTenantAccess)
	f.expect(ben, "GET", "/api/notifications", nil, host, 403, noTenantAccess)
	me.Tenants = nil
	f.decode(f.expect(ben, "GET", "/api/tenancy/me", nil, host, 200, ""), &me)
	if len(me.Tenants) != 0 {
		t.Fatalf("ben on alpha's domain is offered %+v", me.Tenants)
	}
	f.expect(anonymous(), "GET", "/api/notifications", nil, bearer(bravoKey, "Host", "panel.alpha.example"), 403, noTenantAccess)
	f.expect(anonymous(), "GET", "/api/notifications", nil, bearer(bravoKey, "Host", "panel.alpha.example", "X-WMI-Tenant", "bravo"), 403, noTenantAccess)
	f.expect(anonymous(), "GET", "/api/notifications", nil, bearer(annKey, "Host", "panel.alpha.example"), 200, "")
	// Platform staff are refused outright there (stage 8), even for their
	// own account.
	f.expect(f.admin, "GET", "/api/users", nil, host, 403, staffOnDomain)
	f.expect(f.admin, "GET", "/api/tenants", nil, with("X-WMI-Tenant", "platform"), 403, staffOnDomain)
	f.expect(f.admin, "GET", "/api/tenancy/me", nil, host, 403, staffOnDomain)
	f.expect(f.admin, "GET", "/api/me", nil, host, 403, staffOnDomain)
	// A member's password and second factors are not changed there.
	for _, c := range []struct{ method, path string }{{"POST", "/api/me/password"}, {"POST", "/api/me/totp/begin"}, {"DELETE", "/api/me/totp"}, {"POST", "/api/me/passkeys/begin"}, {"DELETE", "/api/me/passkeys/x"}, {"POST", "/api/me/recovery"}} {
		f.expect(ann, c.method, c.path, map[string]any{}, host, 403, securityOnDomain)
	}
	f.expect(ann, "GET", "/api/me/security", nil, host, 200, "")
	// Sign-in there is at alpha's address, whatever the request names.
	f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": "ben", "password": "ben-long-password"}, host, 401, badSignIn)
	f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": "ben", "password": "ben-long-password", "tenant": "bravo"}, host, 401, badSignIn)
	f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, host, 401, badSignIn)
	annDomain := anonymous()
	f.expect(annDomain, "POST", "/api/auth/login", map[string]string{"username": "ann", "password": "ann-long-password", "tenant": "bravo"}, host, 200, "")
	// A session issued on alpha's domain is good there only: whoever holds
	// the domain's DNS could point it elsewhere and take its cookie, so the
	// cookie is worth nothing on the shared address or another domain. The
	// client's jar files the cookie under alpha's domain; a thief copies it.
	f.expect(annDomain, "GET", "/api/tenant", nil, host, 200, "")
	stolen := annDomain.Jar.Cookies(&url.URL{Scheme: "http", Host: "panel.alpha.example"})
	if len(stolen) == 0 {
		t.Fatal("no session cookie on alpha's domain")
	}
	for _, to := range []string{f.srv.URL, "http://p2.alpha.example"} {
		u, _ := url.Parse(to)
		annDomain.Jar.SetCookies(u, stolen)
	}
	const elsewhere = "This session was started at another address. Sign in here."
	f.expect(annDomain, "GET", "/api/tenant", nil, nil, 401, elsewhere)
	f.expect(annDomain, "GET", "/api/me/sessions", nil, nil, 401, elsewhere)
	f.expect(annDomain, "GET", "/api/tenancy/me", nil, map[string]string{"Host": "p2.alpha.example"}, 401, elsewhere)
	f.expect(annDomain, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 401, elsewhere)
	// The gate reads the domain from the database, not the cache: a domain
	// verified a moment ago (here, behind the cache's back) pins at once.
	if _, err := tm.DB.Exec(f.ctx, `UPDATE tenant_domains SET status='verified' WHERE domain='p3.alpha.example'`); err != nil {
		t.Fatal(err)
	}
	fresh := map[string]string{"Host": "p3.alpha.example"}
	f.expect(f.admin, "GET", "/api/users", nil, fresh, 403, staffOnDomain)
	f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, fresh, 401, badSignIn)
	if body := f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, fresh, 200, ""); !strings.Contains(string(body), `"slug":"alpha"`) {
		t.Fatalf("a just-verified domain's brand: %s", body)
	}
	if _, err := tm.DB.Exec(f.ctx, `UPDATE tenant_domains SET status='pending' WHERE domain='p3.alpha.example'`); err != nil {
		t.Fatal(err)
	}
	// Only sign-in, the brand, invitations and the API behind sign-in answer
	// there; Core's other public routes do not.
	f.expect(anonymous(), "POST", "/api/auth/register", map[string]string{"username": "x"}, host, 404, "")
	f.expect(anonymous(), "POST", "/api/auth/route", map[string]string{"email": "x@alpha.example"}, host, 404, "")
	f.expect(anonymous(), "GET", "/api/auth/status", nil, host, 200, "")
	// An invitation of bravo's does not open on alpha's domain.
	var bravoInvite struct{ Token string }
	f.decode(f.expect(ben, "POST", "/api/tenant/invitations", map[string]any{"role": "viewer"}, nil, 201, ""), &bravoInvite)
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/offer", map[string]string{"token": bravoInvite.Token}, host, 404, closedLink)
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/accept", map[string]string{"token": bravoInvite.Token, "username": "eve", "password": "eve-long-password"}, host, 404, closedLink)
	f.expect(otto, "POST", "/api/tenancy/invitations/join", map[string]string{"token": bravoInvite.Token}, host, 404, closedLink)
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/offer", map[string]string{"token": bravoInvite.Token}, nil, 200, "")
	// The sign-in page's brand: alpha's on its domain, nothing elsewhere.
	var public struct {
		Name, Slug string
		Brand      *struct {
			AccentLight, SignInText string
			Logo                    bool
		}
	}
	f.decode(f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, host, 200, ""), &public)
	if public.Slug != "alpha" || public.Brand == nil || public.Brand.AccentLight != "#0b5cad" || !public.Brand.Logo {
		t.Fatalf("alpha's domain brand %+v", public)
	}
	for _, h := range []map[string]string{nil, {"Host": "unknown.example.org"}, {"Host": "p2.alpha.example"}} {
		if body := strings.TrimSpace(string(f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, h, 200, ""))); body != "{}" {
			t.Fatalf("brand on %v: %s", h, body)
		}
		f.expect(anonymous(), "GET", "/api/tenancy/brand/logo", nil, h, 404, "")
	}
	f.expect(anonymous(), "GET", "/api/tenancy/brand/logo", nil, host, 200, "")

	// Suspension: reads go on, the domain still serves, writes are refused.
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/suspend", alphaID), map[string]string{"reason": "Invoice overdue"}, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/branding", nil, nil, 200, "")
	f.expect(ann, "GET", "/api/tenant/domains", nil, nil, 200, "")
	for _, w := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/tenant/branding", map[string]any{"version": 1}},
		{"PUT", "/api/tenant/branding/icon", map[string]any{"data": pngOf(64, 64)}},
		{"DELETE", "/api/tenant/branding/logo", nil},
		{"POST", "/api/tenant/domains", map[string]any{"domain": "late.alpha.example"}},
		{"DELETE", "/api/tenant/domains/" + alphaDomain.ID, nil},
		{"PUT", "/api/tenant/onboarding", map[string]any{"dismissed": true}},
	} {
		if body := f.expect(ann, w.method, w.path, w.body, nil, 403, ""); !strings.Contains(string(body), `"suspended":true`) {
			t.Fatalf("%s %s while suspended: %s", w.method, w.path, body)
		}
	}
	f.expect(anonymous(), "GET", "/api/tenancy/brand/logo", nil, host, 200, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/resume", alphaID), nil, nil, 200, "")

	// Support access is a viewer: it sees the logo and changes nothing.
	staff := anonymous()
	f.expect(staff, "POST", "/api/auth/login", map[string]string{"username": "infra-admin", "password": "infra-long-password"}, nil, 200, "")
	var grant struct{ ID string }
	f.decode(f.expect(staff, "POST", fmt.Sprintf("/api/tenants/%d/support", alphaID), map[string]any{"reason": "Ticket 78: branding", "minutes": 15}, nil, 201, ""), &grant)
	f.expect(staff, "GET", "/api/tenant/branding", nil, host, 403, staffOnDomain)
	f.expect(staff, "POST", "/api/tenancy/switch", map[string]string{"tenant": "alpha"}, nil, 200, "")
	f.expect(staff, "GET", "/api/tenant/branding/logo", nil, nil, 200, "")
	// Support access is used at the shared address only (stage 8).
	f.expect(staff, "GET", "/api/tenant/branding/logo", nil, host, 403, staffOnDomain)
	f.expect(staff, "GET", "/api/tenant/branding", nil, nil, 403, "")
	f.expect(staff, "PUT", "/api/tenant/branding", map[string]any{"version": 1}, nil, 403, "")
	f.expect(staff, "DELETE", "/api/tenant/domains/"+alphaDomain.ID, nil, nil, 403, "")
	f.expect(staff, "PUT", "/api/tenant/onboarding", map[string]any{"dismissed": true}, nil, 403, "")
	f.expect(f.admin, "POST", "/api/tenancy/support/"+grant.ID+"/end", nil, nil, 200, "")

	// Getting started: read from what alpha has, and dismissed for all its
	// managers by one.
	var onboarding struct {
		Steps []struct {
			Key  string
			Done bool
		}
		Dismissed bool
	}
	f.decode(f.expect(ann, "GET", "/api/tenant/onboarding", nil, nil, 200, ""), &onboarding)
	done := map[string]bool{}
	for _, s := range onboarding.Steps {
		done[s.Key] = s.Done
	}
	if !done["invite"] || !done["branding"] || !done["domain"] || onboarding.Dismissed {
		t.Fatalf("alpha's getting started %+v", onboarding)
	}
	f.decode(f.expect(ann, "PUT", "/api/tenant/onboarding", map[string]any{"dismissed": true}, nil, 200, ""), &onboarding)
	if !onboarding.Dismissed {
		t.Fatal("not dismissed")
	}
	f.decode(f.expect(ben, "GET", "/api/tenant/onboarding", nil, nil, 200, ""), &onboarding)
	if onboarding.Dismissed {
		t.Fatal("alpha's dismissal reached bravo")
	}
	// A withheld section's step is left out.
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", bravoID), map[string]any{"withheld": []string{"tenant/domains"}}, nil, 200, "")
	f.decode(f.expect(ben, "GET", "/api/tenant/onboarding", nil, nil, 200, ""), &onboarding)
	for _, s := range onboarding.Steps {
		if s.Key == "domain" {
			t.Fatal("the domain step shows with Domains withheld")
		}
	}
	f.expect(ben, "GET", "/api/tenant/domains", nil, nil, 404, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/sections", bravoID), map[string]any{"withheld": []string{}}, nil, 200, "")

	// Withholding alpha's Domains disconnects its domain at once.
	f.expect(f.admin, "PUT", sections, map[string]any{"withheld": []string{"tenant/domains"}}, nil, 200, "")
	if body := strings.TrimSpace(string(f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, host, 200, ""))); body != "{}" {
		t.Fatalf("a withheld domain still maps: %s", body)
	}
	f.expect(ben, "GET", "/api/tenant", nil, host, 200, "")
	f.expect(f.admin, "PUT", sections, map[string]any{"withheld": []string{}}, nil, 200, "")

	// The platform lists a tenant's domains, removed ones too, and takes one
	// down; the tenant removes its own. Either way it stops mapping at once.
	var listed []domain
	f.decode(f.expect(f.admin, "GET", fmt.Sprintf("/api/tenants/%d/domains", bravoID), nil, nil, 200, ""), &listed)
	if len(listed) != 1 || listed[0].ID != bravoClaim.ID {
		t.Fatalf("bravo's domains %+v", listed)
	}
	f.expect(f.admin, "DELETE", fmt.Sprintf("/api/tenants/%d/domains/%s", bravoID, alphaDomain.ID), nil, nil, 404, "Domain not found")
	f.expect(f.admin, "DELETE", fmt.Sprintf("/api/tenants/%d/domains/%s", bravoID, bravoClaim.ID), nil, nil, 200, "")
	f.expect(ben, "GET", "/api/tenants/"+fmt.Sprint(bravoID)+"/domains", nil, nil, 404, "")
	f.expect(annDomain, "GET", "/api/tenant", nil, host, 200, "")
	f.expect(ann, "DELETE", "/api/tenant/domains/"+alphaDomain.ID, nil, nil, 200, "")
	if body := strings.TrimSpace(string(f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, host, 200, ""))); body != "{}" {
		t.Fatalf("a removed domain still maps: %s", body)
	}
	// Its sessions end with it, on every address.
	f.expect(annDomain, "GET", "/api/tenant", nil, host, 401, elsewhere)
	f.expect(annDomain, "GET", "/api/tenant", nil, nil, 401, elsewhere)
	f.expect(ben, "GET", "/api/tenant", nil, host, 200, "")
	f.decode(f.expect(f.admin, "GET", fmt.Sprintf("/api/tenants/%d/domains", alphaID), nil, nil, 200, ""), &listed)
	removed := 0
	for _, d := range listed {
		if d.Status == "removed" {
			removed++
		}
	}
	if removed != 1 {
		t.Fatalf("alpha's domains after removal %+v", listed)
	}
	// A name that looks like Core's own (core.example.net) maps only once
	// the platform approves it, its TXT record verified or not (stage 8).
	var lookalike struct {
		ID, RecordName, RecordValue, Status, NeedsApproval string
	}
	f.decode(f.expect(ann, "POST", "/api/tenant/domains", map[string]any{"domain": "panel.examp1e.org"}, nil, 201, ""), &lookalike)
	if lookalike.NeedsApproval == "" {
		t.Fatalf("a look-alike name needs no approval: %+v", lookalike)
	}
	publish(struct{ RecordName, RecordValue string }{lookalike.RecordName, lookalike.RecordValue})
	f.decode(f.expect(ann, "POST", "/api/tenant/domains/"+lookalike.ID+"/verify", nil, nil, 200, ""), &lookalike)
	lookHost := map[string]string{"Host": "panel.examp1e.org"}
	if body := strings.TrimSpace(string(f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, lookHost, 200, ""))); lookalike.Status != "verified" || body != "{}" {
		t.Fatalf("an unapproved look-alike maps: %+v %s", lookalike, body)
	}
	approve := fmt.Sprintf("/api/tenants/%d/domains/%s/approve", alphaID, lookalike.ID)
	f.expect(ann, "POST", approve, nil, nil, 404, "")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/domains/%s/approve", bravoID, lookalike.ID), nil, nil, 404, "Domain not found")
	f.expect(f.admin, "POST", approve, nil, nil, 200, "")
	f.expect(f.admin, "POST", approve, nil, nil, 409, "This domain does not wait for approval")
	if body := f.expect(anonymous(), "GET", "/api/tenancy/brand", nil, lookHost, 200, ""); !strings.Contains(string(body), `"slug":"alpha"`) {
		t.Fatalf("an approved look-alike does not map: %s", body)
	}
	// Each change is in alpha's Activity.
	var events []struct{ Action string }
	f.decode(f.expect(ann, "GET", "/api/tenant/activity", nil, nil, 200, ""), &events)
	seen := map[string]bool{}
	for _, e := range events {
		seen[e.Action] = true
	}
	for _, a := range []string{"tenancy.branding.update", "tenancy.branding.upload", "tenancy.branding.remove", "tenancy.domain.add", "tenancy.domain.verify", "tenancy.domain.remove", "tenancy.onboarding.update"} {
		if !seen[a] {
			t.Errorf("alpha's Activity has no %s", a)
		}
	}
}

// trimID drops the request ID from an error body, so two answers compare.
func trimID(body []byte) []byte {
	var e map[string]any
	if json.Unmarshal(body, &e) != nil {
		return body
	}
	delete(e, "request_id")
	out, _ := json.Marshal(e)
	return out
}
