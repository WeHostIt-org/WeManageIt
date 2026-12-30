package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crewjam/saml"
	jose "github.com/go-jose/go-jose/v4"
	"wemanageit/internal/platform"
	"wemanageit/internal/tenancy"
)

// tenantIdP is an OpenID Connect provider that says whatever it is told:
// a tenant runs its own, so Core may not believe more than that.
type tenantIdP struct {
	*httptest.Server
	ca     string
	mu     sync.Mutex
	nonce  string
	from   int
	claims map[string]any
}

func newTenantIdP(t *testing.T) *tenantIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k"))
	if err != nil {
		t.Fatal(err)
	}
	p := &tenantIdP{}
	p.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
		case "/token":
			p.mu.Lock()
			defer p.mu.Unlock()
			claims := map[string]any{"iss": p.URL, "aud": "client", "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "nonce": p.nonce}
			for k, v := range p.claims {
				claims[k] = v
			}
			raw, _ := json.Marshal(claims)
			signed, _ := signer.Sign(raw)
			jwt, _ := signed.CompactSerialize()
			json.NewEncoder(w).Encode(map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": jwt})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.Close)
	p.ca = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.Certificate().Raw}))
	return p
}

// through signs in at the provider with claims: it starts at path with c,
// and returns where the browser ends.
func (f tenancyFixture) through(p *tenantIdP, c *http.Client, path string, body any, claims map[string]any) string {
	f.t.Helper()
	if c.Jar == nil {
		c.Jar, _ = cookiejar.New(nil)
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var out struct{ URL string }
	// Everyone comes from an address of their own: sign-ins are counted by it.
	p.from++
	f.decode(f.expect(c, "POST", path, body, map[string]string{"X-Forwarded-For": fmt.Sprintf("198.51.100.%d", p.from)}, 200, ""), &out)
	u, err := url.Parse(out.URL)
	if err != nil || !strings.HasPrefix(out.URL, p.URL) {
		f.t.Fatalf("sent to %s", out.URL)
	}
	p.mu.Lock()
	p.nonce, p.claims = u.Query().Get("nonce"), claims
	p.mu.Unlock()
	back, _ := url.Parse(u.Query().Get("redirect_uri"))
	res, err := c.Get(f.srv.URL + back.Path + "?code=x&state=" + url.QueryEscape(u.Query().Get("state")))
	if err != nil {
		f.t.Fatal(err)
	}
	res.Body.Close()
	return res.Header.Get("Location")
}

// TestTenantSignIn covers a tenant's own identity provider: who may come in,
// as what, and above all what its operator cannot reach with it.
func TestTenantSignIn(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenantsignin", nil)}
	db := f.app.Auth.DB
	nets, err := platform.ParseTrustedProxies([]string{"127.0.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	platform.SetTrustedProxies(nets)
	t.Cleanup(func() { platform.SetTrustedProxies(nil) })
	txt := map[string][]string{}
	var txtMu sync.Mutex
	f.app.Tenancy.LookupTXT = func(_ context.Context, name string) ([]string, error) {
		txtMu.Lock()
		defer txtMu.Unlock()
		return txt[name], nil
	}
	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")
	if _, err := db.Exec(f.ctx, `UPDATE auth_settings SET public_url='https://manage.example.org'`); err != nil {
		t.Fatal(err)
	}
	alpha, bravo := f.createTenant("alpha"), f.createTenant("bravo")
	f.accept(alpha.Invitation.Token, "ann")
	f.accept(bravo.Invitation.Token, "ben")
	ann, ben := f.login("ann", "", 200), f.login("ben", "", 200)
	f.accept(f.invite(ann, "admin"), "adam")
	f.accept(f.invite(ann, "viewer"), "vera")
	adam, vera := f.login("adam", "", 200), f.login("vera", "", 200)
	idp := newTenantIdP(t)

	page := func(c *http.Client) (s tenancy.SignInSettings) {
		t.Helper()
		f.decode(f.expect(c, "GET", "/api/tenant/sign-in", nil, nil, 200, ""), &s)
		return
	}
	if s := page(ann); s.Provider != nil || s.Address != "https://manage.example.org/t/alpha" || !s.CanEdit || page(adam).CanEdit {
		t.Fatalf("%+v", s)
	}
	f.expect(vera, "GET", "/api/tenant/sign-in", nil, nil, 403, "")
	in := map[string]any{"name": "Alpha Account", "kind": "oidc", "issuer": idp.URL, "clientId": "client", "clientSecret": "hidden-client-secret", "ca": idp.ca, "enabled": true, "groupsClaim": "groups", "joinRole": "none", "domainsOnly": true, "version": 0}
	// Only an Owner: an Admin with a provider could sign in as the Owner.
	f.expect(adam, "PUT", "/api/tenant/sign-in/provider", in, nil, 403, "")
	// The provider is on this machine, so Core does not go there until the
	// platform allows it, and says nothing about what answers.
	f.expect(ann, "PUT", "/api/tenant/sign-in/provider", in, nil, 400, "That address is on a private network, which your provider does not allow for sign-in")
	f.expect(ann, "PUT", fmt.Sprintf("/api/tenants/%d/limits", alpha.Tenant.ID), map[string]any{"privateSignIn": true, "version": 0}, nil, 404, "")
	f.expect(f.admin, "PUT", fmt.Sprintf("/api/tenants/%d/limits", alpha.Tenant.ID), map[string]any{"privateSignIn": true, "version": 0}, nil, 200, "")
	body := f.expect(ann, "PUT", "/api/tenant/sign-in/provider", in, nil, 200, "")
	if strings.Contains(string(body), "hidden-client-secret") || strings.Contains(string(body), "BEGIN CERTIFICATE") {
		t.Fatalf("a secret was shown: %s", body)
	}
	id := page(ann).Provider.ID
	start := "/api/auth/providers/" + id + "/start"

	// Nothing of the platform's or of bravo's knows it.
	for _, path := range []string{"/api/authentication/providers", "/api/auth/status"} {
		if b := f.expect(f.admin, "GET", path, nil, nil, 200, ""); strings.Contains(string(b), id) || strings.Contains(string(b), "Alpha Account") {
			t.Fatalf("%s shows alpha's provider: %s", path, b)
		}
	}
	f.expect(f.admin, "POST", "/api/authentication/providers/"+id+"/check", nil, nil, 404, "")
	f.expect(f.admin, "POST", "/api/me/identities/"+id+"/link", nil, nil, 404, "")
	if page(ben).Provider != nil {
		t.Fatal("bravo sees alpha's provider")
	}
	ways := func(slug string) string {
		t.Helper()
		return string(f.expect(anonymous(), "GET", "/api/tenancy/sign-in?tenant="+slug, nil, nil, 200, ""))
	}
	if !strings.Contains(ways("alpha"), id) || ways("bravo") != ways("no-such-tenant") {
		t.Fatalf("%s %s", ways("alpha"), ways("bravo"))
	}

	// The email domain: a record in DNS first.
	refused := func(claims map[string]any, want string) {
		t.Helper()
		if at := f.through(idp, anonymous(), start, nil, claims); at != "/?auth="+want {
			t.Fatalf("%v ended at %s, not %s", claims, at, want)
		}
	}
	fay := map[string]any{"sub": "fay-1", "email": "fay@alpha.example", "email_verified": true, "preferred_username": "ben", "name": "Fay", "groups": []string{"ops"}}
	refused(fay, "email-domain")
	f.expect(adam, "POST", "/api/tenant/sign-in/domains", map[string]string{"domain": "alpha.example"}, nil, 403, "")
	f.expect(ann, "POST", "/api/tenant/sign-in/domains", map[string]string{"domain": "alpha.example"}, nil, 200, "")
	d := page(ann).Domains[0]
	f.expect(ann, "POST", "/api/tenant/sign-in/domains/"+d.ID+"/check", nil, nil, 200, "")
	if d := page(ann).Domains[0]; d.VerifiedAt != nil || d.CheckError == "" {
		t.Fatalf("%+v", d)
	}
	refused(fay, "email-domain")
	txtMu.Lock()
	txt[d.RecordName] = []string{d.RecordValue}
	txtMu.Unlock()
	f.expect(ann, "POST", "/api/tenant/sign-in/domains/"+d.ID+"/check", nil, nil, 200, "")
	if page(ann).Domains[0].VerifiedAt == nil {
		t.Fatal("the record was not accepted")
	}
	// Bravo cannot hold it too, even with a record of its own there.
	f.expect(ben, "POST", "/api/tenant/sign-in/domains", map[string]string{"domain": "alpha.example"}, nil, 200, "")
	bd := page(ben).Domains[0]
	txtMu.Lock()
	txt[bd.RecordName] = append(txt[bd.RecordName], bd.RecordValue)
	txtMu.Unlock()
	f.expect(ben, "POST", "/api/tenant/sign-in/domains/"+bd.ID+"/check", nil, nil, 200, "")
	if page(ben).Domains[0].VerifiedAt != nil {
		t.Fatal("two tenants hold one email domain")
	}
	f.expect(ben, "DELETE", "/api/tenant/sign-in/domains/"+d.ID, nil, nil, 404, "Domain not found")
	route := func(email string) string {
		t.Helper()
		return string(f.expect(anonymous(), "POST", "/api/auth/route", map[string]string{"email": email}, nil, 200, ""))
	}
	if !strings.Contains(route("someone@alpha.example"), id) || strings.Contains(route("someone@bravo.example"), id) {
		t.Fatal("the email domain does not lead to its provider")
	}

	// Invitations only: nobody new joins, whatever the provider says; then
	// anyone with an address there does, as the highest role of their groups.
	refused(fay, "not-provisioned")
	save := func(change map[string]any) {
		t.Helper()
		next := map[string]any{}
		for k, v := range in {
			next[k] = v
		}
		delete(next, "clientSecret")
		delete(next, "ca")
		for k, v := range change {
			next[k] = v
		}
		next["version"] = page(ann).Provider.Version
		f.expect(ann, "PUT", "/api/tenant/sign-in/provider", next, nil, 200, "")
	}
	save(map[string]any{"joinRole": "viewer"})
	f.expect(ann, "PUT", "/api/tenant/sign-in/mappings", map[string]string{"group": "ops", "role": "owner"}, nil, 400, "")
	f.expect(ann, "PUT", "/api/tenant/sign-in/mappings", map[string]string{"group": "ops", "role": "operator"}, nil, 200, "")
	f.expect(ann, "PUT", "/api/tenant/sign-in/mappings", map[string]string{"group": "leads", "role": "admin"}, nil, 200, "")
	fayBrowser := anonymous()
	enter := func(c *http.Client, claims map[string]any) {
		t.Helper()
		if at := f.through(idp, c, start, nil, claims); at != "/?auth=success" {
			t.Fatalf("%v ended at %s", claims, at)
		}
	}
	enter(fayBrowser, fay)
	role := func(c *http.Client) string {
		t.Helper()
		var v struct{ Tenant struct{ Slug, Role string } }
		f.decode(f.expect(c, "GET", "/api/tenant", nil, nil, 200, ""), &v)
		return v.Tenant.Slug + "/" + v.Tenant.Role
	}
	if got := role(fayBrowser); got != "alpha/operator" {
		t.Fatal(got)
	}
	// "ben" is another tenant's person: the name is not taken over.
	var fayID, fayName, fayEmail string
	if err := db.QueryRow(f.ctx, `SELECT u.id::text,u.username,u.email FROM users u JOIN tenant_identities i ON i.user_id=u.id WHERE i.subject='fay-1'`).Scan(&fayID, &fayName, &fayEmail); err != nil || fayName == "ben" || fayEmail != "fay@alpha.example" {
		t.Fatal(fayID, fayName, fayEmail, err)
	}
	fay["groups"] = []string{"ops", "leads"}
	enter(anonymous(), fay)
	if got := role(fayBrowser); got != "alpha/admin" {
		t.Fatal(got)
	}
	fay["groups"] = []string{"other"}
	enter(anonymous(), fay)
	if got := role(fayBrowser); got != "alpha/viewer" {
		t.Fatal("a group taken away left its role: ", got)
	}

	// What the provider's operator cannot do: come in as someone who is not
	// tied to it, by name or by address, or bring its people anywhere else.
	if _, err := db.Exec(f.ctx, `UPDATE users SET email=username||'@alpha.example' WHERE username IN ('ann','ben','vera')`); err != nil {
		t.Fatal(err)
	}
	refused(map[string]any{"sub": "x-1", "email": "ann@alpha.example", "preferred_username": "ann"}, "connect-first")
	c := anonymous()
	enter(c, map[string]any{"sub": "x-2", "email": "ben@alpha.example", "preferred_username": "ben"})
	if me := f.me(c); len(me.Tenants) != 1 || role(c) != "alpha/viewer" {
		t.Fatalf("%+v", me)
	}
	refused(map[string]any{"sub": "x-3", "email": "zed@alpha.example", "email_verified": false}, "email-domain")
	refused(map[string]any{"sub": "x-3", "email": "zed@bravo.example", "email_verified": true}, "email-domain")
	f.expect(f.admin, "POST", fmt.Sprintf("/api/tenants/%d/members", bravo.Tenant.ID), map[string]string{"username": fayName, "role": "viewer"}, nil, 409, "This person signs in through another tenant's own identity provider, so they can be a member of that tenant only")
	f.expect(fayBrowser, "POST", "/api/tenancy/invitations/join", map[string]string{"token": f.invite(ben, "viewer")}, nil, 409, "This person signs in through another tenant's own identity provider, so they can be a member of that tenant only")
	// Even if such a membership existed, the provider opens nothing.
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_members(tenant_id,user_id,role,added_by) VALUES($1,$2::uuid,'viewer','test')`, bravo.Tenant.ID, fayID); err != nil {
		t.Fatal(err)
	}
	refused(fay, "not-provisioned")
	if _, err := db.Exec(f.ctx, `DELETE FROM tenant_members WHERE tenant_id=$1 AND user_id=$2::uuid`, bravo.Tenant.ID, fayID); err != nil {
		t.Fatal(err)
	}

	// Vera connects her account herself, signed in to it; ann's identity
	// cannot be put on two accounts.
	connect := "/api/tenancy/sign-in/connect"
	veraClaims := map[string]any{"sub": "vera-1", "email": "vera@alpha.example"}
	if at := f.through(idp, vera, connect, nil, veraClaims); !strings.HasPrefix(at, "/?auth=linked") {
		t.Fatal(at)
	}
	if at := f.through(idp, ann, connect, nil, veraClaims); strings.HasPrefix(at, "/?auth=linked") {
		t.Fatal("one identity on two accounts")
	}
	f.expect(vera, "POST", connect, nil, nil, 409, "Your account is already connected")
	f.expect(ben, "POST", connect, nil, nil, 409, "")

	// Requiring the provider: a test or a sign-in must have worked, Owners
	// keep their password, and a password session of a member stops.
	f.expect(ann, "PUT", "/api/tenant/sign-in/required", map[string]bool{"required": true}, nil, 200, "")
	f.expect(vera, "GET", "/api/tenant", nil, nil, 403, "")
	f.expect(ann, "GET", "/api/tenant", nil, nil, 200, "")
	veraNow := anonymous()
	enter(veraNow, veraClaims)
	if got := role(veraNow); got != "alpha/viewer" {
		t.Fatal(got)
	}
	off := map[string]any{}
	for k, v := range in {
		off[k] = v
	}
	off["enabled"], off["version"] = false, page(ann).Provider.Version
	f.expect(ann, "PUT", "/api/tenant/sign-in/provider", off, nil, 409, "Members must sign in with this provider; turn platform sign-in on first")
	f.expect(ann, "DELETE", "/api/tenant/sign-in/provider", nil, nil, 409, "")
	f.expect(ann, "PUT", "/api/tenant/sign-in/required", map[string]bool{"required": false}, nil, 200, "")
	f.expect(vera, "GET", "/api/tenant", nil, nil, 200, "")

	// An Owner's test signs nobody in and shows what would happen.
	if at := f.through(idp, ann, "/api/tenant/sign-in/test", nil, map[string]any{"sub": "new", "email": "new@alpha.example", "groups": []string{"leads"}}); !strings.HasPrefix(at, "/?auth=tested") {
		t.Fatal(at)
	}
	if got := page(ann).Provider.Health.Test; got == nil || !got.OK || got.Role != "admin" || !got.Allowed || got.By != "ann" {
		t.Fatalf("%+v", got)
	}

	// An invitation accepted through the provider gives its role.
	token := f.invite(ann, "billing")
	ivy := anonymous()
	if at := f.through(idp, ivy, "/api/tenancy/invitations/sign-in", map[string]string{"token": token}, map[string]any{"sub": "ivy-1", "email": "ivy@alpha.example"}); at != "/?auth=success" || role(ivy) != "alpha/billing" {
		t.Fatal(at)
	}
	f.expect(anonymous(), "POST", "/api/tenancy/invitations/sign-in", map[string]string{"token": token}, nil, 404, "")

	// A removed member does not come back by signing in, and their session
	// ends; removing the provider ends every session it began.
	f.expect(ann, "DELETE", "/api/tenant/members/"+f.memberID(alpha.Tenant.ID, "vera"), nil, nil, 200, "")
	refused(veraClaims, "not-provisioned")
	f.expect(ivy, "GET", "/api/tenant", nil, nil, 200, "")
	f.expect(ann, "DELETE", "/api/tenant/sign-in/provider", nil, nil, 200, "")
	f.expect(ivy, "GET", "/api/tenant", nil, nil, 401, "")
	f.expect(anonymous(), "POST", start, nil, nil, 404, "")

	// Seven days without the record and the domain stops counting.
	txtMu.Lock()
	delete(txt, d.RecordName)
	txtMu.Unlock()
	now := time.Now()
	for _, days := range []int{2, 4, 10} {
		if err := f.app.Tenancy.RecheckEmailDomains(f.ctx, now.AddDate(0, 0, days)); err != nil {
			t.Fatal(err)
		}
		if held := page(ann).Domains[0].VerifiedAt != nil; held != (days < 9) {
			t.Fatalf("after %d days verified is %v", days, held)
		}
	}
	// Both trails say who came in.
	for _, who := range []int64{1, alpha.Tenant.ID} {
		var n int
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE tenant_id=$1 AND action='tenancy.sign-in.join'`, who).Scan(&n); err != nil || n != 4 {
			t.Fatalf("tenant %d has %d entries (%v)", who, n, err)
		}
	}
}

// tenantSAML is a SAML identity provider that knows Core by the metadata it
// serves.
type tenantSAML struct {
	core    string
	session saml.Session
}

func (p *tenantSAML) GetSession(http.ResponseWriter, *http.Request, *saml.IdpAuthnRequest) *saml.Session {
	s := p.session
	s.ID, s.CreateTime, s.ExpireTime, s.Index = "s", time.Now(), time.Now().Add(time.Hour), "1"
	return &s
}

func (p *tenantSAML) GetServiceProvider(r *http.Request, id string) (*saml.EntityDescriptor, error) {
	u, err := url.Parse(id)
	if err != nil {
		return nil, os.ErrNotExist
	}
	res, err := http.Get(p.core + u.Path)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var ed saml.EntityDescriptor
	return &ed, xml.NewDecoder(res.Body).Decode(&ed)
}

// TestTenantSignInSAML signs a person in through a tenant's SAML provider,
// once per assertion, in the browser that asked.
func TestTenantSignInSAML(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenantsaml", nil)}
	db := f.app.Auth.DB
	var settings struct{ Version int }
	f.decode(f.expect(f.admin, "GET", "/api/tenancy/settings", nil, nil, 200, ""), &settings)
	f.expect(f.admin, "PUT", "/api/tenancy/settings", map[string]any{"enabled": true, "version": settings.Version}, nil, 200, "")
	if _, err := db.Exec(f.ctx, `UPDATE auth_settings SET public_url='https://manage.example.org'`); err != nil {
		t.Fatal(err)
	}
	alpha := f.createTenant("alpha")
	f.accept(alpha.Invitation.Token, "ann")
	ann := f.login("ann", "", 200)

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	people := &tenantSAML{core: f.srv.URL, session: saml.Session{NameID: "sam-1", NameIDFormat: string(saml.PersistentNameIDFormat), UserName: "sam", UserEmail: "sam@alpha.example", Groups: []string{"ops"}}}
	idp := &saml.IdentityProvider{Key: key, Certificate: cert, ServiceProviderProvider: people, SessionProvider: people}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { idp.ServeSSO(w, r) }))
	defer srv.Close()
	meta, _ := url.Parse(srv.URL + "/metadata")
	sso, _ := url.Parse(srv.URL + "/sso")
	idp.MetadataURL, idp.SSOURL = *meta, *sso
	metadata, _ := xml.Marshal(idp.Metadata())

	in := map[string]any{"name": "Alpha", "kind": "saml", "metadata": string(metadata), "enabled": true, "groupsClaim": "eduPersonAffiliation", "joinRole": "viewer", "domainsOnly": false, "version": 0}
	var page tenancy.SignInSettings
	f.decode(f.expect(ann, "PUT", "/api/tenant/sign-in/provider", in, nil, 200, ""), &page)
	if page.Provider.Issuer != srv.URL+"/metadata" || !strings.HasSuffix(page.Provider.RedirectURL, "/acs") || page.Provider.MetadataURL == "" {
		t.Fatalf("%+v", page.Provider)
	}
	f.expect(ann, "PUT", "/api/tenant/sign-in/mappings", map[string]string{"group": "ops", "role": "operator"}, nil, 200, "")
	c := anonymous()
	c.Jar, _ = cookiejar.New(nil)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var out struct{ URL string }
	f.decode(f.expect(c, "POST", "/api/auth/providers/"+page.Provider.ID+"/start", nil, nil, 200, ""), &out)
	res, err := http.Get(out.URL)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	for _, m := range regexp.MustCompile(`name="(SAMLResponse|RelayState)" value="([^"]*)"`).FindAllStringSubmatch(string(raw), -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	post := func() string {
		t.Helper()
		// The provider's page posts it: no cookie of ours comes along.
		other := anonymous()
		other.CheckRedirect = c.CheckRedirect
		res, err := other.PostForm(f.srv.URL+"/auth/saml/"+page.Provider.ID+"/acs", form)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.Header.Get("Location")
	}
	at := post()
	if !strings.Contains(at, "/finish?r=") {
		t.Fatal(at)
	}
	if again := post(); strings.Contains(again, "/finish") {
		t.Fatal("an assertion was accepted twice")
	}
	res, err = c.Get(f.srv.URL + at)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := res.Header.Get("Location"); got != "/?auth=success" {
		t.Fatal(got)
	}
	var v struct{ Tenant struct{ Slug, Role string } }
	if f.decode(f.expect(c, "GET", "/api/tenant", nil, nil, 200, ""), &v); v.Tenant.Slug != "alpha" || v.Tenant.Role != "operator" {
		t.Fatalf("%+v", v)
	}
}

