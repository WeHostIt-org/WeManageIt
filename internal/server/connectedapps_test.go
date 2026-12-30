package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	apimodule "wemanageit/internal/modules/api"
	"wemanageit/internal/modules/auth"
)

// TestConnectedAppWork: a person connects an outside app through the real
// routes, and it manages tasks in the Work projects they may use, never
// elsewhere, though they are an administrator.
func TestConnectedAppWork(t *testing.T) {
	f := newIncidentFixture(t)
	const back = "https://bot.example.org/callback"
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	var app struct{ ID, ClientID, Secret string }
	f.decode(f.call(f.admin, "POST", "/api/iam/connected-apps", map[string]any{"name": "Team Bot", "redirectUri": back, "enabled": true,
		"scopes": []string{"work:read", "work:write", "alerts:read", "me:read"}}, 201), &app)
	connect := func(c *http.Client) func(method, path string, body any, want int) []byte {
		t.Helper()
		var to struct{ Redirect string }
		f.decode(f.call(c, "POST", "/api/me/connected-apps/approve", map[string]any{"responseType": "code", "clientId": app.ClientID, "redirectUri": back, "state": "s",
			"codeChallenge": base64.RawURLEncoding.EncodeToString(sum[:]), "codeChallengeMethod": "S256"}, 200), &to)
		u, _ := url.Parse(to.Redirect)
		// As a plain OAuth client sends it: a form, no WeManageIt header.
		req, _ := http.NewRequest("POST", f.srv.URL+"/oauth/apps/token", strings.NewReader(url.Values{"grant_type": {"authorization_code"},
			"code": {u.Query().Get("code")}, "redirect_uri": {back}, "code_verifier": {verifier}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth(app.ClientID, app.Secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var tokens struct {
			Access string `json:"access_token"`
		}
		_ = json.NewDecoder(res.Body).Decode(&tokens)
		if res.StatusCode != 200 || tokens.Access == "" {
			t.Fatalf("token: %d", res.StatusCode)
		}
		return func(method, path string, body any, want int) []byte {
			t.Helper()
			raw, _ := json.Marshal(body)
			req, _ := http.NewRequest(method, f.srv.URL+path, bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer "+tokens.Access)
			req.Header.Set("X-WMI-Request", "1")
			req.Header.Set("Content-Type", "application/json")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			out, _ := io.ReadAll(res.Body)
			if res.StatusCode != want {
				t.Fatalf("%s %s: got %d want %d: %s", method, path, res.StatusCode, want, out)
			}
			return out
		}
	}

	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "BOT", "name": "Bot", "template": "software"}, 201)
	var types []struct{ ID, Name string }
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	task := ""
	for _, x := range types {
		if x.Name == "Task" {
			task = x.ID
		}
	}

	admin := connect(f.admin)
	var me struct{ Username, Role string }
	f.decode(admin("GET", "/api/me", nil, 200), &me)
	if me.Username != "inc-admin" || me.Role != "viewer" {
		t.Fatalf("me %+v", me)
	}
	admin("GET", "/api/notifications", nil, 200)
	var made struct{ ID, Key string }
	f.decode(admin("POST", "/api/work/issues", map[string]any{"projectId": "BOT", "typeId": task, "summary": "From chat"}, 201), &made)
	admin("GET", "/api/work/issues/"+made.Key, nil, 200)
	// Outside its scopes, and administration inside them.
	admin("GET", "/api/environments", nil, 403)
	admin("POST", "/api/environments", map[string]any{"name": "x"}, 403)
	admin("GET", "/api/users", nil, 403)
	admin("GET", "/api/iam/connected-apps", nil, 403)
	admin("POST", "/api/mcp", map[string]any{}, 403)

	// Nothing that would outlive the login, though its scope covers it.
	for _, op := range auth.AppsRefused {
		method, path, _ := strings.Cut(op, " ")
		if !slices.ContainsFunc(apimodule.AuthOperations(), func(o auth.Operation) bool { return o.Method == method && o.Path == path }) {
			t.Errorf("%s is not an operation", op)
		}
	}
	for path, method := range map[string]string{"/api/work/ical-token": "POST", "/api/work/projects/BOT/hooks": "POST", "/api/work/projects/BOT/forms/x/link": "PUT"} {
		if out := admin(method, path, map[string]any{}, 403); !strings.Contains(string(out), "Connected apps cannot") {
			t.Fatalf("%s: %s", path, out)
		}
	}
}
