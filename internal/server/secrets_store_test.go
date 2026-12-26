package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
	"wemanageit/internal/secretref/baotest"
)

// storeFixture is a secretsFixture with a fake OpenBao as the default
// backend, reached over https.
type storeFixture struct {
	*secretsFixture
	bao     *baotest.Bao
	backend connresources.Backend
}

const baoToken = "s.planted-token-4Kd8fQ"

func newStoreFixture(t *testing.T, name string) *storeFixture {
	bao := baotest.NewReady(baoToken)
	t.Cleanup(bao.Close)
	backoff := secretref.Backoff
	secretref.HTTPClient, secretref.Backoff = bao.Client(), []time.Duration{time.Millisecond}
	t.Cleanup(func() { secretref.HTTPClient, secretref.Backoff = nil, backoff })
	f := &storeFixture{secretsFixture: newSecretsFixture(t, name), bao: bao}
	f.planted = append(f.planted, baoToken)
	f.saveBackend(map[string]any{"address": "https://bao.example.com:8200"}, baoToken, 200)
	return f
}

func (f *storeFixture) saveBackend(config map[string]any, credential string, want int) {
	f.t.Helper()
	method, path := "POST", "/api/secret-backends"
	if f.backend.ID != "" {
		method, path = "PUT", path+"/"+f.backend.ID
	}
	body := f.call(f.admin, method, path, map[string]any{"name": "bao", "kind": "openbao", "config": config, "secret": credential, "workspaces": []string{workspaces.DefaultID}, "default": true, "version": f.backend.Version}, want)
	f.clean("save backend", body)
	if want == 200 {
		f.decode(body, &f.backend)
	}
}

// kept is one key of a secret in the fake, or "".
func (f *storeFixture) kept(location, key string) (value string) {
	f.bao.Set(func(b *baotest.Bao) { value, _ = b.Secrets[location][key].(string) })
	return value
}

