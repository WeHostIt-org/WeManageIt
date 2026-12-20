package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jackc/pgx/v5/pgxpool"
	apimodule "wemanageit/internal/modules/api"
	"wemanageit/internal/platform"
)

func TestAPIIntegration(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	// The whole test shares this deadline: on a loaded runner it takes
	// close to 50 seconds, and 40 ran out before the last socket read.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	root, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "api_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{7}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	call := func(client *http.Client, method, path, key string, body any, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d: %s", method, path, res.StatusCode, data)
		}
		var result map[string]any
		_ = json.Unmarshal(data, &result)
		return result
	}
	call(http.DefaultClient, "GET", "/api/openapi.json", "", nil, 401)
	call(browser, "POST", "/api/auth/setup", "", map[string]string{"username": "api-admin", "password": "test-long-password", "setupToken": "setup"}, 200)
	key := call(browser, "POST", "/api/me/api-keys", "", map[string]any{"name": "integration", "role": "admin", "days": 1}, 201)
	token := key["key"].(string)
	spec := call(http.DefaultClient, "GET", "/api/openapi.json", token, nil, 200)
	if spec["openapi"] != "3.1.0" {
		t.Fatal(spec)
	}
	call(http.DefaultClient, "GET", "/api/me/api-keys", token, nil, 403)
	req, _ := http.NewRequestWithContext(ctx, "PUT", srv.URL+"/api/settings", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("HTTP mutation bypassed protection")
	}
	dial := func(token string, client *http.Client) *websocket.Conn {
		t.Helper()
		headers := http.Header{}
		if token != "" {
			headers.Set("Authorization", "Bearer "+token)
		} else {
			headers.Set("Origin", srv.URL)
		}
		c, _, err := websocket.Dial(ctx, srv.URL+"/api/ws", &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers, Subprotocols: []string{"wmi.v1"}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	c := dial(token, http.DefaultClient)
	rpc := func(method, path string, body any, want int) apimodule.Reply {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		f := apimodule.Message{ID: "rpc", Type: "request", Method: method, Path: path, Body: b}
		if err := wsjson.Write(ctx, c, f); err != nil {
			t.Fatal(err)
		}
		var reply apimodule.Reply
		if err := wsjson.Read(ctx, c, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Status != want {
			t.Fatalf("%s: %+v %s", path, reply, reply.Body)
		}
		return reply
	}
	rpc("GET", "/api/me/api-keys", nil, 400)
	rpc("PUT", "/api/settings", map[string]any{"instanceName": "API integration", "refreshSeconds": 20, "allowContainerRemoval": false}, 200)
	settings := call(browser, "GET", "/api/settings", "", nil, 200)
	if settings["instanceName"] != "API integration" {
		t.Fatal(settings)
	}
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM audit WHERE actor='api-admin' AND action='settings.update'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("WebSocket mutation audit count: %d", count)
	}
	// The queue is not started: these tests never execute Docker workloads.
	env := call(browser, "POST", "/api/environments", "", map[string]any{"name": "fixture", "endpoint": "unix:///var/run/docker.sock"}, 200)
	stack := call(browser, "POST", "/api/stacks", "", map[string]any{"name": "api-test", "environmentId": env["id"], "definition": "services:\n  app:\n    image: busybox"}, 200)
	path := "/api/stacks/" + stack["id"].(string) + "/deploy"
	r := rpc("POST", path, map[string]int{"version": 1}, 202)
	var job map[string]any
	json.Unmarshal(r.Body, &job)
	jobID := job["id"].(string)
	if r.Location != "/api/jobs/"+jobID {
		t.Fatal(r)
	}
	rpc("POST", path, map[string]int{"version": 1}, 409)
	if err := wsjson.Write(ctx, c, apimodule.Message{ID: "watch", Type: "subscribe", Method: "GET", Path: r.Location}); err != nil {
		t.Fatal(err)
	}
	var update apimodule.Reply
	if err := wsjson.Read(ctx, c, &update); err != nil || update.Type != "snapshot" || update.Status != 200 {
		t.Fatalf("snapshot: %+v %v", update, err)
	}
	call(browser, "POST", r.Location+"/cancel", "", nil, 200)
	if err := wsjson.Read(ctx, c, &update); err != nil || !strings.Contains(string(update.Body), `"state":"cancelled"`) {
		t.Fatalf("cancel: %+v %v", update, err)
	}
	if _, err = db.Exec(ctx, "UPDATE auth_api_keys SET role='viewer' WHERE id=$1", key["id"]); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, c, &update); err != nil || update.Status != 403 {
		t.Fatalf("role downgrade: %+v %v", update, err)
	}
	rpc("PUT", "/api/settings", map[string]any{}, 403)
	call(browser, "DELETE", "/api/me/api-keys/"+key["id"].(string), "", nil, 200)
	if err := wsjson.Read(ctx, c, &update); err != nil || update.Status != 401 {
		t.Fatalf("key revocation: %+v %v", update, err)
	}
	c.CloseNow()
	sessionSocket := dial("", browser)
	call(browser, "POST", "/api/auth/logout", "", nil, 200)
	if err := wsjson.Read(ctx, sessionSocket, &update); err != nil || update.Status != 401 {
		t.Fatalf("session revocation: %+v %v", update, err)
	}
}
