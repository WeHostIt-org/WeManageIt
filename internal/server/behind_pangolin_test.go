package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"wemanageit/internal/cli"
)

// pangolinGate stands in front of Core as Pangolin's proxy does: it lets
// through browsers with a Pangolin session cookie and clients with a
// resource access token (P-Access-Token-Id and P-Access-Token), and adds
// identity headers a careless proxy or an attacker might send.
func pangolinGate(t *testing.T, core *httptest.Server) *httptest.Server {
	target, _ := url.Parse(core.URL)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = core.Client().Transport
	gate := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, _ := r.Cookie("p_session")
		token := r.Header.Get("P-Access-Token-Id") == "tok1" && r.Header.Get("P-Access-Token") == "pangolin-secret"
		if (session == nil || session.Value != "ok") && !token {
			http.Error(w, "Pangolin: sign in", http.StatusUnauthorized)
			return
		}
		r.Header.Set("Remote-User", "pangolin-admin")
		r.Header.Set("Remote-Email", "admin@example.com")
		r.Header.Set("Remote-Role", "admin")
		r.Header.Set("X-Forwarded-User", "admin")
		r.Header.Set("X-Auth-Request-User", "admin")
		r.Header.Set("X-Forwarded-Host", "evil.example")
		r.Header.Set("X-Forwarded-Proto", "https")
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(gate.Close)
	return gate
}

// TestBehindPangolin runs WeManageIt behind a Pangolin-like proxy: identity
// headers never authenticate or elevate anyone, sessions keep their roles,
// the CLI passes Pangolin with an access token while WeManageIt checks its
// API key, WebSockets work through the proxy, and OIDC callbacks use the
// configured public address rather than forwarded hosts.
func TestBehindPangolin(t *testing.T) {
	f := newBackupFixture(t)
	gate := pangolinGate(t, f.srv)
	gateURL, _ := url.Parse(gate.URL)
	browser := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		jar.SetCookies(gateURL, []*http.Cookie{{Name: "p_session", Value: "ok", Path: "/"}})
		return &http.Client{Jar: jar, Transport: gate.Client().Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	send := func(c *http.Client, method, path string, body any) (int, []byte, http.Header) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(f.ctx, method, gate.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, data, res.Header
	}

	// Pangolin's identity headers do not sign anyone in.
	anon := browser()
	for _, path := range []string{"/api/me", "/api/users", "/api/environments"} {
		if status, body, _ := send(anon, "GET", path, nil); status != 401 {
			t.Fatalf("%s with identity headers: %d %s", path, status, body)
		}
	}
	// A viewer stays a viewer whatever the proxy says.
	f.call("POST", "/api/users", map[string]string{"username": "pangolin-viewer", "password": "pangolin-viewer-password", "role": "viewer"}, 201)
	viewer := browser()
	if status, body, _ := send(viewer, "POST", "/api/auth/login", map[string]string{"username": "pangolin-viewer", "password": "pangolin-viewer-password"}); status != 200 {
		t.Fatalf("login through Pangolin %d %s", status, body)
	}
	status, body, _ := send(viewer, "GET", "/api/me", nil)
	var me struct{ Username, Role string }
	json.Unmarshal(body, &me)
	if status != 200 || me.Username != "pangolin-viewer" || me.Role != "viewer" {
		t.Fatalf("me %d %s", status, body)
	}
	if status, _, _ = send(viewer, "GET", "/api/users", nil); status != 403 {
		t.Fatalf("viewer reached administration through proxy headers: %d", status)
	}
	if status, _, _ = send(viewer, "POST", "/api/environments", map[string]any{"name": "x", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}); status != 403 {
		t.Fatalf("viewer changed environments: %d", status)
	}

	// WebSockets (the API socket, as terminals and job streams use) work
	// through the proxy, with the WeManageIt session.
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()
	wsURL := "wss" + strings.TrimPrefix(gate.URL, "https") + "/api/ws"
	conn, res, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: viewer, Subprotocols: []string{"wmi.v1"}, HTTPHeader: http.Header{"Origin": {gate.URL}}})
	if err != nil {
		code := 0
		if res != nil {
			code = res.StatusCode
		}
		t.Fatalf("websocket through Pangolin: %v (%d)", err, code)
	}
	msg, _ := json.Marshal(map[string]string{"id": "1", "type": "request", "method": "GET", "path": "/api/me"})
	if err = conn.Write(ctx, websocket.MessageText, msg); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID     string
		Status int
		Body   json.RawMessage
	}
	for reply.ID != "1" {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(raw, &reply)
	}
	conn.Close(websocket.StatusNormalClosure, "")
	if reply.Status != 200 || !strings.Contains(string(reply.Body), `"role":"viewer"`) {
		t.Fatalf("websocket reply %d %s", reply.Status, reply.Body)
	}

	// The CLI: Pangolin's access token gets it past Pangolin; WeManageIt's
	// API key decides what it may do.
	var key struct{ Key string }
	json.Unmarshal(f.call("POST", "/api/me/api-keys", map[string]any{"name": "behind-pangolin", "role": "admin", "days": 1}, 201), &key)
	run := func(env map[string]string, args ...string) (int, string) {
		var out bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, HTTP: &http.Client{Transport: gate.Client().Transport}, Getenv: func(k string) string { return env[k] }, PollInterval: 50 * time.Millisecond}
		return c.Run(f.ctx, args), out.String()
	}
	env := map[string]string{"WMI_URL": gate.URL, "WMI_API_KEY": key.Key}
	if code, out := run(env, "whoami"); code == 0 || !strings.Contains(out, "HTTP 401") {
		t.Fatalf("CLI without a Pangolin token: %d %s", code, out)
	}
	env["WMI_PANGOLIN_TOKEN"] = "tok1"
	if code, out := run(env, "whoami"); code == 0 || !strings.Contains(out, "id.token") {
		t.Fatalf("malformed token: %d %s", code, out)
	}
	env["WMI_PANGOLIN_TOKEN"] = "tok1.pangolin-secret"
	if code, out := run(env, "whoami"); code != 0 || !strings.Contains(out, "backup-admin (admin)") {
		t.Fatalf("CLI through Pangolin: %d %s", code, out)
	}
	env["WMI_API_KEY"] = "wmi_" + strings.Repeat("x", 43)
	if code, out := run(env, "whoami"); code == 0 || !strings.Contains(out, "HTTP 401") {
		t.Fatalf("Pangolin token without a valid API key: %d %s", code, out)
	}

	// OIDC: the callback is the configured public address, not the host the
	// proxy forwarded.
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		issuer := "https://" + r.Host
		json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}})
	}))
	defer provider.Close()
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/authentication/settings", nil, 200), &settings)
	settings["publicURL"] = "https://manage.example.org"
	f.call("PUT", "/api/authentication/settings", settings, 200)
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: provider.Certificate().Raw}))
	var p struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/authentication/providers", map[string]any{"name": "Shared IdP", "kind": "oidc", "issuer": provider.URL, "clientId": "wmi", "enabled": true, "clientSecret": "secret", "ca": ca}, 200), &p)
	status, body, _ = send(browser(), "POST", "/api/auth/providers/"+p.ID+"/start", nil)
	var start struct{ URL string }
	json.Unmarshal(body, &start)
	u, _ := url.Parse(start.URL)
	if status != 200 || u.Query().Get("redirect_uri") != "https://manage.example.org/auth/callback/"+p.ID {
		t.Fatalf("OIDC start through Pangolin %d %s", status, body)
	}
}
