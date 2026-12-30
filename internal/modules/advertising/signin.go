package advertising

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Signing in to a network. Someone who manages Advertising starts it, which
// keeps a single-use state bound to them and to their browser (a
// SameSite=Lax cookie, since the session cookie is Strict and does not come
// back from another site); the network returns them to callbackPath, where
// the state, the browser and the person are checked before the code is used.

const (
	callbackPath = "/oauth/advertising"
	signInCookie = "wmi_ads_"
	signInLife   = 10 * time.Minute
)

// Purposes the module's secrets are sealed for, each bound to its row.
const (
	secretPurpose    = "advertising.app"
	developerPurpose = "advertising.developer"
	accessPurpose    = "advertising.access"
	refreshPurpose   = "advertising.refresh"
	verifierPurpose  = "advertising.verifier"
)

var _ = platform.AuditSecrets("PUT /api/advertising/networks/{network}", "clientSecret", "developerToken")

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NetworkApp is an ad network and the developer app this installation signs
// in with. Its secrets are never shown again.
type NetworkApp struct {
	Network    string `json:"network"`
	Label      string `json:"label"`
	Configured bool   `json:"configured"`
	ClientID   string `json:"clientId"`
	// HasDeveloperToken says whether a Google Ads developer token is saved.
	HasDeveloperToken bool `json:"hasDeveloperToken"`
	// NeedsDeveloperToken says whether the network asks for one.
	NeedsDeveloperToken bool       `json:"needsDeveloperToken"`
	Revision            int        `json:"revision"`
	UpdatedBy           string     `json:"updatedBy"`
	UpdatedAt           *time.Time `json:"updatedAt"`
}

// NetworkList is every network, and the address their apps must allow.
type NetworkList struct {
	RedirectURL string       `json:"redirectUrl"`
	Networks    []NetworkApp `json:"networks"`
}

// NetworkInput saves a network's app. An empty secret keeps the saved one.
type NetworkInput struct {
	ClientID       string `json:"clientId"`
	ClientSecret   string `json:"clientSecret"`
	DeveloperToken string `json:"developerToken"`
	Revision       int    `json:"revision"`
}

// SignInStart is where to send the browser.
type SignInStart struct {
	URL string `json:"url"`
}

func (m *Module) redirectURL(ctx context.Context) string {
	if m.PublicURL == nil {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(m.PublicURL(ctx)), "/")
	if u, err := url.Parse(base); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return base + callbackPath
}

