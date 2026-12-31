package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

type Provider struct {
	// own is set for a tenant's own provider (tenantsso.go).
	own       *tenant.Provider
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Issuer    string          `json:"issuer"`
	ClientID  string          `json:"clientId"`
	Enabled   bool            `json:"enabled"`
	Version   int             `json:"version"`
	HasSecret bool            `json:"hasSecret"`
	HasCA     bool            `json:"hasCA"`
	Directory DirectoryConfig `json:"directory"`
	LastSync  string          `json:"lastSync"`
	SyncError string          `json:"syncError"`
	Policy    ProviderPolicy  `json:"policy"`
	// Health, Warnings, Staged and Rollback are reported, never saved.
	Health   ProviderHealth `json:"health"`
	Warnings []string       `json:"warnings"`
	Staged   bool           `json:"staged"`
	Rollback bool           `json:"rollback"`
	// Signup is whether people can sign up through this provider under
	// the instance's sign-up mode, and why.
	Signup *SignupState `json:"signup,omitempty"`
	// SAML describes a SAML provider's service provider and the identity
	// provider's signing certificates.
	SAML *SAMLInfo `json:"saml,omitempty"`
}
type providerSecret struct {
	ClientSecret, CA, BindPassword string
	// SAML: the service provider's key and certificate (PEM), and the
	// identity provider's metadata, fetched from SAMLMetadataURL or pasted.
	SAMLKey, SAMLCert, SAMLMetadata, SAMLMetadataURL string    `json:",omitempty"`
	SAMLFetched                                      time.Time `json:",omitempty"`
	// Staged credentials wait for a successful test before promotion;
	// Previous keeps the last ones so a promotion can be undone.
	StagedAt time.Time       `json:",omitempty"`
	Staged   *providerSecret `json:",omitempty"`
	Previous *providerSecret `json:",omitempty"`
}
type providerInput struct {
	Provider
	// SAMLMetadata (XML) or SAMLMetadataURL sets a SAML provider's
	// identity provider metadata.
	SAMLMetadata    string `json:"samlMetadata"`
	SAMLMetadataURL string `json:"samlMetadataUrl"`
	ClientSecret    string `json:"clientSecret"`
	CA              string `json:"ca"`
	BindPassword    string `json:"bindPassword"`
	ClearCA         bool   `json:"clearCA"`
}

func (m *Module) provider(ctx context.Context, id string) (p Provider, s providerSecret, err error) {
	var secret string
	var directory, policy, health []byte
	err = m.DB.QueryRow(ctx, `SELECT id,name,kind,issuer,client_id,enabled,version,secret,directory,COALESCE(last_sync::text,''),sync_error,policy,health FROM auth_providers WHERE id::text=$1`, id).Scan(&p.ID, &p.Name, &p.Kind, &p.Issuer, &p.ClientID, &p.Enabled, &p.Version, &secret, &directory, &p.LastSync, &p.SyncError, &policy, &health)
	if err != nil {
		return
	}
	if err = json.Unmarshal(directory, &p.Directory); err != nil {
		return
	}
	if err = json.Unmarshal(policy, &p.Policy); err != nil {
		return
	}
	if err = json.Unmarshal(health, &p.Health); err != nil {
		return
	}
	defer func() {
		if err == nil {
			p.Staged, p.Rollback = s.Staged != nil, s.Previous != nil
			p.Warnings = providerWarnings(p, s, time.Now())
			if p.Kind == "saml" {
				p.SAML = m.samlInfo(ctx, p, s)
				p.Warnings = append(p.Warnings, samlWarnings(p.SAML, time.Now())...)
			}
		}
	}()
	var raw string
	raw, err = m.Vault.Open(secret)
	if err != nil {
		return
	}
	err = json.Unmarshal([]byte(raw), &s)
	p.HasSecret = s.ClientSecret != "" || s.BindPassword != ""
	p.HasCA = s.CA != ""
	return
}

