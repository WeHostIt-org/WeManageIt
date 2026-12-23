package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/s3"
	"wemanageit/internal/sharedvalues"
)

// Tests for the CS5 items: notification templates, the Shared Values
// hand-off, copies in a Backup Repository.

const hookURL = "https://hooks.example.com/services/" + fakeSecret

func (f *fixture) noSecretAnywhere(secret string) {
	f.t.Helper()
	for _, q := range []string{
		`SELECT count(*) FROM audit WHERE details::text LIKE '%'||$1||'%' OR resource LIKE '%'||$1||'%'`,
		`SELECT count(*) FROM crowdsec_plans WHERE body::text LIKE '%'||$1||'%' OR summary::text LIKE '%'||$1||'%'`,
		`SELECT count(*) FROM crowdsec_requests WHERE params::text LIKE '%'||$1||'%'`,
	} {
		var n int
		if err := f.db.QueryRow(f.ctx, q, secret).Scan(&n); err != nil {
			f.t.Fatalf("%s: %v", q, err)
		}
		if n != 0 {
			f.t.Fatalf("secret found by %s", q)
		}
	}
}

// TestCS5NotificationTemplate: the plan names Shared Values and shows the
// file masked; the webhook is resolved only when the plan runs, straight
// into the agent's task.
func TestCS5NotificationTemplate(t *testing.T) {
	f, c := newCS4(t)
	if err := sharedvalues.StoreSecret(f.ctx, f.db, f.m.Vault, "CROWDSEC_HOOK", hookURL, "kim", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(f.ctx, `INSERT INTO stack_values(name,value,secret,reference) VALUES('PLAIN_HOOK',$1,false,false)`, f.m.Vault.Seal(hookURL)); err != nil {
		t.Fatal(err)
	}
	if err := sharedvalues.StoreSecret(f.ctx, f.db, f.m.Vault, "OTHER_SECRET", hookURL, "kim", false); err != nil {
		t.Fatal(err)
	}
	// Only Shared Values an administrator allowed for notifications may be
	// named.
	if _, code, body := f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: crowdsecconf.TemplateNotifySlack, Name: "ops", SecretValue: "CROWDSEC_HOOK"}}); code != 400 || !strings.Contains(body, "not allowed") {
		t.Fatalf("not allowed yet: %d %s", code, body)
	}
	s, _ := f.m.Settings(f.ctx)
	s.NotifyValues = []string{"CROWDSEC_HOOK", "PLAIN_HOOK", "CROWDSEC_AUTH"}
	if w := f.call("admin", "PUT", "/api/crowdsec/settings", s); w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	if w := f.call("admin", "GET", "/api/crowdsec/notify-values", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "OTHER_SECRET") || strings.Contains(w.Body.String(), "PLAIN_HOOK") || strings.Contains(w.Body.String(), fakeSecret) {
		t.Fatalf("notify values %d %s", w.Code, w.Body)
	}
	if _, code, _ := f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: crowdsecconf.TemplateNotifySlack, Name: "ops", SecretValue: "OTHER_SECRET"}}); code != 400 {
		t.Fatalf("a secret not allowed for notifications: %d", code)
	}
	for _, bad := range []crowdsecconf.Template{
		{Kind: crowdsecconf.TemplateNotifyHTTP, Name: "ops"},
		{Kind: crowdsecconf.TemplateNotifyHTTP, Name: "ops", SecretValue: "MISSING"},
		{Kind: crowdsecconf.TemplateNotifyHTTP, Name: "ops", SecretValue: "PLAIN_HOOK"},
		{Kind: crowdsecconf.TemplateNotifyHTTP, Name: "../x", SecretValue: "CROWDSEC_HOOK"},
		{Kind: crowdsecconf.TemplateNotifySlack, Name: "ops", SecretValue: "CROWDSEC_HOOK", HeaderValue: "CROWDSEC_HOOK"},
		{Kind: crowdsecconf.TemplateNotifyRemove, Name: "absent"},
	} {
		if _, code, body := f.plan(PlanInput{Kind: "template", Template: &bad}); code != 400 {
			t.Fatalf("%+v: %d %s", bad, code, body)
		}
	}
	// A Shared Value that needs a second administrator waits for one.
	var given sharedvalues.Consumer
	sharedvalues.SetHandover(func(_ context.Context, c sharedvalues.Consumer, _ []string) error {
		given = c
		return errors.New("not agreed")
	})
	_, code, body := f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: crowdsecconf.TemplateNotifySlack, Name: "ops", SecretValue: "CROWDSEC_HOOK"}})
	sharedvalues.SetHandover(nil)
	if code != 400 || !strings.Contains(body, "not agreed") || given.Kind != "notification" {
		t.Fatalf("%d %s %+v", code, body, given)
	}
	p, code, body := f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: crowdsecconf.TemplateNotifySlack, Name: "ops", SecretValue: "CROWDSEC_HOOK"}})
	if code != 201 || strings.Contains(body, fakeSecret) || len(p.Files) != 1 || p.Files[0].Path != "notifications/wmi-ops.yaml" || len(p.Warnings) == 0 || !strings.Contains(body, "wmi-ops") {
		t.Fatalf("plan %d %s", code, body)
	}
	if w := f.applyPlan(p, nil); w.Code != 202 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	f.run()
	if len(c.applied) != 1 || len(c.applied[0].Files) != 1 {
		t.Fatalf("applied %+v", c.applied)
	}
	sent := c.applied[0].Files[0]
	if sent.Path != "notifications/wmi-ops.yaml" || !strings.Contains(string(sent.Content), "webhook: "+hookURL) || !strings.Contains(string(sent.Content), "type: slack") {
		t.Fatalf("sent %s", sent.Content)
	}
	f.noSecretAnywhere(fakeSecret)
	var audit string
	_ = f.db.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='crowdsec.plan.create' AND resource=$1`, p.ID).Scan(&audit)
	if !strings.Contains(audit, "CROWDSEC_HOOK") || !strings.Contains(p.Label, "CROWDSEC_HOOK") {
		t.Fatalf("audit %s label %s", audit, p.Label)
	}
	// The header's Shared Value is named with its role in the effects, the
	// label (the approval's text) and the audit; a value changed after the
	// plan was made is refused when it runs, and nothing is sent.
	if err := sharedvalues.StoreSecret(f.ctx, f.db, f.m.Vault, "CROWDSEC_AUTH", "Bearer "+fakeSecret, "kim", false); err != nil {
		t.Fatal(err)
	}
	c.state = "state-h"
	p, code, body = f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: crowdsecconf.TemplateNotifyHTTP, Name: "hdr", SecretValue: "CROWDSEC_HOOK", HeaderValue: "CROWDSEC_AUTH"}})
	if code != 201 || !strings.Contains(strings.Join(p.Effects, " "), "Authorization header in Shared Value CROWDSEC_AUTH") || !strings.Contains(p.Label, "CROWDSEC_AUTH") || strings.Contains(body, fakeSecret) {
		t.Fatalf("header plan %d %s", code, body)
	}
	_ = f.db.QueryRow(f.ctx, `SELECT details::text FROM audit WHERE action='crowdsec.plan.create' AND resource=$1`, p.ID).Scan(&audit)
	if !strings.Contains(audit, `"headerSharedValue": "CROWDSEC_AUTH"`) && !strings.Contains(audit, `"headerSharedValue":"CROWDSEC_AUTH"`) {
		t.Fatalf("audit %s", audit)
	}
	if err := sharedvalues.StoreSecret(f.ctx, f.db, f.m.Vault, "CROWDSEC_AUTH", "Bearer other", "kim", true); err != nil {
		t.Fatal(err)
	}
	if w := f.applyPlan(p, nil); w.Code != 202 {
		t.Fatalf("apply %d", w.Code)
	}
	f.run()
	if len(c.applied) != 1 {
		t.Fatal("a changed Shared Value was sent")
	}
	var hstate, hmsg string
	_ = f.db.QueryRow(f.ctx, `SELECT r.state,r.message||coalesce((SELECT string_agg(t::text,' ') FROM jsonb_array_elements(r.targets) t),'') FROM crowdsec_requests r WHERE r.id::text=$1`, planRequest(f, p.ID)).Scan(&hstate, &hmsg)
	if hstate != "failed" || !strings.Contains(hmsg, "changed since the plan") {
		t.Fatalf("%s %s", hstate, hmsg)
	}
	// A Shared Value changed into something that is not an https URL is
	// refused when the plan runs, and nothing is sent.
	if err := sharedvalues.StoreSecret(f.ctx, f.db, f.m.Vault, "CROWDSEC_HOOK", "http://plain.example/x\nkey: y", "kim", true); err != nil {
		t.Fatal(err)
	}
	c.state = "state-1"
	f.noSecretAnywhere(fakeSecret)
	p, code, body = f.plan(PlanInput{Kind: "template", Template: &crowdsecconf.Template{Kind: crowdsecconf.TemplateNotifyHTTP, Name: "ops2", SecretValue: "CROWDSEC_HOOK"}})
	if code != 201 {
		t.Fatalf("plan %d %s", code, body)
	}
	if w := f.applyPlan(p, nil); w.Code != 202 {
		t.Fatalf("apply %d", w.Code)
	}
	f.run()
	if len(c.applied) != 1 {
		t.Fatalf("a bad webhook address was sent: %+v", c.applied[1:])
	}
	var state, msg string
	_ = f.db.QueryRow(f.ctx, `SELECT r.state,r.message||coalesce((SELECT string_agg(t::text,' ') FROM jsonb_array_elements(r.targets) t),'') FROM crowdsec_requests r WHERE r.id::text=$1`, planRequest(f, p.ID)).Scan(&state, &msg)
	if state != "failed" || !strings.Contains(msg, "Shared Value") || strings.Contains(msg, "plain.example") {
		t.Fatalf("%s %s", state, msg)
	}
}

func planRequest(f *fixture, plan string) string {
	var id string
	_ = f.db.QueryRow(f.ctx, `SELECT request_id::text FROM crowdsec_plans WHERE id=$1`, plan).Scan(&id)
	return id
}

// TestCS5Handoff: a new bouncer key or machine's credentials go into a
// secret Shared Value instead of the answer, for an administrator in a
// browser; an existing name needs Replace It.
func TestCS5Handoff(t *testing.T) {
	f, _ := newCS4(t)
	prev := f.m.Act
	f.m.Act = func(ctx context.Context, agent string, in agentprotocol.CrowdSecAction) (agentprotocol.CrowdSecActionResult, error) {
		switch in.Op {
		case agentprotocol.CrowdSecMachineAdd:
			return agentprotocol.CrowdSecActionResult{OK: true, Secret: "login: m1\npassword: " + fakeSecret + "\n"}, nil
		case agentprotocol.CrowdSecBouncerAdd:
			return agentprotocol.CrowdSecActionResult{OK: true, Secret: fakeSecret}, nil
		}
		return prev(ctx, agent, in)
	}
	bouncers := "/api/environments/" + f.env + "/crowdsec/bouncers"
	w := f.call("admin", "POST", bouncers, map[string]any{"name": "proxy", "sharedValue": "CROWDSEC_BOUNCER_KEY"})
	var nb NewBouncer
	_ = json.Unmarshal(w.Body.Bytes(), &nb)
	if w.Code != 201 || strings.Contains(w.Body.String(), fakeSecret) || !nb.Stored || nb.Key != "" {
		t.Fatalf("bouncer %d %s", w.Code, w.Body)
	}
	vals, err := sharedvalues.Lookup(f.ctx, f.db, f.m.Vault, []string{"CROWDSEC_BOUNCER_KEY"})
	if err != nil || vals["CROWDSEC_BOUNCER_KEY"].Value != fakeSecret || !vals["CROWDSEC_BOUNCER_KEY"].Secret {
		t.Fatalf("stored %+v %v", vals, err)
	}
	var raw string
	_ = f.db.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name='CROWDSEC_BOUNCER_KEY'`).Scan(&raw)
	if strings.Contains(raw, fakeSecret) {
		t.Fatal("stored unsealed")
	}
	// An existing name is not overwritten unless asked, and the bouncer is
	// not created.
	if w := f.call("admin", "POST", bouncers, map[string]any{"name": "proxy2", "sharedValue": "CROWDSEC_BOUNCER_KEY"}); w.Code != 409 {
		t.Fatalf("existing %d %s", w.Code, w.Body)
	}
	if w := f.call("admin", "POST", bouncers, map[string]any{"name": "proxy2", "sharedValue": "bad name"}); w.Code != 400 {
		t.Fatalf("bad name %d", w.Code)
	}
	r := f.request("admin", "POST", bouncers, map[string]any{"name": "proxy2", "sharedValue": "OTHER"})
	r.Header.Set("Authorization", "Bearer key")
	if w := f.serve(r); w.Code != 403 {
		t.Fatalf("API key %d", w.Code)
	}
	w = f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/machines", map[string]any{"name": "m1", "sharedValue": "CROWDSEC_BOUNCER_KEY", "replaceSharedValue": true})
	if w.Code != 201 || strings.Contains(w.Body.String(), fakeSecret) || !strings.Contains(w.Body.String(), `"stored":true`) {
		t.Fatalf("machine %d %s", w.Code, w.Body)
	}
	vals, _ = sharedvalues.Lookup(f.ctx, f.db, f.m.Vault, []string{"CROWDSEC_BOUNCER_KEY"})
	if !strings.Contains(vals["CROWDSEC_BOUNCER_KEY"].Value, "login: m1") {
		t.Fatal("not replaced")
	}
	// Without a hand-off the credential is shown once, as before.
	if w := f.call("admin", "POST", bouncers, map[string]any{"name": "proxy3"}); w.Code != 201 || !strings.Contains(w.Body.String(), fakeSecret) {
		t.Fatalf("plain %d", w.Code)
	}
	f.noSecretAnywhere(fakeSecret)
}

