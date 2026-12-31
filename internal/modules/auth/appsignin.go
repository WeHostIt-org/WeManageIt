package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// A connected app may be registered to sign people in only
// (docs/CONNECTED-APPS.md, "Sign people in to another app"). WeManageIt is
// then its OpenID Connect provider: the person approves once, and each
// sign-in tells the app who they are. Such an app never gets a token the API
// takes.

const (
	// appSignInLife is how long an app may ask who has just signed in.
	appSignInLife = 5 * time.Minute
	appIssuerPath = "/oauth/apps"
	appKeyUse     = "connected-app-key"
)

// signInScopes are what an app may be told. The first two always are.
var signInScopes = []string{"openid", "profile", "email", "groups"}

func cleanSignIn(in *ConnectedAppInput) error {
	for _, s := range in.Scopes {
		if !slices.Contains(signInScopes, s) {
			return errors.New("An app that signs people in is told openid, profile, email and groups, and nothing else")
		}
	}
	in.Scopes = slices.DeleteFunc(slices.Clone(signInScopes), func(s string) bool {
		return s != "openid" && s != "profile" && !slices.Contains(in.Scopes, s)
	})
	return nil
}

func (m *Module) registerAppSignIn(public *http.ServeMux) {
	public.HandleFunc("GET "+appIssuerPath+"/.well-known/openid-configuration", m.appDiscovery)
	public.HandleFunc("GET "+appIssuerPath+"/jwks", m.appKeys)
	public.HandleFunc("GET "+appIssuerPath+"/userinfo", m.appUserInfo)
	public.HandleFunc("POST "+appIssuerPath+"/userinfo", m.appUserInfo)
}

// appIssuer is how this instance names itself to apps, from its public
// address only: what a request says its host is could be anyone's.
func (m *Module) appIssuer(ctx context.Context) (string, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return "", err
	}
	if s.PublicURL == "" {
		return "", errors.New("no public address is set")
	}
	return strings.TrimRight(s.PublicURL, "/") + appIssuerPath, nil
}

func (m *Module) appDiscovery(w http.ResponseWriter, r *http.Request) {
	issuer, err := m.appIssuer(r.Context())
	if err != nil {
		platform.Error(w, 404, "Sign-in for apps needs this installation's public address (Settings, Authentication)")
		return
	}
	platform.JSON(w, 200, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/authorize",
		"token_endpoint":                        issuer + "/token",
		"userinfo_endpoint":                     issuer + "/userinfo",
		"revocation_endpoint":                   issuer + "/revoke",
		"jwks_uri":                              issuer + "/jwks",
		"scopes_supported":                      signInScopes,
		"response_types_supported":              []string{"code"},
		"response_modes_supported":              []string{"query"},
		"grant_types_supported":                 []string{"authorization_code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":      []string{"S256"},
		"claims_supported":                      []string{"sub", "name", "preferred_username", "email", "email_verified", "groups", "auth_time"},
	})
}

// appKey is the key ID tokens are signed with, made the first time it is
// needed.
func (m *Module) appKey(ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}) (key jose.JSONWebKey, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.appkeys'))`); err != nil {
			return err
		}
		var id, sealed string
		err := tx.QueryRow(ctx, `SELECT id::text,private_key FROM auth_app_keys ORDER BY created_at DESC LIMIT 1`).Scan(&id, &sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			made, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				return err
			}
			id = platform.ID()
			key = jose.JSONWebKey{Key: made, KeyID: id, Algorithm: "RS256", Use: "sig"}
			_, err = tx.Exec(ctx, `INSERT INTO auth_app_keys(id,private_key) VALUES($1,$2)`, id, m.Vault.SealFor(appKeyUse, id, base64.StdEncoding.EncodeToString(x509.MarshalPKCS1PrivateKey(made))))
			return err
		}
		if err != nil {
			return err
		}
		plain, err := m.Vault.OpenBound(appKeyUse, id, sealed)
		if err != nil {
			return err
		}
		der, err := base64.StdEncoding.DecodeString(plain)
		if err != nil {
			return err
		}
		private, err := x509.ParsePKCS1PrivateKey(der)
		key = jose.JSONWebKey{Key: private, KeyID: id, Algorithm: "RS256", Use: "sig"}
		return err
	})
	return key, err
}

