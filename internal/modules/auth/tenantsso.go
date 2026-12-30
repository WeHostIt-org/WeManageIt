package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Sign-in through a tenant's own identity provider (docs/TENANTS.md,
// "Sign-In"). The protocol work (OpenID Connect, SAML) is the platform
// providers'; everything about who may come in is the tenancy module's,
// behind TenantProviders. What differs from a platform provider:
//
//   - It is stored apart from auth_providers and loaded only by the sign-in
//     routes (signInProvider), so it is never listed, linked to an account
//     from the account page, used for a platform invitation or mapping, or
//     reachable through an administrator's provider routes.
//   - Whoever runs it can say anyone signed in. An account it opens is
//     therefore a member of that tenant only; the tenancy module checks it
//     at every sign-in and refuses to add such an account anywhere else.
//   - Its addresses are the tenant's choice, so Core's requests to it never
//     reach private networks unless platform staff allow it.

// TenantProviders is the tenancy module's side.
type TenantProviders interface {
	// SignInProvider reads a tenant's provider by ID.
	SignInProvider(ctx context.Context, id string) (tenant.Provider, error)
	// SignInPerson finds or makes the person's account in tx and gives it
	// the role its groups say. refusal is the sign-in page's outcome code
	// when the person may not come in.
	SignInPerson(ctx context.Context, tx pgx.Tx, p tenant.Provider, who tenant.Person) (userID, refusal string, err error)
	// SignInTested records an administrator's test sign-in.
	SignInTested(ctx context.Context, p tenant.Provider, sessionID, userID string, who tenant.Person, failure string) bool
	// SignInHealth notes a sign-in's outcome at the provider.
	SignInHealth(ctx context.Context, id string, ok bool, reason string)
	// SignInSecret stores a provider's refreshed secret (SAML metadata).
	SignInSecret(ctx context.Context, id, sealed string) error
	// SignInAssertion records a SAML assertion, false when it was used.
	SignInAssertion(ctx context.Context, id, assertion string, expires time.Time) (bool, error)
	// SignInRoute is the provider for a verified email domain.
	SignInRoute(ctx context.Context, domain string) (tenant.Provider, bool)
	// SignInRoutes reports whether any tenant's email domain leads to its
	// provider, so that the sign-in page asks for an address.
	SignInRoutes(ctx context.Context) bool
}

// SetTenantProviders installs it. Until then no tenant has a provider.
func (m *Module) SetTenantProviders(t TenantProviders) { m.tenantProviders.Store(&t) }

func (m *Module) ofTenants() TenantProviders {
	if t := m.tenantProviders.Load(); t != nil {
		return *t
	}
	return nil
}

// tenantMFA are the values that say a second factor was used: RFC 8176's
// amr, Microsoft's and REFEDS' acr.
var tenantMFA = []string{"mfa", "http://schemas.microsoft.com/claims/multipleauthn", "https://refeds.org/profile/mfa"}

// tenantProviderSeal binds a provider's secrets to its row.
const tenantProviderSeal = "tenancy.provider"

func (m *Module) fromTenant(ctx context.Context, t tenant.Provider) (Provider, providerSecret, error) {
	p := Provider{ID: t.ID, Name: t.Name, Kind: t.Kind, Issuer: t.Issuer, ClientID: t.ClientID, Enabled: t.Enabled, Version: t.Version,
		Directory: DirectoryConfig{Groups: t.GroupsClaim}, Policy: ProviderPolicy{TrustMFA: t.TrustMFA, MFAValues: tenantMFA}, own: &t}
	var s providerSecret
	raw, err := platform.TenantKeys{DB: m.DB, Vault: m.Vault}.Open(ctx, int64(t.Tenant), tenantProviderSeal, t.ID, t.Sealed)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &s)
	}
	if err == nil && t.Kind != "oidc" && t.Kind != "saml" {
		err = errors.New("not a kind a tenant may use")
	}
	return p, s, err
}