// memS3 is an S3 bucket in memory (signatures are not checked).
type memS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	fail    bool
}

func (b *memS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fail {
		http.Error(w, "<Error><Code>AccessDenied</Code></Error>", 403)
		return
	}
	switch r.Method {
	case "PUT":
		body, _ := io.ReadAll(r.Body)
		b.objects[r.URL.Path] = body
	case "HEAD":
		if _, ok := b.objects[r.URL.Path]; !ok {
			w.WriteHeader(404)
		}
	case "GET":
		body, ok := b.objects[r.URL.Path]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", 404)
			return
		}
		_, _ = w.Write(body)
	}
}

// TestCS5ExternalCopies: backups are copied, still sealed, to the S3
// Backup Repository chosen; past Backup Keep the copy alone is kept and a
// restore reads it back, only for its own Server.
func TestCS5ExternalCopies(t *testing.T) {
	f, c := newCS4(t)
	bucket := &memS3{objects: map[string][]byte{}}
	srv := httptest.NewServer(bucket)
	defer srv.Close()
	f.m.ExternalRepositories = func(context.Context) ([]ExternalRepository, error) {
		return []ExternalRepository{{ID: "repo-1", Name: "Offsite", Provider: "s3", Bucket: "b"}}, nil
	}
	f.m.ExternalClient = func(_ context.Context, id string) (*s3.Client, string, error) {
		return &s3.Client{Endpoint: srv.URL, Bucket: "b", Region: "us-east-1", AccessKey: "a", SecretKey: "s", PathStyle: true}, "wmi", nil
	}
	s, _ := f.m.Settings(f.ctx)
	s.BackupRepository, s.BackupKeep = "nope", 1
	if w := f.call("admin", "PUT", "/api/crowdsec/settings", s); w.Code != 400 {
		t.Fatalf("unknown repository %d", w.Code)
	}
	s.BackupRepository = "repo-1"
	if w := f.call("admin", "PUT", "/api/crowdsec/settings", s); w.Code != 200 {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{})
	var first Backup
	_ = json.Unmarshal(w.Body.Bytes(), &first)
	if w.Code != 201 || first.External != "copied" {
		t.Fatalf("backup %d %s", w.Code, w.Body)
	}
	if len(bucket.objects) != 1 {
		t.Fatalf("objects %d", len(bucket.objects))
	}
	for k, v := range bucket.objects {
		if !strings.HasPrefix(k, "/b/wmi/crowdsec-backups/") || !strings.HasSuffix(k, "/"+first.ID+".json") || strings.Contains(string(v), fakeSecret) || strings.Contains(string(v), "SQLite") {
			t.Fatalf("object %s", k)
		}
	}
	// A second backup pushes the first past Backup Keep: only its copy is
	// kept, and a restore plan reads it back.
	f.advance(time.Hour)
	if w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{}); w.Code != 201 {
		t.Fatalf("second %d", w.Code)
	}
	var sealed string
	_ = f.db.QueryRow(f.ctx, `SELECT sealed FROM crowdsec_backups WHERE id=$1`, first.ID).Scan(&sealed)
	if sealed != "" {
		t.Fatal("local copy kept past Backup Keep")
	}
	var list []Backup
	_ = json.Unmarshal(f.call("admin", "GET", "/api/environments/"+f.env+"/crowdsec/backups", nil).Body.Bytes(), &list)
	if len(list) != 2 || list[1].External != "only" {
		t.Fatalf("list %+v", list)
	}
	a, err := f.m.openBackup(f.ctx, f.env, first.ID)
	if err != nil || string(a.Database) != "SQLite "+fakeSecret {
		t.Fatalf("open %v", err)
	}
	if p, code, body := f.plan(PlanInput{Kind: "restore", BackupID: first.ID, Database: true}); code != 201 || !p.Database {
		t.Fatalf("restore %d %s", code, body)
	}
	// The local copy goes only once the copy reads back exactly: a third
	// backup pushes the second past Backup Keep while its copy is damaged,
	// and its local copy stays.
	var second string
	_ = f.db.QueryRow(f.ctx, `SELECT id::text FROM crowdsec_backups WHERE environment_id::text=$1 AND sealed<>'' ORDER BY created_at DESC LIMIT 1`, f.env).Scan(&second)
	for k := range bucket.objects {
		if strings.HasSuffix(k, second+".json") {
			bucket.objects[k] = []byte(`{"id":"x"}`)
		}
	}
	f.advance(time.Hour)
	if w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{}); w.Code != 201 {
		t.Fatalf("third %d", w.Code)
	}
	_ = f.db.QueryRow(f.ctx, `SELECT sealed FROM crowdsec_backups WHERE id::text=$1`, second).Scan(&sealed)
	if sealed == "" {
		t.Fatal("local copy cleared although the external one did not read back")
	}
	// A copy gone from the repository is found by the periodic check, marked
	// and alerted.
	for k := range bucket.objects {
		if strings.HasSuffix(k, second+".json") {
			delete(bucket.objects, k)
		}
	}
	f.m.checkCopies(f.ctx)
	var missing bool
	_ = f.db.QueryRow(f.ctx, `SELECT external_missing FROM crowdsec_backups WHERE id::text=$1`, second).Scan(&missing)
	if !missing {
		t.Fatal("missing copy not marked")
	}
	if _, ok := f.raised["crowdsec:backup-copy:"+f.env]; !ok {
		t.Fatal("no alert for a missing copy")
	}
	// A copy swapped for another Server's is refused.
	for k, v := range bucket.objects {
		if strings.HasSuffix(k, first.ID+".json") {
			bucket.objects[k] = []byte(strings.Replace(string(v), f.env, f.env2, 1))
		}
	}
	if _, err := f.m.openBackup(f.ctx, f.env, first.ID); err == nil {
		t.Fatal("opened a copy that names another Server")
	}
	// A failed copy is recorded; the local backup stands.
	bucket.fail = true
	f.advance(time.Hour)
	w = f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{})
	var third Backup
	_ = json.Unmarshal(w.Body.Bytes(), &third)
	if w.Code != 201 || third.External != "failed" || third.ExternalError == "" || strings.Contains(third.ExternalError, "\n") {
		t.Fatalf("failed copy %d %s", w.Code, w.Body)
	}
	_ = c
}

