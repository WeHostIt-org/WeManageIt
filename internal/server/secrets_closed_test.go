package server

import (
	"context"
	"strings"
	"testing"

	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/sharedvalues"
)

// TestSecretsClosed: what reads a secret that needs a second administrator
// without saying what for is refused, an app's table asks like every other
// consumer and repeats nothing of the value, an approval of a place is for
// one save of one content, and the rounds that deliver files again end with
// the agreement.
func TestSecretsClosed(t *testing.T) {
	f := newFilesTest(t, "secretsclosed")
	const live, plain, next = "Kt6yHb3qVx9mDs5rJw8n", "Zc7gPf2vLm4kXt9sRb6h", "Vq7dTz4mRk9wXc2pLh6s"
	f.production(f.secret("LIVE_TOKEN", live))
	f.secret("TEST_TOKEN", plain)
	f.secret("SAME_TOKEN", live)
	f.planted = append(f.planted, next)
	waiting := func(kind string) int {
		return f.count(`SELECT count(*) FROM secret_admin_requests WHERE kind=$1 AND state='waiting'`, kind)
	}
	reused := func() string {
		for _, x := range f.list(f.admin)["shared/SAME_TOKEN"].Findings {
			if x.Kind == "reused" {
				return x.Text
			}
		}
		return ""
	}
	if s := reused(); s != "Same value as LIVE_TOKEN" {
		t.Fatalf("one administrator may reveal both: %q", s)
	}
	f.setting("productionApprover", true)
	if s := reused(); s != "" {
		t.Fatalf("it says something of a secret that needs a second administrator: %q", s)
	}

	look := func(ctx context.Context, name string) error {
		_, err := sharedvalues.Resolve(ctx, f.app.Secrets.DB, f.app.Secrets.Vault, map[string]string{"V": name})
		return err
	}
	if err := look(f.ctx, "LIVE_TOKEN"); !sharedvalues.Waiting(err) || strings.Contains(err.Error(), live) || waiting("handover") != 0 {
		t.Fatalf("without a consumer: %v", err)
	}
	if err := look(sharedvalues.Own(sharedvalues.Settled(f.ctx)), "LIVE_TOKEN"); !sharedvalues.Waiting(err) {
		t.Fatalf("a consumer that was forgotten: %v", err)
	}
	for what, err := range map[string]error{"nobody has to agree": look(f.ctx, "TEST_TOKEN"), "agreed when it was saved": look(sharedvalues.Settled(f.ctx), "LIVE_TOKEN"), "only looking": look(sharedvalues.Checking(f.ctx), "LIVE_TOKEN")} {
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	gitops := sharedvalues.Consumer{Kind: "gitops", ID: "s1", Name: "web of shop", Print: "1"}
	gitops.User.ID = f.id("infra-admin")
	if err := look(sharedvalues.Settled(sharedvalues.WithConsumer(f.ctx, gitops)), "LIVE_TOKEN"); !sharedvalues.Waiting(err) || waiting("handover") != 1 {
		t.Fatalf("a consumer that is known stays one: %v", err)
	}

	// Files in a Server's memory that were given to a consumer.
	var stack struct{ ID string }
	in := map[string]any{"environmentId": f.env, "name": "shop", "definition": "services:\n  web:\n    image: nginx\n", "configuration": map[string]any{"bindings": map[string]string{"T": "LIVE_TOKEN"}, "deliveries": map[string]string{"T": "memory"}, "secretOwner": "1000:1000"}}
	f.refused(f.admin, "POST", "/api/stacks", in, 403, "agree to LIVE_TOKEN")
	if n := f.approveAll(); n != 2 {
		t.Fatalf("%d approvals", n)
	}
	// Other content than what was agreed to.
	in["definition"] = "services:\n  web:\n    image: nginx\n    command: env\n"
	f.refused(f.admin, "POST", "/api/stacks", in, 403, "agree to LIVE_TOKEN")
	in["definition"] = "services:\n  web:\n    image: nginx\n"
	f.decode(f.call(f.admin, "POST", "/api/stacks", in, 200), &stack)
	files := secrets.StackFiles{StackID: stack.ID, Server: f.env, Bindings: map[string]string{"T": "LIVE_TOKEN"}, Deliveries: map[string]string{"T": "memory"}, UID: 1000, GID: 1000, Deploy: true}
	folder := "stack-" + stack.ID
	if _, _, _, err := f.app.Secrets.PlaceStackFiles(sharedvalues.WithConsumer(f.ctx, gitops), files); err != nil || f.hosts.read(f.env, folder, "T") != live {
		t.Fatal("agreed, and not delivered", err)
	}
	if list, err := f.app.Secrets.Folders(f.ctx, f.env); err != nil || len(list) != 1 || !strings.HasSuffix(list[0], folder) {
		t.Fatal("where they are is not known", list, err)
	}
	// While it is only not agreed, the files stay; revoked, they go.
	f.exec(`UPDATE secret_handovers SET print='x'||print`)
	f.sync()
	if f.hosts.read(f.env, folder, "T") != live {
		t.Fatal("files went that nobody revoked")
	}
	f.exec(`UPDATE secret_handovers SET print=substr(print,2)`)
	var agreed []struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/secret-handovers", nil, 200), &agreed)
	for _, x := range agreed {
		f.call(f.admin, "DELETE", "/api/secret-handovers/"+x.ID, nil, 200)
	}
	f.sync()
	if got := f.hosts.read(f.env, folder, "T"); got != "(none)" {
		t.Fatal("the agreement was revoked and the files stayed")
	}
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)
	f.call(f.admin, "PUT", "/api/shared-values/LIVE_TOKEN", map[string]any{"value": next, "secret": true, "version": 1}, 200)
	f.sync()
	if got, n := f.hosts.read(f.env, folder, "T"), waiting("handover"); got == next || n != 0 {
		t.Fatalf("the agreement was revoked: delivered again %v, asked %d times", got == next, n)
	}
	// The saved Stack itself, deployed by a person.
	if _, _, _, err := f.app.Secrets.PlaceStackFiles(f.ctx, files); err != nil || f.hosts.read(f.env, folder, "T") != next {
		t.Fatal(err)
	}

	// One approval, one save.
	f.call(f.admin, "DELETE", "/api/stacks/"+stack.ID, nil, 200)
	f.refused(f.admin, "POST", "/api/stacks", in, 403, "agree to LIVE_TOKEN")
	f.exec(`UPDATE secret_admin_requests SET state='expired' WHERE state='waiting'`)

	// An app whose table names the secret as its connection.
	const app, build = "5f3f2c1e-0a6b-4c67-9d0e-1a2b3c4d5e6f", "6f3f2c1e-0a6b-4c67-9d0e-1a2b3c4d5e6f"
	tables := `[{"name":"orders","connection":"LIVE_TOKEN","dialect":"postgresql","table":"orders","operations":["select"],"columns":[]}]`
	f.exec(`INSERT INTO app_builds(id,app_id,version,state,created_by,tables) VALUES($1,$2,1,'succeeded','infra-admin',$3)`, build, app, tables)
	f.exec(`INSERT INTO apps(id,workspace_id,name,path,framework,source,tables,deployed_build,publisher_id,updated_by) VALUES($1,(SELECT id FROM workspaces ORDER BY created_at LIMIT 1),'Shop','shop','react','',$2,$3,$4,'infra-admin')`, app, tables, build, f.id("infra-admin"))
	ask := func(want int, words string) {
		t.Helper()
		b := f.call(f.other, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "select"}, want)
		f.clean("a table's answer", b)
		if !strings.Contains(string(b), words) {
			t.Fatalf("%s", b)
		}
	}
	ask(503, "approval of a second administrator")
	ask(503, "approval of a second administrator")
	if n := f.count(`SELECT count(*) FROM secret_admin_requests WHERE kind='handover' AND state='waiting' AND username='infra-admin' AND reason LIKE '%the app Shop (table orders)'`); n != 1 {
		t.Fatalf("%d requests in the publisher's name", n)
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	ask(400, "could not be reached")
	f.exec(`UPDATE app_builds SET tables=replace(tables::text,'postgresql','mysql')::jsonb`)
	ask(503, "approval of a second administrator")
	f.approve(f.other, "approve", 200)
	ask(400, "could not be reached")
	f.sweep()
}

// approveAll answers every request that waits, as the other administrator.
func (f *secretsFixture) approveAll() (n int) {
	f.t.Helper()
	for f.count(`SELECT count(*) FROM secret_admin_requests WHERE state='waiting'`) > 0 {
		f.approve(f.other, "approve", 200)
		if n++; n > 9 {
			f.t.Fatal("requests do not end")
		}
	}
	return n
}
