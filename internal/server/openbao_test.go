package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/secretref/baotest"
)

// TestOpenBao covers the OpenBao add-on and bao:// references against a
// fake OpenBao API: Initialise (recovery kit once, root token revoked,
// managed default backend), status, Core unsealing it on a read and in
// its watcher, a manual share, Shared Values of type Reference, resolve
// tests, browsing, New Secret, workspace path prefixes, a run that reads
// a reference with its value hidden, and failing closed.
func TestOpenBao(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	bao := baotest.New()
	defer bao.Close()
	secretref.HTTPClient = bao.Client()
	backoff := secretref.Backoff
	secretref.Backoff = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond}
	defer func() { secretref.HTTPClient, secretref.Backoff = nil, backoff }()

	core := newInstance(t, ctx, raw, deno, "openbao", 46)
	call, db := core.call, core.db
	core.app.Addons.BaoClient = bao.Client()
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(root, "POST", "/api/users", map[string]string{"username": "dana", "password": "dana-password", "role": "viewer"}, 201)
	dana := core.login(t, "dana")
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Baoed"}, 200))
	call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": "dana", "role": "developer"}, 200)
	var invites []struct{ ID string }
	json.Unmarshal(call(dana, "GET", "/api/invitations", nil, 200), &invites)
	call(dana, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)

	// Without a backend, references fail with a clear message.
	var tested secretref.TestResult
	json.Unmarshal(call(root, "POST", "/api/secret-references/test", map[string]string{"reference": "bao://secret/web/db#password"}, 200), &tested)
	if tested.OK || !strings.Contains(tested.Message, "no default OpenBao backend") {
		t.Fatalf("no backend: %+v", tested)
	}

	// An installation as the install leaves it (the deploy itself is the
	// templates path, covered by TestAddons).
	vault, _ := platform.NewVault(bytes.Repeat([]byte{46}, 32))
	const token = "snapshot-token-0123456789abcdef"
	deployment := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO openbao_installations(environment_id,project,deployment,address,cert,tls_key,snapshot_token) VALUES(gen_random_uuid(),'wmi-openbao',$1,'https://10.0.0.5:8200','',$2,$3)`,
		deployment, vault.Seal("key"), vault.Seal(token)); err != nil {
		t.Fatal(err)
	}
	base := "/api/addons/openbao/installations/" + deployment
	call(dana, "GET", base+"/status", nil, 403)
	var status struct {
		State         string
		CoreHoldsKeys bool
		Backend       *struct {
			ID, Name string
			Default  bool
		}
		Snapshot struct{ Container string }
	}
	json.Unmarshal(call(root, "GET", base+"/status", nil, 200), &status)
	if status.State != "uninitialized" || status.CoreHoldsKeys || status.Snapshot.Container != "wmi-openbao-openbao-1" {
		t.Fatalf("before init %+v", status)
	}

	var init struct {
		RecoveryKit []string
		Threshold   int
		Warning     string
		Status      json.RawMessage
	}
	json.Unmarshal(call(root, "POST", base+"/init", nil, 200), &init)
	if len(init.RecoveryKit) != 5 || init.Threshold != 3 || init.Warning != "" {
		t.Fatalf("init %+v", init)
	}
	json.Unmarshal(init.Status, &status)
	if status.State != "unsealed" || !status.CoreHoldsKeys || status.Backend == nil || status.Backend.Name != "openbao" || !status.Backend.Default {
		t.Fatalf("after init %s", init.Status)
	}
	if !bao.RootRevoked() || bao.Policies["wmi-core"] == "" || len(bao.Tokens[token]) != 1 || bao.Tokens[token][0] != "wmi-snapshot" {
		t.Fatalf("setup: revoked %v, policies %v, snapshot token %v", bao.RootRevoked(), bao.Policies, bao.Tokens[token])
	}
	call(root, "POST", base+"/init", nil, 400)
	// The recovery kit never reaches the audit trail or the database.
	var trail string
	db.QueryRow(ctx, `SELECT coalesce(string_agg(coalesce(details::text,'')||resource,' '),'') FROM audit`).Scan(&trail)
	var stored string
	db.QueryRow(ctx, `SELECT unseal FROM openbao_installations`).Scan(&stored)
	for _, k := range init.RecoveryKit {
		if strings.Contains(trail, k) || strings.Contains(stored, k) {
			t.Fatal("an unseal key was stored or audited in clear")
		}
	}
	// The managed backend keeps what Core set up and cannot be deleted.
	call(root, "DELETE", "/api/secret-backends/"+status.Backend.ID, nil, 409)
	listed := call(root, "GET", "/api/secret-backends", nil, 200)
	if !strings.Contains(string(listed), `"managed":true`) || !strings.Contains(string(listed), `"kind":"openbao"`) {
		t.Fatalf("backends %s", listed)
	}

	// References: a Shared Value of type Reference, a resolve test,
	// browsing, key names and New Secret, none of them showing a value.
	const value = "bao-pw-1234567"
	bao.Put("secret/web/db", map[string]any{"password": value, "user": "app"})
	call(root, "PUT", "/api/stack-values/DB_PASSWORD", map[string]any{"value": "bao://secret/nope", "reference": true, "version": 0}, 200)
	call(root, "PUT", "/api/stack-values/BAD_REF", map[string]any{"value": "secret/web/db", "reference": true, "version": 0}, 400)
	call(root, "PUT", "/api/stack-values/DB_PASSWORD", map[string]any{"value": "bao://secret/web/db#password", "reference": true, "version": 1}, 200)
	values := string(call(root, "GET", "/api/stack-values", nil, 200))
	if !strings.Contains(values, `"value":"bao://secret/web/db#password"`) || !strings.Contains(values, `"reference":true`) || strings.Contains(values, value) {
		t.Fatalf("shared values %s", values)
	}
	body := call(root, "POST", "/api/secret-references/test", map[string]string{"reference": "bao://secret/web/db#password"}, 200)
	json.Unmarshal(body, &tested)
	if !tested.OK || tested.Version != 1 || strings.Contains(string(body), value) {
		t.Fatalf("test %s", body)
	}
	json.Unmarshal(call(root, "POST", "/api/secret-references/test", map[string]string{"reference": "bao://secret/web/db#nokey"}, 200), &tested)
	if tested.OK || !strings.Contains(tested.Message, "has no key nokey") {
		t.Fatalf("missing key %+v", tested)
	}
	if b := string(call(root, "GET", "/api/secret-references/browse?path=secret", nil, 200)); !strings.Contains(b, `"folders":["web"]`) {
		t.Fatalf("browse %s", b)
	}
	if b := string(call(root, "GET", "/api/secret-references/keys?path=secret/web/db", nil, 200)); !strings.Contains(b, `"keys":["password","user"]`) || strings.Contains(b, value) {
		t.Fatalf("keys %s", b)
	}
	created := call(root, "POST", "/api/secret-references", map[string]any{"path": "secret/web/api", "data": map[string]string{"token": "tok-987654321"}}, 201)
	if !strings.Contains(string(created), `"reference":"bao://secret/web/api#token"`) {
		t.Fatalf("created %s", created)
	}
	call(root, "POST", "/api/secret-references", map[string]any{"path": "secret/web/api", "data": map[string]string{"token": "x"}}, 409)
	db.QueryRow(ctx, `SELECT coalesce(string_agg(coalesce(details::text,'')||resource,' '),'') FROM audit`).Scan(&trail)
	if strings.Contains(trail, "tok-987654321") {
		t.Fatal("a new secret's value was audited")
	}

	// Workspaces: only once the backend serves them, and within their
	// path prefix.
	call(dana, "GET", "/api/secret-references/browse?workspaceId="+ws, nil, 403)
	resource := func(auth string, want int) {
		call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "db-api", "type": "http",
			"value": map[string]any{"baseUrl": "https://db.example", "authorization": auth}}, want)
	}
	resource("bao://secret/web/db#password", 400)
	call(root, "PUT", "/api/secret-backends/"+status.Backend.ID, map[string]any{"name": "ignored", "kind": "vault", "workspaces": []string{ws},
		"prefixes": map[string]string{ws: "secret/web/"}, "default": true, "version": 1}, 200)
	listed = call(root, "GET", "/api/secret-backends", nil, 200)
	if !strings.Contains(string(listed), `"name":"openbao"`) || !strings.Contains(string(listed), `"kind":"openbao"`) {
		t.Fatalf("managed backend changed: %s", listed)
	}
	resource("bao://secret/other/x", 400)
	if b := string(call(dana, "GET", "/api/secret-references/browse?workspaceId="+ws+"&path=secret", nil, 200)); !strings.Contains(b, `"folders":["web"]`) {
		t.Fatalf("dana browse %s", b)
	}
	call(dana, "GET", "/api/secret-references/keys?workspaceId="+ws+"&path=secret/other/x", nil, 403)
	resource("bao://secret/web/db#password", 200)
	// A second resource reads the Shared Value of type Reference.
	call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "via-var", "type": "http",
		"value": map[string]any{"baseUrl": "https://db.example", "authorization": "$var:DB_PASSWORD"}}, 200)

	script := "export async function main(api: Record<string, string>) {\n  console.log(\"got \" + api.authorization);\n  return api.authorization === " + strconv.Quote(value) + ";\n}\n"
	actionID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "read", "script": script}, 200))
	run := func(resource string) (string, string) {
		var job struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+actionID+"/run", map[string]any{"version": 1, "arguments": map[string]any{"api": "$res:" + resource}}, 202), &job)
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
	for _, r := range []string{"db-api", "via-var"} {
		output, result := run(r)
		if !strings.HasPrefix(output, "succeeded") || result != "true" || strings.Contains(output, value) || !strings.Contains(output, "got [REDACTED]") {
			t.Fatalf("run %s: %s %s", r, output, result)
		}
	}

	// Sealed: a read unseals it with Core's keys and goes on; so does
	// the watcher.
	bao.Seal()
	if output, _ := run("db-api"); !strings.HasPrefix(output, "succeeded") || bao.Sealed() {
		t.Fatalf("not unsealed on read: %s", output)
	}
	bao.Seal()
	core.app.Addons.CheckOpenBao(ctx)
	if bao.Sealed() {
		t.Fatal("the watcher did not unseal")
	}
	var unseals int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='addon.openbao.unseal' AND actor='WeManageIt'`).Scan(&unseals)
	if unseals < 2 {
		t.Fatalf("%d unseals audited", unseals)
	}
	// Unseal Now: no share, Core's keys.
	bao.Seal()
	json.Unmarshal(call(root, "POST", base+"/unseal", map[string]string{}, 200), &status)
	if bao.Sealed() || status.State != "unsealed" {
		t.Fatalf("unseal now %+v", status)
	}
	// A manual share, for when Core's keys cannot unseal it.
	bao.Seal()
	var progress struct {
		State    string
		Progress int
	}
	json.Unmarshal(call(root, "POST", base+"/unseal", map[string]string{"share": init.RecoveryKit[4]}, 200), &progress)
	if progress.State != "sealed" || progress.Progress != 1 {
		t.Fatalf("share %+v", progress)
	}
	call(root, "POST", base+"/unseal", map[string]string{"share": "not-a-share"}, 400)
	call(root, "POST", base+"/unseal", map[string]string{"share": init.RecoveryKit[3]}, 200)
	json.Unmarshal(call(root, "POST", base+"/unseal", map[string]string{"share": init.RecoveryKit[2]}, 200), &progress)
	if progress.State != "unsealed" {
		t.Fatalf("manual unseal %+v", progress)
	}

	// Fails closed, naming OpenBao, when it is broken.
	bao.Down = true
	if output, _ := run("db-api"); !strings.HasPrefix(output, "failed") || !strings.Contains(output, "OpenBao (openbao)") || strings.Contains(output, value) {
		t.Fatalf("not failed closed: %s", output)
	}
	bao.Down = false
}
