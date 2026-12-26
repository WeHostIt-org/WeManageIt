package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wemanageit/internal/keyring"
	"wemanageit/internal/modules/audit"
	"wemanageit/internal/modules/secrets"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// TestSecretsMasterKey replaces the master key of a whole Core, over the
// API: who may, what needs another administrator, what is audited, and that
// every module still opens what it stored.
func TestSecretsMasterKey(t *testing.T) {
	f := newSecretsFixture(t, "secretsmaster")
	const base = "/api/secrets/master-key"
	dir := t.TempDir()
	first := bytes.Repeat([]byte{9}, 32)
	if err := os.WriteFile(filepath.Join(dir, "master.key"), first, 0600); err != nil {
		t.Fatal(err)
	}
	reason := map[string]any{"reason": "Somebody left the team"}
	for _, role := range []string{"viewer", "operator"} {
		c := f.user("m-"+role, role)
		f.call(c, "GET", base, nil, 403)
		for _, step := range []string{"prepare", "start", "commit", "revert"} {
			f.call(c, "POST", base+"/"+step, reason, 403)
		}
	}
	state := func() (m secrets.MasterKey) {
		t.Helper()
		f.decode(f.call(f.admin, "GET", base, nil, 200), &m)
		return m
	}
	// Without a place for a new key nothing starts.
	if state().Available {
		t.Fatal("a Core without a data directory offers a new key")
	}
	f.call(f.admin, "POST", base+"/prepare", reason, 409)
	keys := f.app.Keyring
	keys.Files = keyring.Files{Dir: dir}

	x := f.secret("APP_DB_PASSWORD", "Vq7dTz4mRk9wXc2pLh6s")
	stack := f.stack("shop", map[string]string{"DB": "APP_DB_PASSWORD"})
	// The key of the commit scan's fingerprints is sealed inside a setting.
	repo := platform.ID()
	const committed = "Zb5kWs8tGn3vQy6mHd2r"
	f.planted = append(f.planted, committed)
	f.app.Secrets.Commits = secrets.CommitSource{
		Repositories: func(context.Context) ([]secrets.CommitRepo, error) {
			return []secrets.CommitRepo{{ID: repo, Name: "infra", Branch: "main"}}, nil
		},
		Read: func(_ context.Context, _, _ string, _ int, visit func(secrets.CommitText)) (secrets.CommitRead, error) {
			visit(secrets.CommitText{Commit: "c1", Path: "prod/.env", Body: "DB_PASSWORD=" + committed + "\n", Lines: []int{1}})
			return secrets.CommitRead{Head: "c1", Commits: 1}, nil
		},
	}
	f.setting("commitScan", true)
	commits := func(when string) (sealed string) {
		t.Helper()
		f.exec(`UPDATE secret_commit_scans SET wanted=true,head=''`)
		if err := f.app.Secrets.ScanCommits(f.ctx); err != nil {
			t.Fatal(when, err)
		}
		if n := f.count(`SELECT count(*) FROM secret_commit_findings`); n != 1 {
			t.Fatalf("%s %d findings of one secret: its fingerprint changed", when, n)
		}
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT value->>'sealed' FROM settings WHERE key='secrets.commit_key'`).Scan(&sealed); err != nil {
			t.Fatal(when, err)
		}
		return sealed
	}
	commitKey := commits("before:")
	f.call(f.admin, "POST", base+"/prepare", map[string]any{"reason": ""}, 400)
	f.call(f.admin, "POST", base+"/start", reason, 409)
	f.call(f.admin, "POST", base+"/prepare", reason, 200)
	f.call(f.admin, "POST", base+"/prepare", reason, 409)

	// With the second administrator on, starting and committing wait.
	var s secrets.SettingsView
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.SecondApprover = true
	f.call(f.admin, "PUT", "/api/secrets/settings", s.Settings, 200)
	f.call(f.admin, "POST", base+"/commit", reason, 409)
	f.call(f.admin, "POST", base+"/start", reason, 202)
	f.call(f.admin, "POST", base+"/start", reason, 409)
	if m := state(); m.Phase != keyring.Prepared || m.Pending == nil || !m.Pending.Mine {
		t.Fatalf("not waiting: %+v", m)
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	wait := func(phase string) {
		t.Helper()
		for i := 0; i < 600 && state().Phase != phase; i++ {
			if err := keys.Work(f.ctx); err != nil {
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond)
		}
		if got := state(); got.Phase != phase {
			t.Fatalf("%s, not %s: %s %+v", got.Phase, phase, got.Message, got.Report)
		}
	}
	wait(keyring.Verified)
	marks := func() (print, changed string) {
		t.Helper()
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT f.fingerprint,COALESCE(s.changed_at::text,'') FROM secret_inventory s JOIN secret_fingerprints f ON f.secret_id=s.id WHERE s.id::text=$1`, x.ID).Scan(&print, &changed); err != nil {
			t.Fatal(err)
		}
		return print, changed
	}
	report := state().Report
	if report == nil || report.Left != 0 || report.Read == 0 {
		t.Fatalf("report: %+v", report)
	}
	open := func(when string) {
		t.Helper()
		var got secrets.Revealed
		var sealed, definition string
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT value,(SELECT definition FROM stacks WHERE id::text=$1) FROM stack_values WHERE name='APP_DB_PASSWORD'`, stack).Scan(&sealed, &definition); err != nil {
			t.Fatal(err)
		}
		v := f.app.Secrets.Vault
		plain, err := v.Open(sealed)
		if err != nil || plain != "Vq7dTz4mRk9wXc2pLh6s" {
			t.Fatal(when, "the value does not open", err)
		}
		if d, err := v.Open(definition); err != nil || d != "services: {}" {
			t.Fatal(when, "the Stack does not open", err)
		}
		_ = got
	}
	open("verified:")
	// A session, sealed with a purpose or not, still works, and new values
	// are written.
	f.secret("LATER", "Hn8vBs3jWe5yQa7tUk2m")

	if print, _ := marks(); print != fingerprint(keys.Vault, "Vq7dTz4mRk9wXc2pLh6s") {
		t.Fatal("the fingerprint was not made again")
	}

	// Back, without another administrator; then forward to the commit.
	f.call(f.other, "POST", base+"/revert", reason, 200)
	wait(keyring.Idle)
	open("reverted:")
	if m := state(); m.Current != platform.KeyID(first) || len(m.History) != 1 || m.History[0].State != "reverted" {
		t.Fatalf("%+v", m)
	}
	f.call(f.admin, "POST", base+"/prepare", reason, 200)
	f.call(f.admin, "POST", base+"/start", reason, 202)
	f.approve(f.other, "reject", 200)
	if state().Phase != keyring.Prepared {
		t.Fatal("a rejected start went ahead")
	}
	f.call(f.admin, "POST", base+"/start", reason, 202)
	f.approve(f.other, "approve", 200)
	wait(keyring.Verified)
	f.call(f.admin, "POST", base+"/commit", reason, 202)
	f.approve(f.other, "approve", 200)
	m := state()
	if m.Phase != keyring.Idle || m.Current == platform.KeyID(first) || m.History[0].State != "committed" || m.History[0].Approver != "second-admin" {
		t.Fatalf("not committed: %+v", m)
	}
	open("committed:")
	if after := commits("committed:"); after == commitKey {
		t.Fatal("the commit scan's key is still sealed with the old key")
	} else if v, err := platform.NewVault(first); err != nil {
		t.Fatal(err)
	} else if _, err = v.OpenBound("secrets.commits", "secrets.commit_key", after); err == nil {
		t.Fatal("the old key opens the commit scan's key")
	}
	if print, _ := marks(); print != fingerprint(keys.Vault, "Vq7dTz4mRk9wXc2pLh6s") {
		t.Fatal("the fingerprint is not the new key's")
	}
	// The audit trail holds over both keys, and the old one changes nothing.
	var chain audit.Verification
	f.decode(f.call(f.admin, "GET", "/api/audit/verify", nil, 200), &chain)
	if !chain.OK || len(chain.Links) != 1 || chain.Links[0].From != platform.KeyID(first) || chain.Links[0].To != m.Current || !chain.Links[0].Intact {
		t.Fatalf("the audit chain: %+v", chain)
	}
	old, _ := platform.NewVault(first)
	if _, err := f.app.Secrets.Vault.Open(old.Seal("forged")); err == nil {
		t.Fatal("a value sealed with the old key opens")
	}
	f.call(f.admin, "GET", "/api/secrets/"+x.ID, nil, 200)

	// No key, and nothing derived from one but its ID, is in the audit
	// trail, an answer or an approval.
	next, err := platform.LoadKeyFile(filepath.Join(dir, "master.key"))
	if err != nil || platform.KeyID(next) != m.Current {
		t.Fatal("master.key is not the new key", err)
	}
	answer := f.call(f.admin, "GET", base, nil, 200)
	for _, table := range []string{"audit", "approvals", "secret_admin_requests", "core_master_key", "core_master_key_rotations", "user_notifications"} {
		var all string
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT COALESCE(string_agg(to_jsonb(t)::text,' '),'') FROM `+table+` t`).Scan(&all); err != nil {
			t.Fatal(err)
		}
		for _, k := range [][]byte{first, next} {
			for _, form := range []string{hex.EncodeToString(k), base64.StdEncoding.EncodeToString(k)} {
				if bytes.Contains([]byte(all), []byte(form)) || bytes.Contains(answer, []byte(form)) {
					t.Fatal(table, " or an answer holds a key")
				}
			}
		}
	}
	for action, want := range map[string]int{"secret.master_key.prepare": 2, "secret.master_key.start.request": 3, "secret.master_key.start": 2, "secret.master_key.revert": 1, "secret.master_key.reverted": 1, "secret.master_key.commit": 1} {
		if n := f.count(`SELECT count(*) FROM audit WHERE action=$1 AND outcome='success'`, action); n != want {
			t.Errorf("%s: %d entries, not %d", action, n, want)
		}
	}
	f.sweep()
}

