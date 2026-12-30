package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/crewjam/saml"
	"wemanageit/internal/platform"
)

// SAML 2.0 sign-in (WMI-0935) uses crewjam/saml for the protocol: signed
// AuthnRequests over the redirect binding, and responses over the POST
// binding whose signature (on the response or the assertion), issuer,
// audience, destination, InResponseTo and time conditions it validates
// against the identity provider's metadata. On top of that:
//
//   - every assertion ID is accepted once (auth_saml_assertions, kept until
//     its NotOnOrAfter), so a captured response cannot be replayed;
//   - IdP-initiated sign-in is off: a response must answer a request this
//     browser started;
//   - the browser is bound to the sign-in it started: the identity
//     provider posts across sites, which carries no SameSite cookies, so the
//     ACS validates and stores the result, then redirects to a same-site
//     finish step that checks the sign-in cookie;
//   - metadata is fetched again daily when it comes from a URL (and on
//     demand), so the identity provider can publish a new signing
//     certificate beside the old one and switch over; expiring
//     certificates raise provider warnings.
//
// After that, a SAML sign-in is a provider sign-in like any other:
// tenants, invitations, provisioning, SCIM linking, role mappings (groups
// from an attribute), SSO enforcement and assurance (AuthnContextClassRef
// as acr, trusted only by the provider's policy) are shared with OIDC.

const samlSchema = `
CREATE TABLE IF NOT EXISTS auth_saml_assertions(provider_id uuid NOT NULL REFERENCES auth_providers(id) ON DELETE CASCADE,assertion_id text NOT NULL,expires_at timestamptz NOT NULL,PRIMARY KEY(provider_id,assertion_id));
CREATE INDEX IF NOT EXISTS auth_saml_assertions_expiry ON auth_saml_assertions(expires_at);
`

// SAMLInfo describes a SAML provider's service provider and its identity
// provider's signing certificates.
type SAMLInfo struct {
	EntityID     string     `json:"entityId"`
	MetadataURL  string     `json:"metadataUrl"`
	ACSURL       string     `json:"acsUrl"`
	IdPEntityID  string     `json:"idpEntityId"`
	IdPSSOURL    string     `json:"idpSsoUrl"`
	Certificates []SAMLCert `json:"certificates"`
	// MetadataFrom is the URL its metadata is fetched from, or empty when
	// it was pasted.
	MetadataFrom string     `json:"metadataFrom"`
	FetchedAt    *time.Time `json:"fetchedAt"`
}

// SAMLCert is an identity provider signing certificate.
type SAMLCert struct {
	Subject  string    `json:"subject"`
	NotAfter time.Time `json:"notAfter"`
}

// parseMetadata reads identity provider metadata (an EntityDescriptor, or
// an EntitiesDescriptor holding one).
func parseMetadata(raw string) (*saml.EntityDescriptor, error) {
	var ed saml.EntityDescriptor
	if err := xml.Unmarshal([]byte(raw), &ed); err == nil && len(ed.IDPSSODescriptors) > 0 {
		return &ed, nil
	}
	var set saml.EntitiesDescriptor
	if err := xml.Unmarshal([]byte(raw), &set); err == nil {
		for i := range set.EntityDescriptors {
			if len(set.EntityDescriptors[i].IDPSSODescriptors) > 0 {
				return &set.EntityDescriptors[i], nil
			}
		}
	}
	return nil, errors.New("The metadata has no identity provider (IDPSSODescriptor)")
}

// idpCertificates lists the signing certificates in metadata.
func idpCertificates(ed *saml.EntityDescriptor) []SAMLCert {
	out := []SAMLCert{}
	for _, d := range ed.IDPSSODescriptors {
		for _, kd := range d.KeyDescriptors {
			if kd.Use != "" && kd.Use != "signing" {
				continue
			}
			for _, c := range kd.KeyInfo.X509Data.X509Certificates {
				cert, err := parseCertData(c.Data)
				if err == nil {
					out = append(out, SAMLCert{Subject: cert.Subject.String(), NotAfter: cert.NotAfter})
				}
			}
		}
	}
	return out
}

func parseCertData(data string) (*x509.Certificate, error) {
	clean := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, data)
	der, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// fetchMetadata downloads metadata over HTTPS (or loopback HTTP, for
