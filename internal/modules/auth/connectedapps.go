package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Connected apps (docs/CONNECTED-APPS.md) are outside programs people let
// act as them with one click: an administrator registers the app, a person
// approves it in the browser, and the app gets tokens over the OAuth 2.0
// authorization code flow with PKCE. They are separate from the AI
// clients' OAuth (docs/MCP.md), whose tokens reach the MCP endpoint only.
//
// A login reaches only the API scopes the app was registered with and the
// person approved, and acts with the viewer role whatever the person's own
// role is, so what it may change comes from access given to the person on
// the resource itself (a Work project, for instance).

const connectedAppsSchema = `
CREATE TABLE IF NOT EXISTS auth_connected_apps(id uuid PRIMARY KEY,client_id text UNIQUE NOT NULL,name text NOT NULL,description text NOT NULL DEFAULT '',
 redirect_uri text NOT NULL,scopes text[] NOT NULL,secret_digest text NOT NULL,enabled boolean NOT NULL DEFAULT true,created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),secret_changed_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS auth_connected_apps_name ON auth_connected_apps(lower(name));
CREATE TABLE IF NOT EXISTS auth_app_grants(id uuid PRIMARY KEY,app_id uuid NOT NULL REFERENCES auth_connected_apps(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,scopes text[] NOT NULL,assurance text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),last_used timestamptz);
CREATE INDEX IF NOT EXISTS auth_app_grants_user ON auth_app_grants(user_id);
CREATE INDEX IF NOT EXISTS auth_app_grants_app ON auth_app_grants(app_id);
CREATE TABLE IF NOT EXISTS auth_app_tokens(digest text PRIMARY KEY,grant_id uuid NOT NULL REFERENCES auth_app_grants(id) ON DELETE CASCADE,kind text NOT NULL,
 redirect_uri text NOT NULL DEFAULT '',challenge text NOT NULL DEFAULT '',expires_at timestamptz NOT NULL,used_at timestamptz);
CREATE INDEX IF NOT EXISTS auth_app_tokens_grant ON auth_app_tokens(grant_id);
CREATE INDEX IF NOT EXISTS auth_app_tokens_expiry ON auth_app_tokens(expires_at);
-- Apps that only sign people in (appsignin.go).
ALTER TABLE auth_connected_apps ADD COLUMN IF NOT EXISTS sign_in boolean NOT NULL DEFAULT false;
ALTER TABLE auth_app_tokens ADD COLUMN IF NOT EXISTS nonce text NOT NULL DEFAULT '';
ALTER TABLE auth_app_tokens ADD COLUMN IF NOT EXISTS authenticated_at timestamptz;
ALTER TABLE auth_app_tokens ADD COLUMN IF NOT EXISTS amr text[] NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS auth_app_keys(id uuid PRIMARY KEY,private_key text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
`

const (
	appTokenPrefix   = "wmiu_"
	appRefreshPrefix = "wmiv_"
	appSecretPrefix  = "wmis_"

	appAccessLife = time.Hour
	// appRefreshLife is how long a login lasts without use: each refresh
	// starts it again.
	appRefreshLife = 90 * 24 * time.Hour
	appCodeLife    = 2 * time.Minute
	// appSpentLife is how long a used code or refresh token is remembered,
	// so using it again is recognised as theft.
	appSpentLife = 7 * 24 * time.Hour
	// maxAppGrants is how many logins one person may have with one app; the
	// oldest ends when another is approved.
	maxAppGrants = 20
	maxApps      = 200
)

