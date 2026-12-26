package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// secretsFixture is a Core with one Docker Server, a second administrator
// and helpers for the Secrets API. planted are the values that must never
// be seen outside a reveal.
type secretsFixture struct {
	*infraFixture
	vault   *platform.Vault
	other   *http.Client
	planted []string
	// plantedMu guards planted where a job adds to it while a test reads.
	plantedMu sync.Mutex
}

func newSecretsFixture(t *testing.T, name string, before ...func(*App)) *secretsFixture {
	f := &secretsFixture{infraFixture: newInfraFixture(t, name, newFakeEngine(), before...)}
	f.vault, _ = platform.NewVault(bytes.Repeat([]byte{9}, 32))
	f.other = f.user("second-admin", "admin")
	return f
}

// secret creates a Shared Configuration secret and returns its entry.
func (f *secretsFixture) secret(name, value string) secrets.Secret {
	f.t.Helper()
	f.planted = append(f.planted, value)
	var x secrets.Secret
	body := f.call(f.admin, "POST", "/api/secrets", map[string]any{"name": name, "value": value, "owner": "Platform Team", "purpose": "For tests"}, 201)
	f.clean("create", body)
	f.decode(body, &x)
	return x
}

func (f *secretsFixture) stack(name string, bindings map[string]string) string {
	f.t.Helper()
	id := platform.ID()
	c, _ := json.Marshal(map[string]any{"bindings": bindings})
	if _, err := f.app.Auth.DB.Exec(f.ctx, `INSERT INTO stacks(id,environment_id,name,definition,configuration) VALUES($1,$2::uuid,$3,$4,$5)`,
		id, f.env, name, f.vault.Seal("services: {}"), f.vault.Seal(string(c))); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// clean fails when a planted value is in b.
func (f *secretsFixture) clean(what string, b []byte) {
	f.t.Helper()
	f.plantedMu.Lock()
	defer f.plantedMu.Unlock()
	for i, v := range f.planted {
		if bytes.Contains(b, []byte(v)) {
			f.t.Errorf("%s contains planted value %d", what, i)
		}
	}
}

// sweep reads every text the database holds about secrets, alerts,
// approvals, executions and the audit trail and fails on a planted value.
func (f *secretsFixture) sweep() {
	f.t.Helper()
	for _, table := range []string{"audit", "secret_inventory", "secret_usages", "secret_fingerprints", "secret_requests", "secret_access_grants", "alerts", "approvals", "jobs", "stack_values", "search_docs", "user_notifications", "service_logs", "secret_admin_requests", "secret_handovers", "secret_runs", "action_results", "flow_runs", "flow_node_runs", "secret_exposures", "secret_commit_scans", "secret_commit_findings", "settings", "config_trees", "config_versions", "config_assignments", "config_deliveries"} {
		rows, err := f.app.Auth.DB.Query(f.ctx, `SELECT to_jsonb(t)::text FROM `+table+` t`)
		if err != nil {
			f.t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				f.t.Fatal(err)
			}
			f.clean("table "+table, []byte(s))
		}
		rows.Close()
	}
}

func (f *secretsFixture) list(c *http.Client) map[string]secrets.Secret {
	f.t.Helper()
	var inv secrets.Inventory
	body := f.call(c, "GET", "/api/secrets", nil, 200)
	f.clean("GET /api/secrets", body)
	f.decode(body, &inv)
	out := map[string]secrets.Secret{}
	for _, x := range inv.Items {
		out[x.Source+"/"+x.Name] = x
	}
	return out
}

func kinds(x secrets.Secret) []string {
	out := []string{}
	for _, f := range x.Findings {
		out = append(out, f.Kind)
	}
	return out
}