// testing).
func fetchMetadata(ctx context.Context, raw string) (string, error) {
	if !trustedURL(raw) {
		return "", errors.New("The metadata URL must be https")
	}
	return metadataBody(ctx, metadataClient(15*time.Second), raw)
}

func metadataBody(ctx context.Context, client *http.Client, raw string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Could not fetch the metadata: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("The metadata URL answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	return string(b), err
}

// newSPKey makes the service provider's signing key and a self-signed
// certificate valid for five years.
func newSPKey(entityID string) (string, string, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: truncate("WeManageIt SAML "+entityID, 64)}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(5, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return string(keyPEM), string(certPEM), nil
}

// prepareSAML validates a SAML provider's input and fills in its
// metadata, identities and service provider key.
func (m *Module) prepareSAML(ctx context.Context, in *providerInput, secret *providerSecret) error {
	if in.ID == "" {
		in.ID = platform.ID()
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return err
	}
	metadataURL, metadata := strings.TrimSpace(in.SAMLMetadataURL), strings.TrimSpace(in.SAMLMetadata)
	switch {
	case metadata != "":
		secret.SAMLMetadataURL, secret.SAMLMetadata, secret.SAMLFetched = "", metadata, time.Time{}
	case metadataURL != "":
		body, err := fetchMetadata(ctx, metadataURL)
		if err != nil {
			return err
		}
		secret.SAMLMetadataURL, secret.SAMLMetadata, secret.SAMLFetched = metadataURL, body, time.Now()
	}
	if secret.SAMLMetadata == "" {
		return errors.New("Give the identity provider's metadata, pasted or as a URL")
	}
	ed, err := parseMetadata(secret.SAMLMetadata)
	if err != nil {
		return err
	}
	if len(idpCertificates(ed)) == 0 {
		return errors.New("The metadata has no signing certificate")
	}
	if in.Issuer == "" {
		in.Issuer = ed.EntityID
	}
	if in.Issuer != ed.EntityID {
		return errors.New("The issuer must be the metadata's entityID, " + ed.EntityID)
	}
	if in.ClientID == "" {
		if !validOrigin(settings.PublicURL) {
			return errors.New("Set the public address under Authentication first: the service provider's identity is made from it")
		}
		in.ClientID = settings.PublicURL + "/auth/saml/" + in.ID + "/metadata"
	}
	if secret.SAMLKey == "" {
		if secret.SAMLKey, secret.SAMLCert, err = newSPKey(in.ClientID); err != nil {
			return err
		}
	}
	return nil
}

// serviceProvider builds the crewjam service provider for a provider.
func (m *Module) serviceProvider(ctx context.Context, p Provider, s providerSecret) (*saml.ServiceProvider, error) {
	settings, err := m.settings(ctx)
	if err != nil || !validOrigin(settings.PublicURL) {
		return nil, errors.New("Set the public address under Authentication first")
	}
	ed, err := parseMetadata(s.SAMLMetadata)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode([]byte(s.SAMLKey))
	certBlock, _ := pem.Decode([]byte(s.SAMLCert))
	if block == nil || certBlock == nil {
		return nil, errors.New("The service provider key is missing")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, err
	}
	base := settings.PublicURL + "/auth/saml/" + p.ID
	metadataURL, _ := url.Parse(base + "/metadata")
	acs, _ := url.Parse(base + "/acs")
	sp := &saml.ServiceProvider{
		EntityID: p.ClientID, Key: key, Certificate: cert, MetadataURL: *metadataURL, AcsURL: *acs, IDPMetadata: ed,
		AuthnNameIDFormat: saml.UnspecifiedNameIDFormat, AllowIDPInitiated: false,
		SignatureMethod: "http://www.w3.org/2001/04/xmldsig-more#rsa-sha256",
	}
	return sp, nil
}

// refreshMetadata fetches a URL-sourced provider's metadata again when it
// is a day old, so certificate rotations are picked up. Failures keep the
// metadata it has.
func (m *Module) refreshMetadata(ctx context.Context, p Provider, s providerSecret, force bool) (providerSecret, error) {
	if s.SAMLMetadataURL == "" || (!force && time.Since(s.SAMLFetched) < 24*time.Hour) {
		return s, nil
	}
	body, err := metadataFor(ctx, p, s, s.SAMLMetadataURL)
	if err == nil {
		var ed *saml.EntityDescriptor
		if ed, err = parseMetadata(body); err == nil && ed.EntityID != p.Issuer {
			err = errors.New("The metadata now names another entityID; check the provider")
		}
	}
	if err != nil {
		m.recordHealth(ctx, p.ID, false, "SAML metadata refresh failed: "+truncate(err.Error(), 200))
		return s, err
	}
	s.SAMLMetadata, s.SAMLFetched = body, time.Now()
	stored := s
	raw, _ := json.Marshal(stored)
	if p.own != nil {
		return s, m.ofTenants().SignInSecret(ctx, p.ID, m.Vault.Seal(string(raw)))
	}
	_, err = m.DB.Exec(ctx, `UPDATE auth_providers SET secret=$2 WHERE id=$1`, p.ID, m.Vault.Seal(string(raw)))
	return s, err
}

func (m *Module) refreshSAML(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil || p.Kind != "saml" {
		platform.Error(w, 404, "SAML provider not found")
		return
	}
	if s.SAMLMetadataURL == "" {
		platform.Error(w, 409, "This provider's metadata was pasted; paste the new metadata in its settings")
		return
	}
	if _, err = m.refreshMetadata(r.Context(), p, s, true); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "auth.provider.saml.refresh", p.ID, "success")
	p, _, _ = m.provider(r.Context(), p.ID)
	platform.JSON(w, 200, p)
}

