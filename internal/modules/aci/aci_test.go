package aci

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/platform"
)

const (
	tenant = "11111111-1111-1111-1111-111111111111"
	appID  = "22222222-2222-2222-2222-222222222222"
	sub    = "33333333-3333-3333-3333-333333333333"
)

// fakeAzure issues tokens and keeps container groups in memory.
type fakeAzure struct {
	mu      sync.Mutex
	groups  map[string]map[string]any // "rg/name"
	actions []string
	bodies  map[string]map[string]any
	tokens  int
	// repeat makes the second page of a listing repeat the first page's
	// group, as Azure's pages can while groups change.
	repeat bool
}

func (f *fakeAzure) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
		r.ParseForm()
		id, secret, ok := r.BasicAuth()
		if !ok {
			id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
		}
		if r.URL.Path != "/"+tenant+"/oauth2/v2.0/token" || id != appID || secret != "s3cret" || r.PostForm.Get("scope") != "https://management.azure.com/.default" {
			w.WriteHeader(401)
			io.WriteString(w, `{"error":"invalid_client"}`)
			return
		}
		f.tokens++
		io.WriteString(w, `{"access_token":"arm-token","token_type":"Bearer","expires_in":3600}`)
		return
	}
	fail := func(status int, code string) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"error":{"code":%q,"message":"%s happened"}}`, code, code)
	}
	if r.Header.Get("Authorization") != "Bearer arm-token" {
		fail(401, "AuthenticationFailed")
		return
	}
	if r.URL.Query().Get("api-version") != APIVersion {
		fail(400, "InvalidApiVersion")
		return
	}
	prefix := "/subscriptions/" + sub
	path := strings.TrimPrefix(r.URL.Path, prefix)
	if path == r.URL.Path {
		fail(404, "SubscriptionNotFound")
		return
	}
	if path == "/providers/Microsoft.ContainerInstance/containerGroups" {
		// In key order: each request lists afresh, and map order would let
		// the second page repeat the first.
		keys := make([]string, 0, len(f.groups))
		for k := range f.groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		list := []any{}
		for _, k := range keys {
			list = append(list, f.groups[k])
		}
		// Two pages: the second through nextLink. With repeat, the second
		// page lists every group again.
		if r.URL.Query().Get("page") == "2" && f.repeat {
			json.NewEncoder(w).Encode(map[string]any{"value": list})
			return
		}
		if r.URL.Query().Get("page") == "" && len(list) > 1 {
			json.NewEncoder(w).Encode(map[string]any{"value": list[:1], "nextLink": "https://management.azure.com" + prefix + path + "?api-version=" + APIVersion + "&page=2"})
			return
		}
		if r.URL.Query().Get("page") == "2" {
			list = list[1:]
		}
		json.NewEncoder(w).Encode(map[string]any{"value": list})
		return
	}
	var rg, name, rest string
	parts := strings.Split(strings.TrimPrefix(path, "/resourceGroups/"), "/")
	if len(parts) >= 5 && parts[1] == "providers" && parts[2] == "Microsoft.ContainerInstance" && parts[3] == "containerGroups" {
		rg, name, rest = parts[0], parts[4], strings.Join(parts[5:], "/")
	} else {
		fail(404, "ResourceNotFound")
		return
	}
	key := rg + "/" + name
	g := f.groups[key]
	switch {
	case r.Method == "GET" && rest == "":
		if g == nil {
			fail(404, "ResourceNotFound")
			return
		}
		json.NewEncoder(w).Encode(g)
	case r.Method == "PUT" && rest == "":
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.bodies[key] = body
		props := body["properties"].(map[string]any)
		props["provisioningState"] = "Creating"
		props["instanceView"] = map[string]any{"state": "Pending"}
		g = map[string]any{"id": prefix + "/resourceGroups/" + rg + "/providers/Microsoft.ContainerInstance/containerGroups/" + name, "name": name, "location": body["location"], "tags": body["tags"], "properties": props}
		f.groups[key] = g
		w.WriteHeader(201)
		json.NewEncoder(w).Encode(g)
	case r.Method == "DELETE" && rest == "":
		delete(f.groups, key)
	case r.Method == "POST" && (rest == "start" || rest == "stop" || rest == "restart"):
		if g == nil {
			fail(404, "ResourceNotFound")
			return
		}
		f.actions = append(f.actions, rest+" "+key)
		w.WriteHeader(202)
	case r.Method == "GET" && strings.HasPrefix(rest, "containers/") && strings.HasSuffix(rest, "/logs"):
		fmt.Fprintf(w, `{"content":"tail %s\nlistening on :80\n"}`, r.URL.Query().Get("tail"))
	default:
		fail(400, "BadRequest")
	}
}

func TestContainerInstances(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "aci_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	vault, _ := platform.NewVault(bytes.Repeat([]byte{3}, 32))
	m, err := New(ctx, db, vault)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(ctx, db, vault); err != nil {
		t.Fatal("schema is not idempotent:", err)
	}
	azure := &fakeAzure{groups: map[string]map[string]any{}, bodies: map[string]map[string]any{}}
	srv := httptest.NewServer(azure)
	defer srv.Close()
	m.LoginURL, m.ManagementURL = srv.URL, srv.URL
	mux := http.NewServeMux()
	m.Register(mux)
	call := func(role, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		r := httptest.NewRequest(method, path, reader)
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{Username: role, Role: role}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %s: %d %s", method, path, role, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}

	// Connections.
	conn := map[string]any{"name": "azure-prod", "tenantId": tenant, "clientId": appID, "subscriptionId": sub, "clientSecret": "s3cret", "resourceGroup": "apps", "location": "eastus"}
	call("operator", "POST", "/api/aci/connections", conn, 403)
	for _, bad := range []map[string]any{
		{"name": "x", "tenantId": "tenant", "clientId": appID, "subscriptionId": sub, "clientSecret": "s"},
		{"name": "x", "tenantId": tenant, "clientId": appID, "subscriptionId": sub, "clientSecret": "s", "location": "East US"},
		{"name": "x", "tenantId": tenant, "clientId": appID, "subscriptionId": sub},
	} {
		call("admin", "POST", "/api/aci/connections", bad, 400)
	}
	var saved struct {
		ID      string
		Version int
	}
	json.Unmarshal(call("admin", "POST", "/api/aci/connections", conn, 200), &saved)
	if listed := call("viewer", "GET", "/api/aci/connections", nil, 200); bytes.Contains(listed, []byte("s3cret")) || !bytes.Contains(listed, []byte(`"hasSecret":true`)) {
		t.Fatalf("listing leaks or lacks the secret flag: %s", listed)
	}
	var stored string
	db.QueryRow(ctx, `SELECT client_secret FROM aci_connections`).Scan(&stored)
	if strings.Contains(stored, "s3cret") {
		t.Fatal("secret stored unencrypted")
	}
	base := "/api/aci/connections/" + saved.ID
	if b := call("admin", "POST", base+"/check", nil, 200); !bytes.Contains(b, []byte(`"ok":true`)) {
		t.Fatalf("check: %s", b)
	}

	// Create: validation, then the Resource Manager body.
	group := map[string]any{"name": "web", "public": true, "dnsLabel": "wmi-web", "restartPolicy": "OnFailure",
		"containers": []map[string]any{
			{"name": "app", "image": "nginx:1.27", "cpu": 1, "memoryGb": 1.5, "ports": []map[string]any{{"port": 80}}, "env": map[string]string{"MODE": "prod"}, "secrets": map[string]string{"TOKEN": "hidden"}},
			{"name": "sidecar", "image": "busybox", "cpu": 0.5, "memoryGb": 0.5, "command": []string{"sleep", "3600"}},
		},
		"registry": map[string]string{"server": "myregistry.azurecr.io", "username": "puller", "password": "pull-secret"}}
	for name, change := range map[string]map[string]any{
		"name":      {"name": "Web App"},
		"cpu":       {"containers": []map[string]any{{"name": "app", "image": "nginx", "cpu": 8, "memoryGb": 1}}},
		"memory":    {"containers": []map[string]any{{"name": "app", "image": "nginx", "cpu": 1, "memoryGb": 0}}},
		"restart":   {"restartPolicy": "Sometimes"},
		"dns":       {"public": false},
		"public":    {"containers": []map[string]any{{"name": "app", "image": "nginx", "cpu": 1, "memoryGb": 1}}, "dnsLabel": ""},
		"duplicate": {"containers": []map[string]any{{"name": "app", "image": "a", "cpu": 1, "memoryGb": 1}, {"name": "app", "image": "b", "cpu": 1, "memoryGb": 1}}},
	} {
		bad := map[string]any{}
		for k, v := range group {
			bad[k] = v
		}
		for k, v := range change {
			bad[k] = v
		}
		if name == "dns" {
			bad["dnsLabel"] = "wmi-web"
		}
		b := call("admin", "POST", base+"/groups", bad, 400)
		_ = b
	}
	call("operator", "POST", base+"/groups", group, 403)
	var created Group
	json.Unmarshal(call("admin", "POST", base+"/groups", group, 201), &created)
	if created.Name != "web" || created.ResourceGroup != "apps" || created.Location != "eastus" || !created.Managed || len(created.Containers) != 2 {
		t.Fatalf("created %+v", created)
	}
	body := azure.bodies["apps/web"]
	sent, _ := json.Marshal(body)
	for _, want := range []string{`"secureValue":"hidden"`, `"value":"prod"`, `"dnsNameLabel":"wmi-web"`, `"type":"Public"`, `"protocol":"TCP"`, `"restartPolicy":"OnFailure"`, `"managed-by":"wemanageit"`, `"server":"myregistry.azurecr.io"`, `"memoryInGB":1.5`, `"command":["sleep","3600"]`} {
		if !strings.Contains(string(sent), want) {
			t.Errorf("body lacks %s: %s", want, sent)
		}
	}
	call("admin", "POST", base+"/groups", group, 409)

	// A second group appears through paging.
	azure.mu.Lock()
	azure.groups["ops/batch"] = map[string]any{"id": "/subscriptions/" + sub + "/resourceGroups/ops/providers/Microsoft.ContainerInstance/containerGroups/batch", "name": "batch", "location": "westeurope",
		"properties": map[string]any{"provisioningState": "Succeeded", "osType": "Linux", "instanceView": map[string]any{"state": "Running", "events": []any{map[string]any{"type": "Normal", "name": "Started", "message": "Started container", "count": 1}}},
			"containers": []any{map[string]any{"name": "job", "properties": map[string]any{"image": "alpine", "resources": map[string]any{"requests": map[string]any{"cpu": 1, "memoryInGB": 1}},
				"instanceView": map[string]any{"restartCount": 2, "currentState": map[string]any{"state": "Running", "startTime": "2026-10-12T10:00:00Z"}}}}}}}
	azure.mu.Unlock()
	var groups []Group
	json.Unmarshal(call("viewer", "GET", base+"/groups", nil, 200), &groups)
	if len(groups) != 2 || groups[0].ResourceGroup != "apps" || groups[1].Name != "batch" || groups[1].State != "Running" || groups[1].Containers[0].RestartCount != 2 || groups[1].Managed {
		t.Fatalf("groups %+v", groups)
	}
	// A group a later page repeats is listed once.
	azure.mu.Lock()
	azure.repeat = true
	azure.mu.Unlock()
	groups = nil
	json.Unmarshal(call("viewer", "GET", base+"/groups", nil, 200), &groups)
	if len(groups) != 2 || groups[0].Name != "web" || groups[1].Name != "batch" {
		t.Fatalf("groups with a repeated page %+v", groups)
	}
	azure.mu.Lock()
	azure.repeat = false
	azure.mu.Unlock()
	var one Group
	json.Unmarshal(call("viewer", "GET", base+"/groups/ops/batch", nil, 200), &one)
	if len(one.Events) != 1 || one.Events[0].Name != "Started" {
		t.Fatalf("detail %+v", one)
	}
	call("viewer", "GET", base+"/groups/ops/missing", nil, 404)
	call("viewer", "GET", base+"/groups/ops/Bad_Name", nil, 400)

	// Lifecycle and logs.
	call("viewer", "POST", base+"/groups/ops/batch/stop", nil, 403)
	call("operator", "POST", base+"/groups/ops/batch/stop", nil, 202)
	call("operator", "POST", base+"/groups/ops/batch/restart", nil, 202)
	call("admin", "POST", base+"/groups/ops/batch/start", nil, 202)
	call("admin", "POST", base+"/groups/ops/batch/kill", nil, 400)
	if got := strings.Join(azure.actions, ","); got != "stop ops/batch,restart ops/batch,start ops/batch" {
		t.Fatalf("actions %s", got)
	}
	if _, err = db.Exec(ctx, `INSERT INTO settings(key,value) VALUES('general','{"instanceName":"x","refreshSeconds":15}') ON CONFLICT(key) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	call("viewer", "GET", base+"/groups/ops/batch/containers/job/logs", nil, 403)
	if b := call("operator", "GET", base+"/groups/ops/batch/containers/job/logs?tail=50", nil, 200); !bytes.Contains(b, []byte("tail 50")) {
		t.Fatalf("logs %s", b)
	}
	call("operator", "DELETE", base+"/groups/ops/batch", nil, 403)
	call("admin", "DELETE", base+"/groups/ops/batch", nil, 200)
	if _, ok := azure.groups["ops/batch"]; ok {
		t.Fatal("not deleted")
	}

	// A wrong secret fails sign-in clearly; the saved secret is kept on edit.
	conn["clientSecret"], conn["version"] = "", saved.Version
	call("admin", "PUT", base, conn, 200)
	if b := call("admin", "POST", base+"/check", nil, 200); !bytes.Contains(b, []byte(`"ok":true`)) {
		t.Fatalf("kept secret: %s", b)
	}
	conn["clientSecret"], conn["version"] = "wrong", saved.Version+1
	call("admin", "PUT", base, conn, 200)
	if b := call("admin", "POST", base+"/check", nil, 200); !bytes.Contains(b, []byte(`"ok":false`)) {
		t.Fatalf("wrong secret: %s", b)
	}
	call("admin", "DELETE", base, nil, 200)
	call("admin", "GET", base+"/groups", nil, 404)
}