// publicProviders lists sign-in buttons in the administrator's order,
// default first. Email domains are not listed: routing answers one address
// at a time.
// publicProviders lists enabled providers for the sign-in page; signup
// says whether people without an account can sign up through each.
func (m *Module) publicProviders(ctx context.Context, mode string) ([]map[string]any, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,name,kind,COALESCE(policy->>'icon',''),COALESCE((policy->>'default')::boolean,false),COALESCE((policy->>'guests')::boolean,false),COALESCE(policy->>'provisioning',''),COALESCE((directory->>'provision')::boolean,false) FROM auth_providers WHERE enabled
 ORDER BY COALESCE((policy->>'default')::boolean,false) DESC,COALESCE((policy->>'order')::integer,0),name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, name, kind, icon, provisioning string
		var def, guests, provision bool
		if err = rows.Scan(&id, &name, &kind, &icon, &def, &guests, &provisioning, &provision); err != nil {
			return nil, err
		}
		signup, _ := providerSignup(mode, Provider{Kind: kind, Directory: DirectoryConfig{Provision: provision}, Policy: ProviderPolicy{Guests: guests, Provisioning: provisioning}})
		out = append(out, map[string]any{"id": id, "name": name, "kind": kind, "icon": icon, "default": def, "guests": guests, "signup": signup})
	}
	return out, rows.Err()
}
func (m *Module) listProviders(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id FROM auth_providers ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load providers")
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil || rowErr != nil {
		platform.Error(w, 500, "Could not load providers")
		return
	}
	settings, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load providers")
		return
	}
	out := []Provider{}
	for _, id := range ids {
		p, _, e := m.provider(r.Context(), id)
		if e != nil {
			platform.Error(w, 500, "Could not read provider")
			return
		}
		open, reason := providerSignup(settings.SignupMode, p)
		p.Signup = &SignupState{Open: open, Reason: reason}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}
