package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/pluginkit"
)

// fakeSignIn is a service that signs people in for a short-lived token
// (as Taiga does) and an API that takes it.
type fakeSignIn struct {
	*httptest.Server
	mu      sync.Mutex
	token   string
	issued  []string
	signIns atomic.Int32
	seen    []string
}

func newFakeSignIn(t *testing.T) *fakeSignIn {
	p := &fakeSignIn{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/auth":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			p.signIns.Add(1)
			if in["type"] != "normal" || in["username"] != "taiga-user" || in["password"] != "taiga-password-value" {
				w.WriteHeader(401)
				fmt.Fprintf(w, `{"detail":"wrong password %s"}`, in["password"])
				return
			}
			p.token = fmt.Sprintf("tk-%d-%s", len(p.issued)+1, strings.Repeat("z", 12))
			p.issued = append(p.issued, p.token)
			json.NewEncoder(w).Encode(map[string]any{"auth_token": p.token, "id": 7})
		case "/api/v1/projects":
			got := r.Header.Get("Authorization")
			p.seen = append(p.seen, got)
			if p.token == "" || got != "Bearer "+p.token {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`[]`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

// expire makes the service forget its token, as an expiry would.
func (p *fakeSignIn) expire() {
	p.mu.Lock()
	p.token = ""
	p.mu.Unlock()
}

// TestPluginCredentialTokenExchange covers a plugin credential type that
// signs in for a token: one sign-in across uses, a new one after a 401
// and after a save, a failed sign-in that names no secret, and tokens
// sealed at rest.
func TestPluginCredentialTokenExchange(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	p := newFakeSignIn(t)
	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "plugincreds", 91)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Plugin Creds"}, 200))
	var rootID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='root'`).Scan(&rootID); err != nil {
		t.Fatal(err)
	}

	taiga := connresources.PluginCredentialType("dev.example.taiga", pluginkit.CredentialType{ID: "login", Title: "Taiga Login",
		Fields: []pluginkit.Field{{ID: "url", Label: "Address", Type: "url", Required: true}, {ID: "username", Label: "Username", Type: "text", Required: true},
			{ID: "password", Label: "Password", Type: "secret", Required: true}},
		Hosts: []string{"{url}"},
		Auth: []pluginkit.Auth{{Type: "token-exchange", Exchange: &pluginkit.TokenExchange{URL: "{url}/api/v1/auth",
			Body: map[string]string{"type": "normal", "username": "{username}", "password": "{password}"}, Token: "auth_token"}}}})
	connresources.SetPluginTypes([]connresources.Type{taiga})
	defer connresources.SetPluginTypes(nil)

	var bodies strings.Builder
	keep := func(b []byte) []byte { bodies.Write(b); return b }
	credID := idOf(keep(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "taiga", "type": taiga.Name,
		"value": map[string]any{"url": p.URL, "username": "taiga-user", "password": "taiga-password-value"}}, 200)))

	svc := core.app.Credentials
	use := credentials.Use{Workspace: ws, UserID: rootID, Flow: "flow-1", Node: "Taiga", Credential: credID}
	do := func() (int, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", p.URL+"/api/v1/projects", nil)
		res, err := svc.Do(ctx, use, req)
		if err != nil {
			return 0, err
		}
		res.Body.Close()
		return res.StatusCode, nil
	}
	for range 3 {
		if code, err := do(); err != nil || code != 200 {
			t.Fatalf("use %d %v", code, err)
		}
	}
	if p.signIns.Load() != 1 {
		t.Fatalf("signed in %d times for three uses", p.signIns.Load())
	}
	var sealed string
	db.QueryRow(ctx, `SELECT access FROM credential_state WHERE resource_id::text=$1`, credID).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "tk-") {
		t.Fatalf("the token is kept sealed: %q", sealed)
	}

	// The service forgets the token: a 401, one new sign-in, one retry.
	p.expire()
	if code, err := do(); err != nil || code != 200 || p.signIns.Load() != 2 {
		t.Fatalf("after expiry %d %v, %d sign-ins", code, err, p.signIns.Load())
	}

	// Saving the Credential signs in again; a wrong password fails
	// without naming it.
	var read struct{ Version int }
	json.Unmarshal(call(root, "GET", "/api/connection-resources/"+credID, nil, 200), &read)
	call(root, "PUT", "/api/connection-resources/"+credID, map[string]any{"name": "taiga", "version": read.Version,
		"value": map[string]any{"url": p.URL, "username": "taiga-user", "password": "wrong-password-value"}}, 200)
	_, err := do()
	if err == nil || strings.Contains(err.Error(), "wrong-password-value") || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("failed sign-in: %v", err)
	}
	var one struct{ Error string }
	json.Unmarshal(keep(call(root, "GET", "/api/credentials/"+credID, nil, 200)), &one)
	if !strings.Contains(one.Error, "signing in failed") {
		t.Fatalf("the Credential shows the failure: %+v", one)
	}
	json.Unmarshal(call(root, "GET", "/api/connection-resources/"+credID, nil, 200), &read)
	call(root, "PUT", "/api/connection-resources/"+credID, map[string]any{"name": "taiga", "version": read.Version,
		"value": map[string]any{"url": p.URL, "username": "taiga-user", "password": "taiga-password-value"}}, 200)
	before := p.signIns.Load()
	if code, err := do(); err != nil || code != 200 || p.signIns.Load() != before+1 {
		t.Fatalf("after a save %d %v", code, err)
	}

	// Nothing returned or audited holds the password or a token.
	core.app.Credentials.Done(ctx, use, nil)
	var audits strings.Builder
	rows, _ := db.Query(ctx, `SELECT COALESCE(details::text,'') FROM audit WHERE action LIKE 'credential.%' OR action='resource.save'`)
	for rows.Next() {
		var d string
		rows.Scan(&d)
		audits.WriteString(d)
	}
	rows.Close()
	for _, secret := range append([]string{"taiga-password-value", "wrong-password-value"}, p.issued...) {
		if strings.Contains(bodies.String(), secret) || strings.Contains(audits.String(), secret) {
			t.Fatalf("%s leaked", secret)
		}
	}
}

// TestPluginOAuth2FromFields covers a plugin OAuth2 client whose token
// address comes from the Credential (a tenant's own host) and whose token
// goes after its own prefix (Zoho's Zoho-oauthtoken).
func TestPluginOAuth2FromFields(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var mu sync.Mutex
	var issued, seen, shop []string
	tenant := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/auth/token":
			r.ParseForm()
			if id, secret, _ := r.BasicAuth(); id != "client-1" || secret != "tenant-secret-value" || r.PostForm.Get("scope") != "all" {
				w.WriteHeader(401)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
				return
			}
			issued = append(issued, fmt.Sprintf("tenant-token-%d-xxxxxxxx", len(issued)+1))
			json.NewEncoder(w).Encode(map[string]any{"access_token": issued[len(issued)-1], "expires_in": 3600})
		case "/shop/token":
			// Shopify asks for expiring=1; grant_type stays Core's.
			r.ParseForm()
			if r.PostForm.Get("expiring") != "1" || r.PostForm.Get("grant_type") != "client_credentials" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "shop-token-xxxxxxxx", "expires_in": 3600})
		case "/admin/products":
			shop = append(shop, r.Header.Get("X-Shopify-Access-Token")+"|"+r.Header.Get("Authorization"))
			w.Write([]byte(`[]`))
		case "/api/tickets":
			seen = append(seen, r.Header.Get("Authorization"))
			w.Write([]byte(`[]`))
		}
	}))
	defer tenant.Close()
	core := newInstance(t, ctx, raw, os.Getenv("DENO_BIN"), "pluginoauth", 92)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Plugin OAuth"}, 200))
	var rootID string
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='root'`).Scan(&rootID)

	halo := connresources.PluginCredentialType("dev.example.halo", pluginkit.CredentialType{ID: "app", Title: "Halo App",
		Fields: []pluginkit.Field{{ID: "url", Label: "Address", Type: "url", Required: true}}, Hosts: []string{"{url}"},
		OAuth2: &pluginkit.OAuth2{Grant: "client_credentials", TokenURL: "{url}/auth/token", Scopes: []string{"all"}, TokenPrefix: "Zoho-oauthtoken"}})
	connresources.SetPluginTypes([]connresources.Type{halo})
	defer connresources.SetPluginTypes(nil)
	credID := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "halo", "type": halo.Name,
		"value": map[string]any{"url": tenant.URL + "/", "clientId": "client-1", "clientSecret": "tenant-secret-value"}}, 200))
	use := credentials.Use{Workspace: ws, UserID: rootID, Credential: credID}
	for range 2 {
		req, _ := http.NewRequestWithContext(ctx, "GET", tenant.URL+"/api/tickets", nil)
		res, err := core.app.Credentials.Do(ctx, use, req)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("use: %v %v", res, err)
		}
		res.Body.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(issued) != 1 || len(seen) != 2 || seen[1] != "Zoho-oauthtoken "+issued[0] {
		t.Fatalf("issued %v, seen %v", issued, seen)
	}
	// A token in its own header, with no prefix, and fixed token fields
	// (Shopify's X-Shopify-Access-Token and expiring=1).
	shopType := connresources.PluginCredentialType("dev.example.shop", pluginkit.CredentialType{ID: "app", Title: "Shop App",
		Fields: []pluginkit.Field{{ID: "url", Label: "Address", Type: "url", Required: true}}, Hosts: []string{"{url}"},
		OAuth2: &pluginkit.OAuth2{Grant: "client_credentials", TokenURL: "{url}/shop/token", TokenHeader: "X-Shopify-Access-Token",
			TokenParams: map[string]string{"expiring": "1"}}})
	connresources.SetPluginTypes([]connresources.Type{halo, shopType})
	shopID := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "shop", "type": shopType.Name,
		"value": map[string]any{"url": tenant.URL + "/", "clientId": "client-1", "clientSecret": "shop-secret-value"}}, 200))
	mu.Unlock()
	req, _ := http.NewRequestWithContext(ctx, "GET", tenant.URL+"/admin/products", nil)
	res, err := core.app.Credentials.Do(ctx, credentials.Use{Workspace: ws, UserID: rootID, Credential: shopID}, req)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("shop: %v %v", res, err)
	}
	res.Body.Close()
	mu.Lock()
	if len(shop) != 1 || shop[0] != "shop-token-xxxxxxxx|" {
		t.Fatalf("shop sent %v", shop)
	}
	// A tenant address that is not one is refused when saved.
	call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "halo2", "type": halo.Name,
		"value": map[string]any{"url": "not an address", "clientId": "client-1", "clientSecret": "x"}}, 400)
}
