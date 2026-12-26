package server

import (
	"testing"

	"wemanageit/internal/modules/secrets"
)

// TestSecretsStackFiles: a Stack's bindings delivered into memory are there
// before it is deployed, follow the value, and go with the setting.
func TestSecretsStackFiles(t *testing.T) {
	f := newFilesTest(t, "secretsstackfiles")
	const first, second, other = "Vq7dTz4mRk9wXc2pLh6s", "tR5nCb8yKe3uZg6xWq2v", "hY3kPw9sLm4vQz8cBn5j"
	f.secret("APP_DB_PASSWORD", first)
	f.secret("APP_TOKEN", other)
	f.planted = append(f.planted, second)
	configuration := func(deliveries map[string]string) map[string]any {
		return map[string]any{"source": "editor", "bindings": map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD", "TOKEN": "APP_TOKEN"}, "deliveries": deliveries, "secretOwner": "1000:1000", "arguments": map[string]any{}, "ignoredServices": []string{}, "files": []any{}, "hostFiles": []string{}, "envFile": ""}
	}
	in := map[string]any{"environmentId": f.env, "name": "shop", "definition": "services:\n  web:\n    image: nginx\n", "configuration": configuration(map[string]string{"NOT_BOUND": "file"})}
	f.call(f.admin, "POST", "/api/stacks", in, 400)
	in["configuration"] = configuration(map[string]string{"DB_PASSWORD": "memory", "TOKEN": "file"})
	var stack struct {
		ID      string
		Version int
	}
	f.decode(f.call(f.admin, "POST", "/api/stacks", in, 200), &stack)

	files := secrets.StackFiles{StackID: stack.ID, Server: f.env, Bindings: map[string]string{"DB_PASSWORD": "APP_DB_PASSWORD", "TOKEN": "APP_TOKEN"}, Deliveries: map[string]string{"DB_PASSWORD": "memory", "TOKEN": "file"}, UID: 1000, GID: 1000, Deploy: true}
	folder := "stack-" + stack.ID
	place := func(want bool) {
		t.Helper()
		dir, changed, done, err := f.app.Secrets.PlaceStackFiles(f.ctx, files)
		if err != nil || dir != "/run/wemanageit-files/"+folder || changed != want {
			t.Fatalf("%s, changed %v, %v", dir, changed, err)
		}
		done(f.ctx)
	}
	place(true)
	if f.hosts.read(f.env, folder, "DB_PASSWORD") != first || f.hosts.read(f.env, folder, "TOKEN") != "(none)" {
		t.Fatal("not what was asked for is in memory")
	}
	f.hosts.mu.Lock()
	x := f.hosts.folders[f.env][folder][0]
	f.hosts.mu.Unlock()
	if x.Mode != 0o400 || x.UID != 1000 || x.GID != 1000 {
		t.Fatalf("mode %o, owner %d:%d", x.Mode, x.UID, x.GID)
	}
	place(false)

	// The value changes: the file follows without a deployment, and the next
	// one makes the containers again.
	f.call(f.admin, "PUT", "/api/shared-values/APP_DB_PASSWORD", map[string]any{"value": second, "secret": true, "version": 1}, 200)
	f.sync()
	if f.hosts.read(f.env, folder, "DB_PASSWORD") != second {
		t.Fatal("the file kept the old value")
	}
	place(true)

	// Offline: the deployment stops before Compose runs.
	f.hosts.setOffline(f.env, true)
	if _, _, _, err := f.app.Secrets.PlaceStackFiles(f.ctx, files); err == nil {
		t.Fatal("deployed without its file")
	}
	f.hosts.setOffline(f.env, false)

	// Another folder of this name cannot be taken by an assignment.
	tree := f.tree("POST", "", map[string]any{"name": "app", "files": []any{text("a.conf", "x")}}, 201)
	f.assign(map[string]any{"treeId": tree.ID, "folder": folder, "targetKind": "server", "targetRef": f.env}, 400)

	in["configuration"], in["version"] = configuration(map[string]string{"TOKEN": "file"}), stack.Version
	f.call(f.admin, "PUT", "/api/stacks/"+stack.ID, in, 200)
	f.sync()
	if f.hosts.read(f.env, folder, "DB_PASSWORD") != "(none)" {
		t.Fatal("the folder stayed although nothing is delivered into it")
	}
	f.sweep()
}