// ConnectedApp is a registered app. Its secret is never returned again.
type ConnectedApp struct {
	ID          string   `json:"id"`
	ClientID    string   `json:"clientId"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	RedirectURI string   `json:"redirectUri"`
	Scopes      []string `json:"scopes"`
	// SignIn is true for an app that only learns who someone is.
	SignIn          bool      `json:"signIn"`
	Enabled         bool      `json:"enabled"`
	CreatedBy       string    `json:"createdBy"`
	CreatedAt       time.Time `json:"createdAt"`
	SecretChangedAt time.Time `json:"secretChangedAt"`
	// People is how many people have a live login with the app.
	People int `json:"people"`
}

// ConnectedAppInput registers or changes an app.
type ConnectedAppInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	RedirectURI string   `json:"redirectUri"`
	Scopes      []string `json:"scopes"`
	// SignIn registers an app that only signs people in, with the scopes
	// of OpenID Connect. It cannot be changed later.
	SignIn  bool `json:"signIn"`
	Enabled bool `json:"enabled"`
}

// ConnectedAppSecret is an app's new secret, shown once.
type ConnectedAppSecret struct {
	ID       string `json:"id"`
	ClientID string `json:"clientId"`
	Secret   string `json:"secret"`
	// Issuer is what an app that signs people in knows this instance by;
	// empty for other apps.
	Issuer string `json:"issuer,omitempty"`
}

// ConnectedAppRequest is what an app asks for on the approval page, as its
// link to /oauth/apps/authorize carried it.
type ConnectedAppRequest struct {
	ResponseType        string `json:"responseType"`
	ClientID            string `json:"clientId"`
	RedirectURI         string `json:"redirectUri"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	CodeChallenge       string `json:"codeChallenge"`
	CodeChallengeMethod string `json:"codeChallengeMethod"`
	Nonce               string `json:"nonce"`
	// Prompt and MaxAge are what a client of OpenID Connect may ask of the
	// sign-in.
	Prompt string `json:"prompt"`
	MaxAge string `json:"maxAge"`
}

// ConnectedAppReview is what the approval page shows.
type ConnectedAppReview struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Scopes      []string `json:"scopes"`
	// ReturnTo is where the browser goes after the answer.
	ReturnTo string `json:"returnTo"`
	Username string `json:"username"`
	// IdleDays is how long the login lasts without use.
	IdleDays int `json:"idleDays"`
	// SignIn is true when the app only learns who the person is.
	SignIn bool `json:"signIn"`
	// Known is true when the person allowed this sign-in before, so the
	// page goes on without asking.
	Known bool `json:"known"`
}

// ConnectedAppRedirect is where the browser goes next.
type ConnectedAppRedirect struct {
	Redirect string `json:"redirect"`
}

// AppConnection is one of a person's logins with an app.
type AppConnection struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Scopes      []string   `json:"scopes"`
	SignIn      bool       `json:"signIn"`
	Enabled     bool       `json:"enabled"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsed    *time.Time `json:"lastUsed"`
}

func (m *Module) registerConnectedApps(private, public *http.ServeMux) {
	public.HandleFunc("POST /oauth/apps/token", m.appToken)
	public.HandleFunc("POST /oauth/apps/revoke", m.appRevoke)
	m.registerAppSignIn(public)
	private.HandleFunc("POST /api/me/connected-apps/review", m.reviewApp)
	private.HandleFunc("POST /api/me/connected-apps/approve", m.approveApp)
	private.HandleFunc("POST /api/me/connected-apps/decline", m.declineApp)
	private.HandleFunc("GET /api/me/connected-apps", m.myApps)
	private.HandleFunc("DELETE /api/me/connected-apps/{id}", m.disconnectApp)
	private.HandleFunc("GET /api/iam/connected-apps", m.listApps)
	private.HandleFunc("POST /api/iam/connected-apps", m.createApp)
	private.HandleFunc("PUT /api/iam/connected-apps/{id}", m.updateApp)
	private.HandleFunc("POST /api/iam/connected-app-signing-key", m.replaceAppKey)
	private.HandleFunc("DELETE /api/iam/connected-apps/{id}", m.removeApp)
	private.HandleFunc("POST /api/iam/connected-apps/{id}/secret", m.rotateAppSecret)
	private.HandleFunc("DELETE /api/iam/connected-apps/{id}/connections", m.disconnectEveryone)
}

// appsClosed refuses connected apps inside tenants: logins act on the
// platform only.
func appsClosed(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 403, "Connected apps are not available inside tenants")
		return true
	}
	return false
}

// liveGrant is true for a grant g with an unused, unexpired refresh token,
// and for one that only signs the person in, which lasts until it is ended.
const liveGrant = `(EXISTS(SELECT 1 FROM auth_app_tokens t WHERE t.grant_id=g.id AND t.kind='refresh' AND t.used_at IS NULL AND t.expires_at>now())
 OR EXISTS(SELECT 1 FROM auth_connected_apps s WHERE s.id=g.app_id AND s.sign_in))`

// --- Administration ---

const appColumns = `a.id::text,a.client_id,a.name,a.description,a.redirect_uri,a.scopes,a.sign_in,a.enabled,a.created_by,a.created_at,a.secret_changed_at,
 (SELECT count(DISTINCT g.user_id) FROM auth_app_grants g WHERE g.app_id=a.id AND ` + liveGrant + `)`

func scanApp(row pgx.Row) (a ConnectedApp, err error) {
	err = row.Scan(&a.ID, &a.ClientID, &a.Name, &a.Description, &a.RedirectURI, &a.Scopes, &a.SignIn, &a.Enabled, &a.CreatedBy, &a.CreatedAt, &a.SecretChangedAt, &a.People)
	return a, err
}

func (m *Module) connectedApp(ctx context.Context, q querier, id string) (ConnectedApp, error) {
	return scanApp(q.QueryRow(ctx, `SELECT `+appColumns+` FROM auth_connected_apps a WHERE a.id::text=$1`, id))
}

func (m *Module) listApps(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || appsClosed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+appColumns+` FROM auth_connected_apps a ORDER BY lower(a.name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load connected apps")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ConnectedApp, error) { return scanApp(row) })
	if err != nil {
		platform.Error(w, 500, "Could not read connected apps")
		return
	}
	if out == nil {
		out = []ConnectedApp{}
	}
	platform.JSON(w, 200, out)
}