func (m *Module) appKeys(w http.ResponseWriter, r *http.Request) {
	if m.limitedFor("app-token:"+m.limitKey(r), 120, time.Minute) {
		w.Header().Set("Retry-After", "60")
		appError(w, 429, "slow_down", "Too many requests from this address")
		return
	}
	key, err := m.appKey(r.Context(), m.DB)
	if err != nil {
		appError(w, 500, "server_error", "Try again")
		return
	}
	platform.JSON(w, 200, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{key.Public()}})
}

// knownSignIn says whether the person allowed the app all it is told.
func (m *Module) knownSignIn(ctx context.Context, app, user string, scopes []string) (known bool) {
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_app_grants WHERE app_id::text=$1 AND user_id::text=$2 AND scopes@>$3)`, app, user, scopes).Scan(&known)
	return known
}

// approveSignIn sends the person back to the app with a code. It gives the
// app no power over the account, so the session is enough and no recent
// sign-in is asked for.
func (m *Module) approveSignIn(w http.ResponseWriter, r *http.Request, in ConnectedAppRequest, app ConnectedApp, scopes []string) {
	session, ok := m.browserSession(w, r)
	if !ok {
		return
	}
	assurance, ok := m.keyAssurance(w, r, "viewer")
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	fail := func() { platform.Error(w, 500, "Could not sign you in to the app") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	var kind string
	if err = tx.QueryRow(ctx, `SELECT kind FROM users WHERE id::text=$1 AND status='active' FOR UPDATE`, u.ID).Scan(&kind); err != nil {
		fail()
		return
	}
	if kind != "person" {
		platform.Error(w, 403, "Only people with an account of their own can sign in to other apps")
		return
	}
	var grant string
	err = tx.QueryRow(ctx, `UPDATE auth_app_grants SET scopes=$3,assurance=$4 WHERE id=(SELECT id FROM auth_app_grants WHERE app_id::text=$1 AND user_id::text=$2 LIMIT 1) RETURNING id::text`, app.ID, u.ID, scopes, assurance).Scan(&grant)
	if errors.Is(err, pgx.ErrNoRows) {
		grant = platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO auth_app_grants(id,app_id,user_id,scopes,assurance) VALUES($1,$2,$3,$4,$5)`, grant, app.ID, u.ID, scopes, assurance); err == nil {
			err = platform.AuditTx(ctx, tx, r, "auth.connected-app.approve", app.ID, "success", nil, map[string]any{"app": app.Name, "scopes": scopes})
		}
	}
	if err != nil {
		fail()
		return
	}
	code := randomToken()
	if _, err = tx.Exec(ctx, `DELETE FROM auth_app_tokens WHERE expires_at<now()`); err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO auth_app_tokens(digest,grant_id,kind,redirect_uri,challenge,expires_at,nonce,authenticated_at) VALUES($1,$2,'code',$3,$4,$5,$6,$7)`,
			digest(code), grant, in.RedirectURI, in.CodeChallenge, time.Now().Add(appCodeLife), in.Nonce, session.AuthenticatedAt)
	}
	if err != nil || tx.Commit(ctx) != nil {
		fail()
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, appReturnTo(in.RedirectURI, url.Values{"code": {code}, "state": {in.State}}))
}

// appClaims is what an app is told about a person now.
func appClaims(ctx context.Context, q querier, grant string) (claims map[string]any, client string, err error) {
	var id, username, name, email, self string
	var scopes, groups []string
	err = q.QueryRow(ctx, `SELECT u.id::text,u.username,COALESCE(NULLIF(d.directory_name,''),NULLIF(u.display_name,''),u.username),u.email,u.email_self,a.client_id,
 ARRAY(SELECT s FROM unnest(g.scopes) s WHERE s=ANY(a.scopes)),
 ARRAY(SELECT i.name FROM iam_group_members x JOIN iam_groups i ON i.id=x.group_id WHERE x.user_id=u.id AND NOT i.everyone ORDER BY lower(i.name))
 FROM auth_app_grants g JOIN auth_connected_apps a ON a.id=g.app_id JOIN users u ON u.id=g.user_id LEFT JOIN auth_directory_users d ON d.user_id=u.id
 WHERE g.id::text=$1 AND a.enabled AND a.sign_in AND u.kind='person' AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now())`, grant).
		Scan(&id, &username, &name, &email, &self, &client, &scopes, &groups)
	if err != nil {
		return nil, "", err
	}
	claims = map[string]any{"sub": id, "name": name, "preferred_username": username}
	if slices.Contains(scopes, "email") && email != "" {
		// An address nobody but the person vouched for could be anyone's.
		claims["email"], claims["email_verified"] = email, !strings.EqualFold(email, self)
	}
	if slices.Contains(scopes, "groups") {
		claims["groups"] = groups
	}
	return claims, client, nil
}

// signInTokens answers a code that appToken has checked and locked.
func (m *Module) signInTokens(w http.ResponseWriter, r *http.Request, tx pgx.Tx, code, grant, user string) {
	ctx := r.Context()
	fault := func() { appError(w, 500, "server_error", "Try again") }
	claims, client, err := appClaims(ctx, tx, grant)
	if errors.Is(err, pgx.ErrNoRows) {
		appError(w, 400, "invalid_grant", "The person cannot sign in to other apps")
		return
	}
	if err != nil {
		fault()
		return
	}
	issuer, err := m.appIssuer(ctx)
	if err != nil {
		fault()
		return
	}
	key, err := m.appKey(ctx, tx)
	if err != nil {
		fault()
		return
	}
	now, access := time.Now(), appTokenPrefix+randomToken()
	var nonce string
	var signedIn *time.Time
	err = tx.QueryRow(ctx, `UPDATE auth_app_tokens SET used_at=now(),expires_at=$2 WHERE digest=$1 RETURNING nonce,authenticated_at`, code, now.Add(appSpentLife)).Scan(&nonce, &signedIn)
	if err == nil {
		// Of a kind of its own, so the API never takes it.
		_, err = tx.Exec(ctx, `INSERT INTO auth_app_tokens(digest,grant_id,kind,expires_at) VALUES($1,$2,'sign-in',$3)`, digest(access), grant, now.Add(appSignInLife))
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE auth_app_grants SET last_used=now() WHERE id::text=$1`, grant)
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: claims["preferred_username"].(string), ActorID: user, Action: "auth.connected-app.sign-in", Resource: client, Outcome: "success", Address: platform.ClientIP(r)})
	}
	if err != nil {
		fault()
		return
	}
	claims["iss"], claims["aud"], claims["iat"], claims["exp"] = issuer, client, now.Unix(), now.Add(appSignInLife).Unix()
	if nonce != "" {
		claims["nonce"] = nonce
	}
	if signedIn != nil {
		claims["auth_time"] = signedIn.Unix()
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		fault()
		return
	}
	token, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil || tx.Commit(ctx) != nil {
		fault()
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	platform.JSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(appSignInLife / time.Second), "id_token": token})
}

func (m *Module) appUserInfo(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var grant string
	var err error
	if ok {
		err = m.DB.QueryRow(r.Context(), `SELECT grant_id::text FROM auth_app_tokens WHERE digest=$1 AND kind='sign-in' AND expires_at>now()`, digest(token)).Scan(&grant)
	}
	var claims map[string]any
	if ok && err == nil {
		claims, _, err = appClaims(r.Context(), m.DB, grant)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		appError(w, 500, "server_error", "Try again")
		return
	}
	if !ok || err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		appError(w, 401, "invalid_token", "The sign-in is over")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 200, claims)
}
