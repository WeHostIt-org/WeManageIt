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
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

func TestAlertingAPI(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "alerting_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{2}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	var mu sync.Mutex
	hooks := []string{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		hooks = append(hooks, r.URL.Path+" "+string(b))
		mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/broken") {
			http.Error(w, "nope", 500)
		}
	}))
	defer receiver.Close()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator, viewer := client(), client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "alert-admin", "password": "alert-long-password", "setupToken": "setup"}, 200)
	for name, c := range map[string]*http.Client{"alert-operator": operator, "alert-viewer": viewer} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": strings.TrimPrefix(name, "alert-")}, 201)
		call(c, "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password"}, 200)
	}
	var env struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/environments", map[string]any{"name": "prod", "endpoint": "unix:///var/run/docker.sock", "tags": []string{}}, 200), &env)

	// Alerters: administrators only, secrets write-only and kept on update.
	call(operator, "GET", "/api/alerters", nil, 403)
	for _, bad := range []map[string]any{
		{"name": "", "kind": "slack", "destination": map[string]any{"url": receiver.URL}},
		{"name": "x", "kind": "pager", "destination": map[string]any{}},
		{"name": "x", "kind": "slack", "destination": map[string]any{"url": "ftp://example.org"}},
		{"name": "x", "kind": "telegram", "destination": map[string]any{"token": "1:a", "chatId": "general"}},
		{"name": "x", "kind": "email", "destination": map[string]any{"host": "smtp.example.org", "port": 587, "security": "starttls", "from": "a@example.org", "to": []string{"not an address"}}},
		{"name": "x", "kind": "webhook", "destination": map[string]any{"url": receiver.URL, "headers": map[string]string{"Bad Header": "x"}}},
		{"name": "x", "kind": "slack", "types": []string{"weather"}, "destination": map[string]any{"url": receiver.URL}},
		{"name": "x", "kind": "slack", "allow": []map[string]string{{"kind": "planet", "id": "x"}}, "destination": map[string]any{"url": receiver.URL}},
	} {
		call(admin, "POST", "/api/alerters", bad, 400)
	}
	var hook alerts.Alerter
	json.Unmarshal(call(admin, "POST", "/api/alerters", map[string]any{"name": "ops hook", "kind": "webhook", "enabled": true, "minLevel": "warning", "sendResolved": true,
		"types": []string{"container_state"}, "allow": []map[string]string{{"kind": "environment", "id": env.ID, "name": "prod"}},
		"destination": map[string]any{"url": receiver.URL + "/hook?token=abc", "secret": "s3cret", "headers": map[string]string{"Authorization": "Bearer x"}}}, 200), &hook)
	if hook.Destination.URL != "" || hook.Destination.Secret != "" || hook.Destination.Headers != nil || strings.Join(hook.Configured, ",") != "url,secret,headers" {
		t.Fatalf("secrets returned %+v", hook)
	}
	call(admin, "POST", "/api/alerters", map[string]any{"name": "ops hook", "kind": "slack", "destination": map[string]any{"url": receiver.URL}}, 409)
	hook.Name, hook.MinLevel = "ops webhook", "critical"
	var updated alerts.Alerter
	json.Unmarshal(call(admin, "PUT", "/api/alerters/"+hook.ID, hook, 200), &updated)
	if updated.Version != 2 || updated.Name != "ops webhook" || len(updated.Configured) != 3 {
		t.Fatalf("updated %+v", updated)
	}
	call(admin, "PUT", "/api/alerters/"+hook.ID, hook, 409)
	call(admin, "POST", "/api/alerters/"+hook.ID+"/test", nil, 200)
	mu.Lock()
	if len(hooks) != 1 || !strings.HasPrefix(hooks[0], "/hook ") || !strings.Contains(hooks[0], `"event":"test"`) {
		t.Fatalf("test delivery %v", hooks)
	}
	mu.Unlock()
	var broken alerts.Alerter
	json.Unmarshal(call(admin, "POST", "/api/alerters", map[string]any{"name": "broken", "kind": "slack", "enabled": true, "destination": map[string]any{"url": receiver.URL + "/broken"}}, 200), &broken)
	if body := call(admin, "POST", "/api/alerters/"+broken.ID+"/test", nil, 502); !strings.Contains(string(body), "HTTP 500") {
		t.Fatalf("failed test %s", body)
	}
	var list []alerts.Alerter
	json.Unmarshal(call(admin, "GET", "/api/alerters", nil, 200), &list)
	if len(list) != 2 || list[1].Name != "ops webhook" || list[1].Destination.URL != "" {
		t.Fatalf("list %+v", list)
	}

	// Alerts are visible to everyone; operators may resolve them.
	if err = app.Alerts.Raise(ctx, alerts.Event{Key: "container:" + env.ID + "/web", Type: alerts.ContainerState, Level: "critical", EnvironmentID: env.ID, ResourceKind: "container", ResourceID: env.ID + "/web", ResourceName: "web", Title: "Container web stopped on prod"}); err != nil {
		t.Fatal(err)
	}
	if err = app.Alerts.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	var open []alerts.Alert
	json.Unmarshal(call(viewer, "GET", "/api/alerts?state=open", nil, 200), &open)
	if len(open) != 1 || open[0].Environment != "prod" || len(open[0].Deliveries) != 2 {
		t.Fatalf("open alerts %+v", open)
	}
	states := map[string]string{}
	for _, d := range open[0].Deliveries {
		states[d.Alerter] = d.State + " " + d.Error
	}
	if states["ops webhook"] != "sent " || !strings.HasPrefix(states["broken"], "failed HTTP 500") {
		t.Fatalf("deliveries %v", states)
	}
	call(viewer, "GET", "/api/alerts?state=closed", nil, 400)
	call(viewer, "POST", "/api/alerts/"+jsonNumber(open[0].ID)+"/resolve", nil, 403)
	call(operator, "POST", "/api/alerts/"+jsonNumber(open[0].ID)+"/resolve", nil, 200)
	call(operator, "POST", "/api/alerts/"+jsonNumber(open[0].ID)+"/resolve", nil, 404)
	json.Unmarshal(call(viewer, "GET", "/api/alerts", nil, 200), &open)
	if len(open) != 1 || open[0].ResolvedAt == nil || open[0].Message != "Resolved by alert-operator" {
		t.Fatalf("resolved %+v", open)
	}
	call(admin, "DELETE", "/api/alerters/"+hook.ID, nil, 200)
	call(admin, "DELETE", "/api/alerters/"+hook.ID, nil, 404)
	var audits int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'alert%'`).Scan(&audits)
	if audits != 7 {
		t.Fatalf("audit entries %d", audits)
	}
}

func jsonNumber(n int64) string { b, _ := json.Marshal(n); return string(b) }