func (f *secretsFixture) approve(c *http.Client, decision string, want int) {
	f.t.Helper()
	var id string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text FROM approvals WHERE kind='secret' AND state='waiting' ORDER BY created_at DESC LIMIT 1`).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	f.call(c, "POST", "/api/approvals/"+id+"/"+decision, map[string]any{}, want)
}

// TestSecretsInventory is phase SM1: who may see the inventory, what it
// finds, what uses each secret, and that no value leaves.
func TestSecretsInventory(t *testing.T) {
	f := newSecretsFixture(t, "secretsinventory")
	db := f.app.Auth.DB
	for _, role := range []string{"viewer", "operator"} {
		c := f.user("a-"+role, role)
		for _, r := range []string{"GET /api/secrets", "GET /api/secrets/usages", "GET /api/secrets/settings", "GET /api/secrets/x", "GET /api/secrets/x/impact", "POST /api/secrets", "POST /api/secrets/scan", "POST /api/secrets/x/reveal", "POST /api/secrets/x/reveal/y/open", "POST /api/secrets/x/delete", "PUT /api/secrets/x", "PUT /api/secrets/settings"} {
			method, path, _ := strings.Cut(r, " ")
			f.call(c, method, path, map[string]any{}, 403)
		}
	}
	used := f.secret("APP_DB_PASSWORD", "Vq7dTz4mRk9wXc2pLh6s")
	twin := f.secret("COPY_OF_PASSWORD", "Vq7dTz4mRk9wXc2pLh6s")
	f.secret("OLD_LOGIN", "changeme123")
	f.call(f.admin, "POST", "/api/secrets", map[string]any{"name": "APP_DB_PASSWORD", "value": "another-value-entirely"}, 409)
	f.call(f.admin, "POST", "/api/secrets", map[string]any{"name": "EMPTY"}, 400)
	f.call(f.admin, "PUT", "/api/shared-values/VISIBLE", map[string]any{"value": "plain", "secret": false}, 200)
	generated := f.call(f.admin, "POST", "/api/secrets", map[string]any{"name": "GENERATED", "generate": true, "length": 40}, 201)
	var g secrets.Secret
	f.decode(generated, &g)
	var sealed string
	if err := db.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name='GENERATED'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	plain, err := f.vault.Open(sealed)
	if err != nil || len(plain) != 40 || bytes.Contains(generated, []byte(plain)) {
		t.Fatalf("generated value: %d characters, %v", len(plain), err)
	}
	f.planted = append(f.planted, plain)

	// Every kind of consumer this database can hold.
	f.stack("shop", map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD"})
	f.stack("vaulted", map[string]string{"TOKEN": "bao://secret/apps/shop#token"})
	f.call(f.admin, "PUT", "/api/shared-values/VAULTED", map[string]any{"value": "bao://secret/apps/shop#token", "reference": true, "secret": true}, 200)
	f.call(f.admin, "POST", "/api/environments/"+f.env+"/containers", map[string]any{"name": "worker", "image": "nginx:1.27", "restart": "no", "bindings": map[string]string{"PASS": "APP_DB_PASSWORD"}, "start": true}, 202)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		list, _ := f.app.Secrets.Containers(f.ctx, f.env)
		if len(list) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the container never appeared")
		}
	}
	key := f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "deploy bot", "role": "viewer", "days": 5}, 201)
	var apiKey struct{ Key string }
	f.decode(key, &apiKey)
	f.planted = append(f.planted, apiKey.Key)

	f.clean("scan", f.call(f.admin, "POST", "/api/secrets/scan", nil, 200))
	all := f.list(f.admin)
	if x := all["shared/APP_DB_PASSWORD"]; x.Uses != 2 || x.Servers != 1 || x.Owner != "Platform Team" || !slices.Contains(kinds(x), "reused") {
		t.Fatalf("used secret: %+v", x)
	}
	if x := all["shared/COPY_OF_PASSWORD"]; x.Uses != 0 || !strings.Contains(x.Findings[0].Text, "APP_DB_PASSWORD") {
		t.Fatalf("twin: %+v", x)
	}
	if x := all["shared/OLD_LOGIN"]; !slices.Contains(kinds(x), "weak") {
		t.Fatalf("weak: %+v", x)
	}
	if x := all["api_key/deploy bot"]; !slices.Contains(kinds(x), "expiring") || x.CanReveal || x.CanDelete {
		t.Fatalf("api key: %+v", x)
	}
	if x := all["shared/VAULTED"]; !x.Reference || x.CanReveal || x.Backend != "openbao" {
		t.Fatalf("reference: %+v", x)
	}
	if x := all["reference/secret/apps/shop#token"]; x.Uses != 2 {
		t.Fatalf("backend reference: %+v", x)
	}
	if _, ok := all["shared/VISIBLE"]; ok {
		t.Fatal("a visible variable is listed as a secret")
	}
	var edges []secrets.Edge
	f.decode(f.call(f.admin, "GET", "/api/secrets/usages?server="+f.env, nil, 200), &edges)
	if len(edges) != 3 {
		t.Fatalf("usage map of the Server: %+v", edges)
	}
	var impact secrets.Impact
	f.decode(f.call(f.admin, "GET", "/api/secrets/"+used.ID+"/impact", nil, 200), &impact)
	if impact.Redeploy != 2 || impact.Live != 0 || !impact.Fresh {
		t.Fatalf("impact: %+v", impact)
	}
	if err := f.app.Secrets.CheckAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	open := func(typ string) (n int) {
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE type=$1 AND resolved_at IS NULL`, typ).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := open(alerts.SecretExpiring); n != 1 {
		t.Fatalf("%d expiry alerts, want the API key's", n)
	}

	// People's entries: versioned, audited, and kept by the next scan.
	soon := time.Now().Add(72 * time.Hour)
	edit := map[string]any{"owner": "Ann", "purpose": "Shop database", "sensitivity": "high", "expiresOn": soon, "version": used.Version}
	f.call(f.admin, "PUT", "/api/secrets/"+used.ID, edit, 200)
	f.call(f.admin, "PUT", "/api/secrets/"+used.ID, edit, 409)
	f.call(f.admin, "PUT", "/api/secrets/"+used.ID, map[string]any{"sensitivity": "huge", "version": 2}, 400)
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	if x := f.list(f.admin)["shared/APP_DB_PASSWORD"]; x.Owner != "Ann" || x.Sensitivity != "high" || !slices.Contains(kinds(x), "expiring") || x.ChangedAt != nil {
		t.Fatalf("after editing: %+v", x)
	}

	// A new value is noticed as a change; saving the same one is not.
	var version int
	if err := db.QueryRow(f.ctx, `SELECT version FROM stack_values WHERE name='COPY_OF_PASSWORD'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	f.planted = append(f.planted, "Nw3bGx8yQt5vJm7rKd2z")
	f.call(f.admin, "PUT", "/api/shared-values/COPY_OF_PASSWORD", map[string]any{"value": "Nw3bGx8yQt5vJm7rKd2z", "secret": true, "version": version}, 200)
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	if x := f.list(f.admin)["shared/COPY_OF_PASSWORD"]; x.ChangedAt == nil || slices.Contains(kinds(x), "reused") {
		t.Fatalf("after a change: %+v", x)
	}

	// Time makes secrets stale and unused; the deploy that read one resets
	// its last use.
	f.app.Secrets.Now = func() time.Time { return time.Now().Add(200 * 24 * time.Hour) }
	all = f.list(f.admin)
	if x := all["shared/OLD_LOGIN"]; !slices.Contains(kinds(x), "stale") || !slices.Contains(kinds(x), "unused") {
		t.Fatalf("old secret: %v", kinds(x))
	}
	if x := all["shared/APP_DB_PASSWORD"]; slices.Contains(kinds(x), "unused") {
		t.Fatalf("a used secret is reported unused: %v", kinds(x))
	}
	if err := f.app.Secrets.CheckAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if open(alerts.SecretStale) != 1 || open(alerts.SecretUnused) != 1 {
		t.Fatal("stale and unused secrets raise one alert each")
	}
	f.app.Secrets.Now = nil
	if err := f.app.Secrets.CheckAlerts(f.ctx); err != nil {
		t.Fatal(err)
	}
	if open(alerts.SecretStale) != 0 || open(alerts.SecretUnused) != 0 {
		t.Fatal("the alerts stay open after their cause is gone")
	}

	// Deleting: refused while used, here and on the older route.
	del := func(id, name string, force bool) map[string]any {
		return map[string]any{"confirm": name, "reason": "No longer needed", "force": force}
	}
	f.call(f.admin, "DELETE", "/api/shared-values/APP_DB_PASSWORD", map[string]any{"version": 1}, 409)
	f.call(f.admin, "POST", "/api/secrets/"+used.ID+"/delete", del(used.ID, "APP_DB_PASSWORD", false), 409)
	f.call(f.admin, "POST", "/api/secrets/"+twin.ID+"/delete", del(twin.ID, "wrong", false), 400)
	f.call(f.admin, "POST", "/api/secrets/"+twin.ID+"/delete", del(twin.ID, "COPY_OF_PASSWORD", false), 200)
	if _, ok := f.list(f.admin)["shared/COPY_OF_PASSWORD"]; ok {
		t.Fatal("a deleted secret is still listed")
	}
	f.call(f.admin, "POST", "/api/secrets/"+used.ID+"/delete", del(used.ID, "APP_DB_PASSWORD", true), 202)
	f.approve(f.admin, "approve", 403) // never the person who asked
	exists := func() (ok bool) {
		if err := db.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM stack_values WHERE name='APP_DB_PASSWORD')`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !exists() {
		t.Fatal("a forced delete did not wait for its approval")
	}
	f.approve(f.other, "approve", 200)
	if exists() {
		t.Fatal("an approved forced delete left the value")
	}
	f.sweep()
}

