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
	"regexp"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/addons"
	"wemanageit/internal/platform"
)

// TestAddons covers the Core add-on catalog: administrators only, install
// through the template deployment path with generated sealed secrets,
// status from the execution, refusal through the template routes, and
// uninstall.
func TestAddons(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	t.Setenv("PATH", t.TempDir())
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "addons_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{9}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator := client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "addon-admin", "password": "addon-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "addon-operator", "password": "addon-operator-password", "role": "operator"}, 201)
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "addon-operator", "password": "addon-operator-password"}, 200)
	env := idOf(call(admin, "POST", "/api/environments", map[string]any{"name": "storage", "endpoint": "unix:///var/run/docker.sock"}, 200))

	// The catalog: administrators only, every entry not installed.
	call(operator, "GET", "/api/addons", nil, 403)
	var list addons.List
	json.Unmarshal(call(admin, "GET", "/api/addons", nil, 200), &list)
	catalog, _ := addons.Load()
	offered := 0
	for _, a := range catalog.Addons {
		if a.Retired == "" {
			offered++
		}
	}
	// A retired add-on with nothing installed is not listed.
	if list.Version < 1 || len(list.Addons) != offered || offered == len(catalog.Addons) || len(list.Addons) < 16 {
		t.Fatalf("catalog %d %d of %d", list.Version, len(list.Addons), len(catalog.Addons))
	}
	// The retired Valkey add-on still opens by its address, says why, and
	// cannot be installed.
	var retired addons.View
	json.Unmarshal(call(admin, "GET", "/api/addons/valkey", nil, 200), &retired)
	if retired.Retired != "Built into Core" || retired.Status != "not-installed" {
		t.Fatalf("retired valkey %q %s", retired.Retired, retired.Status)
	}
	call(admin, "POST", "/api/addons/valkey/install", map[string]any{"environmentId": env}, 410)
	// Core's use of Valkey: off until an administrator turns it on, and
	// then not installed until there is an installation.
	call(operator, "GET", "/api/addons/valkey/core", nil, 403)
	var vk addons.ValkeyStatus
	json.Unmarshal(call(admin, "GET", "/api/addons/valkey/core", nil, 200), &vk)
	if vk.State != "off" || vk.Settings.Enabled || vk.Current != app.Replicas.ID {
		t.Fatalf("valkey %+v", vk)
	}
	call(admin, "PUT", "/api/addons/valkey/core", map[string]any{"enabled": true, "address": "no-port"}, 400)
	call(admin, "PUT", "/api/addons/valkey/core", map[string]any{"enabled": true, "installation": platform.ID()}, 400)
	json.Unmarshal(call(admin, "PUT", "/api/addons/valkey/core", map[string]any{"enabled": true, "address": "10.0.0.5:6379"}, 200), &vk)
	if !vk.Settings.Enabled || vk.Settings.Address != "10.0.0.5:6379" || vk.Settings.UpdatedBy != "addon-admin" {
		t.Fatalf("valkey %+v", vk)
	}
	app.Addons.CheckValkey(ctx)
	json.Unmarshal(call(admin, "GET", "/api/addons/valkey/core", nil, 200), &vk)
	if vk.State != "not-installed" {
		t.Fatalf("valkey without an installation: %+v", vk)
	}
	call(admin, "PUT", "/api/addons/valkey/core", map[string]any{"enabled": false}, 200)
	var configured int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='addon.valkey.configure'`).Scan(&configured)
	if configured != 2 {
		t.Fatalf("valkey audit entries %d", configured)
	}
	for _, a := range list.Addons {
		if a.Status != "not-installed" || len(a.Installations) != 0 || len(a.Images) == 0 {
			t.Fatalf("%s %s %d", a.ID, a.Status, len(a.Installations))
		}
	}
	call(admin, "GET", "/api/addons/redis", nil, 404)

	// Install: validation, roles, then Garage with generated secrets.
	call(admin, "POST", "/api/addons/ntfy/install", map[string]any{"environmentId": env}, 400)
	call(admin, "POST", "/api/addons/garage/install", map[string]any{"environmentId": env, "values": map[string]string{"RPC_SECRET": "short"}}, 400)
	call(admin, "POST", "/api/addons/garage/install", map[string]any{"environmentId": env, "values": map[string]string{"NOPE": "1"}}, 400)
	call(operator, "POST", "/api/addons/garage/install", map[string]any{"environmentId": env}, 403)
	var inst addons.Installation
	body := call(admin, "POST", "/api/addons/garage/install", map[string]any{"environmentId": env, "values": map[string]string{"S3_PORT": "3910"}}, 202)
	json.Unmarshal(body, &inst)
	if inst.ID == "" || inst.Name != "wmi-garage" || inst.Environment != "storage" || inst.JobID == "" {
		t.Fatalf("installation %s", body)
	}
	call(admin, "POST", "/api/addons/garage/install", map[string]any{"environmentId": env}, 409)
	var sealed string
	db.QueryRow(ctx, `SELECT definition FROM stacks WHERE environment_id::text=$1 AND name='wmi-garage'`, env).Scan(&sealed)
	def, err := vault.Open(sealed)
	if err != nil || !strings.Contains(def, `"3910:3900"`) && !strings.Contains(def, ":3910:3900") || !strings.Contains(def, "dxflrs/garage:v2.4.1@sha256:") {
		t.Fatalf("definition %v %s", err, def)
	}
	secret := regexp.MustCompile(`rpc_secret = "([a-f0-9]{64})"`).FindStringSubmatch(def)
	if secret == nil || strings.Contains(sealed, secret[1]) || bytes.Contains(body, []byte(secret[1])) {
		t.Fatalf("rpc secret not generated or not sealed: %s", def)
	}
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='addon.install' AND resource LIKE 'garage/%'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audit entries %d", audited)
	}

	// An installation of the retired Valkey add-on made before it was
	// retired (a copy of Garage's deployment row here) keeps it listed, with
	// its installation, so it can still be removed.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE old_valkey ON COMMIT DROP AS SELECT * FROM app_deployments WHERE id::text=$1`, inst.ID); err == nil {
		_, err = tx.Exec(ctx, `UPDATE old_valkey SET id=gen_random_uuid(),template_id='addon:valkey',name='wmi-valkey'`)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO app_deployments SELECT * FROM old_valkey`)
	}
	if err != nil || tx.Commit(ctx) != nil {
		t.Fatalf("old valkey installation: %v", err)
	}
	json.Unmarshal(call(admin, "GET", "/api/addons", nil, 200), &list)
	found := false
	for _, a := range list.Addons {
		if a.ID == "valkey" {
			found = a.Retired != "" && len(a.Installations) == 1 && a.Installations[0].Name == "wmi-valkey"
		}
	}
	if !found {
		t.Fatal("an installed retired add-on is not listed with its installation")
	}
	if _, err = db.Exec(ctx, `UPDATE app_deployments SET state='removed' WHERE template_id='addon:valkey'`); err != nil {
		t.Fatal(err)
	}

	// Add-ons are not templates: the template routes cannot reach them.
	call(admin, "POST", "/api/templates/deploy", map[string]any{"templateId": "addon:ntfy", "environmentId": env, "name": "sneaky"}, 404)
	call(admin, "POST", "/api/templates/catalogs", map[string]any{"name": "Add-ons", "entries": []map[string]any{{"templateId": "addon:ntfy"}}}, 400)

	// Status follows the execution: without Docker it fails, so the
	// installation is unhealthy.
	waitJob(t, call, admin, inst.JobID)
	var view addons.View
	json.Unmarshal(call(admin, "GET", "/api/addons/garage", nil, 200), &view)
	if view.Status != "unhealthy" || len(view.Installations) != 1 || view.Installations[0].Detail == "" {
		t.Fatalf("status %s %+v", view.Status, view.Installations)
	}

	// Update in place: same Stack and generated secret, new setting.
	call(operator, "PUT", "/api/addons/garage/installations/"+inst.ID, map[string]any{"values": map[string]string{"S3_PORT": "3911"}}, 403)
	call(admin, "PUT", "/api/addons/ntfy/installations/"+inst.ID, map[string]any{"values": map[string]string{}}, 404)
	call(admin, "PUT", "/api/addons/garage/installations/"+inst.ID, map[string]any{"values": map[string]string{"NOPE": "1"}}, 400)
	call(admin, "PUT", "/api/addons/garage/installations/"+inst.ID, map[string]any{"values": map[string]string{"RPC_SECRET": strings.Repeat("a", 64)}}, 400)
	var upd struct{ JobID string }
	json.Unmarshal(call(admin, "PUT", "/api/addons/garage/installations/"+inst.ID, map[string]any{"values": map[string]string{"S3_PORT": "3911"}}, 202), &upd)
	if upd.JobID == "" || upd.JobID == inst.JobID {
		t.Fatalf("update job %q", upd.JobID)
	}
	waitJob(t, call, admin, upd.JobID)
	db.QueryRow(ctx, `SELECT definition FROM stacks WHERE environment_id::text=$1 AND name='wmi-garage'`, env).Scan(&sealed)
	if def, err = vault.Open(sealed); err != nil || !strings.Contains(def, "3911:3900") || !strings.Contains(def, secret[1]) {
		t.Fatalf("updated definition %v %s", err, def)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='addon.update' AND resource LIKE 'garage/%'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("update audit entries %d", audited)
	}
	var stacksNamed int
	db.QueryRow(ctx, `SELECT count(*) FROM stacks WHERE environment_id::text=$1 AND name='wmi-garage'`, env).Scan(&stacksNamed)
	if stacksNamed != 1 {
		t.Fatalf("stacks %d", stacksNamed)
	}

	// Uninstall: only through its own add-on.
	call(admin, "DELETE", "/api/addons/ntfy/installations/"+inst.ID, nil, 404)
	call(operator, "DELETE", "/api/addons/garage/installations/"+inst.ID, nil, 403)
	call(admin, "DELETE", "/api/addons/garage/installations/"+inst.ID, nil, 200)
	call(admin, "DELETE", "/api/addons/garage/installations/"+inst.ID, nil, 409)
	json.Unmarshal(call(admin, "GET", "/api/addons/garage", nil, 200), &view)
	if view.Status != "not-installed" {
		t.Fatalf("after uninstall %s", view.Status)
	}
	if _, found, _ := app.Templates.Stacks.Saved(ctx, env, "wmi-garage"); found {
		t.Fatal("stack kept after uninstall")
	}
}
