package connresources

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// OAuth2 Credentials. Authorization Code: a person with edit access starts
// the sign-in (oauthStart), which stores a single-use state bound to them
// and to their browser (a SameSite=Lax cookie, since the session cookie is
// Strict and does not come back from the provider), and opens the
// provider's consent page; the provider returns to GET /oauth/callback,
// where Core takes the state, checks the browser, the person and their
// access again, and exchanges the code with the PKCE verifier. Client
// Credentials needs no sign-in. Tokens are sealed with the workspace key
// and refreshed in Core under a row lock, so replicas never refresh twice.

// stateLife is how long a sign-in may take.
const stateLife = 10 * time.Minute

// refreshMargin refreshes tokens this close to expiry.
const refreshMargin = time.Minute

const oauthCookie = "wmi_oauth_"

// ErrReconnect is returned when an OAuth2 Credential's consent is gone.
var ErrReconnect = errors.New("needs reconnecting")

// tokenResponse is a token endpoint's answer (RFC 6749 section 5).
type tokenResponse struct {
	Access    string
	Refresh   string
	Type      string
	Scope     string
	ExpiresIn int64
}

// oauthError is a token endpoint's error: its code, never its body.
type oauthError struct {
	Code, Description string
	Status            int
}

func (e *oauthError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("the provider refused: %s (%s)", e.Code, e.Description)
	}
	return "the provider refused: " + e.Code
}