// samlInfo describes a SAML provider for its page.
func (m *Module) samlInfo(ctx context.Context, p Provider, s providerSecret) *SAMLInfo {
	settings, _ := m.settings(ctx)
	base := settings.PublicURL + "/auth/saml/" + p.ID
	info := &SAMLInfo{EntityID: p.ClientID, MetadataURL: base + "/metadata", ACSURL: base + "/acs", Certificates: []SAMLCert{}, MetadataFrom: s.SAMLMetadataURL}
	if !s.SAMLFetched.IsZero() {
		at := s.SAMLFetched
		info.FetchedAt = &at
	}
	if ed, err := parseMetadata(s.SAMLMetadata); err == nil {
		info.IdPEntityID = ed.EntityID
		info.Certificates = idpCertificates(ed)
		for _, d := range ed.IDPSSODescriptors {
			for _, sso := range d.SingleSignOnServices {
				if sso.Binding == saml.HTTPRedirectBinding {
					info.IdPSSOURL = sso.Location
				}
			}
		}
	}
	return info
}

// samlWarnings flags signing certificates that expire soon, or that all
// expired.
func samlWarnings(info *SAMLInfo, now time.Time) []string {
	if info == nil {
		return nil
	}
	out := []string{}
	valid := false
	for _, c := range info.Certificates {
		days := int(c.NotAfter.Sub(now).Hours() / 24)
		switch {
		case days < 0:
			out = append(out, "An identity provider signing certificate expired on "+c.NotAfter.Format("2006-01-02"))
		case days <= 30:
			out = append(out, fmt.Sprintf("An identity provider signing certificate expires in %d days; make sure the metadata has its replacement", days))
			valid = true
		default:
			valid = true
		}
	}
	if !valid {
		out = append(out, "The identity provider has no valid signing certificate; sign-ins will fail")
	}
	return out
}

// startSAML begins a SAML sign-in: the request's ID goes into the flow,
// so only a response to it is accepted.
func (m *Module) startSAML(w http.ResponseWriter, r *http.Request, p Provider, s providerSecret, flow oauthFlow, user string) {
	s, _ = m.refreshMetadata(r.Context(), p, s, false)
	sp, err := m.serviceProvider(r.Context(), p, s)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sso := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)
	if sso == "" {
		platform.Error(w, 400, "The identity provider offers no HTTP-Redirect sign-in")
		return
	}
	req, err := sp.MakeAuthenticationRequest(sso, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		platform.Error(w, 500, "Could not start sign-in")
		return
	}
	flow.Nonce = req.ID
	if flow.Link {
		// Linking always asks who you are (see authURL).
		force := true
		req.ForceAuthn = &force
	}
	state, err := m.challenge(r.Context(), user, "oauth", flow)
	if err != nil {
		platform.Error(w, 500, "Could not start sign-in")
		return
	}
	redirect, err := req.Redirect(state, sp)
	if err != nil {
		platform.Error(w, 500, "Could not start sign-in")
		return
	}
	m.cookie(w, "wmi_oauth", state, 300, true)
	platform.JSON(w, 200, map[string]string{"url": redirect.String()})
}

