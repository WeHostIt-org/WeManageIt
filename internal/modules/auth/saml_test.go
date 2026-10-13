package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/xml"
	"html"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crewjam/saml"
)

// testIdP is a SAML identity provider built on crewjam/saml's own
// IdentityProvider, so the service provider is tested against a real
// implementation of the protocol, not hand-written XML.
type testIdP struct {
	t       *testing.T
	f       authFixture
	server  *httptest.Server
	mu      sync.Mutex
	idp     *saml.IdentityProvider
	session saml.Session
}

func newKeyPair(t *testing.T, name string) (*rsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return key, cert
}

func newTestIdP(t *testing.T, f authFixture) *testIdP {
	t.Helper()
	ti := &testIdP{t: t, f: f}
	ti.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ti.mu.Lock()
		idp := ti.idp
		ti.mu.Unlock()
		switch r.URL.Path {
		case "/metadata":
			b, _ := xml.Marshal(idp.Metadata())
			w.Write(b)
		case "/sso":
			idp.ServeSSO(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ti.server.Close)
	ti.rotate("idp-1")
	return ti
}

// rotate gives the identity provider a new signing key.
func (ti *testIdP) rotate(name string) {
	key, cert := newKeyPair(ti.t, name)
	metadata, _ := url.Parse(ti.server.URL + "/metadata")
	sso, _ := url.Parse(ti.server.URL + "/sso")
	ti.mu.Lock()
	defer ti.mu.Unlock()
	ti.idp = &saml.IdentityProvider{Key: key, Certificate: cert, MetadataURL: *metadata, SSOURL: *sso, ServiceProviderProvider: ti, SessionProvider: ti}
}

func (ti *testIdP) GetSession(w http.ResponseWriter, r *http.Request, req *saml.IdpAuthnRequest) *saml.Session {
	ti.mu.Lock()
	defer ti.mu.Unlock()
	s := ti.session
	s.ID, s.CreateTime, s.ExpireTime, s.Index = "s-"+s.NameID, time.Now(), time.Now().Add(time.Hour), "idx-1"
	return &s
}

// GetServiceProvider reads the service provider's own metadata endpoint.
func (ti *testIdP) GetServiceProvider(r *http.Request, id string) (*saml.EntityDescriptor, error) {
	u, err := url.Parse(id)
	if err != nil {
		return nil, os.ErrNotExist
	}
	req := httptest.NewRequest("GET", u.Path, nil)
	w := httptest.NewRecorder()
	ti.f.handler.ServeHTTP(w, req)
	if w.Code != 200 {
		return nil, os.ErrNotExist
	}
	var ed saml.EntityDescriptor
	if err := xml.Unmarshal(w.Body.Bytes(), &ed); err != nil {
		return nil, os.ErrNotExist
	}
	return &ed, nil
}

var hiddenInput = regexp.MustCompile(`name="(SAMLResponse|RelayState)" value="([^"]*)"`)

// login starts a sign-in, lets the identity provider answer it, and
// returns the posted form and the browser's sign-in cookie.
func (ti *testIdP) login(t *testing.T, providerID, nameID string, groups []string) (url.Values, *http.Cookie) {
	t.Helper()
	ti.mu.Lock()
	ti.session = saml.Session{NameID: nameID, NameIDFormat: string(saml.PersistentNameIDFormat), UserName: nameID, UserEmail: nameID + "@example.org", Groups: groups}
	ti.mu.Unlock()
	start := ti.f.call(t, "POST", "/api/auth/providers/"+providerID+"/start", nil, nil, 200)
	cookie := findCookie(t, start, "wmi_oauth")
	target := decode[map[string]string](t, start)["url"]
	res, err := http.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(res.Body)
	form := url.Values{}
	for _, m := range hiddenInput.FindAllStringSubmatch(buf.String(), -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	if form.Get("SAMLResponse") == "" {
		t.Fatalf("no SAML response: %d %s", res.StatusCode, buf.String())
	}
	return form, cookie
}

// post sends a form to the assertion consumer service and returns where
// it redirects.
func (f authFixture) post(t *testing.T, providerID string, form url.Values) string {
	t.Helper()
	r := httptest.NewRequest("POST", "/auth/saml/"+providerID+"/acs", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatalf("ACS answered %d", w.Code)
	}
	return w.Header().Get("Location")
}

// finish follows the redirect to the finish step in a browser with the
// sign-in cookie (or none).
func (f authFixture) finish(t *testing.T, location string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", location, nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func TestSAMLSignIn(t *testing.T) {
	f := fixture(t)
	f.call(t, "PUT", "/api/authentication/settings", AuthSettings{PublicURL: "https://manage.example.org", Registration: false, Approval: false}, f.admin, 200)
	ti := newTestIdP(t, f)
	f.call(t, "POST", "/api/authentication/providers", map[string]any{"name": "Broken", "kind": "saml", "samlMetadata": "<nope/>"}, f.admin, 400)
	p := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", map[string]any{"name": "Shibboleth", "kind": "saml", "enabled": true,
		"samlMetadataUrl": ti.server.URL + "/metadata", "directory": map[string]string{"groups": "eduPersonAffiliation"}, "policy": map[string]any{"provisioning": "jit"}}, f.admin, 200))
	if p.SAML == nil || p.Issuer != ti.server.URL+"/metadata" || !strings.HasSuffix(p.ClientID, "/auth/saml/"+p.ID+"/metadata") || len(p.SAML.Certificates) != 1 || p.SAML.ACSURL != "https://manage.example.org/auth/saml/"+p.ID+"/acs" {
		t.Fatalf("%+v %+v", p, p.SAML)
	}
	f.call(t, "POST", "/api/authentication/mappings", MappingInput{ProviderID: p.ID, Group: "staff", Role: "operator"}, f.admin, 200)

	// A full sign-in: provisioned, groups mapped, signed in.
	form, cookie := ti.login(t, p.ID, "alice", []string{"staff"})
	location := f.post(t, p.ID, form)
	if !strings.HasPrefix(location, "/auth/saml/"+p.ID+"/finish?r=") {
		t.Fatal(location)
	}
	// Posting the same response again is refused: each assertion once.
	if again := f.post(t, p.ID, form); again != "/?auth=failed" {
		t.Fatalf("replayed assertion accepted: %s", again)
	}
	// Finishing in another browser (no sign-in cookie) is refused.
	if w := f.finish(t, location, nil); w.Header().Get("Location") != "/?auth=failed" {
		t.Fatal(w.Header().Get("Location"))
	}
	form, cookie = ti.login(t, p.ID, "alice", []string{"staff"})
	w := f.finish(t, f.post(t, p.ID, form), cookie)
	if w.Header().Get("Location") != "/?auth=success" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Location"))
	}
	session := findCookie(t, w, "wmi_session")
	me := f.me(t, session)
	if me["role"] != "operator" {
		t.Fatal(me)
	}
	// The second sign-in lands on the same account; leaving the group
	// withdraws the role it mapped.
	form, cookie = ti.login(t, p.ID, "alice", []string{"contractors"})
	w = f.finish(t, f.post(t, p.ID, form), cookie)
	if again := f.me(t, findCookie(t, w, "wmi_session")); again["id"] != me["id"] || again["role"] != "viewer" {
		t.Fatalf("%v %v", me, again)
	}

	// Tampering breaks the signature.
	form, cookie = ti.login(t, p.ID, "mallory", nil)
	raw, _ := base64.StdEncoding.DecodeString(form.Get("SAMLResponse"))
	tampered := strings.Replace(string(raw), ">mallory<", ">alice<", 1)
	if tampered == string(raw) {
		// The assertion is encrypted to the service provider: change its
		// ciphertext instead.
		at := strings.LastIndex(tampered, "CipherValue>") + len("CipherValue>") + 10
		if at < 20 {
			t.Fatal("neither a NameID nor ciphertext in the response")
		}
		b := []byte(tampered)
		b[at] = map[bool]byte{true: 'A', false: 'B'}[b[at] != 'A']
		tampered = string(b)
	}
	form.Set("SAMLResponse", base64.StdEncoding.EncodeToString([]byte(tampered)))
	if loc := f.post(t, p.ID, form); loc != "/?auth=failed" {
		t.Fatalf("tampered response accepted: %s", loc)
	}
	// An unsolicited response (no sign-in started here) is refused.
	form, _ = ti.login(t, p.ID, "bob", nil)
	form.Set("RelayState", "")
	if loc := f.post(t, p.ID, form); loc != "/?auth=failed" {
		t.Fatal(loc)
	}
	// A response for another service provider is refused.
	other := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers", map[string]any{"name": "Other SP", "kind": "saml", "enabled": true,
		"samlMetadataUrl": ti.server.URL + "/metadata", "policy": map[string]any{"provisioning": "jit"}}, f.admin, 200))
	form, _ = ti.login(t, other.ID, "carol", nil)
	if loc := f.post(t, p.ID, form); loc != "/?auth=failed" {
		t.Fatal(loc)
	}

	// The identity provider rotates its key: the cached metadata no longer
	// verifies until it is fetched again.
	ti.rotate("idp-2")
	form, cookie = ti.login(t, p.ID, "alice", nil)
	if loc := f.post(t, p.ID, form); loc != "/?auth=failed" {
		t.Fatal(loc)
	}
	refreshed := decode[Provider](t, f.call(t, "POST", "/api/authentication/providers/"+p.ID+"/saml/refresh", nil, f.admin, 200))
	if len(refreshed.SAML.Certificates) != 1 || !strings.Contains(refreshed.SAML.Certificates[0].Subject, "idp-2") {
		t.Fatalf("%+v", refreshed.SAML)
	}
	form, cookie = ti.login(t, p.ID, "alice", nil)
	if w = f.finish(t, f.post(t, p.ID, form), cookie); w.Header().Get("Location") != "/?auth=success" {
		t.Fatal(w.Header().Get("Location"))
	}
	// The service provider publishes its metadata for the identity provider.
	md := httptest.NewRecorder()
	f.handler.ServeHTTP(md, httptest.NewRequest("GET", "/auth/saml/"+p.ID+"/metadata", nil))
	if md.Code != 200 || !strings.Contains(md.Body.String(), "AssertionConsumerService") {
		t.Fatal(md.Body.String())
	}
	// A provider's identity namespace never changes.
	refreshed.Issuer = "https://elsewhere.example.org"
	f.call(t, "PUT", "/api/authentication/providers/"+p.ID, providerInput{Provider: refreshed}, f.admin, 409)
}