func fingerprint(v *platform.Vault, value string) string {
	h := hmac.New(sha256.New, v.Derive("secrets.fingerprint"))
	h.Write([]byte(value))
	return hex.EncodeToString(h.Sum(nil))
}

// TestSecretsStrictSettings covers the choices an administrator has: bind
// without a grant, which tags are host groups, and a second administrator
// for new values in a backend.
func TestSecretsStrictSettings(t *testing.T) {
	f := newSecretsFixture(t, "secretsstrict")
	const settings = "/api/secrets/settings"
	x := f.secret("APP_DB_PASSWORD", "Vq7dTz4mRk9wXc2pLh6s")
	var s secrets.SettingsView
	read := func() { s = secrets.SettingsView{}; f.decode(f.call(f.admin, "GET", settings, nil, 200), &s) }
	read()
	if !s.BindNeedsGrant || s.BackendApprover || s.HostGroupTags != "" {
		t.Fatalf("defaults: %+v", s.Settings)
	}
	f.exec(`UPDATE environments SET tags=ARRAY['group-web','Rack3'] WHERE id::text=$1`, f.env)
	groups := func() []secrets.Choice {
		var c secrets.Choices
		f.decode(f.call(f.admin, "GET", "/api/secret-access/choices", nil, 200), &c)
		return c.HostGroups
	}
	if len(groups()) != 2 {
		t.Fatal("not every tag is a host group")
	}
	operator := f.user("operator-1", "operator")
	grant := map[string]any{"principalKind": "user", "principalId": f.id("operator-1"), "rights": []string{"bind"}, "appliesKind": "host_group", "appliesRef": "rack3"}
	f.call(f.admin, "POST", "/api/secrets/"+x.ID+"/access", grant, 201)
	allowed := func(c *http.Client) bool {
		return len(sharedvalues.NotGranted(f.ctx, f.app.Auth.DB, f.id("operator-1"), sharedvalues.Bind, []string{"APP_DB_PASSWORD"}, sharedvalues.Place{Server: f.env})) == 0
	}
	if !allowed(operator) {
		t.Fatal("the grant for a host group does not count")
	}
	s.HostGroupTags = "two words"
	f.call(f.admin, "PUT", settings, s.Settings, 400)
	s.HostGroupTags = "group-"
	f.call(f.admin, "PUT", settings, s.Settings, 200)
	if g := groups(); len(g) != 1 || g[0].ID != "group-web" {
		t.Fatalf("host groups: %+v", g)
	}
	if allowed(operator) {
		t.Fatal("a tag that is no host group any more still gives access")
	}
	// Letting operators bind everything is loosening: a reason, and
	// another administrator.
	read()
	s.BindNeedsGrant = false
	f.call(f.admin, "PUT", settings, s.Settings, 400)
	body := secrets.SettingsInput{Settings: s.Settings, Reason: "A small trusted team"}
	f.call(f.admin, "PUT", settings, body, 202)
	if allowed(operator) {
		t.Fatal("loosened before it was approved")
	}
	f.approve(f.other, "approve", 200)
	if read(); s.BindNeedsGrant || !allowed(operator) {
		t.Fatal("not loosened after the approval")
	}
	s.BindNeedsGrant = true
	f.call(f.admin, "PUT", settings, s.Settings, 200)
	if allowed(operator) {
		t.Fatal("a grant is not needed again")
	}
}
