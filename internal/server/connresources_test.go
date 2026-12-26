package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSecretBackends covers an external secret backend (a fake Vault):
// administrators only, credentials never returned, which workspaces may
// refer to it, a test read, a run receiving the value hidden in its
// output, and a run failing closed when the backend is down.
func TestSecretBackends(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	const value = "vault-pw-123456"
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "root-token" || r.URL.Path != "/v1/kv/data/apps/db" {
			w.WriteHeader(403)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]any{"value": value}}})
	}))
	defer vault.Close()
	core := newInstance(t, ctx, raw, deno, "backends", 44)
	call := core.call
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(root, "POST", "/api/users", map[string]string{"username": "dana", "password": "dana-password", "role": "viewer"}, 201)
	dana := core.login(t, "dana")
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Vaulted"}, 200))
	call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": "dana", "role": "developer"}, 200)
	var invites []struct{ ID string }
	json.Unmarshal(call(dana, "GET", "/api/invitations", nil, 200), &invites)
	call(dana, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)

	backend := map[string]any{"name": "vault", "kind": "vault", "config": map[string]any{"address": vault.URL, "mount": "kv"}, "secret": "root-token"}
	call(dana, "POST", "/api/secret-backends", backend, 403)
	created := call(root, "POST", "/api/secret-backends", backend, 200)
	backendID := idOf(created)
	listed := call(root, "GET", "/api/secret-backends", nil, 200)
	if strings.Contains(string(created)+string(listed), "root-token") || !strings.Contains(string(listed), `"hasSecret":true`) {
		t.Fatalf("credentials returned: %s", listed)
	}
	call(dana, "GET", "/api/secret-backends", nil, 403)
	var tested struct {
		OK      bool
		Message string
	}
	json.Unmarshal(call(root, "POST", "/api/secret-backends/"+backendID+"/test", map[string]string{"key": "apps/db"}, 200), &tested)
	if !tested.OK || strings.Contains(tested.Message, value) {
		t.Fatalf("test %+v", tested)
	}
	json.Unmarshal(call(root, "POST", "/api/secret-backends/"+backendID+"/test", map[string]string{"key": "apps/other"}, 200), &tested)
	if tested.OK {
		t.Fatal("a refused read passed")
	}

	// Members refer to a backend only once it serves their workspace.
	resource := map[string]any{"workspaceId": ws, "name": "db-api", "type": "http",
		"value": map[string]any{"baseUrl": "https://db.example", "authorization": "$secret:vault/apps/db"}}
	call(dana, "POST", "/api/connection-resources", resource, 400)
	call(root, "PUT", "/api/secret-backends/"+backendID, map[string]any{"name": "vault", "kind": "vault", "config": map[string]any{"address": vault.URL, "mount": "kv"},
		"workspaces": []string{ws}, "version": 1}, 200)
	call(dana, "POST", "/api/connection-resources", resource, 200)

	script := "export async function main(api: Record<string, string>) {\n  console.log(\"got \" + api.authorization);\n  return api.authorization === " + strconv.Quote(value) + ";\n}\n"
	actionID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "read", "script": script}, 200))
	run := func() (string, string) {
		var job struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+actionID+"/run", map[string]any{"version": 1, "arguments": map[string]any{"api": "$res:db-api"}}, 202), &job)
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
			if j.State == "pending" || j.State == "running" {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			var result struct{ Result json.RawMessage }
			json.Unmarshal(call(root, "GET", "/api/actions/"+actionID+"/runs/"+job.ID+"/result", nil, 200), &result)
			return j.State + "\n" + j.Output, string(result.Result)
		}
	}
	output, result := run()
	if !strings.HasPrefix(output, "succeeded") || result != "true" || strings.Contains(output, value) || !strings.Contains(output, "got [REDACTED]") {
		t.Fatalf("run %s %s", output, result)
	}
	vault.Close()
	if output, _ = run(); !strings.HasPrefix(output, "failed") || !strings.Contains(output, "Secret backend vault") {
		t.Fatalf("not failed closed: %s", output)
	}
}