// consentGone reports whether an error means people must sign in again.
func consentGone(err error) bool {
	var o *oauthError
	return errors.As(err, &o) && (o.Code == "invalid_grant" || o.Code == "unauthorized_client" || o.Code == "invalid_client")
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// configPrint identifies the OAuth2 client and provider tokens came from.
func configPrint(v map[string]any) string {
	parts := []string{}
	for _, k := range oauthFields {
		if k != "clientSecret" {
			parts = append(parts, text(v, k))
		}
	}
	return hashOf(strings.Join(parts, "\x00"))[:32]
}

// clip shortens provider text for messages.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// exchange posts a grant to the Credential's token URL.
func (m *Module) exchange(ctx context.Context, v map[string]any, form url.Values, allowPrivate bool) (tokenResponse, error) {
	var out tokenResponse
	tokenURL := text(v, "tokenUrl")
	if e := text(v, "templateError"); e != "" {
		return out, errors.New(e)
	}
	if err := checkEndpoint("Token URL", tokenURL, allowPrivate); err != nil {
		return out, err
	}
	if extra, err := url.ParseQuery(text(v, "tokenParams")); err == nil {
		// A plugin type's fixed token fields; never one Core sets.
		for k, vals := range extra {
			if form.Get(k) == "" && len(vals) > 0 {
				form.Set(k, vals[0])
			}
		}
	}
	id, secret := text(v, "clientId"), fmt.Sprint(v["clientSecret"])
	if v["clientSecret"] == nil {
		secret = ""
	}
	header := text(v, "clientAuth") != "body" && secret != ""
	if !header {
		form.Set("client_id", id)
		if secret != "" {
			form.Set("client_secret", secret)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return out, errors.New("Token URL: give an absolute https address")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if header {
		req.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(secret))
	}
	res, err := m.egressClient(allowPrivate).Do(req)
	if err != nil {
		return out, fmt.Errorf("could not reach the token URL: %s", clip(scrubText(err.Error(), secret), 200))
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	// JSON, as RFC 6749 asks; some providers answer with a form instead.
	fields := map[string]any{}
	if json.Unmarshal(raw, &fields) != nil {
		fields = map[string]any{}
		media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
		q, err := url.ParseQuery(string(raw))
		if err != nil || media != "application/x-www-form-urlencoded" && media != "text/plain" {
			if res.StatusCode < 300 {
				return out, fmt.Errorf("the token URL answered %d with something other than a token", res.StatusCode)
			}
		} else {
			for k := range q {
				fields[k] = q.Get(k)
			}
		}
	}
	str := func(k string) string {
		switch t := fields[k].(type) {
		case string:
			return t
		case float64:
			return strconv.FormatInt(int64(t), 10)
		}
		return ""
	}
	if code := str("error"); code != "" || res.StatusCode >= 300 {
		if code == "" {
			code = "http_" + strconv.Itoa(res.StatusCode)
		}
		return out, &oauthError{Code: clip(code, 60), Description: clip(scrubText(str("error_description"), secret), 200), Status: res.StatusCode}
	}
	out.Access, out.Refresh, out.Type, out.Scope = str("access_token"), str("refresh_token"), str("token_type"), str("scope")
	out.ExpiresIn, _ = strconv.ParseInt(str("expires_in"), 10, 64)
	if out.Access == "" {
		return out, errors.New("the token URL answered without an access token")
	}
	return out, nil
}

// store saves tokens for a Credential inside tx, sealed with key.
// A refresh keeps the refresh token and scope when the provider sends
// none; a sign-in (connectedBy set) records who connected it.
func storeTokens(ctx context.Context, tx pgx.Tx, id string, key *platform.Vault, t tokenResponse, cfg, connectedBy string) error {
	var expires *time.Time
	if t.ExpiresIn > 0 {
		e := time.Now().Add(time.Duration(t.ExpiresIn) * time.Second)
		expires = &e
	}
	refresh := ""
	if t.Refresh != "" {
		refresh = key.Seal(t.Refresh)
	}
	_, err := tx.Exec(ctx, `INSERT INTO credential_state(resource_id) VALUES($1) ON CONFLICT DO NOTHING`, id)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE credential_state SET access=$2,refresh=CASE WHEN $3='' THEN refresh ELSE $3 END,token_type=$4,expires_at=$5,
 scope=CASE WHEN $6='' THEN scope ELSE $6 END,config=$7,status='connected',error='',refreshed_at=now(),
 connected_by=CASE WHEN $8='' THEN connected_by ELSE $8 END,connected_at=CASE WHEN $8='' THEN connected_at ELSE now() END
 WHERE resource_id::text=$1`, id, key.Seal(t.Access), refresh, t.Type, expires, t.Scope, cfg, connectedBy)
	}
	return err
}

// token returns a usable access token for an OAuth2 Credential whose
// values v are resolved, refreshing or exchanging it when it expires
// within refreshMargin, or when stale (an access token an API refused) is
// still the current one.
func (m *Module) token(ctx context.Context, s stored, v map[string]any, actor platform.User, job, stale string, allowPrivate bool) (string, error) {
	cfg := configPrint(v)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", errors.New("Credential storage unavailable")
	}
	defer tx.Rollback(ctx)
	// The workspace key first, as a rotation takes it: shared, so tokens
	// are never sealed with a key a rotation is replacing.
	var sealedKey string
	if err = tx.QueryRow(ctx, `SELECT key FROM workspace_keys WHERE workspace_id::text=$1 FOR SHARE`, s.WorkspaceID).Scan(&sealedKey); err != nil {
		return "", errors.New("Could not load the workspace key")
	}
	key, err := m.open(ctx, sealedKey)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO credential_state(resource_id) VALUES($1) ON CONFLICT DO NOTHING`, s.ID); err != nil {
		return "", errors.New("Credential storage unavailable")
	}
	st, err := scanState(tx.QueryRow(ctx, `SELECT `+stateColumns+` FROM credential_state WHERE resource_id::text=$1 FOR UPDATE`, s.ID))
	if err != nil {
		return "", errors.New("Credential storage unavailable")
	}
	if st.access != "" && st.config == cfg && (st.expiresAt == nil || st.expiresAt.After(time.Now().Add(refreshMargin))) {
		access, err := key.Open(st.access)
		if err == nil && access != stale {
			return access, tx.Commit(ctx)
		}
	}
	grant := text(v, "grant")
	var t tokenResponse
	if grant == "client_credentials" {
		form := url.Values{"grant_type": {"client_credentials"}}
		if sc := text(v, "scopes"); sc != "" {
			form.Set("scope", sc)
		}
		if a := text(v, "audience"); a != "" {
			form.Set("audience", a)
		}
		t, err = m.exchange(ctx, v, form, allowPrivate)
	} else {
		if st.refresh == "" || st.config != cfg || st.status == "reconnect" {
			if st.status == "reconnect" || st.config != cfg && st.config != "" {
				return "", fmt.Errorf("Credential %s %w: open it under Connections → Credentials and choose Reconnect", s.Name, ErrReconnect)
			}
			if st.access != "" && st.config == cfg {
				// No refresh token: the access token is all there is.
				return "", fmt.Errorf("Credential %s %w: its access token expired and the provider gave no refresh token", s.Name, ErrReconnect)
			}
			return "", fmt.Errorf("Credential %s is not connected: open it under Connections → Credentials and choose Connect", s.Name)
		}
		refresh, oerr := key.Open(st.refresh)
		if oerr != nil {
			return "", fmt.Errorf("Could not decrypt the tokens of credential %s", s.Name)
		}
		t, err = m.exchange(ctx, v, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}}, allowPrivate)
		err = scrubErr(err, refresh)
	}
	if err != nil {
		if consentGone(err) {
			_, _ = tx.Exec(ctx, `UPDATE credential_state SET access='',status='reconnect',error=$2 WHERE resource_id::text=$1`, s.ID, clip(err.Error(), 300))
			_ = live.Publish(ctx, tx, "/credentials/"+s.ID)
			if tx.Commit(ctx) == nil {
				m.audit(ctx, actor, "credential.oauth.refresh", s.ID, "failure", map[string]any{"name": s.Name, "reason": clip(err.Error(), 300), "job": job})
			}
			if grant == "client_credentials" {
				return "", fmt.Errorf("Credential %s: %w", s.Name, err)
			}
			return "", fmt.Errorf("Credential %s %w: %s", s.Name, ErrReconnect, err.Error())
		}
		return "", fmt.Errorf("Credential %s: %w", s.Name, err)
	}
	if err = storeTokens(ctx, tx, s.ID, key, t, cfg, ""); err != nil {
		return "", errors.New("Could not save the credential's tokens")
	}
	_ = live.Publish(ctx, tx, "/credentials/"+s.ID)
	if err = tx.Commit(ctx); err != nil {
		return "", errors.New("Could not save the credential's tokens")
	}
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, job, t.Access, t.Refresh)
	}
	return t.Access, nil
}

