package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/secrets"
)

// setting changes one of the secrets settings.
func (f *secretsFixture) setting(name string, value any) {
	f.t.Helper()
	in := map[string]any{}
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &in)
	delete(in, "pending")
	in[name] = value
	f.call(f.admin, "PUT", "/api/secrets/settings", in, 200)
}

func (f *secretsFixture) production(x secrets.Secret) secrets.Secret {
	f.t.Helper()
	f.decode(f.call(f.admin, "PUT", "/api/secrets/"+x.ID, secrets.UpdateInput{Owner: x.Owner, Purpose: x.Purpose, Production: true, Version: x.Version}, 200), &x)
	return x
}

func (f *secretsFixture) refused(c *http.Client, method, path string, in any, want int, words string) {
	f.t.Helper()
	if b := f.call(c, method, path, in, want); !strings.Contains(string(b), words) {
		f.t.Fatalf("%s %s: %s", method, path, b)
	}
}

// TestSecretsDisclosure: naming a secret in config files, an assignment or
// a Stack puts its value where the person can read it, so one that needs a
// second administrator for a reveal needs one there too, production or not.
func TestSecretsDisclosure(t *testing.T) {
	f := newFilesTest(t, "secretsdisclose")
	f.production(f.secret("LIVE_TOKEN", "Kt6yHb3qVx9mDs5rJw8n"))
	f.secret("TEST_TOKEN", "Zc7gPf2vLm4kXt9sRb6h")
	f.setting("productionApprover", true)

	// A tree that adds a reference, in a file or in a value.
	tree := f.tree("POST", "", map[string]any{"name": "app", "files": []any{text("a", "${secret:TEST_TOKEN}")}}, 201)
	with := map[string]any{"name": "app", "version": 1, "files": []any{text("a", "${secret:TEST_TOKEN}")}, "values": map[string]string{"T": "${secret:LIVE_TOKEN}"}}
	path := "/api/config-trees/" + tree.ID
	f.refused(f.admin, "PUT", path, with, 409, "agree to LIVE_TOKEN")
	f.refused(f.admin, "PUT", path, with, 409, "has not answered")
	f.approve(f.admin, "approve", 403)
	f.refused(f.admin, "PUT", path, with, 409, "has not answered")
	f.approve(f.other, "approve", 200)
	f.call(f.admin, "PUT", path, with, 200)
	if f.count(`SELECT count(*) FROM audit WHERE action='secret.files.update' AND details::text LIKE '%LIVE_TOKEN%'`) == 0 {
		t.Fatal("the audit entry does not name the secret")
	}
	// The file of a child that begins to use its parent's value.
	child := map[string]any{"name": "child", "parentId": tree.ID, "files": []any{text("b", "${value:T}")}}
	f.refused(f.admin, "POST", "/api/config-trees", child, 409, "agree to LIVE_TOKEN")
	// A place in a backend the inventory does not know is not taken for one
	// that needs nobody.
	f.refused(f.admin, "POST", "/api/config-trees", map[string]any{"name": "raw", "files": []any{text("b", "${secret:bao://default/kv/live#token}")}}, 409, "agree to bao://default/kv/live#token")
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)

	// An assignment, although it does not say production.
	with["version"], with["files"] = 2, []any{text("a", "${value:T}")}
	// Now a file has the value too: the approval was for the content before.
	f.refused(f.admin, "PUT", path, with, 409, "agree to LIVE_TOKEN")
	f.approve(f.other, "approve", 200)
	f.call(f.admin, "PUT", path, with, 200)
	assign := map[string]any{"treeId": tree.ID, "folder": "app", "targetKind": "server", "targetRef": f.env, "production": false, "reason": "The shop needs it"}
	f.refused(f.admin, "POST", "/api/config-assignments", assign, 409, "agree to LIVE_TOKEN")
	f.sync()
	if f.hosts.read(f.env, "app", "a") != "(none)" {
		t.Fatal("delivered without the approval")
	}
	f.approve(f.other, "approve", 200)
	f.call(f.admin, "POST", "/api/config-assignments", assign, 201)
	if f.count(`SELECT count(*) FROM audit WHERE action='secret.files.assign' AND details::text LIKE '%LIVE_TOKEN%'`) == 0 {
		t.Fatal("the audit entry does not name the secret")
	}

	// A Stack.
	stack := map[string]any{"environmentId": f.env, "name": "shop", "definition": "services:\n  web:\n    image: nginx\n", "configuration": map[string]any{"bindings": map[string]string{"T": "TEST_TOKEN"}}}
	f.call(f.admin, "POST", "/api/stacks", stack, 200)
	stack["name"], stack["configuration"] = "shop2", map[string]any{"bindings": map[string]string{"T": "LIVE_TOKEN"}}
	f.refused(f.admin, "POST", "/api/stacks", stack, 403, "agree to LIVE_TOKEN")
	f.approve(f.other, "approve", 200)
	var saved struct {
		ID      string
		Version int
	}
	f.decode(f.call(f.admin, "POST", "/api/stacks", stack, 200), &saved)
	// The same again needs nobody again. Other content does, although it
	// names nothing new; what needs no second administrator does not.
	shop := "/api/stacks/" + saved.ID
	stack["version"] = saved.Version
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE kind='disclose'`)
	f.decode(f.call(f.admin, "PUT", shop, stack, 200), &saved)
	stack["version"], stack["definition"] = saved.Version, "services:\n  web:\n    image: nginx:1\n"
	f.refused(f.admin, "PUT", shop, stack, 403, "agree to LIVE_TOKEN")
	// Changed without a person who saves, as a Resource Sync does: nothing
	// is deployed until somebody agrees to that.
	f.exec(`UPDATE stacks SET definition=$2,saved_by='infra-admin' WHERE id::text=$1`, saved.ID, f.vault.Seal(stack["definition"].(string)))
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)
	f.refused(f.admin, "POST", shop+"/deploy", nil, 400, "agree that the Stack shop2 on")
	// It can be stopped all the same.
	f.wait(f.call(f.admin, "POST", shop+"/stop", nil, 202))
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	f.call(f.admin, "POST", shop+"/deploy", nil, 202)

	// With the rule for every secret, the other one waits too.
	f.setting("secondApprover", true)
	stack["name"], stack["configuration"] = "shop3", map[string]any{"bindings": map[string]string{"T": "TEST_TOKEN"}}
	f.refused(f.admin, "POST", "/api/stacks", stack, 403, "agree to TEST_TOKEN")
	f.sweep()
	f.hosts.mu.Lock()
	raw, _ := json.Marshal(f.hosts.told)
	f.hosts.mu.Unlock()
	f.clean("reloads", raw)
}