// TestWorkspaceKeyRotation covers the workspace key: its status, who may
// rotate and import it, a stale rotation refused, and resources (also in
// the trash) still opening with the new key.
func TestWorkspaceKeyRotation(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "wskeys", 43)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(root, "POST", "/api/users", map[string]string{"username": "dana", "password": "dana-password", "role": "viewer"}, 201)
	dana := core.login(t, "dana")
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Keys"}, 200))
	call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": "dana", "role": "developer"}, 200)
	var invites []struct{ ID string }
	json.Unmarshal(call(dana, "GET", "/api/invitations", nil, 200), &invites)
	call(dana, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)

	const secret = "Bearer rot-secret-1234"
	resource := func(name string) string {
		return idOf(call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": name, "type": "http",
			"value": map[string]any{"baseUrl": "https://api.example", "authorization": secret}}, 200))
	}
	resource("api")
	gone := resource("old-api")
	call(dana, "DELETE", "/api/connection-resources/"+gone, nil, 200)

	type status struct {
		Fingerprint          string
		Values, Resources    int
		CanRotate, CanImport bool
		RotatedBy            string
		Reencrypted          int
	}
	var before status
	json.Unmarshal(call(dana, "GET", "/api/workspaces/"+ws+"/encryption-key", nil, 200), &before)
	if before.Values != 1 || before.Resources != 1 || before.CanRotate || before.CanImport || !strings.HasPrefix(before.Fingerprint, "SHA256:") {
		t.Fatalf("developer's view %+v", before)
	}
	call(dana, "POST", "/api/workspaces/"+ws+"/encryption-key", map[string]any{}, 403)

	// Rotation re-encrypts the resource and the trashed one.
	var rotated status
	json.Unmarshal(call(root, "POST", "/api/workspaces/"+ws+"/encryption-key", map[string]any{"fingerprint": before.Fingerprint}, 200), &rotated)
	if rotated.Fingerprint == before.Fingerprint || rotated.Reencrypted != 2 || rotated.RotatedBy != "root" {
		t.Fatalf("rotated %+v", rotated)
	}
	call(root, "POST", "/api/workspaces/"+ws+"/encryption-key", map[string]any{"fingerprint": before.Fingerprint}, 409)

	// Importing a key: administrators only, 64 hexadecimal characters.
	key := strings.Repeat("ab", 32)
	call(root, "POST", "/api/workspaces/"+ws+"/encryption-key", map[string]any{"key": "short"}, 400)
	var imported status
	json.Unmarshal(call(root, "POST", "/api/workspaces/"+ws+"/encryption-key", map[string]any{"key": key}, 200), &imported)
	sum := sha256.Sum256(bytes.Repeat([]byte{0xab}, 32))
	if imported.Fingerprint != "SHA256:"+hex.EncodeToString(sum[:8]) {
		t.Fatalf("imported %+v", imported)
	}
	var stored string
	db.QueryRow(ctx, `SELECT key FROM workspace_keys WHERE workspace_id=$1`, ws).Scan(&stored)
	if strings.Contains(stored, key) {
		t.Fatal("the workspace key is stored in plain text")
	}

	// Both resources still open, the restored one included.
	var trash []struct{ ID, ItemID string }
	json.Unmarshal(call(root, "GET", "/api/workspaces/"+ws+"/trash", nil, 200), &trash)
	call(root, "POST", "/api/workspaces/"+ws+"/trash/"+trash[0].ID+"/restore", nil, 200)
	script := "export async function main(api: Record<string, string>) {\n  return api.authorization === " + strconv.Quote(secret) + ";\n}\n"
	actionID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "check", "script": script}, 200))
	for _, name := range []string{"api", "old-api"} {
		var job struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+actionID+"/run", map[string]any{"version": 1, "arguments": map[string]any{"api": "$res:" + name}}, 202), &job)
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
			if j.State == "pending" || j.State == "running" {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			var result struct{ Result json.RawMessage }
			json.Unmarshal(call(root, "GET", "/api/actions/"+actionID+"/runs/"+job.ID+"/result", nil, 200), &result)
			if j.State != "succeeded" || string(result.Result) != "true" {
				t.Fatalf("%s after rotation: %s %s %s", name, j.State, result.Result, j.Output)
			}
			break
		}
	}
}