// tenantSignIn is the isolation suite's part: alpha's Sign-In page never
// shows or changes bravo's.
func (f tenancyFixture) tenantSignIn(cover func(...string), clean func(string, string, []byte), ann, vera, ben *http.Client) {
	t := f.t
	cover("GET /api/tenant/sign-in", "PUT /api/tenant/sign-in/provider", "DELETE /api/tenant/sign-in/provider", "PUT /api/tenant/sign-in/required", "POST /api/tenant/sign-in/test",
		"PUT /api/tenant/sign-in/mappings", "DELETE /api/tenant/sign-in/mappings/{id}", "POST /api/tenant/sign-in/domains", "POST /api/tenant/sign-in/domains/{id}/check", "DELETE /api/tenant/sign-in/domains/{id}")
	var s tenancy.SignInSettings
	f.decode(f.expect(ben, "PUT", "/api/tenant/sign-in/mappings", map[string]string{"group": "bravo-secret group", "role": "viewer"}, nil, 200, ""), &s)
	f.decode(f.expect(ben, "POST", "/api/tenant/sign-in/domains", map[string]string{"domain": "bravo-secret.example"}, nil, 200, ""), &s)
	clean("alpha", "GET /api/tenant/sign-in", f.expect(ann, "GET", "/api/tenant/sign-in", nil, nil, 200, ""))
	f.expect(vera, "GET", "/api/tenant/sign-in", nil, nil, 403, "")
	f.expect(ann, "DELETE", "/api/tenant/sign-in/mappings/"+s.Mappings[0].ID, nil, nil, 404, "Mapping not found")
	f.expect(ann, "DELETE", "/api/tenant/sign-in/domains/"+s.Domains[0].ID, nil, nil, 404, "Domain not found")
	f.expect(ann, "POST", "/api/tenant/sign-in/domains/"+s.Domains[0].ID+"/check", nil, nil, 404, "Domain not found")
	for _, c := range []*http.Client{ann, vera} {
		f.expect(c, "POST", "/api/tenant/sign-in/test", nil, nil, map[bool]int{true: 404, false: 403}[c == ann], "")
	}
	f.expect(ann, "DELETE", "/api/tenant/sign-in/provider", nil, nil, 404, "There is no identity provider")
	f.expect(ann, "PUT", "/api/tenant/sign-in/required", map[string]bool{"required": true}, nil, 409, "Turn your identity provider on and test it first")
	f.expect(vera, "PUT", "/api/tenant/sign-in/provider", map[string]any{"name": "x", "kind": "oidc", "joinRole": "none", "version": 0}, nil, 403, "")
	f.decode(f.expect(ben, "GET", "/api/tenant/sign-in", nil, nil, 200, ""), &s)
	if len(s.Mappings) != 1 || len(s.Domains) != 1 {
		t.Fatalf("bravo's settings changed: %+v", s)
	}
}