func (m *Module) apps(ctx context.Context) ([]NetworkApp, error) {
	rows, err := m.DB.Query(ctx, `SELECT network,client_id,developer_token<>'',revision,updated_by,updated_at FROM advertising_apps WHERE tenant_id=$1`, owner(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	saved := map[string]NetworkApp{}
	for rows.Next() {
		x := NetworkApp{Configured: true}
		if err = rows.Scan(&x.Network, &x.ClientID, &x.HasDeveloperToken, &x.Revision, &x.UpdatedBy, &x.UpdatedAt); err != nil {
			return nil, err
		}
		saved[x.Network] = x
	}
	out := make([]NetworkApp, 0, len(networkOrder))
	for _, n := range networkOrder {
		x := saved[n]
		x.Network, x.Label, x.NeedsDeveloperToken = n, networkLabels[n], n == Google
		out = append(out, x)
	}
	return out, rows.Err()
}

// app opens a network's saved app.
func (m *Module) app(ctx context.Context, name string) (app, error) {
	var id, secret, developer string
	var a app
	if err := m.DB.QueryRow(ctx, `SELECT id::text,client_id,secret,developer_token FROM advertising_apps WHERE tenant_id=$1 AND network=$2`, owner(ctx), name).Scan(&id, &a.id, &secret, &developer); err != nil {
		return a, err
	}
	b, err := m.Vault.OpenBytesFor(secretPurpose, id, secret)
	if err != nil {
		return a, err
	}
	a.secret = string(b)
	if developer != "" {
		if b, err = m.Vault.OpenBytesFor(developerPurpose, id, developer); err != nil {
			return a, err
		}
		a.developer = string(b)
	}
	return a, nil
}

func (m *Module) listNetworks(w http.ResponseWriter, r *http.Request) {
	if !m.mustManage(w, r) {
		return
	}
	list, err := m.apps(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the ad networks")
		return
	}
	platform.JSON(w, 200, NetworkList{m.redirectURL(r.Context()), list})
}

func plain(s string, most int) bool {
	return len(s) <= most && !strings.ContainsFunc(s, func(r rune) bool { return r <= 0x20 || r >= 0x7f })
}

func (m *Module) saveNetwork(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("network")
	if !m.mustManage(w, r) {
		return
	}
	if m.networks[name] == nil {
		platform.Error(w, 404, "Unknown ad network")
		return
	}
	var in NetworkInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.ClientID, in.ClientSecret, in.DeveloperToken = strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret), strings.TrimSpace(in.DeveloperToken)
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not save the ad network") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	var id, oldClient, secret, developer string
	var revision int
	err = tx.QueryRow(ctx, `SELECT id::text,client_id,secret,developer_token,revision FROM advertising_apps WHERE tenant_id=$1 AND network=$2 FOR UPDATE`, owner(ctx), name).
		Scan(&id, &oldClient, &secret, &developer, &revision)
	if err != nil && !missing(err) {
		fail()
		return
	}
	switch {
	case in.ClientID == "" || !plain(in.ClientID, 300) || !plain(in.ClientSecret, 500) || !plain(in.DeveloperToken, 200):
		platform.Error(w, 400, "Give the app's ID and secret as the network shows them, without spaces")
		return
	case revision != in.Revision:
		platform.Error(w, 409, "This network changed since you opened it; reload it")
		return
	case in.ClientSecret == "" && (id == "" || in.ClientID != oldClient):
		platform.Error(w, 400, "Give the app's secret")
		return
	case name == Google && in.DeveloperToken == "" && developer == "":
		platform.Error(w, 400, "Google Ads also needs a developer token")
		return
	case name != Google && in.DeveloperToken != "":
		platform.Error(w, 400, "Only Google Ads uses a developer token")
		return
	}
	if id == "" {
		id = platform.ID()
	}
	if in.ClientSecret != "" {
		secret = m.Vault.SealBytesFor(secretPurpose, id, []byte(in.ClientSecret))
	}
	if in.DeveloperToken != "" {
		developer = m.Vault.SealBytesFor(developerPurpose, id, []byte(in.DeveloperToken))
	}
	tag, err := tx.Exec(ctx, `INSERT INTO advertising_apps(id,network,client_id,secret,developer_token,updated_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(id) DO UPDATE SET client_id=$3,secret=$4,developer_token=$5,updated_by=$6,updated_at=now(),revision=advertising_apps.revision+1`,
		id, name, in.ClientID, secret, developer, platform.CurrentUser(r).Username, owner(ctx))
	if err == nil && tag.RowsAffected() == 1 && oldClient != "" && oldClient != in.ClientID {
		// Tokens belong to the app they were given to.
		_, err = tx.Exec(ctx, `UPDATE advertising_connections SET state='signin',message='The app changed; sign in again' WHERE tenant_id=$1 AND network=$2 AND state='connected'`, owner(ctx), name)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "advertising.network.update", name, "success", map[string]string{"clientId": oldClient},
			map[string]any{"clientId": in.ClientID, "secretChanged": in.ClientSecret != "", "developerTokenChanged": in.DeveloperToken != ""})
	}
	if err != nil || tx.Commit(ctx) != nil {
		fail()
		return
	}
	m.listNetworks(w, r)
}

// deleteNetwork forgets a network's app, once nobody is signed in with it.
func (m *Module) deleteNetwork(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("network")
	if !m.mustManage(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM advertising_apps WHERE tenant_id=$1 AND network=$2
 AND NOT EXISTS(SELECT 1 FROM advertising_connections WHERE tenant_id=$1 AND network=$2 AND state='connected')`, owner(r.Context()), name)
	if err != nil {
		platform.Error(w, 500, "Could not remove the ad network's app")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "There is no app to remove, or someone is still signed in with it; disconnect them first")
		return
	}
	m.audited(r, "advertising.network.delete", name, nil, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) startSignIn(w http.ResponseWriter, r *http.Request) {
	name, ctx := r.PathValue("network"), r.Context()
	if !m.mustManage(w, r) {
		return
	}
	n := m.networks[name]
	if n == nil {
		platform.Error(w, 404, "Unknown ad network")
		return
	}
	redirect := m.redirectURL(ctx)
	if redirect == "" {
		platform.Error(w, 409, "Set the public address in the sign-in settings of Identity & Access first; ad networks return to it")
		return
	}
	a, err := m.app(ctx, name)
	if missing(err) {
		platform.Error(w, 409, "Add the network's app first")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not open the network's app")
		return
	}
	state, browser, verifier := random(), random(), random()
	hash := hashOf(state)
	if _, err = m.DB.Exec(ctx, `DELETE FROM advertising_signins WHERE expires_at<$1`, m.now()); err == nil {
		_, err = m.DB.Exec(ctx, `INSERT INTO advertising_signins(state_hash,browser_hash,network,user_id,verifier,redirect,expires_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			hash, hashOf(browser), name, platform.CurrentUser(r).ID, m.Vault.SealBytesFor(verifierPurpose, hash, []byte(verifier)), redirect, m.now().Add(signInLife), owner(ctx))
	}
	if err != nil {
		platform.Error(w, 500, "Could not start the sign-in")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: signInCookie + hash[:16], Value: browser, Path: callbackPath, MaxAge: int(signInLife.Seconds()),
		HttpOnly: true, Secure: strings.HasPrefix(redirect, "https:"), SameSite: http.SameSiteLaxMode})
	sum := sha256.Sum256([]byte(verifier))
	m.audited(r, "advertising.signin.start", name, nil, nil)
	platform.JSON(w, 200, SignInStart{n.signInURL(a, redirect, state, base64.RawURLEncoding.EncodeToString(sum[:]))})
}