// signInProvider loads a provider for the sign-in routes: the platform's,
// or a tenant's own.
func (m *Module) signInProvider(ctx context.Context, id string) (Provider, providerSecret, error) {
	p, s, err := m.provider(ctx, id)
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return p, s, err
	}
	if o := m.ofTenants(); o != nil {
		t, terr := o.SignInProvider(ctx, id)
		if terr != nil {
			return Provider{}, providerSecret{}, terr
		}
		return m.fromTenant(ctx, t)
	}
	return p, s, err
}

// clientFor is the HTTPS client for a provider. A tenant's own is checked
// against the address it connects to.
func clientFor(p Provider, s providerSecret) (*http.Client, error) {
	c, err := providerClient(s)
	if err == nil && p.own != nil {
		t := c.Transport.(httpsTransport)
		base, ok := t.base.(*http.Transport)
		if !ok {
			return nil, errors.New("This provider cannot be reached")
		}
		guarded := base.Clone()
		guarded.DialContext = netguard.Guard(netguard.GuardedDialer(p.own.Private, 10*time.Second)).DialContext
		c.Transport = httpsTransport{netguard.Only(p.own.Egress, guarded)}
	}
	return c, err
}

// metadataFor fetches SAML metadata for a provider; a tenant's address is
// checked as in clientFor.
func metadataFor(ctx context.Context, p Provider, s providerSecret, raw string) (string, error) {
	if p.own == nil {
		return fetchMetadata(ctx, raw)
	}
	if !trustedURL(raw) || !strings.HasPrefix(raw, "https://") {
		return "", errors.New("The metadata URL must be https")
	}
	c, err := clientFor(p, s)
	if err != nil {
		return "", err
	}
	defer c.CloseIdleConnections()
	return metadataBody(ctx, c, raw)
}

// TenantProviderInput is what a tenant gives for its provider.
type TenantProviderInput struct {
	Kind, Issuer, ClientID, ClientSecret, CA string
	// Metadata is SAML metadata, pasted or as an https URL.
	Metadata string
}

// PrepareTenantProvider checks a tenant's provider settings and seals its
// secrets. p names the provider as it will be stored; p.Sealed is what is
// stored now, empty for a new one. An empty secret keeps the stored one. It
// asks the provider for its configuration, so a wrong address is caught here.
func (m *Module) PrepareTenantProvider(ctx context.Context, p tenant.Provider, in TenantProviderInput) (tenant.Provider, error) {
	settings, err := m.settings(ctx)
	if err != nil || !validOrigin(settings.PublicURL) {
		return p, errors.New("Your provider has not set this installation's public address yet; ask them to, under Authentication")
	}
	var s providerSecret
	if p.Sealed != "" {
		if _, s, err = m.fromTenant(ctx, p); err != nil {
			return p, errors.New("Could not read the stored settings")
		}
	}
	if in.ClientSecret != "" {
		s.ClientSecret = in.ClientSecret
	}
	if in.CA != "" {
		s.CA = in.CA
	}
	if _, err := tlsRoots(s.CA); err != nil {
		return p, err
	}
	own := Provider{ID: p.ID, Kind: in.Kind, own: &p}
	switch in.Kind {
	case "oidc":
		if !httpsIssuer(in.Issuer) {
			return p, errors.New("Give the issuer's address, starting with https://")
		}
		if in.ClientID == "" || len(in.ClientID) > 500 || s.ClientSecret == "" {
			return p, errors.New("Give the client ID and the client secret")
		}
		p.Issuer, p.ClientID = in.Issuer, in.ClientID
	case "saml":
		pi := providerInput{Provider: own}
		if strings.HasPrefix(strings.TrimSpace(in.Metadata), "https://") {
			body, err := metadataFor(ctx, own, s, strings.TrimSpace(in.Metadata))
			if err != nil {
				return p, plainProvider(err)
			}
			s.SAMLMetadataURL, s.SAMLMetadata, s.SAMLFetched = strings.TrimSpace(in.Metadata), body, time.Now()
		} else {
			pi.SAMLMetadata = in.Metadata
		}
		if err := m.prepareSAML(ctx, &pi, &s); err != nil {
			return p, err
		}
		p.Issuer, p.ClientID = pi.Issuer, pi.ClientID
	default:
		return p, errors.New("Choose OpenID Connect or SAML 2.0")
	}
	p.Kind = in.Kind
	raw, err := json.Marshal(s)
	if err != nil {
		return p, err
	}
	if p.Sealed, err = (platform.TenantKeys{DB: m.DB, Vault: m.Vault}).Seal(ctx, int64(p.Tenant), tenantProviderSeal, p.ID, string(raw)); err != nil {
		return p, err
	}
	own.Issuer, own.ClientID, own.Version = p.Issuer, p.ClientID, p.Version+1
	if in.Kind == "oidc" {
		_, _, client, err := m.oauthConfig(ctx, own, s)
		if err != nil {
			return p, plainProvider(err)
		}
		client.CloseIdleConnections()
	}
	return p, nil
}