// TestSecretsStore is where a secret is kept: created, given a new value,
// moved and deleted in OpenBao, with moving one out held to the rules of a
// reveal.
func TestSecretsStore(t *testing.T) {
	f := newStoreFixture(t, "secretsstore")
	db := f.app.Auth.DB
	const kept, second = "Lw4nBq9sXv2kTz7mRd5h", "Gt6yHc3pNf8wJb1eKs9a"
	f.planted = append(f.planted, kept, second)
	var store secrets.Store
	f.decode(f.call(f.admin, "GET", "/api/secret-stores", nil, 200), &store)
	if !store.Available || store.Name != "bao" {
		t.Fatalf("store: %+v", store)
	}

	// Creating: the value is only in the backend, next to what is there.
	f.bao.Put("secret/shop/api", map[string]any{"other": "stays"})
	create := func(name, path, value string, want int) (x secrets.Secret) {
		t.Helper()
		body := f.call(f.admin, "POST", "/api/secrets", map[string]any{"name": name, "value": value, "store": "backend", "path": path}, want)
		f.clean("create in the backend", body)
		f.decode(body, &x)
		return x
	}
	x := create("SHOP_API", "secret/shop/api#token", kept, 201)
	if !x.Reference || x.CanReveal || x.Detail != "bao://secret/shop/api#token" {
		t.Fatalf("created: %+v", x)
	}
	if f.kept("secret/shop/api", "token") != kept || f.kept("secret/shop/api", "other") != "stays" {
		t.Fatal("the backend does not hold the value next to the others")
	}
	create("SHOP_AGAIN", "secret/shop/api#token", second, 400)
	create("SHOP_API", "secret/shop/new#token", second, 409)
	create("BAD_PATH", "secret", second, 400)
	if f.kept("secret/shop/api", "token") != kept || f.kept("secret/shop/new", "token") != "" {
		t.Fatal("a refused create wrote to the backend")
	}

	// A new value keeps the name and the other keys.
	path := "/api/secrets/" + x.ID
	f.call(f.admin, "POST", path+"/value", map[string]any{"value": second}, 400)
	f.clean("new value", f.call(f.admin, "POST", path+"/value", map[string]any{"value": second, "reason": "The provider changed it"}, 200))
	if f.kept("secret/shop/api", "token") != second || f.kept("secret/shop/api", "other") != "stays" {
		t.Fatal("the new value is not in the backend")
	}
	f.call(f.admin, "POST", path+"/value", map[string]any{"generate": true, "length": 40, "reason": "Rotating it by hand"}, 200)
	generated := f.kept("secret/shop/api", "token")
	if len(generated) != 40 {
		t.Fatalf("generated %d characters", len(generated))
	}
	f.planted = append(f.planted, generated)

	// Moving out of Core is a reveal to whoever reads that path.
	const moved = "Zc7vRx2mWq5nPk8tYh3d"
	y := f.secret("MOVE_ME", moved)
	move := "/api/secrets/" + y.ID + "/store"
	in := map[string]any{"store": "backend", "path": "secret/shop/moved#value", "reason": "OpenBao is the store of record"}
	f.call(f.admin, "POST", move, map[string]any{"store": "backend", "path": "secret/shop/moved#value"}, 400)
	f.call(f.admin, "POST", "/api/secrets/"+y.ID+"/value", map[string]any{"value": second, "reason": "It is kept in Core"}, 409)
	f.exec(`UPDATE sessions SET authenticated_at=now()-interval '1 hour'`)
	f.call(f.admin, "POST", move, in, 403)
	f.exec(`UPDATE sessions SET authenticated_at=now()`)
	var s secrets.SettingsView
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.SecondApprover = true
	f.call(f.admin, "PUT", "/api/secrets/settings", s.Settings, 200)
	ask := func() {
		t.Helper()
		var out secrets.StoreResult
		f.decode(f.call(f.admin, "POST", move, in, 202), &out)
		if out.State != "waiting" || f.kept("secret/shop/moved", "value") != "" {
			t.Fatalf("moving did not wait: %+v", out)
		}
	}
	ask()
	f.approve(f.admin, "approve", 403)
	// The approver agreed to one server. Another one gets nothing.
	f.saveBackend(map[string]any{"address": "https://elsewhere.example.com:8200"}, "", 400)
	f.saveBackend(map[string]any{"address": "https://elsewhere.example.com:8200"}, baoToken, 200)
	f.approve(f.other, "approve", 200)
	if f.kept("secret/shop/moved", "value") != "" {
		t.Fatal("the value went to a server nobody approved")
	}
	ask()
	f.approve(f.other, "approve", 200)
	if f.kept("secret/shop/moved", "value") != moved {
		t.Fatal("an approved move did not write the value")
	}
	if x := f.list(f.admin)["shared/MOVE_ME"]; !x.Reference || x.ID != y.ID || x.Owner != "Platform Team" {
		t.Fatalf("after moving: %+v", x)
	}
	var plain string
	if err := db.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name='MOVE_ME'`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain, _ = f.vault.Open(plain); plain != "bao://secret/shop/moved#value" {
		t.Fatal("Core still holds something other than the reference")
	}

	// Back into Core; the copy in the backend stays.
	f.clean("moving back", f.call(f.admin, "POST", move, map[string]any{"store": "core", "reason": "The backend is going away"}, 200))
	if err := db.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name='MOVE_ME' AND NOT reference`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain, _ = f.vault.Open(plain); plain != moved || f.kept("secret/shop/moved", "value") != moved {
		t.Fatal("moving back lost the value")
	}

	// A reference somebody typed may name anything the backend's token can
	// reach. Core does not write there before another administrator agreed.
	f.bao.Put("secret/theirs", map[string]any{"token": "Kd2mXv8qTn5wRb7zLs4h"})
	f.planted = append(f.planted, "Kd2mXv8qTn5wRb7zLs4h")
	typed := func(ref string, version int) secrets.Secret {
		t.Helper()
		f.call(f.admin, "PUT", "/api/shared-values/TYPED", map[string]any{"value": ref, "reference": true, "secret": true, "version": version}, 200)
		f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
		return f.list(f.admin)["shared/TYPED"]
	}
	z := typed("bao://secret/theirs#token", 0)
	if z.Managed || !f.list(f.admin)["shared/SHOP_API"].Managed {
		t.Fatal("which values Core created is not known")
	}
	value := map[string]any{"value": second, "reason": "The provider changed it"}
	away := map[string]any{"confirm": "TYPED", "reason": "No longer needed", "backend": true}
	refused := func(when string) {
		t.Helper()
		f.call(f.admin, "POST", "/api/secrets/"+z.ID+"/value", value, 409)
		f.call(f.admin, "POST", "/api/secrets/"+z.ID+"/delete", away, 409)
		if f.kept("secret/theirs", "token") != "Kd2mXv8qTn5wRb7zLs4h" {
			t.Fatal(when + ": a value Core did not create was changed")
		}
	}
	refused("typed")
	adopt := func(want int) {
		t.Helper()
		f.clean("adopt", f.call(f.admin, "POST", "/api/secrets/"+z.ID+"/adopt", map[string]any{"reason": "It was made by hand"}, want))
	}
	f.call(f.admin, "POST", "/api/secrets/"+z.ID+"/adopt", map[string]any{}, 400)
	adopt(202)
	adopt(409)
	if n := f.count(`SELECT count(*) FROM secret_admin_requests WHERE kind='adopt'`); n != 1 {
		t.Fatalf("%d requests for one approval", n)
	}
	refused("while it waits")
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	refused("approved, but not done")
	adopt(200)
	adopt(409)
	if !f.list(f.admin)["shared/TYPED"].Managed {
		t.Fatal("not adopted")
	}
	f.call(f.admin, "POST", "/api/secrets/"+z.ID+"/value", value, 200)
	if f.kept("secret/theirs", "token") != second {
		t.Fatal("an adopted value was not changed")
	}
	// It was agreed to for that place only: not for another path, and not
	// for the same path on another server.
	f.bao.Put("secret/theirs", map[string]any{"token": "Kd2mXv8qTn5wRb7zLs4h"})
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{address}','"https://third.example.com:8200"')`)
	refused("on another server")
	if f.list(f.admin)["shared/TYPED"].Managed {
		t.Error("still shown as one Core may change")
	}
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{address}','"https://elsewhere.example.com:8200"')`)
	f.bao.Put("secret/more", map[string]any{"token": "x"})
	z = typed("bao://secret/more#token", 1)
	refused("at another path")
	z = typed("bao://secret/theirs#token", 2)
	refused("back again")
	f.call(f.admin, "DELETE", "/api/shared-values/TYPED", map[string]any{"version": 3}, 200)

	// The backend has moved since Core created this one, so it asks again.
	z = f.list(f.admin)["shared/SHOP_API"]
	adopt(202)
	f.approve(f.other, "approve", 200)
	adopt(200)

	// Deleting in the backend: never what another secret still reads.
	f.call(f.admin, "PUT", "/api/shared-values/SAME_KEY", map[string]any{"value": "bao://secret/shop/api#token", "reference": true, "secret": true}, 200)
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	del := map[string]any{"confirm": "SHOP_API", "reason": "No longer needed", "backend": true}
	f.refused(f.admin, "POST", path+"/delete", del, 409, "SAME_KEY")
	f.call(f.admin, "DELETE", "/api/shared-values/SAME_KEY", map[string]any{"version": 1}, 200)
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	f.call(f.admin, "POST", path+"/delete", del, 200)
	if f.kept("secret/shop/api", "token") != "" || f.kept("secret/shop/api", "other") != "stays" {
		t.Fatal("deleting took the wrong keys")
	}

	// Nothing is sent to a backend without TLS.
	f.saveBackend(map[string]any{"address": "http://bao.example.com:8200"}, baoToken, 200)
	f.decode(f.call(f.admin, "GET", "/api/secret-stores", nil, 200), &store)
	if store.Available {
		t.Fatal("a backend without TLS takes secrets")
	}
	create("PLAIN_HTTP", "secret/shop/http#token", second, 400)
	f.call(f.admin, "POST", move, in, 409)
	f.sweep()
}