// validAppRedirect accepts one https address, or http on this computer for
// development, with nothing in it that could change where a code goes.
func validAppRedirect(raw string) bool {
	if len(raw) > 500 || strings.ContainsAny(raw, "\\ \r\n\t#?") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

func (m *Module) cleanApp(in *ConnectedAppInput) error {
	in.Name = deviceLabel(in.Name)
	in.Description = strings.Join(strings.Fields(in.Description), " ")
	in.RedirectURI = strings.TrimSpace(in.RedirectURI)
	if n := len([]rune(in.Name)); n < 2 || n > 60 {
		return errors.New("Use a name of 2–60 characters")
	}
	if len([]rune(in.Description)) > 300 {
		return errors.New("Use a description of at most 300 characters")
	}
	if !validAppRedirect(in.RedirectURI) {
		return errors.New("The return address must be a full https address without a query or fragment (http only for localhost)")
	}
	if in.SignIn {
		return cleanSignIn(in)
	}
	scopes, ok := m.cleanScopes(in.Scopes)
	if !ok || len(scopes) == 0 {
		return errors.New("Choose 1–50 scopes the API uses (see GET /api/auth/scopes)")
	}
	for _, s := range scopes {
		// The person approves exactly what is listed, so nothing broad or
		// specially guarded may hide in the list.
		if strings.Contains(s, "*") || slices.Contains(m.ExplicitScopes, s) {
			return errors.New("Connected apps cannot have the scope " + s)
		}
	}
	slices.Sort(scopes)
	in.Scopes = slices.Compact(scopes)
	return nil
}

func (m *Module) createApp(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || appsClosed(w, r) || !m.recent(w, r) {
		return
	}
	var in ConnectedAppInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.cleanApp(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	if countRows(ctx, m.DB, `SELECT count(*) FROM auth_connected_apps`) >= maxApps {
		platform.Error(w, 409, "Too many connected apps; delete one first")
		return
	}
	out := ConnectedAppSecret{ID: platform.ID(), ClientID: "app_" + randomToken()[:24], Secret: appSecretPrefix + randomToken()}
	if in.SignIn {
		var err error
		if out.Issuer, err = m.appIssuer(ctx); err != nil {
			platform.Error(w, 400, "Set this installation's public address first (Settings, Authentication): apps know it by that")
			return
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not register the app")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO auth_connected_apps(id,client_id,name,description,redirect_uri,scopes,secret_digest,enabled,created_by,sign_in) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		out.ID, out.ClientID, in.Name, in.Description, in.RedirectURI, in.Scopes, digest(out.Secret), in.Enabled, platform.CurrentUser(r).Username, in.SignIn); err != nil {
		appSaveError(w, err)
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "iam.connected-app.create", out.ID, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not register the app")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, out)
}

func appSaveError(w http.ResponseWriter, err error) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		platform.Error(w, 409, "Another connected app has that name")
		return
	}
	platform.Error(w, 500, "Could not save the app")
}

func (m *Module) updateApp(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || appsClosed(w, r) || !m.recent(w, r) {
		return
	}
	var in ConnectedAppInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.cleanApp(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the app")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.connectedApp(ctx, tx, id)
	if err != nil {
		platform.Error(w, 404, "Connected app not found")
		return
	}
	if before.SignIn != in.SignIn {
		platform.Error(w, 400, "What an app is for cannot be changed; register another one")
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE auth_connected_apps SET name=$2,description=$3,redirect_uri=$4,scopes=$5,enabled=$6 WHERE id::text=$1`,
		id, in.Name, in.Description, in.RedirectURI, in.Scopes, in.Enabled); err != nil {
		appSaveError(w, err)
		return
	}
	if before.SignIn && before.RedirectURI != in.RedirectURI {
		// People said yes to being sent to the old address.
		if _, err = tx.Exec(ctx, `DELETE FROM auth_app_grants WHERE app_id::text=$1`, id); err != nil {
			appSaveError(w, err)
			return
		}
	}
	after, err := m.connectedApp(ctx, tx, id)
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "iam.connected-app.update", id, "success", before, after)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the app")
		return
	}
	platform.JSON(w, 200, after)
}

// changeApp runs one audited statement on the app in the path.
func (m *Module) changeApp(w http.ResponseWriter, r *http.Request, action, sql string, args ...any) bool {
	if !platform.RequireRole(w, r, "admin") || appsClosed(w, r) || !m.recent(w, r) {
		return false
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the app")
		return false
	}
	defer tx.Rollback(ctx)
	app, err := m.connectedApp(ctx, tx, id)
	if err != nil {
		platform.Error(w, 404, "Connected app not found")
		return false
	}
	if _, err = tx.Exec(ctx, sql, append([]any{id}, args...)...); err == nil {
		err = platform.AuditTx(ctx, tx, r, action, id, "success", map[string]any{"name": app.Name, "people": app.People}, nil)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the app")
		return false
	}
	return true
}

func (m *Module) removeApp(w http.ResponseWriter, r *http.Request) {
	if m.changeApp(w, r, "iam.connected-app.delete", `DELETE FROM auth_connected_apps WHERE id::text=$1`) {
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

func (m *Module) disconnectEveryone(w http.ResponseWriter, r *http.Request) {
	if m.changeApp(w, r, "iam.connected-app.disconnect-all", `DELETE FROM auth_app_grants WHERE app_id::text=$1`) {
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

func (m *Module) rotateAppSecret(w http.ResponseWriter, r *http.Request) {
	secret := appSecretPrefix + randomToken()
	if !m.changeApp(w, r, "iam.connected-app.secret", `UPDATE auth_connected_apps SET secret_digest=$2,secret_changed_at=now() WHERE id::text=$1`, digest(secret)) {
		return
	}
	out := ConnectedAppSecret{ID: r.PathValue("id"), Secret: secret}
	if a, err := m.connectedApp(r.Context(), m.DB, out.ID); err == nil && a.SignIn {
		out.Issuer, _ = m.appIssuer(r.Context())
	}
	_ = m.DB.QueryRow(r.Context(), `SELECT client_id FROM auth_connected_apps WHERE id::text=$1`, out.ID).Scan(&out.ClientID)
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, out)
}

// --- Approval ---

// readAppRequest checks an app's request. Nothing is ever sent to a return
// address that is not exactly the registered one: every error is answered
// here, on this instance's own page.
func (m *Module) readAppRequest(w http.ResponseWriter, r *http.Request) (in ConnectedAppRequest, app ConnectedApp, scopes []string, ok bool) {
	if appsClosed(w, r) || !platform.Decode(w, r, &in) {
		return
	}
	app, err := scanApp(m.DB.QueryRow(r.Context(), `SELECT `+appColumns+` FROM auth_connected_apps a WHERE a.client_id=$1 AND a.enabled`, in.ClientID))
	switch {
	case err != nil:
		platform.Error(w, 404, "This app is not registered here, or an administrator turned it off")
		return
	case in.RedirectURI != app.RedirectURI:
		platform.Error(w, 400, "The app sent a return address it is not registered with")
		return
	case in.ResponseType != "code":
		platform.Error(w, 400, "The app asked for a kind of sign-in that is not offered (use response_type=code)")
		return
	case in.CodeChallengeMethod != "S256" || len(in.CodeChallenge) != 43 || !pkceValue.MatchString(in.CodeChallenge):
		platform.Error(w, 400, "The app sent an invalid code challenge; start again from the app")
		return
	case in.State == "" || len(in.State) > 500 || len(in.Nonce) > 500:
		platform.Error(w, 400, "The app sent an invalid state; start again from the app")
		return
	}
	scopes = strings.Fields(in.Scope)
	if app.SignIn {
		if !slices.Contains(scopes, "openid") {
			platform.Error(w, 400, "This app is registered to sign people in only (it must ask for the scope openid)")
			return
		}
		if wrong := checkSignIn(in); wrong != "" {
			platform.Error(w, 400, wrong)
			return
		}
		// What is told is what the administrator chose, whatever the app
		// asks: many apps cannot ask for groups.
		return in, app, app.Scopes, true
	}
	if len(scopes) == 0 {
		scopes = app.Scopes
	}
	for _, s := range scopes {
		if !slices.Contains(app.Scopes, s) {
			platform.Error(w, 400, "The app asked for access it is not registered for")
			return
		}
	}
	scopes = slices.Clone(scopes)
	slices.Sort(scopes)
	return in, app, slices.Compact(scopes), true
}

func (m *Module) reviewApp(w http.ResponseWriter, r *http.Request) {
	in, app, scopes, ok := m.readAppRequest(w, r)
	if !ok {
		return
	}
	u, _ := url.Parse(in.RedirectURI)
	// With any prompt the app wants the person to see this page.
	known := app.SignIn && strings.TrimSpace(in.Prompt) == "" && m.knownSignIn(r.Context(), app.ID, platform.CurrentUser(r).ID, scopes)
	platform.JSON(w, 200, ConnectedAppReview{SignIn: app.SignIn, Known: known, Name: app.Name, Description: app.Description, Scopes: scopes, ReturnTo: u.Scheme + "://" + u.Host,
		Username: platform.CurrentUser(r).Username, IdleDays: int(appRefreshLife / (24 * time.Hour))})
}

func appReturnTo(redirect string, q url.Values) ConnectedAppRedirect {
	return ConnectedAppRedirect{Redirect: redirect + "?" + q.Encode()}
}

func (m *Module) declineApp(w http.ResponseWriter, r *http.Request) {
	in, _, _, ok := m.readAppRequest(w, r)
	if !ok {
		return
	}
	platform.JSON(w, 200, appReturnTo(in.RedirectURI, url.Values{"error": {"access_denied"}, "state": {in.State}}))
}

// approveApp is the person's Allow. It makes a credential, so like an API
// key it needs a browser session with a recent sign-in, and the login
// carries that session's assurance.
func (m *Module) approveApp(w http.ResponseWriter, r *http.Request) {
	in, app, scopes, ok := m.readAppRequest(w, r)
	if ok && app.SignIn {
		m.approveSignIn(w, r, in, app, scopes)
		return
	}
	if !ok || !m.recent(w, r) {
		return
	}
	if _, ok = m.browserSession(w, r); !ok {
		return
	}
	assurance, ok := m.keyAssurance(w, r, "viewer")
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 403, "Sign in again to allow the app")
		return
	}
	defer tx.Rollback(ctx)
	grant, code := platform.ID(), randomToken()
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM auth_app_tokens WHERE expires_at<now()`, nil},
		{`DELETE FROM auth_app_grants g WHERE NOT EXISTS(SELECT 1 FROM auth_app_tokens t WHERE t.grant_id=g.id AND t.kind IN ('code','refresh') AND t.used_at IS NULL)
 AND NOT EXISTS(SELECT 1 FROM auth_connected_apps s WHERE s.id=g.app_id AND s.sign_in)`, nil},
		{`DELETE FROM auth_app_grants WHERE id IN (SELECT id FROM auth_app_grants WHERE user_id::text=$1 AND app_id::text=$2 ORDER BY created_at DESC OFFSET $3)`, []any{u.ID, app.ID, maxAppGrants - 1}},
		{`INSERT INTO auth_app_grants(id,app_id,user_id,scopes,assurance) VALUES($1,$2,$3,$4,$5)`, []any{grant, app.ID, u.ID, scopes, assurance}},
		{`INSERT INTO auth_app_tokens(digest,grant_id,kind,redirect_uri,challenge,expires_at) VALUES($1,$2,'code',$3,$4,$5)`, []any{digest(code), grant, in.RedirectURI, in.CodeChallenge, time.Now().Add(appCodeLife)}},
	} {
		if _, err = tx.Exec(ctx, s.sql, s.args...); err != nil {
			platform.Error(w, 500, "Could not allow the app")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "auth.connected-app.approve", app.ID, "success", nil, map[string]any{"app": app.Name, "scopes": scopes}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not allow the app")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, appReturnTo(in.RedirectURI, url.Values{"code": {code}, "state": {in.State}}))
}

func (m *Module) myApps(w http.ResponseWriter, r *http.Request) {
	if appsClosed(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT g.id::text,a.name,a.description,ARRAY(SELECT s FROM unnest(g.scopes) s WHERE s=ANY(a.scopes) ORDER BY s),a.sign_in,a.enabled,g.created_at,g.last_used
 FROM auth_app_grants g JOIN auth_connected_apps a ON a.id=g.app_id WHERE g.user_id::text=$1 AND `+liveGrant+` ORDER BY lower(a.name),g.created_at DESC`, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load your connected apps")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c AppConnection, err error) {
		err = row.Scan(&c.ID, &c.Name, &c.Description, &c.Scopes, &c.SignIn, &c.Enabled, &c.CreatedAt, &c.LastUsed)
		return c, err
	})
	if err != nil {
		platform.Error(w, 500, "Could not read your connected apps")
		return
	}
	if out == nil {
		out = []AppConnection{}
	}
	platform.JSON(w, 200, out)
}

// disconnectApp ends one of the person's own logins. It only takes access
// away, so it asks for no recent sign-in.
func (m *Module) disconnectApp(w http.ResponseWriter, r *http.Request) {
	if appsClosed(w, r) {
		return
	}
	var app string
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM auth_app_grants WHERE id::text=$1 AND user_id::text=$2 RETURNING app_id::text`, r.PathValue("id"), platform.CurrentUser(r).ID).Scan(&app); err != nil {
		platform.Error(w, 404, "Connected app not found")
		return
	}
	platform.Audit(m.DB, r, "auth.connected-app.disconnect", app, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// --- Tokens ---

func appError(w http.ResponseWriter, status int, code, description string) {
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, status, map[string]string{"error": code, "error_description": description})
}

// appClient reads a form request from an app and proves the app with its
// secret (HTTP Basic, or client_id and client_secret in the form).
func (m *Module) appClient(w http.ResponseWriter, r *http.Request) (id string, ok bool) {
	if m.limitedFor("app-token:"+m.limitKey(r), 120, time.Minute) {
		w.Header().Set("Retry-After", "60")
		appError(w, 429, "slow_down", "Too many token requests from this address")
		return "", false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.ParseForm() != nil {
		appError(w, 400, "invalid_request", "Send the request as a form")
		return "", false
	}
	client, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if user, pass, basic := r.BasicAuth(); basic {
		client, _ = url.QueryUnescape(user)
		secret, _ = url.QueryUnescape(pass)
	}
	var want string
	err := m.DB.QueryRow(r.Context(), `SELECT id::text,secret_digest FROM auth_connected_apps WHERE client_id=$1 AND enabled`, client).Scan(&id, &want)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		appError(w, 500, "server_error", "Try again")
		return "", false
	}
	if err != nil || subtle.ConstantTimeCompare([]byte(digest(secret)), []byte(want)) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="WeManageIt"`)
		appError(w, 401, "invalid_client", "The app ID or secret is wrong, or the app is turned off")
		return "", false
	}
	return id, true
}

// appToken exchanges an approval code, or a refresh token, for new tokens.
func (m *Module) appToken(w http.ResponseWriter, r *http.Request) {
	app, ok := m.appClient(w, r)
	if !ok {
		return
	}
	kind, sent := "", ""
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		kind, sent = "code", r.PostForm.Get("code")
	case "refresh_token":
		kind, sent = "refresh", r.PostForm.Get("refresh_token")
	default:
		appError(w, 400, "unsupported_grant_type", "Use authorization_code or refresh_token")
		return
	}
	ctx := r.Context()
	fault := func() { appError(w, 500, "server_error", "Try again") }
	// Read before anything is locked, and only for apps that need it.
	var keys []jose.JSONWebKey
	var signs bool
	err := m.DB.QueryRow(ctx, `SELECT sign_in FROM auth_connected_apps WHERE id::text=$1`, app).Scan(&signs)
	if err == nil && signs {
		keys, err = m.signingKeys(ctx)
	}
	if err != nil {
		fault()
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fault()
		return
	}
	defer tx.Rollback(ctx)
	var grant, userID, username, status, redirect, challenge string
	var expired, signIn bool
	var used *time.Time
	var scopes []string
	// The grant row is locked too, so a login being disconnected cannot
	// leave tokens behind.
	err = tx.QueryRow(ctx, `SELECT g.id::text,u.id::text,u.username,CASE WHEN u.expires_at<=now() THEN 'expired' ELSE u.status END,t.redirect_uri,t.challenge,t.expires_at<=now(),t.used_at,a.sign_in,
 ARRAY(SELECT s FROM unnest(g.scopes) s WHERE s=ANY(a.scopes) ORDER BY s)
 FROM auth_app_tokens t JOIN auth_app_grants g ON g.id=t.grant_id JOIN auth_connected_apps a ON a.id=g.app_id JOIN users u ON u.id=g.user_id
 WHERE t.digest=$1 AND t.kind=$2 AND g.app_id::text=$3 FOR UPDATE OF t,g`, digest(sent), kind, app).Scan(&grant, &userID, &username, &status, &redirect, &challenge, &expired, &used, &signIn, &scopes)
	if errors.Is(err, pgx.ErrNoRows) {
		appError(w, 400, "invalid_grant", "The code or refresh token is not valid; the person must connect again")
		return
	}
	if err != nil {
		fault()
		return
	}
	// end finishes the login: the person must approve the app again.
	end := func(reason string) {
		_, err := tx.Exec(ctx, `DELETE FROM auth_app_grants WHERE id::text=$1`, grant)
		if err == nil {
			err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: username, ActorID: userID, Action: "auth.connected-app.disconnect", Resource: app, Outcome: "failed: " + reason, Address: platform.ClientIP(r)})
		}
		if err != nil || tx.Commit(ctx) != nil {
			fault()
			return
		}
		appError(w, 400, "invalid_grant", "The login has ended; the person must connect again")
	}
	switch {
	case used != nil:
		// Used twice: someone has a copy.
		end(kind + " used twice")
		return
	case expired:
		end(kind + " expired")
		return
	case status != "active":
		appError(w, 400, "invalid_grant", "The person's account is not active")
		return
	case kind == "code" && (r.PostForm.Get("redirect_uri") != redirect || !pkceMatches(r.PostForm.Get("code_verifier"), challenge)):
		end("verifier or return address did not match")
		return
	}
	if signIn {
		if len(keys) == 0 {
			fault()
			return
		}
		m.signInTokens(w, r, tx, keys, digest(sent), grant, userID)
		return
	}
	access, refresh := appTokenPrefix+randomToken(), appRefreshPrefix+randomToken()
	now := time.Now()
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM auth_app_tokens WHERE grant_id::text=$1 AND expires_at<now()`, []any{grant}},
		{`UPDATE auth_app_tokens SET used_at=now(),expires_at=$2 WHERE digest=$1`, []any{digest(sent), now.Add(appSpentLife)}},
		{`INSERT INTO auth_app_tokens(digest,grant_id,kind,expires_at) VALUES($1,$2,'access',$3)`, []any{digest(access), grant, now.Add(appAccessLife)}},
		{`INSERT INTO auth_app_tokens(digest,grant_id,kind,expires_at) VALUES($1,$2,'refresh',$3)`, []any{digest(refresh), grant, now.Add(appRefreshLife)}},
	} {
		if _, err = tx.Exec(ctx, s.sql, s.args...); err != nil {
			fault()
			return
		}
	}
	if kind == "code" {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: username, ActorID: userID, Action: "auth.connected-app.connect", Resource: app, Outcome: "success", Address: platform.ClientIP(r)})
	}
	if err != nil || tx.Commit(ctx) != nil {
		fault()
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	platform.JSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(appAccessLife / time.Second), "refresh_token": refresh, "scope": strings.Join(scopes, " ")})
}