func (m *Module) samlMetadata(w http.ResponseWriter, r *http.Request) {
	p, s, err := m.signInProvider(r.Context(), r.PathValue("id"))
	if err != nil || p.Kind != "saml" {
		http.NotFound(w, r)
		return
	}
	sp, err := m.serviceProvider(r.Context(), p, s)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	b, err := xml.MarshalIndent(sp.Metadata(), "", "  ")
	if err != nil {
		http.Error(w, "metadata unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, _ = w.Write(append([]byte(xml.Header), b...))
}

// samlResult is a validated response waiting for its browser.
type samlResult struct {
	State   string
	Subject string
	Claims  map[string]any
	Failure string
}

// samlACS validates a response posted by the identity provider. The
// browser is checked at the finish step, which this redirects to.
func (m *Module) samlACS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/?auth=failed", 303)
		return
	}
	id := r.PathValue("id")
	state := r.PostForm.Get("RelayState")
	reject := func(reason string) {
		m.recordHealth(r.Context(), id, false, reason)
		platform.Audit(m.DB, r, "auth.sso", id, "failed: "+reason)
		http.Redirect(w, r, "/?auth=failed", 303)
	}
	var flow oauthFlow
	if _, err := m.readChallenge(r.Context(), state, "oauth", &flow, false); err != nil || flow.ProviderID != id {
		reject("SAML response without a sign-in this site started (IdP-initiated sign-in is off)")
		return
	}
	p, s, err := m.signInProvider(r.Context(), id)
	if err != nil || p.Kind != "saml" || (!p.Enabled && !flow.Test) || p.Version != flow.Version {
		reject("SAML provider unavailable")
		return
	}
	sp, err := m.serviceProvider(r.Context(), p, s)
	if err != nil {
		reject(err.Error())
		return
	}
	result := samlResult{State: state, Claims: map[string]any{}}
	assertion, err := sp.ParseResponse(r, []string{flow.Nonce})
	if err != nil {
		reason := "The SAML response did not validate"
		var invalid *saml.InvalidResponseError
		if errors.As(err, &invalid) && invalid.PrivateErr != nil {
			reason += ": " + truncate(invalid.PrivateErr.Error(), 200)
		}
		if !flow.Test {
			reject(reason)
			return
		}
		result.Failure = reason
	} else {
		result.Subject, result.Claims, err = m.acceptAssertion(r.Context(), p, assertion)
		if err != nil {
			if !flow.Test {
				reject(err.Error())
				return
			}
			result.Failure = err.Error()
		}
	}
	token, err := m.challenge(r.Context(), "", "saml-result", result)
	if err != nil {
		reject("Could not store the SAML result")
		return
	}
	http.Redirect(w, r, "/auth/saml/"+id+"/finish?r="+url.QueryEscape(token), 303)
}

