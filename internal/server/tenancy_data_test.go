package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/audit"
	"wemanageit/internal/tenancy"
)

// dataCovered names the routes TestTenantData tries, for
// TestTenancyOpenModules.
func (f tenancyFixture) dataCovered(cover func(...string), otto, vera *http.Client) {
	const copies = "/api/tenant/copies"
	cover("GET "+copies, "POST "+copies, "GET "+copies+"/{copy}/file", "DELETE "+copies+"/{copy}")
	for _, c := range []*http.Client{otto, vera} {
		f.expect(c, "GET", copies, nil, nil, 403, "")
		f.expect(c, "POST", copies, map[string]any{"kind": "full"}, nil, 403, "")
		f.expect(c, "GET", copies+"/00000000-0000-4000-8000-000000000001/file", nil, nil, 403, "")
		f.expect(c, "DELETE", copies+"/00000000-0000-4000-8000-000000000001", nil, nil, 403, "")
	}
}

// copyOf makes a copy at path, waits for it and downloads it.
func (f tenancyFixture) copyOf(c *http.Client, path string, body map[string]any) (tenancy.TenantCopy, []byte) {
	f.t.Helper()
	var made tenancy.TenantCopy
	f.decode(f.expect(c, "POST", path, body, nil, 202, ""), &made)
	for end := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		var all []tenancy.TenantCopy
		f.decode(f.expect(c, "GET", path, nil, nil, 200, ""), &all)
		for _, x := range all {
			if x.ID == made.ID && x.Status == "ready" {
				return x, f.expect(c, "GET", path+"/"+x.ID+"/file", nil, nil, 200, "")
			} else if x.ID == made.ID && x.Status == "failed" {
				f.t.Fatalf("copy: %+v", x)
			}
		}
		if time.Now().After(end) {
			f.t.Fatal("the copy was not ready")
		}
	}
}

func unzip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, x := range z.File {
		r, err := x.Open()
		if err != nil {
			t.Fatal(err)
		}
		all, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[x.Name] = string(all)
	}
	return out
}

