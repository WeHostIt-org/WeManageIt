package auth

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"wemanageit/internal/platform"
)

type Provider struct {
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
}
type providerSecret struct{ ClientSecret, CA, BindPassword string }
type providerInput struct {
	Provider
	ClientSecret string `json:"clientSecret"`
	CA           string `json:"ca"`
	BindPassword string `json:"bindPassword"`
	ClearCA      bool   `json:"clearCA"`
}

func (m *Module) provider(ctx context.Context, id string) (p Provider, s providerSecret, err error) {
	var secret string
	var directory []byte
	err = m.DB.QueryRow(ctx, `SELECT id,name,kind,issuer,client_id,enabled,version,secret,directory,COALESCE(last_sync::text,''),sync_error FROM auth_providers WHERE id=$1`, id).Scan(&p.ID, &p.Name, &p.Kind, &p.Issuer, &p.ClientID, &p.Enabled, &p.Version, &secret, &directory, &p.LastSync, &p.SyncError)
	if err != nil {
		return
	}
	err = json.Unmarshal(directory, &p.Directory)
	if err != nil {
		return
	}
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
func (m *Module) publicProviders(ctx context.Context) ([]map[string]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,name,kind FROM auth_providers WHERE enabled ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var id, name, kind string
		if err = rows.Scan(&id, &name, &kind); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"id": id, "name": name, "kind": kind})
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
	out := []Provider{}
	for _, id := range ids {
		p, _, e := m.provider(r.Context(), id)
		if e != nil {
			platform.Error(w, 500, "Could not read provider")
			return
		}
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
		platform.Error(w, 400, "Choose GitHub, Google, OIDC, LDAP or Active Directory")
		return
	}
	if in.Kind != "ldap" && in.Kind != "ad" {
		groups := in.Directory.Groups
		in.Directory = DirectoryConfig{Groups: groups}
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
		} else {
			s, err := m.settings(r.Context())
			if err != nil || !validOrigin(s.PublicURL) || in.ClientID == "" || secret.ClientSecret == "" {
				platform.Error(w, 400, "Configure the public origin, client ID and client secret before enabling SSO")
				return
			}
		}
	}
	if in.ID == "" {
		in.ID = platform.ID()
	}
	raw, _ := json.Marshal(secret)
	directory, _ := json.Marshal(in.Directory)
	_, err := m.DB.Exec(r.Context(), `INSERT INTO auth_providers(id,name,kind,issuer,client_id,secret,enabled,directory) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO UPDATE SET name=$2,secret=$6,enabled=$7,directory=$8,version=auth_providers.version+1`, in.ID, in.Name, in.Kind, in.Issuer, in.ClientID, m.Vault.Seal(string(raw)), in.Enabled, directory)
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
	return &http.Client{Timeout: 15 * time.Second, Transport: httpsTransport{&http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}
func (m *Module) oauthConfig(ctx context.Context, p Provider, s providerSecret) (*oauth2.Config, *oidc.Provider, *http.Client, error) {
	settings, err := m.settings(ctx)
	if err != nil || !validOrigin(settings.PublicURL) {
		return nil, nil, nil, errors.New("Configure public origin")
	}
	client, err := providerClient(s)
	if err != nil {
		return nil, nil, nil, err
	}
	cfg := &oauth2.Config{ClientID: p.ClientID, ClientSecret: s.ClientSecret, RedirectURL: settings.PublicURL + "/auth/callback/" + p.ID}
	if p.Kind == "github" {
		cfg.Endpoint = oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token", AuthStyle: oauth2.AuthStyleInParams}
		cfg.Scopes = []string{"read:user"}
		return cfg, nil, client, nil
	}
	if p.Kind != "oidc" && p.Kind != "google" {
		return nil, nil, nil, errors.New("Not an OAuth provider")
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, client), p.Issuer)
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
}