func tlsRoots(ca string) (*x509.CertPool, error) {
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if ca != "" && !pool.AppendCertsFromPEM([]byte(ca)) {
		return nil, errors.New("Invalid CA certificate")
	}
	return pool, nil
}
func httpsIssuer(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(raw, "\\ \r\n")
}
func (m *Module) saveProvider(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if r.PathValue("id") != "" && !m.guardProvider(w, r, r.PathValue("id")) {
		return
	}
	var in providerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.ID = r.PathValue("id")
	secret := providerSecret{}
	if in.ID != "" {
		old, s, err := m.provider(r.Context(), in.ID)
		if err != nil {
			platform.Error(w, 404, "Provider not found")
			return
		}
		secret = s
		// Provider identity namespaces cannot be reassigned, even before first login.
		if old.Kind != in.Kind || old.Issuer != in.Issuer || old.ClientID != in.ClientID || old.Directory.IDAttribute != in.Directory.IDAttribute {
			platform.Error(w, 409, "Create a new provider to change its type, issuer or client ID")
			return
		}
	}
	switch in.Kind {
	case "github":
		in.Issuer = "https://github.com"
	case "google":
		in.Issuer = "https://accounts.google.com"
	case "oidc":
		if !httpsIssuer(in.Issuer) {
			platform.Error(w, 400, "OIDC requires an HTTPS issuer")
			return
		}
	case "saml":
		if err := m.prepareSAML(r.Context(), &in, &secret); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	case "ldap", "ad":
		if err := validateDirectory(in.Issuer, in.Directory); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if in.Directory.Groups != "" && !attributeName.MatchString(in.Directory.Groups) {
			platform.Error(w, 400, "Use a directory attribute name for groups, such as memberOf")
			return
		}
	default:
		platform.Error(w, 400, "Choose GitHub, Google, OIDC, SAML, LDAP or Active Directory")
		return
	}
	if in.Kind != "ldap" && in.Kind != "ad" {
		groups := in.Directory.Groups
		// SAML may name the attribute that carries the subject instead of
		// NameID.
		idAttribute := ""
		if in.Kind == "saml" {
			idAttribute = strings.TrimSpace(in.Directory.IDAttribute)
		}
		in.Directory = DirectoryConfig{Groups: groups, IDAttribute: idAttribute}
		if in.Kind == "github" && groups != "" {
			platform.Error(w, 400, "GitHub sign-in does not report groups")
			return
		}
		if len(groups) > 256 || strings.ContainsAny(groups, " \t\r\n") {
			platform.Error(w, 400, "Use the claim's exact name, without spaces")
			return
		}
	}
	if len(in.Name) < 1 || len(in.Name) > 80 || len(in.ClientID) > 500 {
		platform.Error(w, 400, "Use a provider name of 1–80 characters")
		return
	}
	if in.ClientSecret != "" {
		secret.ClientSecret = in.ClientSecret
	}
	if in.BindPassword != "" {
		secret.BindPassword = in.BindPassword
	}
	if in.ClearCA {
		secret.CA = ""
	} else if in.CA != "" {
		secret.CA = in.CA
	}
	if _, err := tlsRoots(secret.CA); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Enabled {
		if in.Kind == "ldap" || in.Kind == "ad" {
			if secret.BindPassword == "" {
				platform.Error(w, 400, "Directory search password is required")
				return
			}
		} else if in.Kind == "saml" {
			// prepareSAML required metadata and the public address.
		} else {
			s, err := m.settings(r.Context())
			if err != nil || !validOrigin(s.PublicURL) || in.ClientID == "" || secret.ClientSecret == "" {
				platform.Error(w, 400, "Configure the public origin, client ID and client secret before enabling SSO")
				return
			}
		}
	}
	if err := in.Policy.normalize(in.Kind); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.ID == "" {
		in.ID = platform.ID()
	}
	raw, _ := json.Marshal(secret)
	directory, _ := json.Marshal(in.Directory)
	policy, _ := json.Marshal(in.Policy)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save provider")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.providers'))`); err != nil {
		platform.Error(w, 500, "Could not save provider")
		return
	}
	if err = m.checkPolicy(r.Context(), tx, in.ID, in.Policy, in.Enabled); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if in.Policy.Default {
		if _, err = tx.Exec(r.Context(), `UPDATE auth_providers SET policy=jsonb_set(policy,'{default}','false') WHERE id::text<>$1 AND policy ? 'default'`, in.ID); err != nil {
			platform.Error(w, 500, "Could not save provider")
			return
		}
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled,directory,policy) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(id) DO UPDATE SET name=$2,secret=$6,enabled=$7,directory=$8,policy=$9,version=auth_providers.version+1`, in.ID, in.Name, in.Kind, in.Issuer, in.ClientID, m.Vault.Seal(string(raw)), in.Enabled, directory, policy)
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save provider")
		return
	}
	platform.Audit(m.DB, r, "auth.provider.save", in.ID, "success")
	p, _, err := m.provider(r.Context(), in.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load saved provider")
		return
	}
	platform.JSON(w, 200, p)
}

type httpsTransport struct{ base http.RoundTripper }

func (t httpsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, errors.New("Identity provider endpoints must use HTTPS")
	}
	return t.base.RoundTrip(r)
}
func providerClient(s providerSecret) (*http.Client, error) {
	pool, err := tlsRoots(s.CA)
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: 15 * time.Second, Transport: httpsTransport{netguard.Transport(&http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}})}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
func (m *Module) oauthConfig(ctx context.Context, p Provider, s providerSecret) (*oauth2.Config, *oidc.Provider, *http.Client, error) {
	settings, err := m.settings(ctx)
	if err != nil || !validOrigin(settings.PublicURL) {
		return nil, nil, nil, errors.New("Configure public origin")
	}
	cfg := &oauth2.Config{ClientID: p.ClientID, ClientSecret: s.ClientSecret, RedirectURL: settings.PublicURL + "/auth/callback/" + p.ID}
	if p.Kind == "github" {
		client, err := providerClient(s)
		if err != nil {
			return nil, nil, nil, err
		}
		cfg.Endpoint = oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}
		cfg.Scopes = []string{"read:user"}
		return cfg, nil, client, nil
	}
	if p.Kind != "oidc" && p.Kind != "google" {
		return nil, nil, nil, errors.New("Not an OAuth provider")
	}
	// Discovery and keys are cached per provider version.
	provider, client, err := m.oidcProvider(ctx, p, s)
	if err != nil {
		return nil, nil, nil, err
	}
	cfg.Endpoint = provider.Endpoint()
	if !httpsIssuer(cfg.Endpoint.AuthURL) || !httpsIssuer(cfg.Endpoint.TokenURL) {
		return nil, nil, nil, errors.New("Invalid provider endpoints")
	}
	cfg.Scopes = []string{oidc.ScopeOpenID, "profile"}
	return cfg, provider, client, nil
}

type oauthFlow struct {
	ProviderID, Verifier, Nonce, Session string
	Version                              int
	// Test marks an administrator's test sign-in: claims are recorded,
	// nobody is signed in. Staged tests the staged credentials.
	Test, Staged bool `json:",omitempty"`
	// Invite is the digest of the invitation this sign-in accepts.
	Invite string `json:",omitempty"`
	// TenantInvite is the digest of the tenant invitation a sign-in through
	// that tenant's own provider accepts.
	TenantInvite string `json:",omitempty"`
	// App is the app a guest signs in for, to return to it.
	App string `json:",omitempty"`
	// Link marks linking a sign-in to the signed-in account. SessionID is
	// that session, which survives token rotation during the round trip,
	// and Started is when the link began, to tell a fresh provider login
	// from a browser still signed in as someone else.
	Link      bool   `json:",omitempty"`
	SessionID string `json:",omitempty"`
	Started   int64  `json:",omitempty"`
}

func authURL(cfg *oauth2.Config, state string, flow oauthFlow) string {
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(flow.Verifier), oauth2.SetAuthURLParam("nonce", flow.Nonce), oauth2.SetAuthURLParam("prompt", "select_account")}
	if flow.Link && !strings.Contains(cfg.Endpoint.AuthURL, "github.com") {
		// Linking always asks who you are: a browser still signed in to
		// the provider as someone else must not link their account.
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
	}
	return cfg.AuthCodeURL(state, opts...)
}

func (m *Module) startProvider(w http.ResponseWriter, r *http.Request) { m.providerFlow(w, r, "", "") }
func (m *Module) linkProvider(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	m.providerFlow(w, r, platform.CurrentUser(r).ID, "")
}
func (m *Module) providerFlow(w http.ResponseWriter, r *http.Request, user, invite string) {
	if m.limited("oauth:" + m.limitKey(r)) {
		platform.Error(w, 429, "Too many sign-in attempts")
		return
	}
	p, s, err := m.signInProvider(r.Context(), r.PathValue("id"))
	// A tenant's own provider only signs people in: it is never linked to an
	// account or used for a platform invitation.
	if err != nil || !p.Enabled || p.own != nil && (user != "" || invite != "") {
		platform.Error(w, 404, "Provider unavailable")
		return
	}
	app := r.URL.Query().Get("app")
	if !appPath.MatchString(app) {
		app = ""
	}
	flow := oauthFlow{ProviderID: p.ID, Version: p.Version, Invite: invite, App: app}
	if user != "" {
		flow.Session = digest(cookieValue(r, "wmi_session"))
		flow.Link, flow.Started = true, time.Now().Unix()
		flow.SessionID, _ = r.Context().Value(sessionKey{}).(string)
	}
	m.startFlow(w, r, p, s, flow, user)
}
func (m *Module) providerCallback(w http.ResponseWriter, r *http.Request) {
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
	state := r.URL.Query().Get("state")
	if state == "" || state != cookieValue(r, "wmi_oauth") {
		fail("", "")
		return
	}
	m.cookie(w, "wmi_oauth", "", -1, true)
	var flow oauthFlow
	linkedUser, err := m.readChallenge(r.Context(), state, "oauth", &flow, true)
	if err != nil || flow.ProviderID != r.PathValue("id") {
		fail("", "")
		return
	}
	fail = m.linkFailures(fail, linkedUser, flow)
	p, s, err := m.signInProvider(r.Context(), flow.ProviderID)
	if reason, code := providerChanged(p, err, flow); code != "" {
		fail(reason, code)
		return
	}
	if flow.Staged {
		if s.Staged == nil {
			fail("", "")
			return
		}
		s = *s.Staged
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
	if e := r.URL.Query().Get("error"); e != "" {
		if flow.Test {
			test("", nil, providerError(e))
			return
		}
		fail(providerError(e), "")
		return
	}
	cfg, provider, client, err := m.oauthConfig(r.Context(), p, s)
	if err != nil {
		if flow.Test {
			test("", nil, "Discovery failed")
			return
		}
		fail("Discovery failed", "")
		return
	}
	defer client.CloseIdleConnections()
	ctx := oidc.ClientContext(r.Context(), client)
	token, err := cfg.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		if flow.Test {
			test("", nil, "The token exchange failed: check the client ID and secret")
			return
		}
		fail("Token exchange failed", "")
		return
	}
	subject := ""
	claims := map[string]any{}
	if p.Kind == "github" {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/user", nil)
		req.Header.Set("Authorization", "Bearer "+token.AccessToken)
		req.Header.Set("Accept", "application/vnd.github+json")
		res, err := client.Do(req)
		if err != nil {
			fail("GitHub user lookup failed", "")
			return
		}
		defer res.Body.Close()
		var info struct {
			ID    json.Number `json:"id"`
			Login string      `json:"login"`
		}
		if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&info) != nil {
			fail("GitHub user lookup failed", "")
			return
		}
		subject = info.ID.String()
		claims = map[string]any{"sub": subject, "login": info.Login}
	} else {
		raw, ok := token.Extra("id_token").(string)
		if !ok {
			fail("No ID token", "")
			return
		}
		idToken, err := provider.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(ctx, raw)
		if err != nil || idToken.Nonce != flow.Nonce {
			if flow.Test {
				test("", nil, "The ID token did not verify")
				return
			}
			fail("ID token verification failed", "")
			return
		}
		subject = idToken.Subject
		_ = idToken.Claims(&claims)
	}
	m.completeSSO(w, r, ctx, p, flow, linkedUser, subject, claims, fail, test)
}

type ssoClaims struct{}
type viaProvider struct{}

// sealClaims stores a sign-in's claims, minus per-request values, sealed:
// mappings can be re-simulated against them, and they are shown redacted.
func (m *Module) sealClaims(claims map[string]any) string {
	raw, err := json.Marshal(keepClaims(claims))
	if err != nil || len(raw) > 64<<10 {
		return ""
	}
	return m.Vault.Seal(string(raw))
}

// provisionSSO creates an account for an unknown subject when the
// provider's policy, or an invitation, allows it. Accounts start with the
// invitation's role or viewer; mappings may then grant more.
func (m *Module) provisionSSO(ctx context.Context, tx pgx.Tx, p Provider, flow oauthFlow, claims map[string]any) (string, string) {
	var mode string
	var approval bool
	if err := tx.QueryRow(ctx, `SELECT signup_mode,approval FROM auth_settings FOR SHARE`).Scan(&mode, &approval); err != nil {
		return "", "failed"
	}
	var invite *Invitation
	if flow.Invite != "" && p.Policy.Provisioning != "off" {
		var i Invitation
		err := tx.QueryRow(ctx, `SELECT id,email,COALESCE(provider_id::text,''),role,expires_at,workspaces,account_days FROM auth_invitations WHERE digest=$1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at>now() FOR UPDATE`, flow.Invite).
			Scan(&i.ID, &i.Email, &i.ProviderID, &i.Role, &i.ExpiresAt, &i.Workspaces, &i.AccountDays)
		if err == nil && (i.ProviderID == "" || i.ProviderID == p.ID) {
			invite = &i
		}
	}
	// A Customers provider makes every new subject a customer, as far as
	// the instance's sign-up mode and the provider's provisioning allow,
	// and new customers wait for approval unless the provider turned it off.
	if invite == nil && p.Policy.Customers {
		if !customerSignupOpen(mode, p) {
			return "", "not-provisioned"
		}
		id, err := customerAccount(ctx, tx, p, claims, p.Policy.Approval != "none")
		if err != nil {
			return "", "failed"
		}
		return id, ""
	}
	// A Share Users provider makes every new subject a Share User.
	if invite == nil && p.Policy.ShareUsers {
		id, err := shareAccount(ctx, tx, p, claims)
		if err != nil {
			return "", "failed"
		}
		return id, ""
	}
	// A guests provider makes every new subject a guest.
	if invite == nil && p.Policy.Guests {
		id, err := guestAccount(ctx, tx, p, claims)
		if err != nil {
			return "", "failed"
		}
		return id, ""
	}
	// The instance's sign-up mode gates the provider's own setting; an
	// invitation admits either way.
	open, _ := providerSignup(mode, p)
	if invite == nil && !open {
		return "", "not-provisioned"
	}
	switch p.Policy.Approval {
	case "required":
		approval = true
	case "none":
		approval = false
	}
	id := platform.ID()
	status, role, source := "active", "viewer", "default"
	if approval && invite == nil {
		status = "pending"
	}
	// The name, email and display name come from the claims. A name or
	// address another account holds is never a reason to link to it.
	prof := profileFromClaims(p, claims)
	name, err := newAccountName(ctx, tx, p, prof, id)
	if err != nil {
		return "", "failed"
	}
	email, err := freeEmail(ctx, tx, prof.Email, id)
	if err != nil {
		return "", "failed"
	}
	if invite != nil {
		role, source = invite.Role, "manual"
		if invite.Email != "" {
			email = invite.Email
		}
	}
	// What the provider checked is the claim named email, no other.
	vouched, checked := "", claims["email_verified"] == true || claims["email_verified"] == "true"
	if checked && prof.EmailClaim == "email" || invite != nil && invite.Email != "" {
		vouched = email
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,email,display_name,provisioned_by,email_vouched) VALUES($1,$2,'',$3,$4,$5,$6,$7,$8,$9)`, id, name, role, status, source, email, prof.DisplayName, p.ID, vouched); err != nil {
		return "", "failed"
	}
	if invite != nil {
		if err := m.consumeInvitation(ctx, tx, *invite, id); err != nil {
			return "", "failed"
		}
	}
	return id, ""
}
func (m *Module) unlinkProvider(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 500, "Could not unlink identity")
		return
	}
	defer tx.Rollback(r.Context())
	id := platform.CurrentUser(r).ID
	tag, err := tx.Exec(r.Context(), `DELETE FROM auth_identities WHERE id=$1 AND user_id=$2`, r.PathValue("id"), id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Identity not found")
		return
	}
	var remaining bool
	if err = tx.QueryRow(r.Context(), `SELECT password_hash<>'' OR EXISTS(SELECT 1 FROM auth_identities i JOIN auth_providers p ON p.id=i.provider_id WHERE i.user_id=$1 AND p.enabled) FROM users WHERE id=$1`, id).Scan(&remaining); err != nil || !remaining {
		platform.Error(w, 409, "Keep at least one working primary login method")
		return
	}
	if err = invalidateFactors(r.Context(), tx, id, digest(cookieValue(r, "wmi_session"))); err != nil {
		platform.Error(w, 500, "Could not revoke other sessions")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not unlink identity")
		return
	}
	platform.Audit(m.DB, r, "auth.identity.unlink", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// completeSSO finishes a sign-in a provider proved (OIDC, GitHub or
// SAML): tenant checks, test sign-ins, linking, SCIM matching,
// provisioning, role mappings, enforcement and the session.
func (m *Module) completeSSO(w http.ResponseWriter, r *http.Request, ctx context.Context, p Provider, flow oauthFlow, linkedUser, subject string, claims map[string]any, fail func(string, string), test func(string, map[string]any, string)) {
	if p.own != nil {
		m.completeTenantSSO(w, r, ctx, p, flow, linkedUser, subject, claims, "", fail)
		return
	}
	defer m.accessChanged(r.Context())
	if subject == "" || len(subject) > 1024 {
		fail("Missing subject", "")
		return
	}
	if flow.Test {
		var valid bool
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.user_id::text=$2 AND u.role='admin' AND s.expires_at>now())`, flow.Session, linkedUser).Scan(&valid)
		if !valid {
			fail("", "")
			return
		}
		test(subject, claims, "")
		return
	}
	if _, ok := tenantOf(p.Policy, claims); !ok {
		fail("Tenant not allowed", "tenant")
		return
	}
	subj := subjectFromClaims(p, claims)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail("", "")
		return
	}
	defer tx.Rollback(ctx)
	var version int
	if err = tx.QueryRow(ctx, `SELECT version FROM auth_providers WHERE id=$1 AND enabled FOR SHARE`, p.ID).Scan(&version); err != nil || version != flow.Version {
		_ = tx.Rollback(ctx)
		if err != nil {
			fail("The provider was turned off during the sign-in", "link-disabled")
		} else {
			fail(fmt.Sprintf("The provider's settings changed during the sign-in (version %d, now %d)", flow.Version, version), "link-changed")
		}
		return
	}
	if linkedUser != "" {
		m.completeLink(w, r, ctx, tx, p, flow, linkedUser, subject, claims, fail)
		return
	}
	var id string
	err = tx.QueryRow(ctx, `SELECT user_id FROM auth_identities WHERE provider_id=$1 AND subject=$2`, p.ID, subject).Scan(&id)
	if err != nil {
		// An account a SCIM connector provisioned is linked when the
		// provider's identity claim carries its externalId.
		if matched := m.scimMatch(ctx, tx, p.ID, claims); matched != "" {
			if _, err = tx.Exec(ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject) VALUES($1,$2,$3,$4)`, platform.ID(), matched, p.ID, subject); err != nil {
				fail("", "")
				return
			}
			if err = clearRelease(ctx, tx, p.ID, subject); err != nil {
				fail("", "")
				return
			}
			if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "scim", Action: "auth.identity.link", Resource: matched, Outcome: "linked a SCIM-provisioned account at first sign-in through " + p.Name, Category: "identity"}); err != nil {
				fail("", "")
				return
			}
			id, err = matched, nil
		} else if scimNeedsApproval(ctx, tx, p.ID, claims) {
			fail(ScimLinkRefusal, "scim-approval")
			return
		}
	}
	created := ""
	if err != nil {
		// A sign-in an administrator released from a removed account is
		// linked only where someone chooses: from an account's security
		// page, or by an invitation. It never creates an account by itself.
		if flow.Invite == "" && released(ctx, tx, p.ID, subject) {
			_ = tx.Rollback(ctx)
			fail("The sign-in was released from a removed account; link it from the account it belongs to", "released")
			return
		}
		var outcome string
		created, outcome = m.provisionSSO(ctx, tx, p, flow, claims)
		if created == "" {
			fail("", outcome)
			return
		}
		id = created
		if _, err = tx.Exec(ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject) VALUES($1,$2,$3,$4)`, platform.ID(), id, p.ID, subject); err != nil {
			fail("", "")
			return
		}
		if err = clearRelease(ctx, tx, p.ID, subject); err != nil {
			fail("", "")
			return
		}
	}
	d, err := m.applyMappings(ctx, tx, id, p.ID, subj, p.Directory.Groups != "")
	if err != nil {
		fail("", "")
		return
	}
	if d.Denied || d.NoAccess {
		// Removing grants the provider owned is kept; the sign-in is not.
		if err = tx.Commit(ctx); err == nil {
			platform.Audit(m.DB, r, "auth.sso", p.ID, "refused: "+d.Reason)
		}
		http.Redirect(w, r, "/?auth=no-access", 303)
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE auth_identities SET last_login=now(),claims=$3 WHERE user_id=$1 AND provider_id=$2`, id, p.ID, m.sealClaims(claims)); err != nil {
		fail("", "")
		return
	}
	if p.Policy.SyncProfile && created == "" {
		if err = syncProfile(ctx, tx, p, id, profileFromClaims(p, claims)); err != nil {
			fail("", "")
			return
		}
	}
	if err = tx.Commit(ctx); err != nil {
		fail("", "")
		return
	}
	m.recordHealth(r.Context(), p.ID, true, "")
	if msg, err := m.enforced(ctx, id, p.ID); err != nil || msg != "" {
		platform.Audit(m.DB, r, "auth.sso", p.ID, "refused: SSO enforcement")
		http.Redirect(w, r, "/?auth=sso-required", 303)
		return
	}
	u, err := m.currentUser(ctx, id)
	if err != nil {
		http.Redirect(w, r, "/?auth=pending", 303)
		return
	}
	ctx = context.WithValue(context.WithValue(r.Context(), viaProvider{}, p.ID), ssoClaims{}, claims)
	if flow.App != "" {
		ctx = context.WithValue(ctx, appReturn{}, flow.App)
	}
	if sid, ok := claims["sid"].(string); ok {
		ctx = context.WithValue(ctx, ssoSID{}, sid)
	}
	m.primary(w, r.WithContext(withAMR(ctx, append([]string{"sso"}, providerAssurance(p.Policy, claims)...)...)), u, true)
}