// plainProvider says why a provider could not be reached without repeating
// what answered, which could describe another service.
func plainProvider(err error) error {
	switch {
	case errors.Is(err, netguard.ErrPrivate), errors.Is(err, netguard.ErrMetadata):
		return errors.New("That address is on a private network, which your provider does not allow for sign-in")
	case errors.Is(err, netguard.ErrHost):
		return errors.New("That address is not among the outgoing addresses your provider allows")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("The provider did not answer in time")
	}
	return errors.New("Could not read the provider's configuration at that address; check it and its certificate")
}

// TenantProviderAddresses are what a tenant enters at its provider.
func (m *Module) TenantProviderAddresses(ctx context.Context, p tenant.Provider) (redirect, metadata string) {
	settings, err := m.settings(ctx)
	if err != nil || !validOrigin(settings.PublicURL) {
		return "", ""
	}
	if p.Kind == "saml" {
		base := settings.PublicURL + "/auth/saml/" + p.ID
		return base + "/acs", base + "/metadata"
	}
	return settings.PublicURL + "/auth/callback/" + p.ID, ""
}

// PublicAddress is the installation's own address, "" until it is set.
func (m *Module) PublicAddress(ctx context.Context) string {
	settings, err := m.settings(ctx)
	if err != nil || !validOrigin(settings.PublicURL) {
		return ""
	}
	return settings.PublicURL
}

// StartTenantProvider begins a sign-in through a tenant's provider for the
// tenancy module: a test by the signed-in person, accepting the tenant
// invitation with that digest, or connecting the signed-in person's account.
func (m *Module) StartTenantProvider(w http.ResponseWriter, r *http.Request, id string, test, connect bool, invitation string) {
	if m.limited("oauth:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many sign-in attempts")
		return
	}
	p, s, err := m.signInProvider(r.Context(), id)
	if err != nil || p.own == nil || !p.Enabled && !test {
		platform.Error(w, 404, "Provider unavailable")
		return
	}
	flow := oauthFlow{ProviderID: p.ID, Version: p.Version, Test: test, Link: connect, TenantInvite: invitation}
	user := ""
	if test || connect {
		user, flow.Session = platform.CurrentUser(r).ID, digest(cookieValue(r, "wmi_session"))
		flow.SessionID, _ = r.Context().Value(sessionKey{}).(string)
	}
	m.startFlow(w, r, p, s, flow, user)
}

// startFlow sends the browser to a provider.
func (m *Module) startFlow(w http.ResponseWriter, r *http.Request, p Provider, s providerSecret, flow oauthFlow, user string) {
	if p.Kind == "saml" {
		m.startSAML(w, r, p, s, flow, user)
		return
	}
	cfg, _, client, err := m.oauthConfig(r.Context(), p, s)
	if err != nil {
		platform.Error(w, 400, "Provider discovery failed; check configuration and CA trust")
		return
	}
	defer client.CloseIdleConnections()
	flow.Verifier, flow.Nonce = oauth2.GenerateVerifier(), randomToken()
	state, err := m.challenge(r.Context(), user, "oauth", flow)
	if err != nil {
		platform.Error(w, 500, "Could not start sign-in")
		return
	}
	m.cookie(w, "wmi_oauth", state, 300, true)
	platform.JSON(w, 200, map[string]string{"url": authURL(cfg, state, flow)})
}