func (m *Module) startProvider(w http.ResponseWriter, r *http.Request) { m.providerStart(w, r, "") }
func (m *Module) linkProvider(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	m.providerStart(w, r, platform.CurrentUser(r).ID)
}
func (m *Module) providerStart(w http.ResponseWriter, r *http.Request, user string) {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if m.limited("oauth:" + ip) {
		platform.Error(w, 429, "Too many sign-in attempts")
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil || !p.Enabled {
		platform.Error(w, 404, "Provider unavailable")
		return
	}
	cfg, _, client, err := m.oauthConfig(r.Context(), p, s)
	if err != nil {
		platform.Error(w, 400, "Provider discovery failed; check configuration and CA trust")
		return
	}
	defer client.CloseIdleConnections()
	flow := oauthFlow{ProviderID: p.ID, Version: p.Version, Verifier: oauth2.GenerateVerifier(), Nonce: randomToken()}
	if user != "" {
		flow.Session = digest(cookieValue(r, "wmi_session"))
	}
	state, err := m.challenge(r.Context(), user, "oauth", flow)
	if err != nil {
		platform.Error(w, 500, "Could not start sign-in")
		return
	}
	m.cookie(w, "wmi_oauth", state, 300, true)
	platform.JSON(w, 200, map[string]string{"url": cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(flow.Verifier), oauth2.SetAuthURLParam("nonce", flow.Nonce), oauth2.SetAuthURLParam("prompt", "select_account"))})
}
func (m *Module) providerCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	fail := func() {
		platform.Audit(m.DB, r, "auth.sso", r.PathValue("id"), "failed")
		http.Redirect(w, r, "/?auth=failed", 303)
	}
	state := r.URL.Query().Get("state")
	if state == "" || state != cookieValue(r, "wmi_oauth") {
		fail()
		return
	}
	m.cookie(w, "wmi_oauth", "", -1, true)
	var flow oauthFlow
	linkedUser, err := m.readChallenge(r.Context(), state, "oauth", &flow, true)
	if err != nil || flow.ProviderID != r.PathValue("id") {
		fail()
		return
	}
	p, s, err := m.provider(r.Context(), flow.ProviderID)
	if err != nil || !p.Enabled || p.Version != flow.Version {
		fail()
		return
	}
	cfg, provider, client, err := m.oauthConfig(r.Context(), p, s)
	if err != nil {
		fail()
		return
	}
	defer client.CloseIdleConnections()
	ctx := oidc.ClientContext(r.Context(), client)
	token, err := cfg.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		fail()
		return
	}
	subject := ""
	var groups []string
	if p.Kind == "github" {
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/user", nil)
		req.Header.Set("Authorization", "Bearer "+token.AccessToken)
		req.Header.Set("Accept", "application/vnd.github+json")
		res, err := client.Do(req)
		if err != nil {
			fail()
			return
		}
		defer res.Body.Close()
		var info struct {
			ID json.Number `json:"id"`
		}
		if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&info) != nil {
			fail()
			return
		}
		subject = info.ID.String()
	} else {
		raw, ok := token.Extra("id_token").(string)
		if !ok {
			fail()
			return
		}
		idToken, err := provider.Verifier(&oidc.Config{ClientID: p.ClientID}).Verify(ctx, raw)
		if err != nil || idToken.Nonce != flow.Nonce {
			fail()
			return
		}
		subject = idToken.Subject
		if p.Directory.Groups != "" {
			var claims map[string]any
			if idToken.Claims(&claims) == nil {
				groups = claimGroups(claims, p.Directory.Groups)
			}
		}
	}
	if subject == "" || len(subject) > 1024 {
		fail()
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	var version int
	if err = tx.QueryRow(ctx, `SELECT version FROM auth_providers WHERE id=$1 AND enabled FOR SHARE`, p.ID).Scan(&version); err != nil || version != flow.Version {
		fail()
		return
	}
	if linkedUser != "" {
		var valid bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.user_id=$2 AND s.expires_at>now() AND u.status='active')`, flow.Session, linkedUser).Scan(&valid); err != nil || !valid {
			fail()
			return
		}
		if _, err = tx.Exec(ctx, `INSERT INTO auth_identities VALUES($1,$2,$3,$4)`, platform.ID(), linkedUser, p.ID, subject); err != nil {
			fail()
			return
		}
		if err = tx.Commit(ctx); err != nil {
			fail()
			return
		}
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: linkedUser, Username: "linked-user:" + linkedUser}))
		platform.Audit(m.DB, r, "auth.identity.link", p.ID, "success")
		http.Redirect(w, r, "/?auth=linked", 303)
		return
	}
	var id string
	err = tx.QueryRow(ctx, `SELECT user_id FROM auth_identities WHERE provider_id=$1 AND subject=$2`, p.ID, subject).Scan(&id)
	if err != nil {
		var registration, approval bool
		if err = tx.QueryRow(ctx, `SELECT registration,approval FROM auth_settings FOR SHARE`).Scan(&registration, &approval); err != nil || !registration {
			fail()
			return
		}
		id = platform.ID()
		status := "active"
		if approval {
			status = "pending"
		}
		name := p.Kind + "-" + strings.ReplaceAll(id, "-", "")[:16]
		if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source) VALUES($1,$2,'','viewer',$3,'default')`, id, name, status); err != nil {
			fail()
			return
		}
		if _, err = tx.Exec(ctx, `INSERT INTO auth_identities(id,user_id,provider_id,subject) VALUES($1,$2,$3,$4)`, platform.ID(), id, p.ID, subject); err != nil {
			fail()
			return
		}
	}
	if _, err = m.applyMappings(ctx, tx, id, p.ID, groups, p.Directory.Groups != ""); err != nil {
		fail()
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE auth_identities SET last_login=now() WHERE user_id=$1 AND provider_id=$2`, id, p.ID); err != nil {
		fail()
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail()
		return
	}
	u, err := m.currentUser(ctx, id)
	if err != nil {
		http.Redirect(w, r, "/?auth=pending", 303)
		return
	}
	m.primary(w, r, u, true)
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