// TestCS5ReviewRestore: a PostgreSQL restore names the database the
// backup was taken from and is bound to it and to the superuser
// confirmation; a backup opens only for the tenant its Server belongs to.
func TestCS5ReviewRestore(t *testing.T) {
	f, c := newCS4(t)
	c.database = []byte("PGDMP" + fakeSecret)
	c.files["config.yaml"] = []byte("db_config:\n  type: postgresql\n  user: crowdsec\n  password: " + fakeSecret + "\n  db_name: cs\n  host: db.internal\n")
	w := f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{"database": true})
	var b Backup
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if w.Code != 201 {
		t.Fatalf("backup %d %s", w.Code, w.Body)
	}
	p, code, body := f.plan(PlanInput{Kind: "restore", BackupID: b.ID, Database: true})
	if code != 201 || p.DatabaseTarget != "crowdsec@db.internal:5432/cs" || !strings.Contains(strings.Join(p.Effects, " "), "superuser") || strings.Contains(body, fakeSecret) {
		t.Fatalf("plan %d %s", code, body)
	}
	if w := f.applyPlan(p, nil); w.Code != 202 {
		t.Fatalf("apply %d %s", w.Code, w.Body)
	}
	f.run()
	last := c.applied[len(c.applied)-1]
	if last.DatabaseTarget != "crowdsec@db.internal:5432/cs" || last.AllowSuperuser {
		t.Fatalf("sent %q %v", last.DatabaseTarget, last.AllowSuperuser)
	}
	c.state = "state-2"
	p, code, body = f.plan(PlanInput{Kind: "restore", BackupID: b.ID, Database: true, AllowSuperuser: true})
	if code != 201 || !strings.Contains(strings.Join(p.Warnings, " "), "superuser") {
		t.Fatalf("plan %d %s", code, body)
	}
	// A dump whose backup has no PostgreSQL configuration is refused.
	delete(c.files, "config.yaml")
	f.advance(time.Hour)
	w = f.call("admin", "POST", "/api/environments/"+f.env+"/crowdsec/backups", map[string]any{"database": true})
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if _, code, _ := f.plan(PlanInput{Kind: "restore", BackupID: b.ID, Database: true}); code != 409 {
		t.Fatalf("no target %d", code)
	}
	// Moved to another tenant, the Server's backups no longer open.
	if _, err := f.db.Exec(f.ctx, `ALTER TABLE environments ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.openBackup(f.ctx, f.env, b.ID); err != nil {
		t.Fatalf("own tenant %v", err)
	}
	if _, err := f.db.Exec(f.ctx, `UPDATE environments SET tenant_id=2 WHERE id::text=$1`, f.env); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.openBackup(f.ctx, f.env, b.ID); err == nil {
		t.Fatal("opened a backup for a Server now in another tenant")
	}
}