// TestSecretsStoreOwnRight: writing to a store and managing backends needs
// an administrator in their own right.
func TestSecretsStoreOwnRight(t *testing.T) {
	f := newStoreFixture(t, "secretsstoown")
	x := f.secret("API_TOKEN", "Hs8kPw3nZr6tYb9cQf4m")
	mux := http.NewServeMux()
	f.app.Secrets.Register(mux)
	f.app.Credentials.(*connresources.Module).Register(mux)
	var u platform.User
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='infra-admin'`).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		t.Fatal(err)
	}
	own := platform.WithUser(f.ctx, u)
	viewer := u
	viewer.Role = "viewer"
	for name, ctx := range map[string]context.Context{
		"a raised role": platform.WithDelegation(own, platform.Delegation{Grant: "server:x:execute", Role: "operator"}),
		"an AI client":  platform.WithAIPrincipal(own, platform.AIPrincipal{}),
		"a viewer":      platform.WithUser(f.ctx, viewer),
		"a tenant":      tenant.With(own, 2),
	} {
		for _, q := range []string{"POST /api/secrets", "POST /api/secrets/" + x.ID + "/store", "POST /api/secrets/" + x.ID + "/value", "POST /api/secrets/" + x.ID + "/adopt", "POST /api/secret-backends", "PUT /api/secret-backends/" + f.backend.ID,
			"DELETE /api/secret-backends/" + f.backend.ID, "POST /api/secret-backends/" + f.backend.ID + "/test", "POST /api/secret-backends/check", "POST /api/secret-backends/" + f.backend.ID + "/transit", "POST /api/secret-leases/x/revoke"} {
			method, path, _ := strings.Cut(q, " ")
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(`{"name":"X","value":"y","store":"backend","path":"secret/x","reason":"Looking around","action":"wrap","key":"transit/k","kind":"openbao"}`)))
			if w.Code != 403 {
				t.Errorf("%s: %s answers %d", name, q, w.Code)
			}
		}
	}

	// Somebody whose role is raised to administrator for one request refers
	// to the workspace's part of a backend only; an administrator to all.
	f.exec(`UPDATE secret_backends SET prefixes=jsonb_build_object($1::text,'secret/web')`, workspaces.DefaultID)
	raised := platform.WithDelegation(platform.WithUser(f.ctx, viewer), platform.Delegation{Grant: "workspace:x:admin", Role: "admin"})
	for i, c := range []struct {
		ctx context.Context
		ref string
		ok  bool
	}{{raised, "$secret:bao/web/db", true}, {raised, "$secret:bao/team/db", false}, {raised, "$secret:bao/web/../team/db", false}, {raised, "bao://secret/team/db#x", false}, {own, "$secret:bao/team/db", true}} {
		w := httptest.NewRecorder()
		body := fmt.Sprintf(`{"name":"api-%d","type":"http","workspaceId":"%s","value":{"baseUrl":"https://api.example.com","authorization":"%s"}}`, i, workspaces.DefaultID, c.ref)
		mux.ServeHTTP(w, httptest.NewRequestWithContext(c.ctx, "POST", "/api/connection-resources", strings.NewReader(body)))
		if want := map[bool]int{true: 200, false: 400}[c.ok]; w.Code != want {
			t.Errorf("%s answers %d: %s", c.ref, w.Code, w.Body)
		}
	}
}

// TestSecretsBackendUse: what each kind of backend can do, its health and its
// alerts, database accounts lent to a run, and workspace keys wrapped and
// rotated by transit.
func TestSecretsBackendUse(t *testing.T) {
	f := newStoreFixture(t, "secretsbacke")
	db := f.app.Auth.DB
	conn := f.app.Credentials.(*connresources.Module)
	backends := func(body []byte) map[string]connresources.Backend {
		t.Helper()
		f.clean("backends", body)
		var list []connresources.Backend
		f.decode(body, &list)
		out := map[string]connresources.Backend{}
		for _, b := range list {
			out[b.Name] = b
		}
		return out
	}
	open := func(key string) (n int) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT count(*) FROM alerts WHERE type=$1 AND key=$2 AND resolved_at IS NULL`, alerts.SecretBackend, key+":"+f.backend.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Capabilities.
	for _, b := range []map[string]any{
		{"name": "hashi", "kind": "vault", "config": map[string]any{"address": "http://vault.example.com:8200"}},
		{"name": "azure", "kind": "azure", "config": map[string]any{"vaultUrl": "https://vault.example.com", "tenantId": "t", "clientId": "c"}},
		{"name": "aws", "kind": "aws", "config": map[string]any{"region": "eu-west-1", "accessKeyId": "id", "endpoint": "https://aws.example.com"}},
	} {
		b["secret"] = baoToken
		f.call(f.admin, "POST", "/api/secret-backends", b, 200)
	}
	// As an earlier version let somebody save them.
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{vaultUrl}','"http://vault.example.com"') WHERE name='azure'`)
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{endpoint}','"http://aws.example.com"') WHERE name='aws'`)
	list := backends(f.call(f.admin, "GET", "/api/secret-backends", nil, 200))
	all, cloud := connresources.Capabilities{Read: true, Write: true, Rotate: true, Dynamic: true, Transit: true}, connresources.Capabilities{Read: true, Write: true, Rotate: true}
	for name, want := range map[string]connresources.Capabilities{"bao": all, "hashi": all, "azure": cloud, "aws": cloud} {
		if list[name].Capabilities != want {
			t.Errorf("%s can %+v", name, list[name].Capabilities)
		}
	}

	// Health: a token without an end, one that ends soon and is renewed,
	// a sealed backend, one that refuses Core. Without TLS Core sends no
	// credentials to find out.
	check := func() connresources.Backend {
		t.Helper()
		list = backends(f.call(f.admin, "POST", "/api/secret-backends/check", nil, 200))
		return list["bao"]
	}
	if b := check(); b.Health.State != "ok" || b.Health.TokenExpiresAt != nil || b.Health.ServerVersion == "" || open("secret_backend") != 0 {
		t.Fatalf("healthy: %+v", b.Health)
	}
	for name, want := range map[string]string{"hashi": "unchecked", "azure": "refused", "aws": "refused"} {
		if h := list[name].Health; h.State != want || !strings.Contains(h.Message, "not https") {
			t.Errorf("%s: %+v", name, h)
		}
	}
	f.bao.Set(func(b *baotest.Bao) { b.TokenTTL = 72 * time.Hour })
	if b := check(); b.Health.TokenExpiresAt == nil || open("secret_backend_token") != 1 {
		t.Fatalf("a token that ends in three days: %+v", b.Health)
	}
	f.bao.Set(func(b *baotest.Bao) {
		if b.Renewals == 0 {
			t.Error("a renewable token was not renewed")
		}
		b.TokenTTL = 0
	})
	if check(); open("secret_backend_token") != 0 {
		t.Fatal("the alert about the token stays open")
	}
	f.bao.Seal()
	if b := check(); b.Health.State != "sealed" || open("secret_backend") != 1 {
		t.Fatalf("sealed: %+v", b.Health)
	}
	f.bao.Set(func(b *baotest.Bao) { b.Down = true })
	if b := check(); b.Health.State != "unreachable" || b.Health.Failures != 2 {
		t.Fatalf("down: %+v", b.Health)
	}
	fresh := baotest.NewReady("another-token")
	t.Cleanup(fresh.Close)
	secretref.HTTPClient = fresh.Client()
	if b := check(); b.Health.State != "refused" || open("secret_backend") != 1 {
		t.Fatalf("a refused token: %+v", b.Health)
	}
	fresh.Set(func(b *baotest.Bao) {
		b.Tokens[baoToken] = []string{"root"}
		b.Roles, b.Transit = []string{"database/app"}, map[string]int{"transit/wemanageit": 1}
	})
	f.bao = fresh
	if b := check(); b.Health.State != "ok" || open("secret_backend") != 0 {
		t.Fatalf("recovered: %+v", b.Health)
	}

	// Lent accounts.
	resource := func(value map[string]any, want int) (id string) {
		t.Helper()
		body := f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"name": "orders", "type": "postgresql", "value": value}, want)
		var out struct{ ID string }
		f.decode(body, &out)
		return out.ID
	}
	value := map[string]any{"host": "db.example.com", "dbname": "orders", "auth": "dynamic", "backend": "bao", "role": "database/app"}
	resource(map[string]any{"host": "db.example.com", "dbname": "orders"}, 400)
	resource(value, 400) // TLS that does not check the certificate
	value["sslmode"] = "verify-full"
	id := resource(value, 200)
	var u platform.User
	if err := db.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='infra-admin'`).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		t.Fatal(err)
	}
	job := func() string {
		id := platform.ID()
		f.exec(fmt.Sprintf(`INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,remote) VALUES('%[1]s','test.lease','%[1]s','x','infra-admin','%[2]s','running','',true)`, id, u.ID))
		return id
	}
	first, second := job(), job()
	resolve := func(job string) (map[string]any, error) {
		v, _, err := conn.Resolve(f.ctx, workspaces.DefaultID, u, job, "orders")
		return v, err
	}
	if _, err := resolve(first); err == nil || !strings.Contains(err.Error(), "does not lend") {
		t.Fatalf("a role nobody listed: %v", err)
	}
	f.saveBackend(map[string]any{"address": "https://bao.example.com:8200", "dynamicRoles": []string{"database/app"}}, "", 200)
	a, err := resolve(first)
	if err != nil {
		t.Fatal(err)
	}
	password := fmt.Sprint(a["password"])
	f.planted = append(f.planted, password)
	again, _ := resolve(first)
	other, _ := resolve(second)
	if a["auth"] != "password" || !strings.HasPrefix(password, "lent-") || again["password"] != a["password"] || other["password"] == a["password"] || a["backend"] != nil {
		t.Fatal("a run does not have one account of its own")
	}
	f.planted = append(f.planted, fmt.Sprint(other["password"]))
	var masked bool
	if err = db.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM job_masks WHERE job_id::text=$1)`, first).Scan(&masked); err != nil || !masked {
		t.Fatalf("the password is not hidden in the run's output: %v", err)
	}
	leases := func() (out []connresources.Lease) {
		t.Helper()
		body := f.call(f.admin, "GET", "/api/secret-leases", nil, 200)
		f.clean("leases", body)
		f.decode(body, &out)
		return out
	}
	lent := func() (n int) {
		f.bao.Set(func(b *baotest.Bao) { n = len(b.Leases) })
		return n
	}
	if len(leases()) != 2 || lent() != 2 {
		t.Fatalf("leases: %+v", leases())
	}
	f.call(f.admin, "DELETE", "/api/secret-backends/"+f.backend.ID, nil, 409)
	f.exec(`UPDATE secret_leases SET expires_at=now()+interval '5 minutes'`)
	f.exec(fmt.Sprintf(`UPDATE jobs SET state='succeeded',finished_at=now() WHERE id='%s'`, second))
	if err = conn.TendLeases(f.ctx); err != nil {
		t.Fatal(err)
	}
	for _, l := range leases() {
		if l.JobID == first && (l.State != "active" || l.Renewals != 1 || time.Until(l.ExpiresAt) < 50*time.Minute) || l.JobID == second && l.State != "revoked" {
			t.Errorf("after one run ended: %+v", l)
		}
	}
	if lent() != 1 {
		t.Fatal("the ended run's account still exists")
	}
	f.call(f.admin, "POST", "/api/secret-leases/"+leases()[0].ID+"/revoke", nil, 200)
	if lent() != 0 {
		t.Fatal("a revoked account still exists")
	}

	// The backend lends an account and breaks before it says so: nothing is
	// left behind, with a token of the account's own or later by its record.
	third := job()
	f.bao.Set(func(b *baotest.Bao) { b.Children, b.LoseLease = true, true })
	if _, err = resolve(third); err == nil || lent() != 1 {
		t.Fatalf("lent %d: %v", lent(), err)
	}
	state := func(job string) (l connresources.Lease) {
		t.Helper()
		for _, x := range leases() {
			if x.JobID == job {
				return x
			}
		}
		t.Fatal("there is no record of the account")
		return l
	}
	tend := func() {
		t.Helper()
		if err := conn.TendLeases(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	if l := state(third); l.State != "pending" {
		t.Fatalf("%+v", l)
	}
	old3 := func() { f.exec(`UPDATE secret_leases SET issued_at=now()-interval '3 minutes' WHERE state='pending'`) }
	for range 4 {
		old3()
		tend()
	}
	if open("secret_backend_lease") != 1 {
		t.Fatal("nobody hears of an account that cannot be revoked")
	}
	f.bao.Set(func(b *baotest.Bao) { b.Down, b.LoseLease = false, false })
	if tend(); lent() != 0 || state(third).State != "revoked" || open("secret_backend_lease") != 0 {
		t.Fatalf("lent %d: %+v", lent(), state(third))
	}
	// Without the right to make tokens Core says what it does not know.
	fourth := job()
	f.bao.Set(func(b *baotest.Bao) { b.Children, b.LoseLease = false, true })
	_, _ = resolve(fourth)
	f.bao.Set(func(b *baotest.Bao) { b.Down, b.LoseLease = false, false; clear(b.Leases) })
	old3()
	if tend(); state(fourth).State != "unknown" || open("secret_backend_lease") != 1 {
		t.Fatalf("%+v", state(fourth))
	}
	f.exec(`UPDATE secret_leases SET ended_at=now()-interval '2 days' WHERE state='unknown'`)
	// A refusal leaves no record, and renewing ends some time.
	fifth := job()
	f.bao.Set(func(b *baotest.Bao) { b.Children, b.Roles = true, nil })
	if _, err = resolve(fifth); err == nil || slices.ContainsFunc(leases(), func(l connresources.Lease) bool { return l.JobID == fifth }) {
		t.Fatalf("a refused account: %v", err)
	}
	f.bao.Set(func(b *baotest.Bao) { b.Roles = []string{"database/app"} })
	if v, err := resolve(fifth); err != nil {
		t.Fatal(err)
	} else {
		f.planted = append(f.planted, fmt.Sprint(v["password"]))
	}
	f.exec(`UPDATE secret_leases SET issued_at=now()-interval '25 hours',expires_at=now()+interval '5 minutes' WHERE state='active'`)
	if tend(); state(fifth).Renewals != 0 || !strings.Contains(state(fifth).Error, "24 hours") || open("secret_backend_lease") != 0 {
		t.Fatalf("%+v", state(fifth))
	}
	f.exec(fmt.Sprintf(`UPDATE jobs SET state='succeeded',finished_at=now() WHERE id='%s'`, fifth))
	if tend(); lent() != 0 || state(fifth).State != "revoked" {
		t.Fatal("the account outlives its run")
	}

	// Transit: the workspace key is wrapped, rotated and unwrapped, and
	// what it seals opens all the while.
	const sealed = "Rk5tWn8qVz3xLb6yMc2f"
	f.planted = append(f.planted, sealed)
	f.call(f.admin, "PUT", "/api/connection-resources/"+id, map[string]any{"name": "orders", "type": "postgresql", "version": 1,
		"value": map[string]any{"host": "db.example.com", "dbname": "orders", "user": "app", "password": sealed}}, 200)
	stored := func() (key string) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT key FROM workspace_keys WHERE workspace_id::text=$1`, workspaces.DefaultID).Scan(&key); err != nil {
			t.Fatal(err)
		}
		return key
	}
	opens := func(when string) {
		t.Helper()
		if v, err := resolve(first); err != nil || v["password"] != sealed {
			t.Fatalf("%s the Credential does not open: %v", when, err)
		}
	}
	transit := func(action, key string, want int) (out connresources.TransitResult) {
		t.Helper()
		f.decode(f.call(f.admin, "POST", "/api/secret-backends/"+f.backend.ID+"/transit", map[string]string{"action": action, "key": key}, want), &out)
		return out
	}
	before := stored()
	transit("rotate", "", 409)
	transit("wrap", "transit/unknown", 409)
	if stored() != before {
		t.Fatal("a refused transit key changed the workspace key")
	}
	if out := transit("wrap", "transit/wemanageit", 200); out.Moved == 0 || out.Left != 0 || !strings.HasPrefix(stored(), "transit:"+f.backend.ID+":transit/wemanageit:vault:v1:") {
		t.Fatalf("wrapped: %+v", out)
	}
	if strings.Contains(stored(), before) {
		t.Fatal("the wrapped key holds the old form")
	}
	opens("wrapped,")
	old := stored()
	if out := transit("rotate", "", 200); out.Moved == 0 || !strings.Contains(stored(), ":vault:v2:") {
		t.Fatalf("rotated: %+v", out)
	}
	opens("after a rotation")
	// Another Core may still hold what it read before the rotation.
	f.exec(fmt.Sprintf(`UPDATE workspace_keys SET key='%s' WHERE workspace_id='%s'`, old, workspaces.DefaultID))
	opens("with the older version")
	var status struct{ Fingerprint string }
	f.decode(f.call(f.admin, "GET", "/api/workspaces/"+workspaces.DefaultID+"/encryption-key", nil, 200), &status)
	f.call(f.admin, "POST", "/api/workspaces/"+workspaces.DefaultID+"/encryption-key", map[string]string{"fingerprint": status.Fingerprint}, 200)
	if !strings.HasPrefix(stored(), "transit:") {
		t.Fatal("a new workspace key is not wrapped")
	}
	opens("with a new workspace key")
	f.call(f.admin, "DELETE", "/api/secret-backends/"+f.backend.ID, nil, 409)
	unwrap := func(want int) (out connresources.TransitResult) {
		t.Helper()
		f.decode(f.call(f.admin, "POST", "/api/secret-backends/"+f.backend.ID+"/transit", map[string]string{"action": "unwrap", "reason": "Leaving this backend"}, want), &out)
		return out
	}
	transit("unwrap", "", 409) // No reason.
	if out := unwrap(202); !out.Waiting || !strings.HasPrefix(stored(), "transit:") {
		t.Fatal("one administrator alone unwraps the keys")
	}
	unwrap(409)
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	unwrap(200)
	if strings.HasPrefix(stored(), "transit:") {
		t.Fatal("the key is still wrapped")
	}
	opens("unwrapped,")
	f.call(f.admin, "DELETE", "/api/secret-backends/"+f.backend.ID, nil, 200)

	for _, table := range []string{"secret_leases", "secret_backends", "connection_resources", "workspace_keys"} {
		var text string
		if err = db.QueryRow(f.ctx, `SELECT COALESCE(string_agg(to_jsonb(t)::text,' '),'') FROM `+table+` t`).Scan(&text); err != nil {
			t.Fatal(err)
		}
		f.clean("table "+table, []byte(text))
	}
	f.sweep()
}

// TestSecretsBackendApprover: with the setting on, a value reaches the
// backend only once another administrator agreed to exactly that path, and
// Core keeps none while it waits.
func TestSecretsBackendApprover(t *testing.T) {
	f := newStoreFixture(t, "secretsagree")
	const kept, second = "Lw4nBq9sXv2kTz7mRd5h", "Gt6yHc3pNf8wJb1eKs9a"
	f.planted = append(f.planted, kept, second)
	var s secrets.SettingsView
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.BackendApprover = true
	f.call(f.admin, "PUT", "/api/secrets/settings", s.Settings, 200)
	in := map[string]any{"name": "SHOP_API", "value": kept, "store": "backend", "path": "secret/shop/api#token"}
	f.call(f.admin, "POST", "/api/secrets", in, 202)
	f.call(f.admin, "POST", "/api/secrets", in, 409)
	if f.kept("secret/shop/api", "token") != "" {
		t.Fatal("written before it was approved")
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	// The approval is for that person and that path, once.
	f.call(f.other, "POST", "/api/secrets", in, 202)
	other := map[string]any{"name": "SHOP_API", "value": kept, "store": "backend", "path": "secret/shop/else#token"}
	f.call(f.admin, "POST", "/api/secrets", other, 202)
	var x secrets.Secret
	f.decode(f.call(f.admin, "POST", "/api/secrets", in, 201), &x)
	if f.kept("secret/shop/api", "token") != kept || f.kept("secret/shop/else", "token") != "" {
		t.Fatal("not written where it was approved")
	}
	// Nor is an approval to create one an approval to change it: the other
	// administrator's request for the same path still waits.
	path, value := "/api/secrets/"+x.ID+"/value", map[string]any{"value": second, "reason": "The provider changed it"}
	f.call(f.admin, "POST", path, value, 202)
	f.approve(f.other, "approve", 200)
	f.exec(`UPDATE secret_admin_requests SET open_until=now()-interval '1 second' WHERE state='approved'`)
	f.call(f.admin, "POST", path, value, 202)
	f.approve(f.other, "approve", 200)
	f.call(f.admin, "POST", path, value, 200)
	if f.kept("secret/shop/api", "token") != second {
		t.Fatal("the approved value is not in the backend")
	}
	f.sweep()
}