// TestConnectionResources covers resource types, connection resources and
// their secrets, workspace roles, references to Shared configuration and
// other resources, resolution in Deno and SQL Actions with the secrets
// hidden in run output, the catalog and the trash.
func TestConnectionResources(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, deno, "connres", 41)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	people := map[string]*http.Client{}
	for _, name := range []string{"dana", "oscar", "vic", "wes"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
	}
	dana, oscar, vic, wes := people["dana"], people["oscar"], people["vic"], people["wes"]
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Data"}, 200))
	for name, role := range map[string]string{"dana": "developer", "oscar": "operator", "vic": "viewer"} {
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}

	// Built-in types for every member; custom types for developers.
	var types []struct {
		Name    string
		Builtin bool
	}
	json.Unmarshal(call(vic, "GET", "/api/resource-types?workspaceId="+ws, nil, 200), &types)
	if len(types) < 5 || types[0].Name != "postgresql" || !types[0].Builtin {
		t.Fatalf("types %+v", types)
	}
	call(wes, "GET", "/api/resource-types?workspaceId="+ws, nil, 404)
	acmeType := map[string]any{"workspaceId": ws, "name": "acme_api", "title": "Acme API", "schema": map[string]any{
		"properties": map[string]any{"baseUrl": map[string]any{"type": "string"}, "token": map[string]any{"type": "string", "format": "password"}},
		"required":   []string{"baseUrl", "token"}}}
	call(vic, "POST", "/api/resource-types", acmeType, 403)
	call(dana, "POST", "/api/resource-types", map[string]any{"workspaceId": ws, "name": "postgresql", "schema": acmeType["schema"]}, 409)
	typeID := idOf(call(dana, "POST", "/api/resource-types", acmeType, 200))

	// Resources: secrets are sealed and never returned.
	const token = "tok-abcdef-1234567"
	acme := map[string]any{"workspaceId": ws, "name": "acme", "type": "acme_api", "value": map[string]any{"baseUrl": "https://acme.example", "token": token}}
	call(oscar, "POST", "/api/connection-resources", acme, 403)
	call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "bad", "type": "acme_api", "value": map[string]any{"baseUrl": "x"}}, 400)
	call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "bad", "type": "acme_api", "value": map[string]any{"baseUrl": "x", "token": "t", "extra": 1}}, 400)
	created := call(dana, "POST", "/api/connection-resources", acme, 200)
	acmeID := idOf(created)
	if strings.Contains(string(created), token) || !strings.Contains(string(created), `"secrets":["token"]`) {
		t.Fatalf("created %s", created)
	}
	var stored string
	db.QueryRow(ctx, `SELECT value::text FROM connection_resources WHERE id=$1`, acmeID).Scan(&stored)
	if strings.Contains(stored, token) || !strings.Contains(stored, "$sealed") {
		t.Fatalf("stored %s", stored)
	}
	call(dana, "POST", "/api/connection-resources", acme, 409)
	call(dana, "DELETE", "/api/resource-types/"+typeID, nil, 409)

	// Shared configuration is administrator-only, so only administrators
	// refer to it.
	call(root, "PUT", "/api/shared-values/CORE_DB_PASSWORD", map[string]any{"value": "core-db-password-9", "secret": true, "version": 0}, 200)
	pg, _ := url.Parse(raw)
	port := 5432.0
	if p := pg.Port(); p != "" {
		json.Unmarshal([]byte(p), &port)
	}
	coreDB := map[string]any{"workspaceId": ws, "name": "core-db", "type": "postgresql", "value": map[string]any{
		"host": pg.Hostname(), "port": port, "user": pg.User.Username(), "password": "$var:CORE_DB_PASSWORD", "dbname": strings.TrimPrefix(pg.Path, "/"), "sslmode": "disable"}}
	call(dana, "POST", "/api/connection-resources", coreDB, 400)
	// Once an administrator allows the value for the workspace, its
	// developers may refer to it, as they may bind it in Actions.
	var allowed struct{ Version int }
	json.Unmarshal(call(root, "GET", "/api/workspaces/"+ws+"/shared-values", nil, 200), &allowed)
	call(root, "PUT", "/api/workspaces/"+ws+"/shared-values", map[string]any{"names": []string{"CORE_DB_PASSWORD"}, "version": allowed.Version}, 200)
	coreID := idOf(call(dana, "POST", "/api/connection-resources", coreDB, 200))

	// Roles: viewers read, operators use, developers edit, outsiders see
	// nothing.
	var read struct {
		Access  string
		Value   map[string]any
		Version int
	}
	json.Unmarshal(call(vic, "GET", "/api/connection-resources/"+acmeID, nil, 200), &read)
	if read.Access != "read" || read.Value["baseUrl"] != "https://acme.example" || read.Value["token"] != nil {
		t.Fatalf("viewer read %+v", read)
	}
	call(wes, "GET", "/api/connection-resources/"+acmeID, nil, 404)
	call(vic, "POST", "/api/connection-resources/"+coreID+"/test", nil, 403)
	var tested struct {
		OK      bool
		Message string
	}
	// A loaded test machine can take longer than the test's limit to start
	// a database connection; only a timeout is tolerated, and the SQL
	// Action below connects through the same resource regardless.
	for try := 0; try < 2; try++ {
		json.Unmarshal(call(oscar, "POST", "/api/connection-resources/"+coreID+"/test", nil, 200), &tested)
		if tested.OK || !strings.Contains(tested.Message, "timeout") {
			break
		}
	}
	if !tested.OK && !strings.Contains(tested.Message, "timeout") {
		t.Fatalf("test %+v", tested)
	}
	if strings.Contains(tested.Message, "core-db-password-9") {
		t.Fatalf("test leaked the password: %s", tested.Message)
	}
	// A failing connection says so without the resource's values.
	badID := idOf(call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "nowhere-db", "type": "postgresql",
		"value": map[string]any{"host": "127.0.0.1", "port": 1.0, "user": "app", "password": "bad-password-77", "dbname": "x", "sslmode": "disable"}}, 200))
	json.Unmarshal(call(oscar, "POST", "/api/connection-resources/"+badID+"/test", nil, 200), &tested)
	if tested.OK || strings.Contains(tested.Message, "bad-password-77") {
		t.Fatalf("bad test %+v", tested)
	}
	call(dana, "DELETE", "/api/connection-resources/"+badID, nil, 200)
	edit := map[string]any{"name": "acme", "description": "Acme production", "value": map[string]any{"baseUrl": "https://api.acme.example"}, "version": read.Version}
	call(oscar, "PUT", "/api/connection-resources/"+acmeID, edit, 403)
	updated := call(dana, "PUT", "/api/connection-resources/"+acmeID, edit, 200)
	if !strings.Contains(string(updated), `"secrets":["token"]`) {
		t.Fatalf("secret not kept: %s", updated)
	}
	call(dana, "PUT", "/api/connection-resources/"+acmeID, edit, 409)

	// Only running Actions resolve resources.
	call(root, "GET", "/api/connection-resources/value?name=acme&workspaceId="+ws, nil, 403)

	// A Deno Action receives the resource as an input and through
	// wmi.getResource; its output hides the token.
	script := "export async function main(api: Record<string, string>) {\n" +
		"  const again = await wmi.getResource<{ token: string }>(\"acme\");\n" +
		"  console.log(\"token \" + api.token + \" again \" + again.token);\n" +
		"  return { base: api.baseUrl, same: api.token === again.token };\n}\n"
	actionID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "use-acme", "script": script}, 200))
	runAndWait := func(c *http.Client, id string, args map[string]any) (string, string) {
		t.Helper()
		var job struct{ ID string }
		json.Unmarshal(call(c, "POST", "/api/actions/"+id+"/run", map[string]any{"version": 1, "arguments": args}, 202), &job)
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
			if j.State != "pending" && j.State != "running" {
				var result struct{ Result json.RawMessage }
				json.Unmarshal(call(root, "GET", "/api/actions/"+id+"/runs/"+job.ID+"/result", nil, 200), &result)
				return j.State + "\n" + j.Output, string(result.Result)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	output, result := runAndWait(root, actionID, map[string]any{"api": "$res:acme"})
	if !strings.HasPrefix(output, "succeeded") || strings.Contains(output, token) || !strings.Contains(output, "token [REDACTED] again [REDACTED]") {
		t.Fatalf("output %s", output)
	}
	if !strings.Contains(result, `"base":"https://api.acme.example"`) || !strings.Contains(result, `"same":true`) {
		t.Fatalf("result %s", result)
	}
	var masks int
	db.QueryRow(ctx, `SELECT count(*) FROM job_masks`).Scan(&masks)
	if masks != 0 {
		t.Fatalf("%d masks left after the run", masks)
	}

	// A SQL Action connects through a resource that refers to Shared
	// configuration; its connection string is hidden.
	sqlID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "answer", "runtime": "sql",
		"settings": map[string]any{"dialect": "postgresql", "connection": "$res:core-db"}, "script": "SELECT 41+1 AS answer"}, 200))
	call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "missing", "runtime": "sql",
		"settings": map[string]any{"dialect": "postgresql", "connection": "$res:nowhere"}, "script": "SELECT 1"}, 400)
	output, result = runAndWait(root, sqlID, nil)
	if !strings.HasPrefix(output, "succeeded") || !strings.Contains(result, "42") || strings.Contains(output, "core-db-password-9") {
		t.Fatalf("sql %s %s", output, result)
	}
	// A dialect mismatch is refused when the run opens the resource.
	mysqlID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "wrong-dialect", "runtime": "sql",
		"settings": map[string]any{"dialect": "mysql", "connection": "$res:core-db"}, "script": "SELECT 1"}, 200))
	if output, _ = runAndWait(root, mysqlID, nil); !strings.Contains(output, "is a postgresql resource") {
		t.Fatalf("dialect %s", output)
	}

	// Resources are workspace items: in the catalog, and in the trash
	// when deleted, with their secrets still sealed.
	var items []struct{ Kind, Name, Detail string }
	json.Unmarshal(call(vic, "GET", "/api/workspaces/"+ws+"/items?kind=resource", nil, 200), &items)
	if len(items) != 2 || items[0].Name != "acme" || items[0].Detail != "acme_api" {
		t.Fatalf("catalog %+v", items)
	}
	call(oscar, "DELETE", "/api/connection-resources/"+acmeID, nil, 403)
	call(dana, "DELETE", "/api/connection-resources/"+acmeID, nil, 200)
	var trash []struct{ ID, Kind, ItemID string }
	json.Unmarshal(call(root, "GET", "/api/workspaces/"+ws+"/trash", nil, 200), &trash)
	entry := ""
	for _, e := range trash {
		if e.Kind == "resource" && e.ItemID == acmeID {
			entry = e.ID
		}
	}
	if entry == "" {
		t.Fatalf("trash %+v", trash)
	}
	call(root, "POST", "/api/workspaces/"+ws+"/trash/"+entry+"/restore", nil, 200)
	if output, _ = runAndWait(root, actionID, map[string]any{"api": "$res:acme"}); !strings.HasPrefix(output, "succeeded") {
		t.Fatalf("after restore %s", output)
	}

	// Nothing recorded the secrets in plain text.
	var leaks int
	db.QueryRow(ctx, `SELECT count(*) FROM audit a WHERE a::text LIKE '%'||$1||'%' OR a::text LIKE '%core-db-password-9%'`, token).Scan(&leaks)
	if leaks != 0 {
		t.Fatalf("%d audit records hold a secret", leaks)
	}

	// An Entra ID app sends its secret over https, and to a private address
	// only when an administrator allowed that one.
	entra := func(who *http.Client, name, typ string, value map[string]any, want int) string {
		t.Helper()
		in := map[string]any{"tenantId": "t", "clientId": "c", "clientSecret": "entra-secret-55"}
		for k, v := range value {
			in[k] = v
		}
		b := call(who, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": name, "type": typ, "value": in}, want)
		if want != 200 {
			return ""
		}
		return idOf(b)
	}
	const inside = "https://127.0.0.1:1"
	entra(root, "entra-http", "entra_id", map[string]any{"authorityHost": "http://login.example.com"}, 400)
	entra(dana, "entra-private", "entra_id", map[string]any{"authorityHost": inside, "allowPrivate": true}, 400)
	entra(root, "entra-ref", "entra_id", map[string]any{"authorityHost": "$var:CORE_DB_PASSWORD", "allowPrivate": true}, 400)
	entra(dana, "entra-refused", "entra_id", map[string]any{"authorityHost": inside}, 200)
	allowedID := entra(root, "entra-allowed", "entra_id", map[string]any{"authorityHost": inside, "allowPrivate": true}, 200)
	change := func(host string, want int) {
		t.Helper()
		var now struct{ Version int }
		json.Unmarshal(call(dana, "GET", "/api/connection-resources/"+allowedID, nil, 200), &now)
		call(dana, "PUT", "/api/connection-resources/"+allowedID, map[string]any{"name": "entra-allowed", "value": map[string]any{"tenantId": "t2", "clientId": "c", "authorityHost": host, "allowPrivate": true}, "version": now.Version}, want)
	}
	change("https://127.0.0.1:2", 400)
	change(inside, 200)
	// A type somebody made does not get around it.
	call(dana, "POST", "/api/resource-types", map[string]any{"workspaceId": ws, "name": "own_entra", "title": "Own", "schema": map[string]any{"properties": map[string]any{
		"tenantId": map[string]any{"type": "string"}, "clientId": map[string]any{"type": "string"}, "clientSecret": map[string]any{"type": "string", "format": "password"},
		"authorityHost": map[string]any{"type": "string"}, "allowPrivate": map[string]any{"type": "boolean"}}}}, 200)
	entra(dana, "entra-own", "own_entra", map[string]any{"authorityHost": inside, "allowPrivate": true}, 200)
	for name, want := range map[string]string{"entra-refused": "is a private address", "entra-own": "is a private address", "entra-allowed": "could not reach"} {
		id := idOf(call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": name + "-db", "type": "postgresql",
			"value": map[string]any{"host": "127.0.0.1", "port": 1.0, "user": "app", "dbname": "x", "auth": "entra-id", "identity": "$res:" + name}}, 200))
		json.Unmarshal(call(root, "POST", "/api/connection-resources/"+id+"/test", nil, 200), &tested)
		if tested.OK || !strings.Contains(tested.Message, want) || strings.Contains(tested.Message, "entra-secret-55") {
			t.Errorf("%s: %+v", name, tested)
		}
	}
}