func signedManifest(t *testing.T, files map[string]string) tenancy.Manifest {
	t.Helper()
	var s tenancy.Signature
	if err := json.Unmarshal([]byte(files["signature.json"]), &s); err != nil {
		t.Fatal(err)
	}
	if !tenancy.VerifySigned([]byte(files["manifest.json"]), s) || tenancy.VerifySigned([]byte(files["manifest.json"]+" "), s) {
		t.Fatal("the signature does not cover the manifest")
	}
	var m tenancy.Manifest
	if err := json.Unmarshal([]byte(files["manifest.json"]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// upload sends a file to be checked.
func (f tenancyFixture) upload(c *http.Client, b []byte, status int, part string) (out tenancy.ImportCheck) {
	f.t.Helper()
	req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/api/tenancy/imports", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Origin", f.srv.URL)
	res, err := c.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(res.Body)
	if res.StatusCode != status || !strings.Contains(string(got), part) {
		f.t.Fatalf("upload: %d %s", res.StatusCode, got)
	}
	_ = json.Unmarshal(got, &out)
	return out
}

// TestTenantData covers a tenant's data as a whole: its health, signed
// copies without secrets or anybody else's data, a new tenant made of one,
// and an erasure that leaves nothing and proves it.
func TestTenantData(t *testing.T) {
	f, alpha, bravo, ann, ben := ownServersFixture(t, "tenantdata")
	db := f.app.Auth.DB
	otto := f.join(ann, "operator", "otto")
	path := func(id int64, rest string) string { return fmt.Sprintf("/api/tenants/%d/%s", id, rest) }
	scan := func(dest any, sql string, args ...any) {
		t.Helper()
		if err := db.QueryRow(f.ctx, sql, args...).Scan(dest); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(f.ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	// One of everything in both tenants.
	type made struct{ space, page string }
	fill := func(c *http.Client, words string) (out made) {
		space, page := f.docsSpace(c, "handbook", "internal", words)
		out = made{space, page.ID}
		f.expect(c, "POST", "/api/docs/pages", map[string]any{"spaceId": space, "parentId": page.ID, "title": words + " child", "body": "See [the page](/docs/" + page.ID + ")."}, nil, 201, "")
		f.expect(c, "POST", "/api/docs/pages/"+page.ID+"/comments", map[string]any{"body": words + " remark"}, nil, 201, "")
		f.attach(c, page.ID, "notes.txt", []byte(words+" attached"), 201)
		f.runFlow(c, f.saveFlow(c, "Nightly", flowGraph(flowNode("start", "trigger.manual", nil), flowNode("say", "core.code", map[string]any{"code": "return {said: '" + words + "'};"}))))
		var book struct {
			ID      string
			Version int
		}
		f.decode(f.expect(c, "POST", "/api/runbooks", map[string]any{"name": "Restart", "draft": map[string]any{"steps": []map[string]any{{"id": "look", "kind": "instruction", "title": words}}}}, nil, 201, ""), &book)
		f.expect(c, "POST", "/api/runbooks/"+book.ID+"/publish", map[string]any{"version": book.Version}, nil, 200, "")
		f.setUpOnCall(c, words)
		f.expect(c, "POST", "/api/tenant/secrets", map[string]any{"name": "DB_PASSWORD", "value": words + "-hidden-value"}, nil, 201, "")
		f.expect(c, "POST", statusPath+"/services", map[string]any{"name": words + " shop", "address": "https://" + words + ".example.org"}, nil, 200, "")
		return out
	}
	mine := fill(ann, "alphawords")
	fill(ben, "bravowords")
	f.app.Auth.DB.Exec(f.ctx, `UPDATE users SET email=username||'@example.org' WHERE username IN ('ann','otto','ben')`)
	owned := func(id int64) (n int64) {
		t.Helper()
		scan(&n, `SELECT (SELECT count(*) FROM docs_pages WHERE tenant_id=$1)+(SELECT count(*) FROM flows WHERE tenant_id=$1)+(SELECT count(*) FROM jobs WHERE tenant_id=$1)+(SELECT count(*) FROM incidents WHERE tenant_id=$1)+(SELECT count(*) FROM tenant_secrets WHERE tenant_id=$1)`, id)
		return n
	}
	bravoHas := owned(bravo)

	// Health: what takes points off, and nothing for other tenants' staff.
	var h tenancy.Health
	f.decode(f.expect(f.admin, "GET", path(alpha, "health"), nil, nil, 200, ""), &h)
	texts := fmt.Sprint(h.Findings)
	if h.Score >= 100 || h.Score <= 0 || !strings.Contains(texts, "2 of 2 members have no second factor") || !strings.Contains(texts, "Only one member is an Owner") || !strings.Contains(texts, "1 incident is open") {
		t.Fatalf("health %+v", h)
	}
	exec(`UPDATE tenant_members SET role='owner' WHERE tenant_id=$1`, alpha)
	var again tenancy.Health
	f.decode(f.expect(f.admin, "GET", path(alpha, "health"), nil, nil, 200, ""), &again)
	if !again.CheckedAt.Equal(h.CheckedAt) {
		t.Fatal("health was worked out again within the hour")
	}
	f.decode(f.expect(f.admin, "GET", path(alpha, "health?now=1"), nil, nil, 200, ""), &again)
	if again.Score != h.Score+5 {
		t.Fatalf("a second Owner gave %d after %d", again.Score, h.Score)
	}
	exec(`UPDATE tenant_members m SET role='operator' FROM users u WHERE u.id=m.user_id AND u.username='otto' AND m.tenant_id=$1`, alpha)
	f.expect(ann, "GET", path(alpha, "health"), nil, nil, 404, "")

	// The Activity: for Owners and Admins, signed, only its own.
	const own = "/api/tenant/copies"
	today := time.Now().UTC().Format(time.DateOnly)
	f.dataCovered(func(...string) {}, otto, f.join(ann, "viewer", "vera"))
	ada := f.join(ann, "admin", "ada")
	f.expect(ada, "POST", own, map[string]any{"kind": "full"}, nil, 403, "Only a Tenant Owner can copy everything of the tenant")
	f.expect(ada, "POST", own, map[string]any{"kind": "activity", "from": today, "to": "2020-01-01"}, nil, 400, "")
	c, file := f.copyOf(ada, own, map[string]any{"kind": "activity", "from": today, "to": today})
	files := unzip(t, file)
	man := signedManifest(t, files)
	if c.Records == 0 || man.Records != c.Records || int64(strings.Count(files["activity.jsonl"], "\n")) != c.Records || !strings.Contains(files["activity.jsonl"], "tenancy.data.copy") || strings.Contains(files["activity.jsonl"], "bravowords") {
		t.Fatalf("activity copy %+v\n%s", c, files["activity.jsonl"])
	}
	f.expect(ben, "GET", own+"/"+c.ID+"/file", nil, nil, 404, "Copy not found")
	f.expect(ben, "DELETE", own+"/"+c.ID, nil, nil, 404, "Copy not found")
	f.expect(f.admin, "GET", path(bravo, "copies/"+c.ID+"/file"), nil, nil, 404, "Copy not found")

	// Everything: alpha's records and files, no secret and nothing of
	// bravo or the platform.
	full, file := f.copyOf(ann, own, map[string]any{"kind": "full"})
	f.expect(ada, "GET", own+"/"+full.ID+"/file", nil, nil, 404, "")
	files = unzip(t, file)
	man = signedManifest(t, files)
	whole := ""
	for _, x := range files {
		whole += x
	}
	for _, want := range []string{"alphawords page", "alphawords child", "alphawords remark", "alphawords attached", "alphawords-hidden", "bravowords", "ann@example.org", "DB_PASSWORD", "v2:"} {
		if has, should := strings.Contains(whole, want), want != "alphawords-hidden" && want != "bravowords" && want != "v2:"; has != should {
			t.Errorf("the full copy has %q: %v", want, has)
		}
	}
	for _, name := range []string{"tenant.yaml", "data/docs_pages.jsonl", "data/flows.jsonl", "data/runbooks.jsonl", "data/oncall_schedules.jsonl", "data/audit.jsonl", "data/members.jsonl"} {
		if files[name] == "" {
			t.Errorf("the full copy has no %s", name)
		}
	}
	if full.Files == 0 || full.Tables < 20 || len(man.Files) != len(files)-2 {
		t.Fatalf("full copy %+v with %d files", full, len(files))
	}
	f.says(ann, "GET", "/api/tenant/activity", nil, 200, "tenancy.data.download")

	// A file that was changed, or is something else, is refused.
	bad := bytes.Replace(append([]byte{}, file...), []byte("PK\x01\x02"), []byte("PK\x01\x03"), 1)
	f.upload(f.admin, bad, 400, "not a full export")
	f.upload(f.admin, []byte("not a zip"), 400, "not a complete zip file")
	forged := func(change func(name, content string) string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for name, content := range files {
			w, _ := z.Create(name)
			io.WriteString(w, change(name, content))
		}
		z.Close()
		return b.Bytes()
	}
	f.upload(f.admin, forged(func(name, x string) string {
		if name == "data/docs_pages.jsonl" {
			return strings.ReplaceAll(x, "alphawords", "evil")
		}
		return x
	}), 400, "is not what the manifest says")
	f.upload(f.admin, forged(func(name, x string) string {
		if name == "manifest.json" {
			return strings.ReplaceAll(x, `"alpha"`, `"other"`)
		}
		return x
	}), 400, "its signature does not fit")
	f.upload(ann, file, 404, "")

	// A new tenant of the file: members who are here join, the rest has new
	// IDs, and nothing runs or is public.
	check := f.upload(f.admin, file, 201, "")
	if check.Slug != "alpha" || check.Suggested != "alpha-2" || !check.Here || len(check.Secrets) != 1 || len(check.Members) != 4 {
		t.Fatalf("check %+v", check)
	}
	f.expect(f.admin, "POST", "/api/tenancy/imports/"+check.ID, map[string]any{"name": "Alpha", "slug": "alpha"}, nil, 409, "That slug is taken; choose another")
	var in tenancy.Imported
	f.decode(f.expect(f.admin, "POST", "/api/tenancy/imports/"+check.ID, map[string]any{"name": "Alpha Moved", "slug": "alpha-2"}, nil, 201, ""), &in)
	if in.Joined != 2 || len(in.Invited) != 2 || in.Skipped != 0 || len(in.Secrets) != 1 {
		t.Fatalf("import %+v", in)
	}
	f.expect(f.admin, "POST", "/api/tenancy/imports/"+check.ID, map[string]any{"name": "Again", "slug": "alpha-3"}, nil, 404, "")
	moved := in.Tenant.ID
	for table, want := range map[string]int64{"docs_spaces": 1, "docs_pages": 2, "docs_comments": 1, "docs_attachments": 1, "flows": 1, "runbooks": 1, "runbook_versions": 1, "oncall_schedules": 1, "oncall_layers": 1, "escalation_policies": 1, "jobs": 0, "schedules": 0, "audit": 1, "uptime_monitors": 1, "uptime_pages": 1, "uptime_page_monitors": 1, "tenant_secrets": 0} {
		var n int64
		scan(&n, `SELECT count(*) FROM `+table+` WHERE tenant_id=$1`, moved)
		if n != want {
			t.Errorf("%s: %d records, not %d", table, n, want)
		}
	}
	var ok bool
	scan(&ok, `SELECT NOT EXISTS(SELECT 1 FROM docs_pages a JOIN docs_pages b ON a.id=b.id AND a.tenant_id<>b.tenant_id) AND
 (SELECT c.parent_id=p.id AND strpos(c.body,p.id::text)>0 AND c.space_id=p.space_id FROM docs_pages c JOIN docs_pages p ON p.tenant_id=c.tenant_id AND p.parent_id IS NULL WHERE c.tenant_id=$1 AND c.parent_id IS NOT NULL)`, moved)
	if !ok {
		t.Error("the copied pages do not refer to each other")
	}
	scan(&ok, `SELECT workspace_id::text='00000000-0000-4000-9001-'||lpad(to_hex($1::bigint),12,'0') FROM flows WHERE tenant_id=$1`, moved)
	if !ok {
		t.Error("the copied Flow is not where the tenant's Flows are")
	}
	scan(&ok, `SELECT participants=ARRAY(SELECT id FROM users WHERE username='ann') FROM oncall_layers WHERE tenant_id=$1`, moved)
	if !ok {
		t.Error("the copied schedule lost its people")
	}
	visit := f.login("ann", "alpha-2", 200)
	f.expect(visit, "POST", "/api/tenancy/switch", map[string]any{"tenant": "alpha-2"}, nil, 200, "")
	f.says(visit, "GET", "/api/docs/spaces", nil, 200, "alphawords space")
	f.expect(visit, "GET", "/api/docs/pages/"+mine.page, nil, nil, 404, "")
	var list struct {
		Flows []struct{ ID string }
	}
	raw := f.expect(visit, "GET", "/api/flows", nil, nil, 200, "")
	if json.Unmarshal(raw, &list); !strings.Contains(string(raw), "Nightly") {
		t.Fatalf("flows %s", raw)
	}
	if owned(bravo) != bravoHas {
		t.Error("the import touched another tenant")
	}

	// Erasing waits for the archive, and the archive for its retention.
	var e tenancy.Erasure
	f.decode(f.expect(f.admin, "GET", path(alpha, "erasure"), nil, nil, 200, ""), &e)
	if e.Allowed || e.Records == 0 || !e.Key || e.Tables < 20 {
		t.Fatalf("erasure before %+v", e)
	}
	confirm := map[string]any{"confirm": "alpha"}
	f.expect(f.admin, "POST", path(alpha, "erasure"), confirm, nil, 409, "Archive the tenant first. Erasing also waits until its retention ends")
	f.expect(f.admin, "POST", path(alpha, "archive"), map[string]any{"confirm": "alpha", "retentionDays": 30}, nil, 200, "")
	f.expect(f.admin, "POST", path(alpha, "erasure"), confirm, nil, 409, "Its data is kept until its retention ends")
	exec(`UPDATE tenants SET retain_until=now()-interval '1 minute' WHERE id=$1`, alpha)
	f.expect(f.admin, "POST", path(alpha, "erasure"), map[string]any{"confirm": "bravo"}, nil, 400, "Type the tenant's slug to confirm")
	f.expect(ben, "POST", path(alpha, "erasure"), confirm, nil, 404, "")
	f.expect(f.admin, "POST", path(alpha, "erasure"), confirm, nil, 202, "")
	for end := time.Now().Add(time.Minute); e.Status != "done"; time.Sleep(200 * time.Millisecond) {
		f.decode(f.expect(f.admin, "GET", path(alpha, "erasure"), nil, nil, 200, ""), &e)
		if e.Status == "failed" || time.Now().After(end) {
			t.Fatalf("erasure %+v", e)
		}
	}
	if e.Report.LeftAfter != 0 || !e.Report.KeyDestroyed || e.Report.Records == 0 || e.Report.Activity == 0 {
		t.Fatalf("report %+v", e.Report)
	}
	var rep tenancy.ErasureReport
	f.decode(f.expect(f.admin, "GET", path(alpha, "erasure/report"), nil, nil, 200, ""), &rep)
	if !tenancy.VerifySigned([]byte(rep.Report), rep.Signature) || !strings.Contains(rep.Report, `"docs_pages"`) || strings.Contains(rep.Report, "alphawords") {
		t.Fatalf("signed report %+v", rep)
	}
	// Nothing of it is left in any table, by its number or by its words;
	// everybody else's data is as it was, and the audit trail still holds.
	rows, err := db.Query(f.ctx, `SELECT c.relname::text,EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='tenant_id' AND a.atttypid=20) FROM pg_class c WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		var has bool
		if err := rows.Scan(&name, &has); err != nil {
			t.Fatal(err)
		}
		tables[name] = has
	}
	rows.Close()
	for name, has := range tables {
		var n int64
		if has && name != "audit" && name != "tenant_erasures" {
			if scan(&n, `SELECT count(*) FROM "`+name+`" WHERE tenant_id=$1`, alpha); n > 0 {
				t.Errorf("%s has %d records of the erased tenant", name, n)
			}
		}
	}
	var n int64
	if scan(&n, `SELECT count(*) FROM audit WHERE tenant_id=$1 AND (actor<>'erased' OR resource<>'' OR details IS NOT NULL OR actor_id<>'')`, alpha); n > 0 {
		t.Errorf("%d entries of its Activity still have words", n)
	}
	var v audit.Verification
	f.decode(f.expect(f.admin, "GET", "/api/audit/verify", nil, nil, 200, ""), &v)
	if !v.OK {
		t.Errorf("the audit chain does not verify: %+v", v.Problems)
	}
	if owned(bravo) != bravoHas {
		t.Error("the erasure touched another tenant")
	}
	f.says(visit, "GET", "/api/docs/spaces", nil, 200, "alphawords space")
	f.expect(f.admin, "POST", path(alpha, "erasure"), confirm, nil, 409, "This tenant is being erased, or was already")
	f.expect(f.admin, "POST", path(alpha, "copies"), map[string]any{"kind": "full"}, nil, 409, "This tenant was erased; nothing of it is left to copy")
	f.expect(f.admin, "POST", "/api/tenants", map[string]any{"slug": "alpha", "name": "Someone else"}, nil, 409, "That slug is taken; choose another")
}
