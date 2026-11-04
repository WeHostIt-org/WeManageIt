package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/credentials"
)

// fakeProvider is an OAuth2 provider and an API behind it.
type fakeProvider struct {
	*httptest.Server
	mu         sync.Mutex
	challenge  string
	codes      map[string]bool
	access     string
	refresh    string
	refreshes  atomic.Int32
	exchanges  atomic.Int32
	refuse     bool // refresh answers invalid_grant
	seen       []string
	issued     []string
	clientAuth string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	p := &fakeProvider{codes: map[string]bool{}}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		issue := func(refresh bool) {
			n := len(p.issued) + 1
			p.access = fmt.Sprintf("at-%d-%s", n, strings.Repeat("x", 12))
			p.issued = append(p.issued, p.access)
			out := map[string]any{"access_token": p.access, "token_type": "Bearer", "expires_in": 3600, "scope": "api"}
			if refresh {
				p.refresh = fmt.Sprintf("rt-%d-%s", n, strings.Repeat("y", 12))
				p.issued = append(p.issued, p.refresh)
				out["refresh_token"] = p.refresh
			}
			json.NewEncoder(w).Encode(out)
		}
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "client-1" {
				http.Error(w, "bad authorize", 400)
				return
			}
			p.challenge = q.Get("code_challenge")
			code := "code-" + q.Get("state")[:8]
			p.codes[code] = true
			to, _ := url.Parse(q.Get("redirect_uri"))
			back := to.Query()
			back.Set("code", code)
			back.Set("state", q.Get("state"))
			to.RawQuery = back.Encode()
			http.Redirect(w, r, to.String(), http.StatusFound)
		case "/token":
			r.ParseForm()
			id, secret, _ := r.BasicAuth()
			if id != "client-1" || secret != "client-secret-value" {
				w.WriteHeader(401)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
				return
			}
			switch r.PostForm.Get("grant_type") {
			case "authorization_code":
				sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
				code := r.PostForm.Get("code")
				if !p.codes[code] || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
					w.WriteHeader(400)
					json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
					return
				}
				delete(p.codes, code)
				p.exchanges.Add(1)
				issue(true)
			case "refresh_token":
				p.refreshes.Add(1)
				time.Sleep(50 * time.Millisecond)
				if p.refuse || r.PostForm.Get("refresh_token") != p.refresh {
					w.WriteHeader(400)
					json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "error_description": "refresh token " + r.PostForm.Get("refresh_token") + " is not valid"})
					return
				}
				issue(true)
			case "client_credentials":
				p.exchanges.Add(1)
				issue(false)
			default:
				w.WriteHeader(400)
			}
		case "/api":
			got := r.Header.Get("Authorization")
			p.seen = append(p.seen, got)
			if got != "Bearer "+p.access {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"ok":true}`))
		case "/hop":
			http.Redirect(w, r, "http://localhost"+strings.TrimPrefix(p.URL, "http://127.0.0.1")+"/api", http.StatusFound)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

// TestCredentials covers Credentials v2: types and validation, the OAuth2
// sign-in (PKCE, single-use state bound to the browser), egress injection
// limited to allowed hosts, refresh (once across concurrent uses, after a
// 401, revoked consent), key rotation, sharing by workspace role, audit,
// and that no secret or token leaves Core.
func TestCredentials(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	p := newFakeProvider(t)
	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "credentials", 57)
	call, db := core.call, core.db
	var bodies strings.Builder
	keep := func(b []byte) []byte { bodies.Write(b); return b }
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Creds"}, 200))
	clients := map[string]*http.Client{}
	ids := map[string]string{}
	for name, role := range map[string]string{"dana": "developer", "olga": "operator", "vic": "viewer"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		clients[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(clients[name], "GET", "/api/invitations", nil, 200), &invites)
		call(clients[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	for _, name := range []string{"root", "dana", "olga", "vic"} {
		var id string
		if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username=$1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	dana, olga, vic := clients["dana"], clients["olga"], clients["vic"]
	providerHost := strings.TrimPrefix(p.URL, "http://")

	// Validation: members get https only and must name hosts.
	oauth := map[string]any{"workspaceId": ws, "name": "provider", "type": "oauth2", "value": map[string]any{
		"grant": "authorization_code", "authUrl": p.URL + "/authorize", "tokenUrl": p.URL + "/token", "clientId": "client-1",
		"clientSecret": "client-secret-value", "scopes": "api", "allowedHosts": providerHost}}
	call(dana, "POST", "/api/connection-resources", oauth, 400)
	call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "nohosts", "type": "bearer_token", "value": map[string]any{"token": "t-1234567890"}}, 400)
	call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "anyhost", "type": "bearer_token", "value": map[string]any{"token": "t-1234567890", "allowedHosts": "*"}}, 400)
	call(olga, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "op", "type": "bearer_token", "value": map[string]any{"token": "t-1234567890", "allowedHosts": "a.example.com"}}, 403)
	credID := idOf(keep(call(root, "POST", "/api/connection-resources", oauth, 200)))

	// Not connected yet, and no public URL to return to.
	var list struct {
		RedirectURL string
		Credentials []struct {
			ID, Name, Type, Status, Access string
			AllowedHosts                   []string
			Uses                           int64
		}
	}
	json.Unmarshal(keep(call(dana, "GET", "/api/credentials?workspaceId="+ws, nil, 200)), &list)
	if len(list.Credentials) != 1 || list.Credentials[0].Status != "not_connected" || list.Credentials[0].AllowedHosts[0] != providerHost || list.RedirectURL != "" {
		t.Fatalf("list %+v", list)
	}
	call(root, "POST", "/api/credentials/"+credID+"/oauth/start", nil, 409)
	if _, err := db.Exec(ctx, `UPDATE auth_settings SET public_url=$1`, core.srv.URL); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(call(vic, "GET", "/api/credentials?workspaceId="+ws, nil, 200), &list)
	if list.RedirectURL != core.srv.URL+"/oauth/callback" || list.Credentials[0].Access != "read" {
		t.Fatalf("list %+v", list)
	}

	// Only editors connect.
	call(olga, "POST", "/api/credentials/"+credID+"/oauth/start", nil, 403)
	call(vic, "POST", "/api/credentials/"+credID+"/oauth/start", nil, 403)

	// The sign-in: the browser follows the provider back to Core.
	start := func(c *http.Client) string {
		var s struct{ URL string }
		json.Unmarshal(call(c, "POST", "/api/credentials/"+credID+"/oauth/start", nil, 200), &s)
		u, _ := url.Parse(s.URL)
		if u.Query().Get("redirect_uri") != core.srv.URL+"/oauth/callback" || u.Query().Get("code_challenge") == "" || len(u.Query().Get("state")) < 40 {
			t.Fatalf("authorize URL %s", s.URL)
		}
		return s.URL
	}
	follow := func(c *http.Client, target string) (*http.Response, string) {
		res, err := c.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		bodies.Write(b)
		return res, string(b)
	}
	// The provider's redirect, without following it.
	callbackOf := func(authorize string) string {
		nofollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := nofollow.Get(authorize)
		if err != nil || res.StatusCode != 302 {
			t.Fatalf("authorize %v %v", res, err)
		}
		res.Body.Close()
		return res.Header.Get("Location")
	}

	// A callback from another browser is refused, and burns the state.
	stolen := callbackOf(start(dana))
	res, page := follow(&http.Client{}, stolen)
	if res.StatusCode != 400 || !strings.Contains(page, "browser that started it") {
		t.Fatalf("other browser %d %s", res.StatusCode, page)
	}
	res, page = follow(dana, stolen)
	if res.StatusCode != 400 || !strings.Contains(page, "expired or was already used") {
		t.Fatalf("burnt state %d %s", res.StatusCode, page)
	}
	// A forged state is refused.
	res, _ = follow(dana, core.srv.URL+"/oauth/callback?state=forged-state-value&code=x")
	if res.StatusCode != 400 {
		t.Fatalf("forged state %d", res.StatusCode)
	}
	// A provider error is shown escaped.
	back := callbackOf(start(dana))
	u, _ := url.Parse(back)
	q := u.Query()
	q.Del("code")
	q.Set("error", "access_denied")
	q.Set("error_description", "<script>alert(1)</script>")
	u.RawQuery = q.Encode()
	res, page = follow(dana, u.String())
	if res.StatusCode != 400 || strings.Contains(page, "<script>alert") || !strings.Contains(page, "access_denied") {
		t.Fatalf("provider error %d %s", res.StatusCode, page)
	}
	// The real one.
	res, page = follow(dana, start(dana))
	if res.StatusCode != 200 || !strings.Contains(page, "is connected") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'none'") || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("callback %d %v %s", res.StatusCode, res.Header, page)
	}
	if p.exchanges.Load() != 1 {
		t.Fatalf("exchanges %d", p.exchanges.Load())
	}
	// Replaying the callback fails: the state was single-use.
	res, _ = follow(dana, res.Request.URL.String())
	if res.StatusCode != 400 || p.exchanges.Load() != 1 {
		t.Fatalf("replay %d", res.StatusCode)
	}
	var one struct {
		Status, ConnectedBy, Scope string
		ExpiresAt                  *time.Time
	}
	json.Unmarshal(keep(call(vic, "GET", "/api/credentials/"+credID, nil, 200)), &one)
	if one.Status != "connected" || one.ConnectedBy != "dana" || one.Scope != "api" || one.ExpiresAt == nil {
		t.Fatalf("connected %+v", one)
	}

	// Egress: Core adds the token for allowed hosts only.
	svc := core.app.Credentials
	use := credentials.Use{Workspace: ws, UserID: ids["olga"], Job: "", Flow: "flow-1", Node: "GitLab", Credential: credID}
	do := func(use credentials.Use, target string) (int, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", target, nil)
		req.Header.Set("Authorization", "Bearer node-supplied")
		res, err := svc.Do(ctx, use, req)
		if err != nil {
			return 0, err
		}
		res.Body.Close()
		if res.Request.Header.Get("Authorization") != "Bearer node-supplied" {
			t.Errorf("the response carries the request Core sent")
		}
		return res.StatusCode, nil
	}
	if code, err := do(use, p.URL+"/api"); err != nil || code != 200 {
		t.Fatalf("use %d %v", code, err)
	}
	if _, err := do(use, "http://localhost"+strings.TrimPrefix(p.URL, "http://127.0.0.1")+"/api"); err == nil || !strings.Contains(err.Error(), "allowed hosts") {
		t.Fatalf("other host %v", err)
	}
	// A redirect to another host is not followed with the token.
	if code, err := do(use, p.URL+"/hop"); err != nil || code != 302 {
		t.Fatalf("redirect %d %v", code, err)
	}
	info, err := svc.Describe(ctx, use)
	if err != nil || info.Status != "connected" || info.Name != "provider" {
		t.Fatalf("describe %+v %v", info, err)
	}
	// Viewers read but do not use; other workspaces see nothing.
	if _, err = do(credentials.Use{Workspace: ws, UserID: ids["vic"], Credential: credID}, p.URL+"/api"); err == nil || !strings.Contains(err.Error(), "not use") {
		t.Fatalf("viewer used %v", err)
	}
	if _, err = do(credentials.Use{Workspace: "00000000-0000-0000-0000-000000000001", UserID: ids["root"], Credential: credID}, p.URL+"/api"); err == nil {
		t.Fatal("used from another workspace")
	}

	// Expiry: concurrent uses refresh once, and the rotated refresh token is kept.
	db.Exec(ctx, `UPDATE credential_state SET expires_at=now() WHERE resource_id::text=$1`, credID)
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, err := do(use, p.URL+"/api"); err != nil || code != 200 {
				errs <- fmt.Errorf("%d %v", code, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if p.refreshes.Load() != 1 {
		t.Fatalf("refreshed %d times", p.refreshes.Load())
	}
	// A 401 gets one fresh token and one more try.
	p.mu.Lock()
	p.access = "revoked-elsewhere"
	p.mu.Unlock()
	if code, err := do(use, p.URL+"/api"); err != nil || code != 200 || p.refreshes.Load() != 2 {
		t.Fatalf("after 401 %d %v %d", code, err, p.refreshes.Load())
	}

	// Tokens are sealed at rest.
	var access, refresh string
	db.QueryRow(ctx, `SELECT access,refresh FROM credential_state WHERE resource_id::text=$1`, credID).Scan(&access, &refresh)
	for _, tok := range p.issued {
		if strings.Contains(access+refresh, tok) {
			t.Fatal("token stored in plain text")
		}
	}

	// Key rotation re-encrypts tokens, which still work.
	call(root, "POST", "/api/workspaces/"+ws+"/encryption-key", map[string]any{}, 200)
	if code, err := do(use, p.URL+"/api"); err != nil || code != 200 || p.refreshes.Load() != 2 {
		t.Fatalf("after rotation %d %v", code, err)
	}

	// One audit entry for the node run, with the request count.
	svc.Done(ctx, use, nil)
	var details string
	if err = db.QueryRow(ctx, `SELECT details::text FROM audit WHERE action='credential.use' AND outcome='success' AND resource=$1`, credID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"requests": 10`) && !strings.Contains(details, `"requests":10`) {
		t.Fatalf("use audit %s", details)
	}
	json.Unmarshal(keep(call(olga, "GET", "/api/credentials?workspaceId="+ws, nil, 200)), &list)
	if list.Credentials[0].Uses != 10 {
		t.Fatalf("uses %+v", list.Credentials[0])
	}
	var denied int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='credential.use' AND outcome='denied'`).Scan(&denied)
	if denied < 3 {
		t.Fatalf("denied uses audited %d", denied)
	}

	// Revoked consent: the Credential needs reconnecting.
	p.mu.Lock()
	p.refuse = true
	p.mu.Unlock()
	db.Exec(ctx, `UPDATE credential_state SET expires_at=now() WHERE resource_id::text=$1`, credID)
	if _, err = do(use, p.URL+"/api"); err == nil || !strings.Contains(err.Error(), "needs reconnecting") {
		t.Fatalf("revoked %v", err)
	}
	if _, err = do(use, p.URL+"/api"); err == nil || p.refreshes.Load() != 3 {
		t.Fatalf("a reconnect-needed credential refreshed again %v %d", err, p.refreshes.Load())
	}
	json.Unmarshal(keep(call(vic, "GET", "/api/credentials/"+credID, nil, 200)), &one)
	if one.Status != "reconnect" {
		t.Fatalf("status %+v", one)
	}

	// Disconnect forgets the tokens; the Credential stays.
	call(olga, "POST", "/api/credentials/"+credID+"/oauth/disconnect", nil, 403)
	call(dana, "POST", "/api/credentials/"+credID+"/oauth/disconnect", nil, 200)
	json.Unmarshal(keep(call(vic, "GET", "/api/credentials/"+credID, nil, 200)), &one)
	db.QueryRow(ctx, `SELECT access,refresh FROM credential_state WHERE resource_id::text=$1`, credID).Scan(&access, &refresh)
	if one.Status != "not_connected" || access != "" || refresh != "" {
		t.Fatalf("disconnected %+v", one)
	}

	// Client Credentials: exchanged on first use, then cached.
	cc := map[string]any{"workspaceId": ws, "name": "machine", "type": "oauth2", "value": map[string]any{
		"grant": "client_credentials", "tokenUrl": p.URL + "/token", "clientId": "client-1", "clientSecret": "client-secret-value", "allowedHosts": providerHost}}
	ccID := idOf(keep(call(root, "POST", "/api/connection-resources", cc, 200)))
	call(root, "POST", "/api/credentials/"+ccID+"/oauth/start", nil, 400)
	before := p.exchanges.Load()
	ccUse := credentials.Use{Workspace: ws, UserID: ids["olga"], Credential: ccID}
	for range 3 {
		if code, err := do(ccUse, p.URL+"/api"); err != nil || code != 200 {
			t.Fatalf("client credentials %d %v", code, err)
		}
	}
	if p.exchanges.Load() != before+1 {
		t.Fatalf("client credentials exchanged %d times", p.exchanges.Load()-before)
	}

	// A member's Credential reaches neither plain http nor private networks.
	bearer := idOf(keep(call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "member-token", "type": "bearer_token",
		"value": map[string]any{"token": "member-secret-token", "allowedHosts": providerHost}}, 200)))
	if _, err = do(credentials.Use{Workspace: ws, UserID: ids["olga"], Credential: bearer}, p.URL+"/api"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("member credential over http %v", err)
	}
	if _, err = do(credentials.Use{Workspace: ws, UserID: ids["olga"], Credential: bearer}, "https://"+providerHost+"/api"); err == nil || strings.Contains(err.Error(), "member-secret-token") {
		t.Fatalf("member credential to a private address %v", err)
	}

	// Nothing returned or audited holds a secret or token.
	var audits strings.Builder
	rows, _ := db.Query(ctx, `SELECT COALESCE(details::text,'') FROM audit WHERE action LIKE 'credential.%' OR action='resource.save'`)
	for rows.Next() {
		var d string
		rows.Scan(&d)
		audits.WriteString(d)
	}
	rows.Close()
	for _, secret := range append([]string{"client-secret-value", "member-secret-token"}, p.issued...) {
		if strings.Contains(bodies.String(), secret) || strings.Contains(audits.String(), secret) {
			t.Fatalf("%s leaked", secret)
		}
	}
}