// TestSecretsReveal is who may see a value, and what it takes.
func TestSecretsReveal(t *testing.T) {
	f := newSecretsFixture(t, "secretsreveal")
	db := f.app.Auth.DB
	const value = "Hs8kPw3nZr6tYb9cQf4m"
	x := f.secret("API_TOKEN", value)
	path := "/api/secrets/" + x.ID + "/reveal"
	reason := map[string]string{"reason": "Checking the provider's console"}
	audits := func(action string) (n int) {
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action=$1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	reveal := func(c *http.Client, p string, body any, want int) secrets.Revealed {
		t.Helper()
		var out secrets.Revealed
		f.decode(f.call(c, "POST", p, body, want), &out)
		return out
	}

	// No reason, too short a reason, an unknown secret.
	f.call(f.admin, "POST", path, map[string]string{}, 400)
	f.call(f.admin, "POST", path, map[string]string{"reason": " a "}, 400)
	f.call(f.admin, "POST", "/api/secrets/"+platform.ID()+"/reveal", reason, 404)
	// An old sign-in, and an API key, are refused.
	old := func(who string) {
		if _, err := db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now()-interval '1 hour' WHERE user_id=(SELECT id FROM users WHERE username=$1)`, who); err != nil {
			t.Fatal(err)
		}
	}
	fresh := func(who string) {
		if _, err := db.Exec(f.ctx, `UPDATE sessions SET authenticated_at=now() WHERE user_id=(SELECT id FROM users WHERE username=$1)`, who); err != nil {
			t.Fatal(err)
		}
	}
	old("infra-admin")
	f.clean("refused reveal", f.call(f.admin, "POST", path, reason, 403))
	fresh("infra-admin")
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "admin key", "role": "admin", "days": 1}, 201), &key)
	req, _ := http.NewRequest("POST", f.srv.URL+path, strings.NewReader(`{"reason":"With an API key"}`))
	req.Header.Set("Authorization", "Bearer "+key.Key)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("an API key revealed a secret: %d", res.StatusCode)
	}
	if audits("secret.reveal") != 0 {
		t.Fatal("a refused reveal is recorded as one")
	}

	got := reveal(f.admin, path, reason, 200)
	if got.State != "revealed" || got.Value != value || got.HideSeconds != 30 {
		t.Fatal("the reveal did not answer with the value")
	}
	if audits("secret.reveal") != 1 {
		t.Fatal("the reveal is not audited")
	}

	// The second approver: nothing is shown until another administrator
	// approves, then once, to the person who asked, for a limited time.
	var s secrets.Settings
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.SecondApprover = true
	f.decode(f.call(f.admin, "PUT", "/api/secrets/settings", s, 200), &s)
	ask := func() string {
		t.Helper()
		out := reveal(f.admin, path, reason, 202)
		if out.State != "waiting" || out.Value != "" {
			t.Fatal("a reveal waiting for approval answered with a value")
		}
		return path + "/" + out.RequestID + "/open"
	}
	open := ask()
	f.call(f.admin, "POST", open, nil, 409)
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	f.call(f.other, "POST", open, nil, 409)
	if got = reveal(f.admin, open, nil, 200); got.Value != value {
		t.Fatal("an approved reveal did not answer with the value")
	}
	f.call(f.admin, "POST", open, nil, 409)
	open = ask()
	f.approve(f.other, "reject", 200)
	f.call(f.admin, "POST", open, nil, 409)
	open = ask()
	f.approve(f.other, "approve", 200)
	f.app.Secrets.Now = func() time.Time { return time.Now().Add(time.Hour) }
	f.call(f.admin, "POST", open, nil, 409)
	f.app.Secrets.Now = nil

	// Turning the second approver off needs a reason, a recent sign-in and
	// the other administrator; what else was changed is saved at once.
	const settings = "/api/secrets/settings"
	off := secrets.SettingsInput{Settings: s, Reason: "The team is one person now"}
	off.SecondApprover, off.UnusedDays = false, 45
	f.call(f.admin, "PUT", settings, secrets.SettingsInput{Settings: off.Settings}, 400)
	old("infra-admin")
	f.call(f.admin, "PUT", settings, off, 403)
	fresh("infra-admin")
	view := func(c *http.Client, method string, body any, want int) (out secrets.SettingsView) {
		t.Helper()
		f.decode(f.call(c, method, settings, body, want), &out)
		return out
	}
	got2 := view(f.admin, "PUT", off, 202)
	if !got2.SecondApprover || got2.UnusedDays != 45 || got2.Pending == nil || got2.Pending.Username != "infra-admin" || !got2.Pending.SecondApprover {
		t.Fatalf("turned off alone: %+v", got2)
	}
	ask()
	f.call(f.admin, "PUT", settings, off, 409)
	off.Version = got2.Version
	f.call(f.admin, "PUT", settings, off, 409)
	answer := func(c *http.Client, decision string, want int) {
		t.Helper()
		var id string
		if err := db.QueryRow(f.ctx, `SELECT id::text FROM approvals WHERE kind='secret' AND key='settings' AND state='waiting'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		f.call(c, "POST", "/api/approvals/"+id+"/"+decision, map[string]any{}, want)
	}
	notices := func(user string) (n int) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM user_notifications n JOIN users u ON u.id=n.user_id WHERE n.context='Secrets' AND u.username=$1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	answer(f.admin, "approve", 403)
	answer(f.other, "reject", 200)
	if got2 = view(f.admin, "GET", nil, 200); !got2.SecondApprover || got2.Pending != nil || notices("infra-admin") != 0 {
		t.Fatalf("a rejected request: %+v", got2)
	}
	view(f.admin, "PUT", off, 202)
	answer(f.other, "approve", 200)
	if got2 = view(f.admin, "GET", nil, 200); got2.SecondApprover || got2.Pending != nil || notices("infra-admin") != 1 || notices("second-admin") != 1 {
		t.Fatalf("an approved request: %+v", got2)
	}
	// With no other active administrator it is done at once, with a record
	// and a notice, also for the one who is away.
	on := got2.Settings
	on.SecondApprover, on.ApproveRotations = true, true
	got2 = view(f.admin, "PUT", on, 200)
	if _, err := db.Exec(f.ctx, `UPDATE users SET status='disabled' WHERE username='second-admin'`); err != nil {
		t.Fatal(err)
	}
	off.Settings = got2.Settings
	off.SecondApprover, off.ApproveRotations, off.Reason = false, false, ""
	f.call(f.admin, "PUT", settings, off, 400)
	off.Reason = "Nobody else is left to ask"
	if got2 = view(f.admin, "PUT", off, 200); got2.SecondApprover || got2.ApproveRotations || notices("infra-admin") != 2 || notices("second-admin") != 2 {
		t.Fatalf("the only administrator: %+v", got2)
	}
	if audits("secret.settings.unapproved") != 1 || audits("secret.settings.request") != 2 {
		t.Fatal("turning the second approver off is not audited")
	}
	if _, err := db.Exec(f.ctx, `UPDATE users SET status='active' WHERE username='second-admin'`); err != nil {
		t.Fatal(err)
	}
	s = got2.Settings
	s.HideSeconds = 1
	f.call(f.admin, "PUT", settings, s, 400)
	s.HideSeconds, s.StuckDays = 30, 0
	f.call(f.admin, "PUT", settings, s, 400)

	var detail secrets.Detail
	body := f.call(f.admin, "GET", "/api/secrets/"+x.ID, nil, 200)
	f.clean("detail", body)
	f.decode(body, &detail)
	if len(detail.Requests) != 5 || detail.Requests[4].State != "done" || detail.Requests[2].State != "rejected" {
		t.Fatalf("requests: %+v", detail.Requests)
	}
	limited := false
	for range 12 {
		req, _ := http.NewRequestWithContext(context.Background(), "POST", f.srv.URL+path, strings.NewReader(`{"reason":"Again and again"}`))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := f.admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		limited = limited || res.StatusCode == 429
	}
	if !limited {
		t.Fatal("reveals are not limited")
	}
	f.sweep()
}

// TestSecretsOwnRight: a request whose role was raised, and one of an AI
// client, reads metadata and starts, changes and approves nothing.
func TestSecretsOwnRight(t *testing.T) {
	f := newSecretsFixture(t, "secretsright")
	x := f.secret("API_TOKEN", "Hs8kPw3nZr6tYb9cQf4m")
	mux := http.NewServeMux()
	f.app.Secrets.Register(mux)
	var u platform.User
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='infra-admin'`).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		t.Fatal(err)
	}
	own := platform.WithUser(f.ctx, u)
	others := map[string]context.Context{
		"a raised role": platform.WithDelegation(own, platform.Delegation{Grant: "server:x:execute", Role: "operator"}),
		"no grant":      platform.WithDelegation(own, platform.Delegation{Role: "viewer"}),
		"an AI client":  platform.WithAIPrincipal(own, platform.AIPrincipal{}),
		// An administrator of a tenant is none of the platform.
		"a tenant": tenant.With(own, 2),
	}
	send := func(ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	scanned := func() (at time.Time) {
		t.Helper()
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT seen_at FROM secret_inventory WHERE id::text=$1`, x.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	path := "/api/secrets/" + x.ID
	for name, ctx := range others {
		before := scanned()
		for _, q := range []struct{ method, path, body string }{
			{"PUT", path, `{"owner":"Someone","version":1}`}, {"POST", "/api/secrets/scan", ""}, {"POST", path + "/reveal", `{"reason":"Looking around"}`},
			{"PUT", "/api/secrets/settings", `{"version":0}`}, {"POST", path + "/rotate", `{"reason":"Looking around"}`}, {"POST", path + "/delete", `{}`},
			{"POST", path + "/break-glass", `{"reason":"Looking around"}`}, {"POST", path + "/access", `{}`}, {"DELETE", "/api/secret-access/x", ""}, {"POST", "/api/secret-access/requests", `{}`}, {"GET", "/api/secret-access/mine", ""},
		} {
			if w := send(ctx, q.method, q.path, q.body); w.Code != 403 {
				t.Errorf("%s: %s %s answers %d", name, q.method, q.path, w.Code)
			}
		}
		if name == "a tenant" {
			for _, p := range []string{"/api/secrets", "/api/secrets/settings", "/api/secrets/usages", "/api/secrets/master-key", path, path + "/impact", path + "/access", path + "/rotation", "/api/secret-access", "/api/secret-access/choices?kind=user", "/api/secret-access/mine",
				"/api/secret-exposures", "/api/secret-commits", "/api/config-trees", "/api/config-trees/x", "/api/config-trees/x/compare?from=1&to=2", "/api/config-assignments", "/api/secret-references/API_TOKEN", "/api/secret-reports/reveals", "/api/secret-rotations",
				"/api/secret-rotations/rotators", "/api/secret-rotations/x", "/api/secret-stores"} {
				if w := send(ctx, "GET", p, ""); w.Code != 403 {
					t.Errorf("%s: GET %s answers %d", name, p, w.Code)
				}
			}
			for _, p := range []string{"/api/config-trees", "/api/config-assignments", "/api/config-deliveries/sync", "/api/secret-targets", "/api/secrets", "/api/secrets/export", "/api/secrets/import", "/api/secret-exposures/search", "/api/secret-commits/scan", "/api/secrets/master-key/prepare"} {
				if w := send(ctx, "POST", p, "{}"); w.Code != 403 {
					t.Errorf("%s: POST %s answers %d", name, p, w.Code)
				}
			}
			continue
		}
		var impact secrets.Impact
		if w := send(ctx, "GET", path+"/impact", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &impact) != nil || impact.Fresh {
			t.Errorf("%s: the impact answers %d, fresh %v", name, w.Code, impact.Fresh)
		}
		if !scanned().Equal(before) {
			t.Errorf("%s started a scan", name)
		}
		if ok, _ := f.app.Secrets.ApprovalPermit(ctx, approvals.Approval{Kind: secrets.ApprovalKind}, u); ok {
			t.Errorf("%s may approve", name)
		}
	}
	before := scanned()
	if w := send(own, "GET", path+"/impact", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"fresh":true`) || scanned().Equal(before) {
		t.Errorf("an administrator's own impact: %d", w.Code)
	}
	if ok, why := f.app.Secrets.ApprovalPermit(own, approvals.Approval{Kind: secrets.ApprovalKind}, u); !ok {
		t.Errorf("an administrator may not approve: %s", why)
	}
}