// tenantPerson is who the claims name.
func (m *Module) tenantPerson(ctx context.Context, q querier, r *http.Request, p Provider, flow oauthFlow, subject string, claims map[string]any) (tenant.Person, error) {
	prof := profileFromClaims(p, claims)
	who := tenant.Person{Subject: subject, Email: strings.ToLower(prof.Email), DisplayName: prof.DisplayName, NewID: platform.ID(), Invitation: flow.TenantInvite, Address: clientAddress(r)}
	if v, given := claims["email_verified"]; given && v != true && v != "true" {
		who.Email = ""
	}
	if p.Directory.Groups != "" {
		subj := subjectFromClaims(p, claims)
		who.Groups, who.GroupsKnown = subj.Groups, subj.Complete
	}
	var err error
	who.Username, err = newAccountName(ctx, q, p, prof, who.NewID)
	return who, err
}

// stillSignedIn is the person who started a test or a connection and their
// session, empty when that session has ended.
func (m *Module) stillSignedIn(ctx context.Context, q querier, flow oauthFlow, startedBy string) (user, session string) {
	_ = q.QueryRow(ctx, `SELECT u.id::text,s.id::text FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.id::text=$1 AND u.id::text=$2 AND s.expires_at>now() AND u.status='active'`, flow.SessionID, startedBy).Scan(&user, &session)
	return user, session
}

// completeTenantSSO finishes a sign-in a tenant's own provider proved.
func (m *Module) completeTenantSSO(w http.ResponseWriter, r *http.Request, ctx context.Context, p Provider, flow oauthFlow, startedBy, subject string, claims map[string]any, failure string, fail func(string, string)) {
	o := m.ofTenants()
	if o == nil || flow.Invite != "" || (failure == "" && (subject == "" || len(subject) > 1024)) {
		fail("", "")
		return
	}
	if flow.Test {
		var user, session string
		user, session = m.stillSignedIn(ctx, m.DB, flow, startedBy)
		who := tenant.Person{}
		if failure == "" {
			var err error
			if who, err = m.tenantPerson(ctx, m.DB, r, p, flow, subject, claims); err != nil {
				failure = "Could not read who signed in"
			}
		}
		outcome := "test-failed"
		if user != "" && o.SignInTested(ctx, *p.own, session, user, who, failure) {
			outcome = "tested"
		}
		http.Redirect(w, r, "/?"+url.Values{"auth": {outcome}, "tenant": {"sign-in"}}.Encode(), 303)
		return
	}
	if failure != "" {
		fail(failure, "")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail("", "")
		return
	}
	defer tx.Rollback(ctx)
	who, err := m.tenantPerson(ctx, tx, r, p, flow, subject, claims)
	if err != nil {
		fail("", "")
		return
	}
	if flow.Link {
		if who.Connect, _ = m.stillSignedIn(ctx, tx, flow, startedBy); who.Connect == "" {
			fail("Signed out while connecting the account", "")
			return
		}
	}
	id, refusal, err := o.SignInPerson(ctx, tx, *p.own, who)
	if err != nil {
		fail("The sign-in could not be completed", "")
		return
	}
	if refusal != "" {
		_ = tx.Rollback(ctx)
		fail("Refused: "+refusal, refusal)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail("", "")
		return
	}
	o.SignInHealth(ctx, p.ID, true, "")
	m.accessChanged(ctx)
	if flow.Link {
		http.Redirect(w, r, authRedirect("linked", p.ID), 303)
		return
	}
	u, err := m.currentUser(ctx, id)
	if err != nil {
		http.Redirect(w, r, "/?auth=pending", 303)
		return
	}
	ctx = context.WithValue(r.Context(), viaProvider{}, p.ID)
	if sid, ok := claims["sid"].(string); ok {
		ctx = context.WithValue(ctx, ssoSID{}, sid)
	}
	m.primary(w, r.WithContext(withAMR(ctx, append([]string{"sso"}, providerAssurance(p.Policy, claims)...)...)), u, true)
}