// appRevoke ends the login a token belongs to (RFC 7009). Unknown tokens
// answer 200 too.
func (m *Module) appRevoke(w http.ResponseWriter, r *http.Request) {
	app, ok := m.appClient(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var userID, username string
	err := m.DB.QueryRow(ctx, `WITH g AS (DELETE FROM auth_app_grants WHERE app_id::text=$2 AND id IN (SELECT grant_id FROM auth_app_tokens WHERE digest=$1) RETURNING user_id)
 SELECT u.id::text,u.username FROM users u JOIN g ON g.user_id=u.id`, digest(r.PostForm.Get("token")), app).Scan(&userID, &username)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		appError(w, 500, "server_error", "Try again")
		return
	}
	if err == nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: username, ActorID: userID, Action: "auth.connected-app.disconnect", Resource: app, Outcome: "success: by the app", Address: platform.ClientIP(r)})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
}

// AppsRefused are operations no connected app may call, whatever its
// scopes: each makes a secret or public address that would go on working,
// some with the person's own role, after the app is disconnected.
var AppsRefused = []string{
	"POST /api/work/ical-token",
	"POST /api/work/projects/{project}/hooks",
	"PUT /api/work/projects/{project}/hooks/{id}",
	"PUT /api/work/projects/{project}/forms/{id}/link",
	"POST /api/changes/ical-token",
	"POST /api/oncall/schedules/{id}/ics",
	"POST /api/observe/public-dashboards",
	"POST /api/file-shares/{id}/links",
	"POST /api/share-users/{id}/secrets",
	"POST /api/web-analytics/sites/{id}/shares",
	"POST /api/errors/projects/{id}/keys",
	"POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks",
}

