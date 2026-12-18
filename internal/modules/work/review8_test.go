package work

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// readyImport stores a job whose source was read, for the tests below.
func (h *harness) readyImport(admin person, projectKey, source string, d ImportData) ImportJob {
	h.t.Helper()
	p := decode[Project](h.t, h.call(admin, "GET", "/api/work/projects/"+projectKey, nil, 200))
	raw, _ := json.Marshal(d)
	id := platform.ID()
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_import_jobs(tenant_id,id,project_id,source,name,state,data,total,created_by,created_by_name)
 VALUES(1,$1,$2,$3,'test','ready',$4,$5,$6,$7)`, id, p.ID, source, raw, len(d.Issues), admin.id, admin.name); err != nil {
		h.t.Fatal(err)
	}
	return decode[ImportJob](h.t, h.call(admin, "GET", "/api/work/imports/"+id, nil, 200))
}

// ranImport checks a job with the mapping, runs it and waits for its end.
func (h *harness) ranImport(admin person, job ImportJob, mp ImportMapping) ImportJob {
	h.t.Helper()
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/check", mp, 200)
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/run", nil, 202)
	deadline := time.Now().Add(60 * time.Second)
	for {
		job = decode[ImportJob](h.t, h.call(admin, "GET", "/api/work/imports/"+job.ID, nil, 200))
		if job.State != "running" {
			return job
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("the run did not end: %+v", job)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestImportReviewParsing covers review items 1 and 10: reads stop when
// cancelled, wide headers are refused, deep documents are cut, transfer
// slots are bounded, and numbers are capped.
func TestImportReviewParsing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readExport(ctx, "jira_csv", []byte("Summary,Issue key\nA,ABC-1\n")); err == nil {
		t.Fatal("a cancelled read went on")
	}
	wide := strings.Repeat("c,", importColumns) + "Summary\nx\n"
	if _, err := readExport(context.Background(), "jira_csv", []byte(wide)); err == nil || !strings.Contains(importMessage(err), "columns") {
		t.Fatalf("a header of %d columns: %v", importColumns+1, err)
	}
	deep := strings.Repeat(`{"type":"p","content":[`, 5000) + `{"type":"text","text":"deep"}` + strings.Repeat("]}", 5000)
	start := time.Now()
	if s := adfText(json.RawMessage(deep)); strings.Contains(s, "deep") || time.Since(start) > 5*time.Second {
		t.Fatalf("a deep document was walked to the bottom (%s)", time.Since(start))
	}
	d := &ImportData{}
	d.addIssue(ImportIssue{Ref: "A-1", Summary: "Negative", Number: -5})
	d.addIssue(ImportIssue{Ref: "A-2", Summary: "Huge", Number: 1 << 41})
	if d.Issues[0].Number != 0 || d.Issues[1].Number != 0 {
		t.Fatalf("numbers not capped: %+v", d.Issues)
	}

	// With every transfer slot taken an upload is refused before its body
	// is read.
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SLO", Name: "Slots", Template: "software"}, 201)
	var held []func()
	for range cap(importSlots) {
		r, err := takeSlot(context.Background(), importSlots, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, r)
	}
	h.call(admin, "POST", "/api/work/imports/upload?source=jira_csv&project=SLO", []byte("Summary\nA\n"), 429)
	for _, r := range held {
		r()
	}
	var jobs int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_import_jobs`).Scan(&jobs)
	if jobs != 0 {
		t.Fatal("a refused upload made a job")
	}
}

// TestImportReviewRun covers items 3, 5 and 6: parents follow the
// hierarchy, a run holds a lease, a cancel stops a running import, and
// people are suggested by email but used only when chosen; comments carry
// the importer's name.
func TestImportReviewRun(t *testing.T) {
	h := newHarness(t)
	if _, err := h.m.DB.Exec(h.ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT ''`); err != nil {
		t.Fatal(err)
	}
	admin := h.person("ada", "admin", "")
	ann := h.person("ann", "operator", "")
	_, _ = h.m.DB.Exec(h.ctx, `UPDATE users SET email='ann@example.com' WHERE id::text=$1`, ann.id)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "RUN", Name: "Run", Template: "software"}, 201)

	now := time.Now()
	d := ImportData{Issues: []ImportIssue{
		{Ref: "S-1", Type: "Story", Summary: "Parent story", Created: now},
		{Ref: "S-2", Type: "Story", Summary: "Same level", Parent: "S-1", Created: now,
			Assignee: ImportUser{Ref: "ann.source", Email: "ann@example.com"},
			Comments: []ImportComment{{Author: ImportUser{Ref: "ann.source", Name: "Ann Source"}, Body: "Hello", Created: now}}},
		{Ref: "S-3", Type: "Story", Summary: "Missing parent", Parent: "S-404", Created: now,
			Assignee: ImportUser{Ref: "ann", Name: "ann"}},
	}}
	job := h.readyImport(admin, "RUN", "jira_json", d)
	job = decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/"+job.ID+"/check", ImportMapping{}, 200))
	var byEmail, byName ImportCount
	for _, u := range job.Report.Users {
		switch u.Ref {
		case "ann.source":
			byEmail = u
		case "ann":
			byName = u
		}
	}
	if byEmail.Suggested != ann.id || byEmail.MappedTo != "" || byName.Suggested != "" || job.Mapping.Users["ann.source"] != "" {
		t.Fatalf("suggestions: %+v / %+v / %+v", byEmail, byName, job.Mapping.Users)
	}
	// A live run holds its lease: a second run is refused.
	_, _ = h.m.DB.Exec(h.ctx, `UPDATE work_import_jobs SET state='running',lease='other',updated_at=now() WHERE id::text=$1`, job.ID)
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/run", nil, 409)
	_, _ = h.m.DB.Exec(h.ctx, `UPDATE work_import_jobs SET state='ready',lease='' WHERE id::text=$1`, job.ID)

	job = h.ranImport(admin, job, ImportMapping{Users: map[string]string{"ann.source": ann.id}})
	if job.State != "done" || job.Report.Created != 3 {
		t.Fatalf("the run: %+v", job)
	}
	problems := strings.Join(job.Report.Problems, "\n")
	if !strings.Contains(problems, "S-2: its parent S-1 was skipped") || !strings.Contains(problems, "S-3: its parent S-404 was not imported") {
		t.Fatalf("parent problems: %s", problems)
	}
	var parents int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_issues WHERE parent_id IS NOT NULL`).Scan(&parents)
	if parents != 0 {
		t.Fatal("a parent at the same level was kept")
	}
	var authorID, authorName string
	_ = h.m.DB.QueryRow(h.ctx, `SELECT author_id::text,author_name FROM work_comments`).Scan(&authorID, &authorName)
	if authorID != admin.id || authorName != "ann (imported by ada)" {
		t.Fatalf("the comment's author: %s %q", authorID, authorName)
	}

	// A cancel stops a running import; the closed job stays closed.
	var many ImportData
	for i := range 400 {
		many.Issues = append(many.Issues, ImportIssue{Ref: "M-" + strconv.Itoa(i+1), Type: "Task", Summary: "Many", Created: now})
	}
	big := h.readyImport(admin, "RUN", "jira_json", many)
	h.call(admin, "POST", "/api/work/imports/"+big.ID+"/check", ImportMapping{}, 200)
	h.call(admin, "POST", "/api/work/imports/"+big.ID+"/run", nil, 202)
	time.Sleep(200 * time.Millisecond)
	big = decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/"+big.ID+"/close", nil, 200))
	if big.State != "cancelled" {
		t.Fatalf("the cancel: %+v", big)
	}
	time.Sleep(2 * time.Second)
	var made int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_import_refs WHERE job_id::text=$1`, big.ID).Scan(&made)
	big = decode[ImportJob](t, h.call(admin, "GET", "/api/work/imports/"+big.ID, nil, 200))
	if big.State != "cancelled" || made >= 400 {
		t.Fatalf("the cancelled run went on: %+v, %d made", big, made)
	}
}

// TestImportReviewSweep covers item 4: tokens of stopped or ended jobs
// and source data older than the setting are dropped.
func TestImportReviewSweep(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SWP", Name: "Sweep", Template: "software"}, 201)
	stale := h.readyImport(admin, "SWP", "gitlab", ImportData{})
	old := h.readyImport(admin, "SWP", "jira_json", ImportData{})
	fresh := h.readyImport(admin, "SWP", "jira_json", ImportData{})
	_, _ = h.m.DB.Exec(h.ctx, `UPDATE work_import_jobs SET state='running',secret='sealed',lease='x',updated_at=now()-interval '1 hour' WHERE id::text=$1`, stale.ID)
	_, _ = h.m.DB.Exec(h.ctx, `UPDATE work_import_jobs SET state='done',secret='sealed',updated_at=now()-interval '20 days' WHERE id::text=$1`, old.ID)
	h.m.sweepImports(h.ctx)
	var state, secret string
	_ = h.m.DB.QueryRow(h.ctx, `SELECT state,secret FROM work_import_jobs WHERE id::text=$1`, stale.ID).Scan(&state, &secret)
	if state != "failed" || secret != "" {
		t.Fatalf("a stopped job: %s %q", state, secret)
	}
	var oldData, freshData []byte
	_ = h.m.DB.QueryRow(h.ctx, `SELECT secret,data FROM work_import_jobs WHERE id::text=$1`, old.ID).Scan(&secret, &oldData)
	_ = h.m.DB.QueryRow(h.ctx, `SELECT data FROM work_import_jobs WHERE id::text=$1`, fresh.ID).Scan(&freshData)
	if secret != "" || oldData != nil || freshData == nil {
		t.Fatalf("old data kept %v, token %q, fresh data dropped %v", oldData != nil, secret, freshData == nil)
	}
	body := string(h.call(admin, "POST", "/api/work/imports/"+old.ID+"/check", ImportMapping{}, 409))
	if !strings.Contains(body, "no longer keeps the source") {
		t.Fatalf("the check of a swept job: %s", body)
	}
	// The setting is bounded.
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	if s.ImportKeepDays != 14 {
		t.Fatalf("the default keep: %d", s.ImportKeepDays)
	}
	in := SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: 400, Version: s.Version}
	h.call(admin, "PUT", "/api/work/settings", in, 400)
}

// TestImportReviewGitLab covers items 2 and 9: addresses Core must not
// reach are refused, remote statuses are classes only, and an attachment
// over the size limit is linked, not copied.
func TestImportReviewGitLab(t *testing.T) {
	for _, c := range []struct {
		ip      string
		private bool
		want    bool
	}{
		{"127.0.0.1", true, false}, {"169.254.169.254", true, false}, {"::1", true, false}, {"0.0.0.0", true, false},
		{"10.0.0.5", false, false}, {"10.0.0.5", true, true}, {"192.168.1.2", false, false}, {"93.184.216.34", false, true},
	} {
		if got := importAddressAllowed(netip.MustParseAddr(c.ip), c.private); got != c.want {
			t.Errorf("%s (private %v): %v", c.ip, c.private, got)
		}
	}
	for _, code := range []int{401, 404, 418, 503} {
		if msg := importMessage(gitlabStatus(code)); strings.Contains(msg, "418") || strings.Contains(msg, "503") {
			t.Errorf("a status is echoed: %s", msg)
		}
	}

	h := newHarness(t)
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	h.m.Vault = vault
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "GLR", Name: "GitLab Review", Template: "software"}, 201)
	upload := "/uploads/0123456789abcdef0123456789abcdef/big.txt"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		var out any = []any{}
		switch {
		case strings.HasSuffix(p, "/issues"):
			out = []map[string]any{{"iid": 1, "title": "Big file", "description": "See [big](" + upload + ")", "state": "opened", "author": map[string]any{"username": "ada"}, "created_at": "2025-01-02T10:00:00Z"}}
		case strings.Contains(p, "/uploads/"):
			_, _ = w.Write([]byte(strings.Repeat("x", 2<<20)))
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	// Loopback is refused for real imports.
	job := decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/gitlab", ImportGitLabInput{ProjectID: "GLR", BaseURL: srv.URL, Path: "g/app", Token: "glpat-test", AllowPrivate: true}, 202))
	for job.State == "fetching" {
		time.Sleep(50 * time.Millisecond)
		job = decode[ImportJob](t, h.call(admin, "GET", "/api/work/imports/"+job.ID, nil, 200))
	}
	var secret string
	var private bool
	_ = h.m.DB.QueryRow(h.ctx, `SELECT secret,allow_private FROM work_import_jobs WHERE id::text=$1`, job.ID).Scan(&secret, &private)
	if job.State != "failed" || secret != "" || !private {
		t.Fatalf("a loopback read: %+v, token kept %v, private %v", job, secret != "", private)
	}
	var audited int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM audit WHERE action='work.import.create' AND details::text LIKE '%allowPrivate%'`).Scan(&audited)
	if audited == 0 {
		t.Fatal("the private address choice is not audited")
	}

	importDialLoopback = true
	defer func() { importDialLoopback = false }()
	s := decode[Settings](t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	in := SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: 1, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, Version: s.Version}
	h.call(admin, "PUT", "/api/work/settings", in, 200)
	job = decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/gitlab", ImportGitLabInput{ProjectID: "GLR", BaseURL: srv.URL, Path: "g/app", Token: "glpat-test"}, 202))
	for job.State == "fetching" {
		time.Sleep(50 * time.Millisecond)
		job = decode[ImportJob](t, h.call(admin, "GET", "/api/work/imports/"+job.ID, nil, 200))
	}
	job = h.ranImport(admin, job, ImportMapping{Attachments: true})
	if job.State != "done" || job.Report.Copied != 0 {
		t.Fatalf("an over-size file: %+v", job)
	}
	is := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/GLR-1", nil, 200))
	var files int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_attachments`).Scan(&files)
	if files != 0 || !strings.Contains(is.Description, "Attachments not copied:") {
		t.Fatalf("files %d, description %q", files, is.Description)
	}
}

// TestImportReviewResolveAndPanels covers items 7 and 8: resolve returns
// the first candidate the caller may browse; panels need a grant and the
// project switch, which is off for restricted projects by default.
func TestImportReviewResolveAndPanels(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	ann := h.person("ann", "operator", "")
	ty := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))[0].ID
	for _, k := range []string{"OPN", "HID"} {
		h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: k, Name: k, Template: "software"}, 201)
		h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: k, TypeID: ty, Summary: "One"}, 201)
	}
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPN/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPN/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "everyone", Permissions: []string{"browse"}}}}, 200)
	rules = decode[Rules](t, h.call(admin, "GET", "/api/work/projects/HID/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/HID/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{}}, 200)
	// Two imports kept the same old key; the newer one is hidden from Ann.
	for _, k := range []string{"OPN", "HID"} {
		job := h.readyImport(admin, k, "jira_json", ImportData{})
		if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_import_refs(tenant_id,job_id,project_id,source,ref,issue_id)
 SELECT 1,$1::uuid,p.id,'jira_json','OLD-1',i.id FROM work_projects p JOIN work_issues i ON i.project_id=p.id WHERE p.key=$2`, job.ID, k); err != nil {
			t.Fatal(err)
		}
	}
	if res := decode[ImportResolved](t, h.call(ann, "GET", "/api/work/imports/resolve?from=OLD-1", nil, 200)); res.Key != "OPN-1" {
		t.Fatalf("resolve: %+v", res)
	}

	// Panels.
	ran := 0
	h.m.IssuePanel = func(w http.ResponseWriter, r *http.Request, plugin, conn string, args map[string]any) {
		ran++
		platform.JSON(w, 200, map[string]any{})
	}
	h.call(ann, "POST", "/api/work/issues/OPN-1/plugin-panels/demo", IssuePanelInput{}, 403)
	if l := decode[IssuePanels](t, h.call(ann, "GET", "/api/work/issues/OPN-1/plugin-panels", nil, 200)); len(l.Plugins) != 0 {
		t.Fatalf("an ungranted panel is listed: %+v", l)
	}
	h.grantPanel(admin, "demo")
	h.call(ann, "POST", "/api/work/issues/OPN-1/plugin-panels/demo", IssuePanelInput{}, 200)
	h.call(ann, "POST", "/api/work/issues/OPN-1/plugin-panels/other", IssuePanelInput{}, 403)
	// A restricted project shows none until its administrator turns them on.
	if st := decode[PluginPanelsSetting](t, h.call(admin, "GET", "/api/work/projects/HID/plugin-panels", nil, 200)); st.Mode != "default" || st.Effective {
		t.Fatalf("a restricted project's switch: %+v", st)
	}
	h.call(admin, "POST", "/api/work/issues/HID-1/plugin-panels/demo", IssuePanelInput{}, 403)
	h.call(ann, "GET", "/api/work/projects/OPN/plugin-panels", nil, 403)
	h.call(admin, "PUT", "/api/work/projects/HID/plugin-panels", PluginPanelsSetting{Mode: "bad"}, 400)
	h.call(admin, "PUT", "/api/work/projects/HID/plugin-panels", PluginPanelsSetting{Mode: "on"}, 200)
	h.call(admin, "POST", "/api/work/issues/HID-1/plugin-panels/demo", IssuePanelInput{}, 200)
	h.call(admin, "PUT", "/api/work/projects/OPN/plugin-panels", PluginPanelsSetting{Mode: "off"}, 200)
	h.call(ann, "POST", "/api/work/issues/OPN-1/plugin-panels/demo", IssuePanelInput{}, 403)
	// The rate is per person and plugin.
	_, _ = h.m.DB.Exec(h.ctx, `INSERT INTO work_rate(tenant_id,user_id,kind,window_start,count) VALUES(1,$1,'issue-panel:demo',date_trunc('minute',now()),$2)
 ON CONFLICT(tenant_id,user_id,kind) DO UPDATE SET window_start=date_trunc('minute',now()),count=$2`, admin.id, issuePanelsPerMinute)
	h.call(admin, "POST", "/api/work/issues/HID-1/plugin-panels/demo", IssuePanelInput{}, 429)
	if ran != 2 {
		t.Fatalf("panels ran %d times", ran)
	}
}

