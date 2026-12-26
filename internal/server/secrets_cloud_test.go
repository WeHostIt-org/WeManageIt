package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
	"wemanageit/internal/secretref/cloudtest"
)

// TestSecretsClouds keeps secrets in Azure Key Vault and AWS Secrets Manager
// under the same rules as in OpenBao: created, given a new value, moved with
// a second administrator, referred to and deleted.
func TestSecretsClouds(t *testing.T) {
	f := newSecretsFixture(t, "secretsclouds")
	db := f.app.Auth.DB
	const credential, account = "cloud-credential-8Hq2vLx5", "AKIAEXAMPLE"
	const kept, second, moved = "Lw4nBq9sXv2kTz7mRd5h", "Gt6yHc3pNf8wJb1eKs9a", "Zc7vRx2mWq5nPk8tYh3d"
	f.planted = append(f.planted, credential, kept, second)
	fake := cloudtest.New(credential, account)
	t.Cleanup(fake.Close)
	secretref.HTTPClient = fake.Client()
	t.Cleanup(func() { secretref.HTTPClient = nil })
	azure := func() (s cloudtest.AzureSecret) {
		fake.Set(func(c *cloudtest.Cloud) { s = c.Azure["shop-api"] })
		return s
	}
	aws := func(name string) (s string) {
		fake.Set(func(c *cloudtest.Cloud) {
			if x := c.AWS[name]; x != nil && !x.Deleted {
				s = x.Current()
			}
		})
		return s
	}
	backends := map[string]*connresources.Backend{"vault": {}, "store": {}}
	save := func(name string, change map[string]any, want int) {
		t.Helper()
		b := backends[name]
		in := map[string]any{"name": name, "kind": "azure", "config": map[string]any{"vaultUrl": "https://vault.example.com", "tenantId": "t", "clientId": "c"}, "secret": credential, "workspaces": []string{workspaces.DefaultID}, "version": b.Version}
		if name == "store" {
			in["kind"], in["config"] = "aws", map[string]any{"region": "eu-west-1", "accessKeyId": account}
		}
		for k, v := range change {
			in[k] = v
		}
		method, path := "POST", "/api/secret-backends"
		if b.ID != "" {
			method, path = "PUT", path+"/"+b.ID
		}
		body := f.call(f.admin, method, path, in, want)
		f.clean("save backend", body)
		if want == 200 {
			f.decode(body, b)
		}
	}
	save("vault", nil, 200)
	save("store", nil, 200)

	// Both are offered, though there is no default OpenBao.
	var store secrets.Store
	f.decode(f.call(f.admin, "GET", "/api/secret-stores", nil, 200), &store)
	if store.Available || len(store.Choices) != 2 || !slices.ContainsFunc(store.Choices, func(c secrets.StoreChoice) bool {
		return c.Backend == "vault" && c.Available && c.Prefix == "azurekv://vault/"
	}) {
		t.Fatalf("store: %+v", store)
	}

	create := func(name, backend, path string, want int) (x secrets.Secret) {
		t.Helper()
		body := f.call(f.admin, "POST", "/api/secrets", map[string]any{"name": name, "value": kept, "store": "backend", "backend": backend, "path": path}, want)
		f.clean("create", body)
		f.decode(body, &x)
		return x
	}
	x := create("SHOP_API", "vault", "shop-api", 201)
	y := create("SHOP_TOKEN", "store", "shop/api#token", 201)
	if x.Detail != "azurekv://vault/shop-api" || y.Detail != "awssm://store/shop/api#token" || !x.Reference || x.CanReveal {
		t.Fatalf("created: %+v %+v", x, y)
	}
	if azure().Value != kept || aws("shop/api") != `{"token":"`+kept+`"}` {
		t.Fatal("the services do not hold the values")
	}
	create("TAKEN", "vault", "shop-api", 400)
	create("OTHER_BACKEND", "vault", "awssm://store/a", 400)
	create("NO_SUCH", "nowhere", "a", 400)
	create("NO_DEFAULT", "", "secret/a#b", 400)

	// What an earlier version created is Core's, as far as its records say.
	keptAs := func(name string) (kept string) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT kept FROM secret_inventory WHERE name=$1 AND source='shared' AND gone_at IS NULL`, name).Scan(&kept); err != nil {
			t.Fatal(err)
		}
		return kept
	}
	backfilled := func(name string, want bool) {
		t.Helper()
		was := keptAs(name)
		if was == "" {
			t.Fatalf("%s is not marked", name)
		}
		f.exec(`UPDATE secret_inventory SET kept='' WHERE name=$1`, name)
		f.exec(secrets.KeptBackfill)
		if got := keptAs(name); want && got != was || !want && got != "" {
			t.Errorf("%s: %q, not %q", name, got, was)
		}
		f.exec(`UPDATE secret_inventory SET kept=$2 WHERE name=$1`, name, was)
	}
	note := func(action, resource string) {
		f.exec(`INSERT INTO audit(actor,action,resource,outcome) VALUES('root',$1,$2,'success')`, action, resource)
	}
	backfilled("SHOP_API", true)
	backfilled("SHOP_TOKEN", true)
	note("stack-value.save", "SHOP_TOKEN")
	backfilled("SHOP_TOKEN", false)
	backfilled("SHOP_API", true)
	note("secret.backend.save", "vault")
	backfilled("SHOP_API", false)

	// Two do not create one secret at once.
	release, err := secretref.Lock(f.ctx, db, backends["vault"].ID, secretref.Ref{Kind: secretref.Azure, Mount: "vault", Path: "Shop-Twice"}, "somebody else")
	if err != nil {
		t.Fatal(err)
	}
	created := make(chan struct{})
	go func() {
		defer close(created)
		create("SHOP_TWICE", "vault", "shop-twice", 201)
	}()
	select {
	case <-created:
		t.Fatal("it did not wait for the other one")
	case <-time.After(500 * time.Millisecond):
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if _, ok := c.Azure["shop-twice"]; ok {
			t.Error("it was written while somebody else creates it")
		}
	})
	release()
	<-created

	// A new value.
	for _, s := range []secrets.Secret{x, y} {
		body := f.call(f.admin, "POST", "/api/secrets/"+s.ID+"/value", map[string]any{"value": second, "reason": "The provider changed it"}, 200)
		f.clean("new value", body)
	}
	if azure().Value != second || aws("shop/api") != `{"token":"`+second+`"}` {
		t.Fatal("the new values are not there")
	}

	// Moving one out waits for a second administrator, who agrees to one
	// account.
	f.setting("secondApprover", true)
	z := f.secret("MOVE_ME", moved)
	move := "/api/secrets/" + z.ID + "/store"
	in := map[string]any{"store": "backend", "backend": "store", "path": "shop/moved", "reason": "AWS is the store of record"}
	f.call(f.admin, "POST", move, in, 202)
	f.approve(f.admin, "approve", 403)
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{region}','"us-east-1"') WHERE name='store'`)
	f.approve(f.other, "approve", 200)
	if aws("shop/moved") != "" {
		t.Fatal("the value went to a region nobody approved")
	}
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{region}','"eu-west-1"') WHERE name='store'`)
	f.call(f.admin, "POST", move, in, 202)
	if aws("shop/moved") != "" {
		t.Fatal("moving did not wait")
	}
	f.approve(f.other, "approve", 200)
	if aws("shop/moved") != moved {
		t.Fatal("an approved move did not write the value")
	}
	var plain string
	if err := db.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name='MOVE_ME' AND reference`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain, _ = f.vault.Open(plain); plain != "awssm://store/shop/moved" {
		t.Fatal("Core still holds something other than the reference")
	}

	backfilled("MOVE_ME", true)
	note("secret.backend.save", "store")
	backfilled("MOVE_ME", true)
	note("stack-value.save", "MOVE_ME")
	backfilled("MOVE_ME", false)

	// A backend keeps its name and stays while a secret is kept in it.
	f.call(f.admin, "POST", "/api/secrets/scan", nil, 200)
	save("store", map[string]any{"name": "renamed"}, 409)
	f.call(f.admin, "DELETE", "/api/secret-backends/"+backends["store"].ID, nil, 409)

	f.clean("moving back", f.call(f.admin, "POST", move, map[string]any{"store": "core", "reason": "The account is closed"}, 200))
	if err := db.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name='MOVE_ME' AND NOT reference`).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain, _ = f.vault.Open(plain); plain != moved {
		t.Fatal("moving back lost the value")
	}

	// Who may refer to one: its workspaces, under their prefix.
	for _, c := range []struct {
		prefix, listed, workspace, ref string
		admin, ok                      bool
	}{
		{"", workspaces.DefaultID, workspaces.DefaultID, "azurekv://vault/shop-api", false, true},
		{"shop", workspaces.DefaultID, workspaces.DefaultID, "azurekv://vault/shop-api", false, true},
		{"sho", workspaces.DefaultID, workspaces.DefaultID, "azurekv://vault/shop-api", false, false},
		{"team", workspaces.DefaultID, workspaces.DefaultID, "azurekv://vault/shop-api", false, false},
		{"", workspaces.DefaultID, platform.ID(), "azurekv://vault/shop-api", false, false},
		{"", "", workspaces.DefaultID, "azurekv://vault/shop-api", false, false},
		{"team", "", "", "azurekv://vault/shop-api", true, true},
		{"", workspaces.DefaultID, workspaces.DefaultID, "azurekv://nowhere/shop-api", false, false},
	} {
		listed := []string{}
		if c.listed != "" {
			listed = append(listed, c.listed)
		}
		f.exec(`UPDATE secret_backends SET workspaces=$1::uuid[],prefixes=jsonb_build_object($2::text,$3::text) WHERE name='vault'`, listed, workspaces.DefaultID, c.prefix)
		if err := secretref.Allowed(f.ctx, db, c.admin, c.workspace, c.ref); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	values, err := secretref.Resolve(f.ctx, db, f.vault, []string{"azurekv://vault/shop-api", "awssm://store/shop/api#token"})
	if err != nil || values["azurekv://vault/shop-api"] != second || values["awssm://store/shop/api#token"] != second {
		t.Errorf("resolving failed: %v", err)
	}
	body := f.call(f.admin, "POST", "/api/secret-references/test", map[string]string{"reference": "azurekv://vault/shop-api"}, 200)
	if !strings.Contains(string(body), `"ok":true`) {
		t.Errorf("test: %s", body)
	}
	f.clean("test", body)

	// A service that refuses is quoted by its code only.
	fake.Set(func(c *cloudtest.Cloud) { c.Refuse = 403 })
	for _, s := range []secrets.Secret{x, y} {
		f.clean("refused", f.call(f.admin, "POST", "/api/secrets/"+s.ID+"/value", map[string]any{"value": second, "reason": "The provider changed it"}, 409))
	}
	fake.Set(func(c *cloudtest.Cloud) { c.Refuse = 0 })

	for s, name := range map[string]string{x.ID: "SHOP_API", y.ID: "SHOP_TOKEN"} {
		f.call(f.admin, "POST", "/api/secrets/"+s+"/delete", map[string]any{"confirm": name, "reason": "No longer needed", "backend": true}, 200)
	}
	if azure().Value != "" || strings.Contains(aws("shop/api"), second) {
		t.Fatal("the services still hold the values")
	}

	// Not over http.
	save("store", map[string]any{"config": map[string]any{"region": "eu-west-1", "accessKeyId": account, "endpoint": "http://aws.example.com"}}, 400)
	save("vault", map[string]any{"config": map[string]any{"vaultUrl": "http://vault.example.com", "tenantId": "t", "clientId": "c"}}, 400)
	// One an earlier version saved is neither read nor written.
	fake.Set(func(c *cloudtest.Cloud) {
		c.Requests = nil
		c.AWS["plain"] = &cloudtest.AWSSecret{Versions: map[string]string{"v1": kept}, Stages: map[string]string{"AWSCURRENT": "v1"}}
		c.Azure["plain"] = cloudtest.AzureSecret{Value: kept}
	})
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{endpoint}','"http://aws.example.com"') WHERE name='store'`)
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{vaultUrl}','"http://vault.example.com"') WHERE name='vault'`)
	create("PLAIN_HTTP", "store", "shop/http", 400)
	for _, ref := range []string{"awssm://store/plain", "azurekv://vault/plain"} {
		if _, err := secretref.Resolve(f.ctx, db, f.vault, []string{ref}); err == nil || !strings.Contains(err.Error(), "not https") {
			t.Errorf("%s: %v", ref, err)
		}
		if body := f.call(f.admin, "POST", "/api/secret-references/test", map[string]string{"reference": ref}, 200); !strings.Contains(string(body), "not https") {
			t.Errorf("%s: %s", ref, body)
		}
	}
	for name, b := range backends {
		if body := f.call(f.admin, "POST", "/api/secret-backends/"+b.ID+"/test", map[string]string{"key": "plain"}, 200); !strings.Contains(string(body), "not https") {
			t.Errorf("%s: %s", name, body)
		}
	}
	fake.Set(func(c *cloudtest.Cloud) {
		if len(c.Requests) != 0 {
			t.Errorf("sent without TLS: %v", c.Requests)
		}
	})
	// Nor does Core go to an address in its own network unless that is
	// allowed, with the client it really uses.
	secretref.HTTPClient = nil
	at := `"https://` + fake.Listener.Addr().String() + `"`
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{endpoint}',$1::jsonb) WHERE name='store'`, at)
	message := func() string {
		_, err := secretref.Resolve(f.ctx, db, f.vault, []string{"awssm://store/plain"})
		return fmt.Sprint(err)
	}
	if got := message(); !strings.Contains(got, "Allow Private Addresses") {
		t.Error(got)
	}
	f.exec(`UPDATE secret_backends SET config=jsonb_set(config,'{allowPrivate}','true') WHERE name='store'`)
	if got := message(); !strings.Contains(got, "could not reach") { // Its certificate is nobody's.
		t.Error(got)
	}
	f.sweep()
}