// protectApp serves a request made with an app's access token: as the
// person, with the viewer role, within the approved scopes, on the
// platform. protectAPI has refused the account security paths already.
func (m *Module) protectApp(next http.Handler, w http.ResponseWriter, r *http.Request, token string) {
	var u platform.User
	var grant, assurance string
	var scopes []string
	err := m.DB.QueryRow(r.Context(), `SELECT u.id::text,u.username,g.id::text,g.assurance,ARRAY(SELECT s FROM unnest(g.scopes) s WHERE s=ANY(a.scopes) ORDER BY s)
 FROM auth_app_tokens t JOIN auth_app_grants g ON g.id=t.grant_id JOIN auth_connected_apps a ON a.id=g.app_id JOIN users u ON u.id=g.user_id
 WHERE t.digest=$1 AND t.kind='access' AND t.expires_at>now() AND a.enabled AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, digest(token)).Scan(&u.ID, &u.Username, &grant, &assurance, &scopes)
	if err != nil {
		platform.Error(w, 401, "The app's login is expired or was disconnected")
		return
	}
	if len(scopes) == 0 {
		// No scopes would mean no limit further on.
		platform.Error(w, 403, "The app no longer has any access; connect it again")
		return
	}
	if m.Limits.Over(r.Context(), tenant.Platform, perfcache.LimitAPIKey, grant, 1) {
		w.Header().Set("Retry-After", strconv.Itoa(int(60-time.Now().Unix()%60)))
		platform.Error(w, 429, "This login made too many requests this minute; try again shortly")
		return
	}
	if op, ok := findOperation(m.operations(), methodOf(r), r.URL.EscapedPath()); ok && slices.Contains(AppsRefused, op.Method+" "+op.Path) {
		platform.Error(w, 403, "Connected apps cannot make keys, webhooks or public links; use a browser session")
		return
	}
	u.Role = "viewer"
	if need := m.securityPolicy(r.Context()).required(u.Role); assuranceRank[assurance] < assuranceRank[need] {
		platform.Error(w, 403, "The app was connected without the factor this account now requires; connect it again")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `WITH g AS (UPDATE auth_app_grants SET last_used=now() WHERE id::text=$1 AND (last_used IS NULL OR last_used<now()-interval '1 minute') RETURNING user_id)
 UPDATE users SET last_seen_at=now() WHERE id IN (SELECT user_id FROM g)`, grant)
	ctx := platform.WithUser(r.Context(), u)
	ctx = tenant.WithKey(ctx, tenant.Key{Tenant: tenant.Platform, Role: u.Role, SecondFactor: assuranceRank[assurance] >= assuranceRank["mfa"]})
	ctx = context.WithValue(ctx, keyCapped{}, true)
	ctx = platform.WithScopes(ctx, scopes)
	next.ServeHTTP(w, r.WithContext(ctx))
}