// acceptAssertion records an assertion as used and reads its subject and
// attributes.
func (m *Module) acceptAssertion(ctx context.Context, p Provider, a *saml.Assertion) (string, map[string]any, error) {
	if a.ID == "" {
		return "", nil, errors.New("The assertion has no ID")
	}
	expires := time.Now().Add(time.Hour)
	if a.Conditions != nil && !a.Conditions.NotOnOrAfter.IsZero() {
		expires = a.Conditions.NotOnOrAfter.Add(5 * time.Minute)
	}
	if p.own != nil {
		fresh, err := m.ofTenants().SignInAssertion(ctx, p.ID, a.ID, expires)
		if err != nil {
			return "", nil, err
		}
		if !fresh {
			return "", nil, errors.New("This SAML assertion was already used")
		}
		return assertionClaims(p, a)
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO auth_saml_assertions(provider_id,assertion_id,expires_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.ID, a.ID, expires)
	if err != nil {
		return "", nil, err
	}
	if tag.RowsAffected() == 0 {
		return "", nil, errors.New("This SAML assertion was already used")
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM auth_saml_assertions WHERE expires_at<now()`)
	return assertionClaims(p, a)
}

// assertionClaims reads an assertion's subject and attributes.
func assertionClaims(p Provider, a *saml.Assertion) (string, map[string]any, error) {
	claims := map[string]any{}
	subject := ""
	if a.Subject != nil && a.Subject.NameID != nil {
		subject = strings.TrimSpace(a.Subject.NameID.Value)
		claims["sub"] = subject
		claims["name_id_format"] = a.Subject.NameID.Format
	}
	for _, st := range a.AttributeStatements {
		for _, attr := range st.Attributes {
			values := []any{}
			for _, v := range attr.Values {
				if v.NameID != nil {
					values = append(values, v.NameID.Value)
				} else {
					values = append(values, v.Value)
				}
			}
			var value any = values
			if len(values) == 1 {
				value = values[0]
			}
			claims[attr.Name] = value
			if attr.FriendlyName != "" {
				claims[attr.FriendlyName] = value
			}
		}
	}
	if len(a.AuthnStatements) > 0 {
		st := a.AuthnStatements[0]
		if st.AuthnContext.AuthnContextClassRef != nil {
			claims["acr"] = st.AuthnContext.AuthnContextClassRef.Value
		}
		if !st.AuthnInstant.IsZero() {
			claims["auth_time"] = float64(st.AuthnInstant.Unix())
		}
		if st.SessionIndex != "" {
			claims["session_index"] = st.SessionIndex
		}
	}
	// A configured attribute can carry the subject instead of NameID.
	if p.Directory.IDAttribute != "" {
		if v, ok := scalar(claims[p.Directory.IDAttribute]); ok {
			subject = v
		} else {
			return "", nil, errors.New("The assertion lacks the subject attribute " + p.Directory.IDAttribute)
		}
	}
	if subject == "" {
		return "", nil, errors.New("The assertion has no subject")
	}
	return subject, claims, nil
}

// samlFinish completes a validated sign-in in the browser that started it.
func (m *Module) samlFinish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func(reason, outcome string) {
		if outcome == "" {
			outcome = "failed"
		}
		if reason != "" {
			m.recordHealth(r.Context(), r.PathValue("id"), false, reason)
		}
		platform.Audit(m.DB, r, "auth.sso", r.PathValue("id"), "failed: "+reason)
		http.Redirect(w, r, authRedirect(outcome, r.PathValue("id")), 303)
	}
	var result samlResult
	if _, err := m.readChallenge(r.Context(), r.URL.Query().Get("r"), "saml-result", &result, true); err != nil {
		fail("", "")
		return
	}
	if result.State == "" || result.State != cookieValue(r, "wmi_oauth") {
		fail("The SAML sign-in finished in another browser", "")
		return
	}
	m.cookie(w, "wmi_oauth", "", -1, true)
	var flow oauthFlow
	linkedUser, err := m.readChallenge(r.Context(), result.State, "oauth", &flow, true)
	if err != nil || flow.ProviderID != r.PathValue("id") {
		fail("", "")
		return
	}
	fail = m.linkFailures(fail, linkedUser, flow)
	p, _, err := m.signInProvider(r.Context(), flow.ProviderID)
	if reason, code := providerChanged(p, err, flow); code != "" {
		fail(reason, code)
		return
	}
	test := func(subject string, claims map[string]any, failure string) {
		if p.own != nil {
			m.completeTenantSSO(w, r, r.Context(), p, flow, linkedUser, subject, claims, failure, fail)
			return
		}
		t := m.finishTest(r, p, flow, subject, claims, failure)
		outcome := "tested"
		if !t.OK {
			outcome = "test-failed"
		}
		http.Redirect(w, r, "/?auth="+outcome+"&provider="+p.ID+"#Identity%20%26%20access", 303)
	}
	if result.Failure != "" {
		if flow.Test {
			test("", nil, result.Failure)
			return
		}
		fail(result.Failure, "")
		return
	}
	m.completeSSO(w, r, r.Context(), p, flow, linkedUser, result.Subject, result.Claims, fail, test)
}
