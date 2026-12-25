package server

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/platform"
)

// TestSecretsRotateElsewhere: fields of Credentials and the signing secrets
// of webhooks are rotated where Core keeps them, with the same way back.
func TestSecretsRotateElsewhere(t *testing.T) {
	f := newRotationFixture(t, "secretselsewhere")
	db := f.app.Auth.DB
	const password, hook, iac = "Cred-Vq7dTz4mRk9wXc2pLh6s", "Hook-Vq7dTz4mRk9wXc2pLh6s", "Plan-Vq7dTz4mRk9wXc2pLh6s"
	f.planted = append(f.planted, password, hook, iac)
	for _, v := range []string{password, hook, iac} {
		f.source.valid[v] = true
	}
	var workspace string
	if err := db.QueryRow(f.ctx, `SELECT id::text FROM workspaces ORDER BY created_at LIMIT 1`).Scan(&workspace); err != nil {
		t.Fatal(err)
	}
	var credential struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/connection-resources", map[string]any{"workspaceId": workspace, "name": "shop-db", "type": "postgresql",
		"value": map[string]any{"host": "db.example.com", "user": "shop", "dbname": "shop", "password": password}}, 200), &credential)
	repository, project := platform.ID(), platform.ID()
	f.exec(`INSERT INTO git_repositories(id,name,url,provider,branch,commit_pin,compose_path,project,webhook,webhook_secret,owner_id) SELECT $1::uuid,'shop','https://git.example.com/shop','generic','main','','','',true,$2,id FROM users WHERE role='admin' ORDER BY username LIMIT 1`, repository, f.vault.Seal(hook))
	image := platform.ID()
	f.exec(`INSERT INTO iac_runner_images(id,name,tool,image) VALUES($1::uuid,'tofu','tofu','example.com/tofu')`, image)
	f.exec(`INSERT INTO iac_projects(id,name,repository_id,image_id,webhook_secret) VALUES($1::uuid,'network','r',$2::uuid,$3)`, project, image, f.vault.SealFor("iac.webhook", project, iac))
	f.call(f.admin, "POST", "/api/secrets/scan", map[string]any{}, 200)
	all := f.list(f.admin)

	inCredential := func() string {
		t.Helper()
		v, err := f.app.Secrets.Fields.Field(f.ctx, credential.ID, "password")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	sealed := func(table, column, id string) (s string) {
		t.Helper()
		if err := db.QueryRow(f.ctx, `SELECT `+column+` FROM `+table+` WHERE id::text=$1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	inHook := func() string {
		t.Helper()
		v, err := f.vault.Open(sealed("git_repositories", "webhook_secret", repository))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	inIaC := func() string {
		t.Helper()
		v, err := f.vault.OpenBound("iac.webhook", project, sealed("iac_projects", "webhook_secret", project))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct {
		entry, field, step string
		now                func() string
	}{{"credential/shop-db", "password", "Update Credential", inCredential}, {"git_webhook/shop", "", "Update Git Webhook Secret", inHook}, {"iac_webhook/network", "", "Update Infrastructure Webhook Secret", inIaC}} {
		x, first := all[c.entry], c.now()
		if !x.CanRotate || x.CanReveal {
			t.Fatalf("%s: %+v", c.entry, x)
		}
		path := "/api/secrets/" + x.ID
		policy := map[string]any{"rotator": "scripted", "field": c.field, "everyDays": 30, "approval": true, "batch": 1, "config": map[string]string{}, "version": 0}
		with := func(k string, v any) map[string]any {
			out := map[string]any{}
			for a, b := range policy {
				out[a] = b
			}
			out[k] = v
			return out
		}
		f.call(f.admin, "PUT", path+"/rotation", with("rotator", "generated"), 400) // Nobody would learn it.
		f.call(f.admin, "PUT", path+"/rotation", with("field", "host"), 400)
		f.call(f.admin, "PUT", path+"/rotation", policy, 200)
		var about secrets.Rotation
		f.decode(f.call(f.admin, "GET", path+"/rotation", nil, 200), &about)
		if !about.CanRotate || about.Policy == nil || about.Policy.Field != c.field || c.field != "" && (len(about.Fields) != 1 || about.Fields[0] != c.field) {
			t.Fatalf("%s: %+v", c.entry, about)
		}

		f.source.set()
		r := f.rotate(x.ID)
		second := c.now()
		if r.State != "succeeded" || second == first || f.source.accepts(first) || !f.source.accepts(second) || r.Field != c.field {
			t.Fatalf("%s: %+v", c.entry, r)
		}
		found := false
		for _, s := range r.Steps {
			found = found || s.Name == c.step
		}
		if !found {
			t.Fatalf("%s: steps %+v", c.entry, r.Steps)
		}
		// It fails after the value was saved: the old one is back.
		f.source.set()
		f.source.failAt("verify", 2)
		if r = f.rotate(x.ID); r.State != "rolled_back" || c.now() != second || !f.source.accepts(second) {
			t.Fatalf("%s fails: %+v", c.entry, r)
		}
	}

	// The rest of the Credential is as it was, and it was audited by field.
	var body json.RawMessage
	if err := db.QueryRow(f.ctx, `SELECT value FROM connection_resources WHERE id::text=$1`, credential.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	var entries int
	if err := db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='resource.save' AND resource=$1 AND details->>'by'='rotation'`, credential.ID).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"db.example.com"`) || !strings.Contains(string(body), "$sealed") || entries != 3 {
		t.Fatalf("%s, %d entries", body, entries)
	}
	// Somebody else's change is never overwritten.
	if f.app.Secrets.Fields.SetField(f.ctx, credential.ID, "password", "Mine-Kq7vTz4mRk9wXc2p", "not what it is", "x") == nil {
		t.Fatal("a Credential somebody changed was overwritten")
	}
	f.sweep()
}