var failedPage = template.Must(template.New("failed").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Not Connected</title>
<style>body{font:15px system-ui,sans-serif;background:#f3f5f7;color:#172027;display:grid;place-items:center;min-height:100vh;margin:0}
main{background:#fff;border:1px solid #cbd2d9;border-radius:9px;padding:24px 28px;max-width:440px;overflow-wrap:anywhere}h1{font-size:18px;margin:0 0 8px}a{color:inherit}
@media (prefers-color-scheme:dark){body{background:#0f1215;color:#f3f5f7}main{background:#171b1f;border-color:#30373f}}</style></head>
<body><main><h1>Not Connected</h1><p>{{.Message}}</p><p><a href="{{.Back}}">Back to Advertising</a></p></main></body></html>`))

// callback finishes a sign-in.
func (m *Module) callback(w http.ResponseWriter, r *http.Request) {
	ctx, q := tenant.AsPlatform(r.Context()), r.URL.Query()
	home := "/#" + url.PathEscape(accountsPage)
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	fail := func(status int, message string) {
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
		w.WriteHeader(status)
		_ = failedPage.Execute(w, map[string]string{"Message": message, "Back": home})
	}
	state := q.Get("state")
	if state == "" || len(state) > 200 {
		fail(400, "The ad network did not say which sign-in this is. Start again from Connections in Advertising.")
		return
	}
	hash := hashOf(state)
	name := signInCookie + hash[:16]
	http.SetCookie(w, &http.Cookie{Name: name, Path: callbackPath, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	var browser, network, userID, sealed, redirect string
	var expires time.Time
	var ten int64
	// Taken once, whatever happens next.
	err := m.DB.QueryRow(ctx, `DELETE FROM advertising_signins WHERE state_hash=$1 RETURNING browser_hash,network,user_id,verifier,redirect,expires_at,tenant_id`, hash).
		Scan(&browser, &network, &userID, &sealed, &redirect, &expires, &ten)
	if err != nil || m.now().After(expires) {
		fail(400, "This sign-in has expired or was already used. Start again from Connections in Advertising.")
		return
	}
	cookie, err := r.Cookie(name)
	if err != nil || subtle.ConstantTimeCompare([]byte(hashOf(cookie.Value)), []byte(browser)) != 1 {
		fail(400, "Finish the sign-in in the browser that started it.")
		return
	}
	ctx = tenant.With(ctx, tenant.ID(ten))
	var u platform.User
	active := false
	if m.ActiveUser != nil {
		u, active = m.ActiveUser(ctx, userID)
	}
	if !active || u.ID == "" || (u.Role != "admin" && (m.UserHoldsRight == nil || !m.UserHoldsRight(ctx, u.ID, ManageRight))) {
		fail(403, "The account that started this sign-in may no longer manage Advertising.")
		return
	}
	refused := func(status int, message string) {
		m.auditAs(ctx, u, "advertising.connect", network, "failure", map[string]string{"reason": message})
		fail(status, message)
	}
	if e := firstOf(q.Get("error_description"), q.Get("error")); e != "" {
		refused(400, networkLabels[network]+" answered: "+clip(e, 200))
		return
	}
	code := firstOf(q.Get("auth_code"), q.Get("code"))
	if code == "" || len(code) > 4096 {
		refused(400, "The ad network returned without a code. Start again from Connections in Advertising.")
		return
	}
	verifier, err := m.Vault.OpenBytesFor(verifierPurpose, hash, sealed)
	var a app
	if err == nil {
		a, err = m.app(ctx, network)
	}
	if err != nil {
		refused(500, "Could not open the network's app.")
		return
	}
	n := m.networks[network]
	t, p, err := n.exchange(ctx, a, redirect, code, string(verifier))
	if err != nil {
		refused(502, err.Error())
		return
	}
	if p.id == "" {
		refused(502, networkLabels[network]+" did not say who signed in.")
		return
	}
	id, err := m.keep(ctx, network, t, p, u.Username)
	if err != nil {
		slog.ErrorContext(ctx, "Advertising: could not keep a sign-in", "error", err)
		refused(500, "Could not save the sign-in.")
		return
	}
	m.auditAs(ctx, u, "advertising.connect", id, "success", map[string]string{"network": network, "person": p.name})
	// A list that fails now shows on the page and can be tried again.
	if err = m.listAt(ctx, id); err != nil {
		slog.WarnContext(ctx, "Advertising: could not list ad accounts", "network", network, "error", err)
	}
	http.Redirect(w, r, home+"?connected="+id, http.StatusSeeOther)
}

func (m *Module) auditAs(ctx context.Context, u platform.User, action, resource, outcome string, details any) {
	if err := platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: resource,
		Outcome: outcome, Category: "change", Details: details}); err != nil {
		slog.ErrorContext(ctx, "Advertising: a sign-in was not audited", "error", err)
	}
}

// keep saves a sign-in. The same person signing in again renews their
// connection rather than adding another.
func (m *Module) keep(ctx context.Context, network string, t token, p person, by string) (string, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO advertising_connections(id,network,person_id,person,connected_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id,network,person_id) DO UPDATE SET person=$4,connected_by=$5,connected_at=now() RETURNING id::text`,
		platform.ID(), network, p.id, p.name, by, owner(ctx)).Scan(&id); err != nil {
		return "", err
	}
	access, refresh := m.sealToken(id, t)
	if _, err = tx.Exec(ctx, `UPDATE advertising_connections SET access=$2,refresh=$3,expires_at=$4,state='connected',message='' WHERE id=$1`, id, access, refresh, t.expires); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `UPDATE advertising_accounts SET failures=0,message='',next_at=now() WHERE connection_id=$1 AND used`, id); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

func (m *Module) sealToken(id string, t token) (string, string) {
	refresh := ""
	if t.refresh != "" {
		refresh = m.Vault.SealBytesFor(refreshPurpose, id, []byte(t.refresh))
	}
	return m.Vault.SealBytesFor(accessPurpose, id, []byte(t.access)), refresh
}

// session is a connection ready to be used.
type session struct {
	id, network string
	n           network
	app         app
	token       token
	person      person
}

// open readies a connection, renewing its token when that ends soon. A
// token that can only be renewed by a person marks the connection.
func (m *Module) open(ctx context.Context, id string) (session, error) {
	s := session{id: id}
	var access, refresh, state string
	if err := m.DB.QueryRow(ctx, `SELECT network,person_id,person,access,refresh,expires_at,state FROM advertising_connections WHERE id=$1`, id).
		Scan(&s.network, &s.person.id, &s.person.name, &access, &refresh, &s.token.expires, &state); err != nil {
		return s, err
	}
	if state != "connected" {
		return s, errSignIn
	}
	s.n = m.networks[s.network]
	var err error
	if s.app, err = m.app(ctx, s.network); missing(err) {
		return s, errors.New("the app for " + networkLabels[s.network] + " was removed; add it again")
	} else if err != nil {
		return s, err
	}
	b, err := m.Vault.OpenBytesFor(accessPurpose, id, access)
	if err != nil {
		return s, err
	}
	s.token.access = string(b)
	if refresh != "" {
		if b, err = m.Vault.OpenBytesFor(refreshPurpose, id, refresh); err != nil {
			return s, err
		}
		s.token.refresh = string(b)
	}
	if s.token.expires != nil && s.token.expires.Before(m.now().Add(2*time.Minute)) {
		t, err := s.n.renew(ctx, s.app, s.token)
		if err != nil {
			return s, m.spent(ctx, id, err)
		}
		access, refresh = m.sealToken(id, t)
		// A sign-in or disconnect that came first wins.
		if _, err = m.DB.Exec(ctx, `UPDATE advertising_connections SET access=$2,refresh=$3,expires_at=$4 WHERE id=$1 AND state='connected' AND expires_at IS NOT DISTINCT FROM $5`,
			id, access, refresh, t.expires, s.token.expires); err != nil {
			return s, err
		}
		s.token = t
	}
	return s, nil
}