// TestConfigYAMLReview covers item 11: groups go by name and people are
// stripped, any workflow of the name blocks a make, and a failed project
// import leaves nothing behind.
func TestConfigYAMLReview(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	group := platform.ID()
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO iam_groups(id,name) VALUES($1,'Release Managers')`, group); err != nil {
		t.Fatal(err)
	}
	wf := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Group Flow"}, 201))
	def := wf.Draft
	def.Transitions[0].Conditions = []Step{{Type: "who", Groups: []string{group}}}
	def.Transitions[0].Actions = []Step{{Type: "assign", To: admin.id}}
	wf = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: *def, Version: wf.Version}, 200))
	wf = decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 200))
	// An archived or draft workflow of another name still blocks it.
	h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Group Flow Two"}, 201)
	y := string(h.call(admin, "GET", "/api/work/workflows/"+wf.ID+"/yaml", nil, 200))
	if strings.Contains(y, group) || strings.Contains(y, admin.id) || !strings.Contains(y, "Release Managers") {
		t.Fatalf("the file: %s", y)
	}
	// A draft of the name blocks a make, so nothing is made half-way.
	h.call(admin, "POST", "/api/work/workflows/import", []byte(y), 409)
	h.call(admin, "POST", "/api/work/workflows/import", []byte(strings.Replace(y, "name: Group Flow", "name: Group Flow Two", 1)), 409)
	copy1 := strings.Replace(y, "name: Group Flow", "name: Group Flow Five", 1)
	made := decode[ConfigImportResult](t, h.call(admin, "POST", "/api/work/workflows/import", []byte(copy1), 201))
	var groups []string
	var raw []byte
	_ = h.m.DB.QueryRow(h.ctx, `SELECT draft FROM work_workflows WHERE name='Group Flow Five'`).Scan(&raw)
	var back Definition
	_ = json.Unmarshal(raw, &back)
	for _, tr := range back.Transitions {
		for _, c := range tr.Conditions {
			groups = append(groups, c.Groups...)
		}
	}
	if len(made.Workflows) != 1 || len(groups) != 1 || groups[0] != group {
		t.Fatalf("groups after import: %v (%+v)", groups, made)
	}
	h.call(admin, "POST", "/api/work/workflows/import", []byte(strings.Replace(copy1, "Group Flow Five", "Group Flow Three", 1)+"\n"), 201)
	unknown := strings.Replace(strings.Replace(y, "Release Managers", "Nobody Here", 1), "name: Group Flow", "name: Group Flow Four", 1)
	h.call(admin, "POST", "/api/work/workflows/import", []byte(unknown), 400)

	// A project import that fails after the project was made keeps nothing.
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SRC", Name: "Source", Template: "kanban"}, 201)
	py := string(h.call(admin, "GET", "/api/work/projects/SRC/config", nil, 200))
	bad := py + "components:\n  - name: " + strings.Repeat("x", 400) + "\n"
	if strings.Contains(py, "components:") {
		bad = strings.Replace(py, "components:", "components:\n  - name: "+strings.Repeat("x", 400), 1)
	}
	h.call(admin, "POST", "/api/work/projects/import?key=GONE", []byte(bad), 409)
	h.call(admin, "GET", "/api/work/projects/GONE", nil, 404)
	var left int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_projects WHERE key='GONE'`).Scan(&left)
	if left != 0 {
		t.Fatal("a failed project import left its project")
	}
}
