package server

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/secrets"
)

// TestSecretsExposures: the inventory's values are found where they do not
// belong, by place and line; a value a container gets from Shared
// Configuration is reported as visible to docker inspect; and no answer or
// row holds a value.
func TestSecretsExposures(t *testing.T) {
	f := newSecretsFixture(t, "secretsexposed")
	const value, other = "Vq7dTz4mRk9wXc2pLh6s", "Hn8vBs3jWe5yQa7tUk2m"
	x := f.secret("APP_DB_PASSWORD", value)
	y := f.secret("OTHER", other)
	f.exec(`INSERT INTO stacks(id,environment_id,name,definition,configuration) VALUES(gen_random_uuid(),$1::uuid,'shop',$2,$3)`, f.env,
		f.vault.Seal("services:\n  db:\n    environment:\n      PASS: "+value+"\n"), f.vault.Seal(`{"envFile":"A=1\nB=`+other+`\n"}`))
	texts := []secrets.Text{
		{Kind: "env", ServerID: f.env, Place: "web", Detail: "DB_PASSWORD", Body: value, Bound: true},
		{Kind: "file", ServerID: f.env, Place: "web", Detail: "/etc/app.conf", Body: "a\nb\npassword=" + value},
		{Kind: "git", Place: "infra", Detail: "prod/.env", Body: "X=1\nTOKEN=" + other + "\n"},
	}
	skipped := []string{}
	f.app.Secrets.Texts = func(_ context.Context, visit func(secrets.Text)) []string {
		for _, x := range texts {
			visit(x)
		}
		return skipped
	}
	search := func() (out secrets.Exposures) {
		t.Helper()
		if err := f.app.Secrets.Search(f.ctx); err != nil {
			t.Fatal(err)
		}
		body := f.call(f.admin, "GET", "/api/secret-exposures", nil, 200)
		f.clean("exposures", body)
		f.decode(body, &out)
		return out
	}
	want := map[string]bool{
		x.ID + "|env|web|DB_PASSWORD|true":             true,
		x.ID + "|file|web|/etc/app.conf line 3|false":  true,
		y.ID + "|git|infra|prod/.env line 2|false":     true,
		x.ID + "|stack|shop|Compose file line 4|false": true,
		y.ID + "|stack|shop|Variables and files|false": true,
	}
	out := search()
	for _, e := range out.Items {
		bound := "false"
		if e.Bound {
			bound = "true"
		}
		key := strings.Join([]string{e.SecretID, e.Kind, e.Place, strings.TrimSuffix(e.Detail, " line 1"), bound}, "|")
		if !want[key] {
			t.Errorf("unexpected: %s", key)
		}
		delete(want, key)
	}
	if len(want) > 0 || out.SearchedAt == nil {
		t.Fatalf("not found: %v", want)
	}
	// Where a second administrator has to agree to a reveal, one alone does
	// not learn that two secrets have the same value either: no line, no
	// variable and no moment is told, for any of them.
	f.exec(`INSERT INTO secret_exposures(secret_id,kind,place,detail,first_seen,seen_at) SELECT id,'log','container api','Log line',now(),now() FROM secret_inventory WHERE id::text IN ($1,$2)`, x.ID, y.ID)
	texts = append(texts, secrets.Text{Kind: "file", ServerID: f.env, Place: "web", Detail: "/etc/more.conf", Body: value})
	search()
	f.setting("secondApprover", true)
	var coarse secrets.Exposures
	body := f.call(f.admin, "GET", "/api/secret-exposures", nil, 200)
	f.decode(body, &coarse)
	files := 0
	for _, e := range coarse.Items {
		if !e.Coarse || !e.Bound && e.Detail != "" || !e.SeenAt.Equal(e.SeenAt.Truncate(24*time.Hour)) || !e.FirstSeen.Equal(e.FirstSeen.Truncate(24*time.Hour)) {
			t.Errorf("tells too much: %+v", e)
		}
		if e.Kind == "file" {
			files++
		}
	}
	if len(coarse.Items) != 7 || files != 1 {
		t.Errorf("%d rows, %d for the files: %s", len(coarse.Items), files, body)
	}
	if report := f.call(f.admin, "GET", "/api/secret-reports/exceptions?format=csv", nil, 200); strings.Contains(string(report), "app.conf") || !strings.Contains(string(report), "found outside") {
		t.Errorf("the report: %s", report)
	}
	f.exec(`UPDATE settings SET value=jsonb_set(value,'{secondApprover}','false') WHERE key='secrets'`)
	f.exec(`DELETE FROM secret_exposures WHERE kind='log'`)

	// The files that name a secret are among what uses it. A plugin's
	// settings are too.
	credential := "0b8f3f0e-3c1c-4f0c-9a6a-2f0b8a7f6c11"
	f.exec(`INSERT INTO connection_resources(id,workspace_id,name,type,value) VALUES($1::uuid,(SELECT id FROM workspaces ORDER BY created_at LIMIT 1),'shop-db','postgresql','{}')`, credential)
	f.exec(`INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by,connection) VALUES('example','1','local','upload','','{"name":"Example Plugin"}','','','','test',$1)`, f.vault.Seal(`{"token":"$var:APP_DB_PASSWORD"}`))
	texts = append(texts, secrets.Text{Kind: "git", Place: "infra", Detail: "prod/app.conf", Body: "password=${secret:APP_DB_PASSWORD}\ntoken=$var:OTHER\nname=$var:NOBODY\ndb=$res:shop-db\n"})
	search()
	uses := func(id string) string {
		t.Helper()
		if err := f.app.Secrets.Scan(f.ctx); err != nil {
			t.Fatal(err)
		}
		var list string
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT COALESCE(string_agg(u.kind||' '||u.name,',' ORDER BY u.kind,u.name),'') FROM secret_usages u JOIN secret_inventory s ON s.id=u.secret_id WHERE s.id::text=$1 OR s.ref=$1`, id).Scan(&list); err != nil {
			t.Fatal(err)
		}
		return list
	}
	if got := uses(x.ID); got != "git_file infra/prod/app.conf,plugin Example Plugin" {
		t.Errorf("the first is used by %q", got)
	}
	if got := uses(y.ID); got != "git_file infra/prod/app.conf" {
		t.Errorf("the second is used by %q", got)
	}
	if got := uses(credential); got != "git_file infra/prod/app.conf" {
		t.Errorf("the Credential is used by %q", got)
	}
	// A place that could not be read keeps what was found there; one that
	// was read and is clean loses it.
	texts, skipped = texts[:0], []string{"infra"}
	kinds := map[string]bool{}
	for _, e := range search().Items {
		kinds[e.Kind] = true
	}
	if !kinds["git"] || kinds["env"] || kinds["file"] || !kinds["stack"] {
		t.Fatalf("after a partial search: %v", kinds)
	}
	if uses(y.ID) == "" {
		t.Error("a repository that was not read lost what it names")
	}
	skipped = skipped[:0]
	search()
	if got := uses(y.ID); got != "" {
		t.Errorf("a file that is gone still uses it: %q", got)
	}
	for _, role := range []string{"viewer", "operator"} {
		c := f.user("exposure-"+role, role)
		f.call(c, "GET", "/api/secret-exposures", nil, 403)
		f.call(c, "POST", "/api/secret-exposures/search", map[string]any{}, 403)
		f.call(c, "GET", "/api/secret-reports/reveals", nil, 403)
		f.call(c, "POST", "/api/secrets/export", map[string]any{}, 403)
		f.call(c, "POST", "/api/secrets/import", map[string]any{}, 403)
	}
	f.sweep()
	if n := f.count(`SELECT count(*) FROM secret_exposures e WHERE to_jsonb(e)::text LIKE '%'||$1||'%'`, value); n != 0 {
		t.Fatal("an exposure holds the value")
	}
}

// TestSecretsCheckText: a text is checked before it is saved. The answer
// says what and where, never the value, and a weak secret is not confirmed.
func TestSecretsCheckText(t *testing.T) {
	f := newSecretsFixture(t, "secretscheck")
	const value = "Vq7dTz4mRk9wXc2pLh6s"
	f.secret("APP_DB_PASSWORD", value)
	f.secret("WEAK", "changeme1234")
	writer := f.user("writer", "viewer")
	check := func(text string) (out []secrets.TextFinding) {
		t.Helper()
		body := f.call(writer, "POST", "/api/secret-check", map[string]any{"text": text}, 200)
		f.clean("the check", body)
		f.decode(body, &out)
		return out
	}
	// Somebody who may not see a secret does not make Core open them all.
	if got := check("The login is " + value); slices.ContainsFunc(got, func(x secrets.TextFinding) bool { return x.What == "A secret from the inventory" }) {
		t.Fatal("a viewer's check opened every secret")
	}
	f.call(f.admin, "POST", "/api/secret-check", map[string]any{"text": "x"}, 200)
	const later = "Zb5kWs8tGn3vQy6mHd2r"
	f.secret("LATER", later)
	if got := check("The login is " + later); slices.ContainsFunc(got, func(x secrets.TextFinding) bool { return x.What == "A secret from the inventory" }) {
		t.Fatal("a viewer's check read the secrets again")
	}
	if got := check("# How to\n\nThe login is " + value + ".\n"); len(got) == 0 || got[len(got)-1].Line != 3 || got[len(got)-1].What != "A secret from the inventory" {
		t.Fatalf("%+v", got)
	}
	if got := check("guess: changeme1234"); len(got) != 0 {
		t.Fatalf("a weak secret was confirmed: %+v", got)
	}
	if got := check("-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7\n-----END PRIVATE KEY-----"); len(got) == 0 {
		t.Fatal("a private key was not noticed")
	}
	if got := check("Nothing secret in here."); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	f.sweep()
}

// TestSecretsExportImport: an export opens only with its passphrase, a value
// in it is a reveal with everything that needs, and an import never
// replaces a value unless it is told to.
func TestSecretsExportImport(t *testing.T) {
	f := newSecretsFixture(t, "secretsexport")
	const value, second, pass = "Vq7dTz4mRk9wXc2pLh6s", "Hn8vBs3jWe5yQa7tUk2m", "a long enough passphrase"
	f.planted = append(f.planted, pass)
	x := f.secret("APP_DB_PASSWORD", value)
	y := f.secret("OTHER", second)
	const export, imp = "/api/secrets/export", "/api/secrets/import"
	in := map[string]any{"passphrase": pass, "reason": "Moving to a new install", "values": false}
	run := func(want int) (out secrets.Exported) {
		t.Helper()
		body := f.call(f.admin, "POST", export, in, want)
		f.clean("export", body)
		if want < 300 {
			f.decode(body, &out)
		}
		return out
	}
	in["passphrase"] = "short"
	run(400)
	in["passphrase"], in["reason"] = pass, ""
	run(400)
	in["reason"] = "Moving to a new install"
	f.exec(`UPDATE sessions SET authenticated_at=now()-interval '1 hour'`)
	run(403)
	f.exec(`UPDATE sessions SET authenticated_at=now()`)
	meta := run(200)
	if meta.State != "done" || meta.Count != 2 {
		t.Fatalf("%+v", meta)
	}
	in["values"] = true
	open := run(200)
	if n := f.count(`SELECT count(*) FROM secret_requests WHERE kind='reveal' AND state='done'`); n != 2 {
		t.Fatalf("%d reveals recorded for two exported values", n)
	}
	// With the second administrator on, an approval is for these secrets,
	// this person, once.
	var s secrets.SettingsView
	f.decode(f.call(f.admin, "GET", "/api/secrets/settings", nil, 200), &s)
	s.SecondApprover = true
	f.call(f.admin, "PUT", "/api/secrets/settings", s.Settings, 200)
	in["ids"] = []string{x.ID}
	if got := run(202); got.State != "waiting" || got.Bundle != nil {
		t.Fatalf("%+v", got)
	}
	f.approve(f.admin, "approve", 403)
	f.approve(f.other, "approve", 200)
	in["ids"] = []string{x.ID, y.ID}
	run(202)
	in["ids"] = []string{x.ID}
	if got := run(200); got.Count != 1 {
		t.Fatalf("%+v", got)
	}
	run(202)
	in["values"] = false
	run(200)

	read := func(b *secrets.Bundle, extra map[string]any, want int) (out secrets.Imported) {
		t.Helper()
		body := map[string]any{"bundle": b, "passphrase": pass}
		for k, v := range extra {
			body[k] = v
		}
		got := f.call(f.admin, "POST", imp, body, want)
		f.clean("import", got)
		if want < 300 {
			f.decode(got, &out)
		}
		return out
	}
	actions := func(i secrets.Imported) string {
		list := []string{}
		for _, x := range i.Items {
			list = append(list, x.Name+":"+x.Action)
		}
		return strings.Join(list, " ")
	}
	read(open.Bundle, map[string]any{"passphrase": "another long passphrase"}, 400)
	broken := *open.Bundle
	broken.Data = append([]byte{}, broken.Data...)
	broken.Data[20] ^= 1
	read(&broken, nil, 400)
	f.exec(`UPDATE secret_admin_requests SET state='expired'`)
	f.exec(`DELETE FROM stack_values WHERE name='OTHER'`)
	if err := f.app.Secrets.Scan(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE stack_values SET value=$1 WHERE name='APP_DB_PASSWORD'`, f.vault.Seal("changed-since-then-9d"))
	if got := actions(read(open.Bundle, nil, 200)); got != "APP_DB_PASSWORD:skip OTHER:create" {
		t.Fatal(got)
	}
	if n := f.count(`SELECT count(*) FROM stack_values WHERE name='OTHER'`); n != 0 {
		t.Fatal("the preview stored something")
	}
	if got := actions(read(meta.Bundle, nil, 200)); got != "APP_DB_PASSWORD:skip OTHER:skip" {
		t.Fatal(got)
	}
	read(open.Bundle, map[string]any{"apply": true}, 400)
	apply := map[string]any{"apply": true, "reason": "Moving to a new install"}
	stored := func(name string) string {
		t.Helper()
		var sealed string
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT value FROM stack_values WHERE name=$1`, name).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		v, _ := f.vault.Open(sealed)
		return v
	}
	// The file has another purpose and sensitivity than the secret has here
	// by now, the name of the owner alone, and no expiry.
	var admin string
	if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT id::text FROM users WHERE username='infra-admin'`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE secret_inventory SET owner='Platform Team',owner_kind='user',owner_ref=$1,purpose='The shop',sensitivity='critical',expires_on='2030-01-01' WHERE name='APP_DB_PASSWORD'`, admin)
	details := func() (out string) {
		t.Helper()
		if err := f.app.Auth.DB.QueryRow(f.ctx, `SELECT concat_ws('|',owner,owner_kind,owner_ref<>'',purpose,sensitivity,expires_on) FROM secret_inventory WHERE name='APP_DB_PASSWORD'`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := details()
	read(open.Bundle, apply, 200)
	if details() != before {
		t.Fatal("an import without replace changed the details of a secret: " + details())
	}
	if stored("OTHER") != second || stored("APP_DB_PASSWORD") != "changed-since-then-9d" {
		t.Fatal("the import did not create one and leave the other")
	}
	apply["replace"] = true
	read(open.Bundle, apply, 200)
	if stored("APP_DB_PASSWORD") != value {
		t.Fatal("the value was not replaced")
	}
	if got := details(); got != strings.NewReplacer("critical", x.Sensitivity, "The shop", "For tests").Replace(before) {
		t.Fatal("replacing cleared what the file does not say: " + got)
	}
	raw, _ := json.Marshal(open.Bundle)
	for _, name := range []string{"APP_DB_PASSWORD", "Moving"} {
		if strings.Contains(string(raw), name) {
			t.Fatal("the file shows metadata without its passphrase")
		}
	}
	f.sweep()
}

// TestSecretsReports: the auditor's reports count what happened and hold no
// value; the CSV cannot carry a formula.
func TestSecretsReports(t *testing.T) {
	f := newSecretsFixture(t, "secretsreports")
	x := f.secret("APP_DB_PASSWORD", "Vq7dTz4mRk9wXc2pLh6s")
	f.secret("OLD", "Hn8vBs3jWe5yQa7tUk2m")
	f.user("operator-1", "operator")
	f.call(f.admin, "POST", "/api/secrets/"+x.ID+"/access", map[string]any{"principalKind": "user", "principalId": f.id("operator-1"), "rights": []string{"bind"}, "appliesKind": "any", "reason": "=HYPERLINK(1)"}, 201)
	f.call(f.admin, "POST", "/api/secrets/"+x.ID+"/reveal", map[string]any{"reason": "Fixing the database"}, 200)
	f.exec(`UPDATE secret_inventory SET created_at=now()-interval '2 years',changed_at=now()-interval '2 years' WHERE name='OLD'`)
	report := func(kind string) (out secrets.Report) {
		t.Helper()
		body := f.call(f.admin, "GET", "/api/secret-reports/"+kind, nil, 200)
		f.clean(kind, body)
		f.decode(body, &out)
		for _, row := range out.Rows {
			if len(row) != len(out.Columns) {
				t.Fatalf("%s: %d cells in %d columns", kind, len(row), len(out.Columns))
			}
		}
		return out
	}
	fact := func(r secrets.Report, label string) int {
		for _, s := range r.Summary {
			if s.Label == label {
				return s.Value
			}
		}
		t.Fatalf("no %s in %+v", label, r.Summary)
		return 0
	}
	if r := report("rotation"); fact(r, "Overdue") != 1 || fact(r, "Compliant") != 1 || fact(r, "Without a Policy") != 2 {
		t.Fatalf("%+v", r)
	}
	if r := report("access"); fact(r, "Active") != 1 || fact(r, "Without an End") != 1 {
		t.Fatalf("%+v", r)
	}
	if r := report("reveals"); fact(r, "Values Shown") != 1 || fact(r, "Without a Second Administrator") != 1 || r.Rows[0][5] != "Fixing the database" {
		t.Fatalf("%+v", r)
	}
	if r := report("exceptions"); fact(r, "Warnings") == 0 {
		t.Fatalf("%+v", r)
	}
	csv := string(f.call(f.admin, "GET", "/api/secret-reports/access?format=csv", nil, 200))
	if !strings.Contains(csv, "'=HYPERLINK(1)") || strings.Contains(csv, ",=HYPERLINK") {
		t.Fatal(csv)
	}
	f.call(f.admin, "GET", "/api/secret-reports/other", nil, 404)
	f.call(f.admin, "GET", "/api/secret-reports/access?days=0", nil, 400)
}

// TestSecretsFlowStep: a Flow gets a secret's reference, never its value,
// and a rotation it asks for waits for somebody else unless the policy
// says it runs by itself.
func TestSecretsFlowStep(t *testing.T) {
	deno := os.Getenv("DENO_BIN")
	if deno == "" {
		t.Skip("DENO_BIN required")
	}
	f := newSecretsFixture(t, "secretsflow")
	f.app.Actions.APIBase, f.app.Actions.Deno, f.app.Actions.DenoDir = f.srv.URL, deno, t.TempDir()
	const value = "Vq7dTz4mRk9wXc2pLh6s"
	x := f.secret("APP_DB_PASSWORD", value)
	policy := map[string]any{"rotator": "generated", "everyDays": 30, "enabled": true, "approval": true, "batch": 1, "pauseSeconds": 0, "config": map[string]string{}}
	f.call(f.admin, "PUT", "/api/secrets/"+x.ID+"/rotation", policy, 200)
	node := func(id, name, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": name, "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	var flow struct {
		ID      string
		Version int
	}
	f.decode(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": "secret steps", "kind": "graph", "graph": map[string]any{
		"nodes": []any{node("start", "Start", "trigger.manual", nil), node("ref", "Name It", "wmi.secret", map[string]any{"operation": "reference", "name": "APP_DB_PASSWORD"}),
			node("turn", "Rotate It", "wmi.secret", map[string]any{"operation": "rotate", "name": "{{ $json.name }}", "reason": "Monthly job"})},
		"edges": []any{map[string]any{"id": "a", "source": "start", "sourceHandle": "main", "target": "ref"}, map[string]any{"id": "b", "source": "ref", "sourceHandle": "main", "target": "turn"}}}}, 200), &flow)
	f.decode(f.call(f.admin, "GET", "/api/flows/"+flow.ID, nil, 200), &flow)
	var run struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/flows/"+flow.ID+"/run", map[string]any{"version": flow.Version, "input": map[string]any{}}, 202), &run)
	var body []byte
	var state struct{ State string }
	for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		// There is no run until its job has started.
		res, err := f.admin.Get(f.srv.URL + "/api/flow-runs/" + run.ID)
		if err != nil {
			t.Fatal(err)
		}
		body, _ = io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 {
			continue
		}
		f.decode(body, &state)
		if state.State == "succeeded" || state.State == "failed" {
			break
		}
	}
	f.clean("the run", body)
	if state.State != "succeeded" || !strings.Contains(string(body), "awaiting_approval") {
		t.Fatal(string(body))
	}
	if n := f.count(`SELECT count(*) FROM secret_rotation_runs WHERE state='awaiting_approval' AND trigger='manual'`); n != 1 {
		t.Fatalf("%d rotations wait", n)
	}
	const at = "/api/secret-references/APP_DB_PASSWORD"
	if s := string(f.call(f.admin, "GET", at, nil, 200)); !strings.Contains(s, "$var:APP_DB_PASSWORD") {
		t.Fatal(s)
	}
	f.approve(f.admin, "approve", 403) // Not by whoever asked.
	// Without a right the secret cannot be told from one that is not there.
	op := f.user("operator-1", "operator")
	reason := map[string]any{"reason": "Monthly job"}
	f.call(op, "GET", at, nil, 404)
	f.call(op, "GET", "/api/secret-references/NOT_THERE", nil, 404)
	f.call(op, "POST", at+"/rotate", reason, 404)
	f.call(f.admin, "POST", "/api/secrets/"+x.ID+"/access", map[string]any{"principalKind": "user", "principalId": f.id("operator-1"), "rights": []string{"bind"}, "appliesKind": "any", "reason": "Deploys"}, 201)
	f.call(op, "GET", at, nil, 200)
	f.call(op, "POST", at+"/rotate", reason, 404)
	f.sweep()
}