// StartResult is where the browser goes to sign in.
type StartResult struct {
	URL string `json:"url"`
}

func (m *Module) oauthStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, level, ok := m.load(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if credentialKind(s.Type) != "oauth2" {
		platform.Error(w, 400, "Only OAuth2 credentials connect")
		return
	}
	if level < 3 {
		platform.Error(w, 403, "You may use this credential but not connect it")
		return
	}
	redirect := m.redirectURL(ctx)
	if redirect == "" {
		platform.Error(w, 409, "Set Core's public URL under Settings → Authentication first; providers return to it")
		return
	}
	u := workspaces.Caller(ctx)
	v, _, err := m.resolve(ctx, s.WorkspaceID, u, "", s.Name, nil)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if text(v, "grant") != "authorization_code" {
		platform.Error(w, 400, "Client Credentials needs no sign-in; Core gets a token when the credential is used")
		return
	}
	var adminSaved bool
	_ = m.DB.QueryRow(ctx, `SELECT admin_saved FROM credential_state WHERE resource_id::text=$1`, s.ID).Scan(&adminSaved)
	if e := text(v, "templateError"); e != "" {
		platform.Error(w, 400, e)
		return
	}
	if err = checkEndpoint("Authorization URL", text(v, "authUrl"), adminSaved); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	target, _ := url.Parse(text(v, "authUrl"))
	q := target.Query()
	if extra, err := url.ParseQuery(text(v, "authParams")); err == nil {
		for k := range extra {
			q.Set(k, extra.Get(k))
		}
	}
	stateValue, nonce, verifier := random(), random(), random()
	q.Set("response_type", "code")
	q.Set("client_id", text(v, "clientId"))
	q.Set("redirect_uri", redirect)
	q.Set("state", stateValue)
	q.Del("code_challenge")
	q.Del("code_challenge_method")
	if sc := text(v, "scopes"); sc != "" {
		q.Set("scope", sc)
	}
	if a := text(v, "audience"); a != "" {
		q.Set("audience", a)
	}
	if v["pkce"] != false {
		sum := sha256.Sum256([]byte(verifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	target.RawQuery = q.Encode()
	if _, err = m.DB.Exec(ctx, `DELETE FROM credential_oauth_states WHERE expires_at<now()`); err == nil {
		_, err = m.DB.Exec(ctx, `INSERT INTO credential_oauth_states(state_hash,nonce_hash,resource_id,user_id,verifier,expires_at) VALUES($1,$2,$3,$4,$5,$6)`,
			hashOf(stateValue), hashOf(nonce), s.ID, u.ID, m.Vault.Seal(verifier), time.Now().Add(stateLife))
	}
	if err != nil {
		platform.Error(w, 500, "Could not start the sign-in")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookie + hashOf(stateValue)[:16], Value: nonce, Path: "/oauth/callback", MaxAge: int(stateLife.Seconds()),
		HttpOnly: true, Secure: strings.HasPrefix(redirect, "https:"), SameSite: http.SameSiteLaxMode})
	platform.Audit(m.DB, r, "credential.oauth.start", s.ID, "success")
	platform.JSON(w, 200, StartResult{URL: target.String()})
}

var callbackPage = template.Must(template.New("callback").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title>
<style>body{font:15px system-ui,sans-serif;background:#f3f5f7;color:#172027;display:grid;place-items:center;min-height:100vh;margin:0}
main{background:#fff;border:1px solid #cbd2d9;border-radius:9px;padding:24px 28px;max-width:420px}h1{font-size:18px;margin:0 0 8px}
@media (prefers-color-scheme:dark){body{background:#0f1215;color:#f3f5f7}main{background:#171b1f;border-color:#30373f}}</style></head>
<body><main><h1>{{.Title}}</h1><p>{{.Message}}</p></main>
<script nonce="{{.Nonce}}">try{if(window.opener)window.opener.postMessage({{.Event}},{{.Origin}})}catch(e){}{{if .OK}}setTimeout(function(){window.close()},1200){{end}}</script>
</body></html>`))

// callback finishes an Authorization Code sign-in. It needs no session:
// the single-use state and the browser's cookie prove who started it.
func (m *Module) oauthCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	credential := ""
	page := func(code int, ok bool, title, message string) {
		nonce := random()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+nonce+"'; frame-ancestors 'none'")
		w.WriteHeader(code)
		origin := strings.TrimSuffix(m.redirectURL(ctx), "/oauth/callback")
		if origin == "" {
			origin = "null"
		}
		_ = callbackPage.Execute(w, map[string]any{"Title": title, "Message": message, "OK": ok, "Nonce": nonce, "Origin": origin,
			"Event": map[string]any{"type": "wmi-oauth", "credential": credential, "ok": ok}})
	}
	stateValue := q.Get("state")
	if stateValue == "" || len(stateValue) > 200 {
		page(400, false, "Sign-In Failed", "The provider sent no sign-in state. Start again from the credential.")
		return
	}
	stateHash := hashOf(stateValue)
	cookieName := oauthCookie + stateHash[:16]
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/oauth/callback", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	// Taken once, whatever happens next.
	var nonceHash, resourceID, userID, sealedVerifier string
	var expires time.Time
	err := m.DB.QueryRow(ctx, `DELETE FROM credential_oauth_states WHERE state_hash=$1 RETURNING nonce_hash,resource_id::text,user_id,verifier,expires_at`, stateHash).
		Scan(&nonceHash, &resourceID, &userID, &sealedVerifier, &expires)
	if err != nil || time.Now().After(expires) {
		page(400, false, "Sign-In Expired", "This sign-in has expired or was already used. Start again from the credential.")
		return
	}
	credential = resourceID
	cookie, cerr := r.Cookie(cookieName)
	if cerr != nil || subtle.ConstantTimeCompare([]byte(hashOf(cookie.Value)), []byte(nonceHash)) != 1 {
		page(400, false, "Sign-In Failed", "Finish the sign-in in the browser that started it.")
		return
	}
	u, err := m.user(ctx, userID)
	if err != nil {
		page(403, false, "Sign-In Failed", "The account that started this sign-in is no longer active.")
		return
	}
	s, err := scanResource(m.DB.QueryRow(ctx, `SELECT `+resourceColumns+resourceFrom+`WHERE r.id::text=$1`, resourceID))
	if err != nil || credentialKind(s.Type) != "oauth2" || m.level(ctx, u, s.ID) < 3 {
		page(403, false, "Sign-In Failed", "The credential is gone, or you may no longer edit it.")
		return
	}
	if code := q.Get("error"); code != "" {
		m.audit(ctx, u, "credential.oauth.connect", s.ID, "failure", map[string]any{"name": s.Name, "reason": clip(code, 60)})
		page(400, false, "Sign-In Refused", "The provider answered "+clip(code, 60)+": "+clip(q.Get("error_description"), 200))
		return
	}
	code := q.Get("code")
	if code == "" {
		page(400, false, "Sign-In Failed", "The provider sent no authorization code.")
		return
	}
	verifier, err := m.Vault.Open(sealedVerifier)
	if err != nil {
		page(500, false, "Sign-In Failed", "Could not read the sign-in state.")
		return
	}
	v, _, err := m.resolve(ctx, s.WorkspaceID, u, "", s.Name, nil)
	if err != nil {
		page(400, false, "Sign-In Failed", err.Error())
		return
	}
	var adminSaved bool
	_ = m.DB.QueryRow(ctx, `SELECT admin_saved FROM credential_state WHERE resource_id::text=$1`, s.ID).Scan(&adminSaved)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {m.redirectURL(ctx)}}
	if v["pkce"] != false {
		form.Set("code_verifier", verifier)
	}
	t, err := m.exchange(ctx, v, form, adminSaved)
	if err != nil {
		err = scrubErr(err, code, verifier)
		m.audit(ctx, u, "credential.oauth.connect", s.ID, "failure", map[string]any{"name": s.Name, "reason": clip(err.Error(), 300)})
		page(502, false, "Sign-In Failed", clip(err.Error(), 300))
		return
	}
	if err = m.saveTokens(ctx, s, t, configPrint(v), u.Username); err != nil {
		page(500, false, "Sign-In Failed", err.Error())
		return
	}
	m.audit(ctx, u, "credential.oauth.connect", s.ID, "success", map[string]any{"name": s.Name, "scope": clip(t.Scope, 300)})
	page(200, true, "Connected", s.Name+" is connected. You can close this window.")
}

// saveTokens stores a sign-in's tokens under the workspace key.
func (m *Module) saveTokens(ctx context.Context, s stored, t tokenResponse, cfg, by string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return errors.New("Credential storage unavailable")
	}
	defer tx.Rollback(ctx)
	var sealedKey string
	if err = tx.QueryRow(ctx, `SELECT key FROM workspace_keys WHERE workspace_id::text=$1 FOR SHARE`, s.WorkspaceID).Scan(&sealedKey); err != nil {
		if _, _, err = m.key(ctx, s.WorkspaceID); err == nil {
			err = tx.QueryRow(ctx, `SELECT key FROM workspace_keys WHERE workspace_id::text=$1 FOR SHARE`, s.WorkspaceID).Scan(&sealedKey)
		}
		if err != nil {
			return errors.New("Could not load the workspace key")
		}
	}
	key, err := m.open(ctx, sealedKey)
	if err != nil {
		return err
	}
	// A new sign-in replaces the refresh token too.
	if _, err = tx.Exec(ctx, `UPDATE credential_state SET refresh='' WHERE resource_id::text=$1`, s.ID); err != nil {
		return errors.New("Could not save the credential's tokens")
	}
	if err = storeTokens(ctx, tx, s.ID, key, t, cfg, by); err != nil {
		return errors.New("Could not save the credential's tokens")
	}
	_ = live.Publish(ctx, tx, "/credentials/"+s.ID)
	_ = live.Publish(ctx, tx, "/connection-resources/"+s.ID)
	if err = tx.Commit(ctx); err != nil {
		return errors.New("Could not save the credential's tokens")
	}
	return nil
}

// oauthDisconnect forgets an OAuth2 Credential's tokens; the Credential
// stays.
func (m *Module) oauthDisconnect(w http.ResponseWriter, r *http.Request) {
	s, level, ok := m.load(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if credentialKind(s.Type) != "oauth2" {
		platform.Error(w, 400, "Only OAuth2 credentials connect")
		return
	}
	if level < 3 {
		platform.Error(w, 403, "You may use this credential but not disconnect it")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Credential storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE credential_state SET access='',refresh='',token_type='',expires_at=NULL,scope='',config='',status='',error='',
 connected_by='',connected_at=NULL,refreshed_at=NULL WHERE resource_id::text=$1`, s.ID); err == nil {
		err = platform.AuditTx(ctx, tx, r, "credential.oauth.disconnect", s.ID, "success", nil, map[string]string{"name": s.Name})
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not disconnect the credential")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// audit records a credential event outside a request.
func (m *Module) audit(ctx context.Context, u platform.User, action, resource, outcome string, details any) {
	category := "change"
	if action == "credential.use" {
		category = "access"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: resource,
		Outcome: outcome, Category: category, Details: details})
}

// scrubText hides secret values in text.
func scrubText(s string, secrets ...string) string {
	for _, v := range secrets {
		if len(v) >= 4 {
			s = strings.ReplaceAll(s, v, "[REDACTED]")
			if e := url.QueryEscape(v); e != v {
				s = strings.ReplaceAll(s, e, "[REDACTED]")
			}
		}
	}
	return s
}

// scrubErr hides secret values in an error's text.
func scrubErr(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	text := scrubText(err.Error(), secrets...)
	if text == err.Error() {
		return err
	}
	var o *oauthError
	if errors.As(err, &o) {
		return &oauthError{Code: o.Code, Description: scrubText(o.Description, secrets...), Status: o.Status}
	}
	return errors.New(text)
}
