package work

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestImportReaders reads a small export of each file source.
func TestImportReaders(t *testing.T) {
	cases := map[string]string{
		"jira_csv": "Summary,Issue key,Issue id,Issue Type,Status,Status Category,Priority,Assignee,Reporter,Created,Due Date,Labels,Labels,Comment,Fix Version/s,Parent id,Custom field (Team)\n" +
			"Build it,ABC-7,10007,Story,In Progress,In Progress,High,Ann,Bob,2025-01-02 10:00,2025-02-01,one,two,\"2025-01-03 09:00;bob;Looks good\",1.0,10003,Blue\n" +
			"Epic,ABC-3,10003,Epic,Done,Done,Low,,Bob,2025-01-01 10:00,,,,,,,\n",
		"jira_json": `{"issues":[{"key":"ABC-1","fields":{"summary":"From JSON","issuetype":{"name":"Bug"},"status":{"name":"Done","statusCategory":{"key":"done"}},
 "description":{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello"}]}]},"customfield_100":{"value":"Red"},
 "comment":{"comments":[{"author":{"accountId":"a1","displayName":"Ann"},"body":"Hi","created":"2025-01-02T10:00:00.000+0000"}]}}}]}`,
		"jira_xml": `<rss><channel><title>Export</title><item><title>[ABC-2] From XML</title><link>https://jira.example.com/browse/ABC-2</link><key>ABC-2</key>
 <summary>From XML</summary><type>Task</type><status>Open</status><assignee username="ann">Ann</assignee><description>&lt;p&gt;Body&nbsp;text&lt;/p&gt;</description>
 <customfields><customfield><customfieldname>Team</customfieldname><customfieldvalues><customfieldvalue>Blue</customfieldvalue></customfieldvalues></customfield></customfields></item></channel></rss>`,
		"trello": `{"name":"Board","lists":[{"id":"l1","name":"Doing"}],"labels":[{"id":"g1","name":"urgent"}],"members":[{"id":"m1","username":"ann","fullName":"Ann"}],
 "cards":[{"id":"5f0000000000000000000001","idShort":4,"name":"A card","desc":"Text","idList":"l1","idLabels":["g1"],"idMembers":["m1"],"shortUrl":"https://trello.example.com/c/abc"}],
 "actions":[{"type":"commentCard","date":"2025-01-02T10:00:00Z","data":{"text":"A note","card":{"id":"5f0000000000000000000001"}},"memberCreator":{"username":"ann","fullName":"Ann"}}],
 "checklists":[{"idCard":"5f0000000000000000000001","name":"Steps","checkItems":[{"name":"First","state":"complete"}]}]}`,
		"linear_csv": "ID,Title,Description,Status,Priority,Assignee,Labels,Created,Cycle Name,Cycle Start,Cycle End,Estimate\n" +
			"ENG-5,From Linear,Body,Todo,Urgent,ann@example.com,\"a, b\",2025-01-02T10:00:00Z,Cycle 1,2025-01-01,2025-01-14,3\n",
		"github_json": `[{"number":9,"title":"From GitHub","body":"Body","state":"closed","html_url":"https://github.example.com/o/r/issues/9","labels":[{"name":"bug"}],
 "user":{"login":"bob"},"assignees":[{"login":"ann"}],"created_at":"2025-01-02T10:00:00Z","closed_at":"2025-01-05T10:00:00Z","milestone":{"title":"v1","due_on":"2025-03-01T00:00:00Z","state":"open"}},
 {"number":10,"title":"A pull request","pull_request":{"url":"x"}}]`,
	}
	for source, body := range cases {
		d, err := readExport(context.Background(), source, []byte(body))
		if err != nil {
			t.Fatalf("%s: %v", source, err)
		}
		x := d.Issues[0]
		if x.Summary == "" || x.Ref == "" {
			t.Fatalf("%s: %+v", source, x)
		}
		switch source {
		case "jira_csv":
			if len(d.Issues) != 2 || x.Number != 7 || len(x.Labels) != 2 || x.Parent != "ABC-3" || x.Fields["Team"] != "Blue" || len(x.Comments) != 1 || x.Comments[0].Body != "Looks good" || !d.Issues[1].Closed {
				t.Fatalf("jira csv: %+v", d.Issues)
			}
		case "jira_json":
			if !x.Closed || strings.TrimSpace(x.Description) != "Hello" || x.Fields["customfield_100"] != "Red" || x.Comments[0].Author.Name != "Ann" {
				t.Fatalf("jira json: %+v", x)
			}
		case "jira_xml":
			if x.Number != 2 || x.Assignee.Ref != "ann" || !strings.Contains(x.Description, "Body") || strings.Contains(x.Description, "<p>") || x.Fields["Team"] != "Blue" {
				t.Fatalf("jira xml: %+v", x)
			}
		case "trello":
			if x.Status != "Doing" || x.Labels[0] != "urgent" || x.Assignee.Ref != "ann" || len(x.Comments) != 1 || !strings.Contains(x.Description, "[x] First") {
				t.Fatalf("trello: %+v", x)
			}
		case "linear_csv":
			if x.Number != 5 || x.Assignee.Email != "ann@example.com" || len(x.Labels) != 2 || x.Milestone != "Cycle 1" || x.Fields["Estimate"] != "3" || d.Milestones[0].Due != "2025-01-14" {
				t.Fatalf("linear: %+v %+v", x, d.Milestones)
			}
		case "github_json":
			if len(d.Issues) != 1 || !x.Closed || x.Assignee.Ref != "ann" || x.Milestone != "v1" || d.Milestones[0].Due != "2025-03-01" {
				t.Fatalf("github: %+v", d.Issues)
			}
		}
	}
	for source, body := range map[string]string{"jira_csv": "", "jira_json": "{}", "trello": "[]", "linear_csv": "a,b\n1,2\n", "github_json": "{}", "jira_xml": "not xml"} {
		if _, err := readExport(context.Background(), source, []byte(body)); err == nil {
			t.Errorf("%s read a bad file", source)
		}
	}
	if importDay("1900-01-01") != "" || importDay("2025-02-30") != "" || importDay("2025-02-03T10:00:00Z") != "2025-02-03" {
		t.Error("importDay bounds")
	}
	if importURL("javascript:alert(1)") != "" || importURL("https://example.com/x") == "" {
		t.Error("importURL keeps only web addresses")
	}
}

// TestImportFlow uploads an export, checks it (the dry run), runs it, and
// resolves the old keys; only Work administrators import, and old keys
// resolve only for people who may browse the issue.
func TestImportFlow(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	ann := h.person("ann", "operator", "")
	outsider := h.person("sam", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "IMP", Name: "Imported", Template: "software", LeadID: lead.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/IMP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/IMP/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: ann.id, Permissions: []string{"browse"}},
	}}, 200)
	csv := "Summary,Issue key,Issue Type,Status,Status Category,Assignee,Reporter,Created,Comment,Fix Version/s,Parent,Custom field (Team)\n" +
		"Child <b>story</b>,ABC-2,Story,In Progress,In Progress,ann,bob,2025-01-02 10:00,\"2025-01-03 09:00;bob;Secret note\",1.0,ABC-1,Blue\n" +
		"Parent epic,ABC-1,Epic,Done,Done,,bob,2025-01-01 10:00,,,,\n"
	up := "/api/work/imports/upload?source=jira_csv&project=IMP&name=" + url.QueryEscape("export.csv")
	h.call(lead, "POST", up, []byte(csv), 403)
	h.call(admin, "POST", "/api/work/imports/upload?source=nope&project=IMP", []byte(csv), 400)
	// A file that is not an export is read in the background and fails
	// there, keeping nothing.
	if bad := h.uploaded(admin, "/api/work/imports/upload?source=jira_csv&project=IMP", "Summary\n"); bad.State != "failed" || bad.Message == "" {
		t.Fatalf("a bad file: %+v", bad)
	}
	job := h.uploaded(admin, up, csv)
	if job.State != "ready" || job.Total != 2 {
		t.Fatalf("the new job: %+v", job)
	}
	h.call(lead, "GET", "/api/work/imports/"+job.ID, nil, 403)
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/run", nil, 409)

	// The dry run maps only the people the administrator chose, and keeps
	// the numbers.
	job = decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/"+job.ID+"/check", ImportMapping{KeepNumbers: true, Users: map[string]string{"ann": ann.id}}, 200))
	if !job.Checked || job.Report.Issues != 2 || job.Report.Comments != 1 || !job.Report.KeepNumbers || job.Mapping.Users["ann"] != ann.id || job.Mapping.Users["bob"] != "" {
		t.Fatalf("the dry run: %+v", job)
	}
	if len(job.Report.Sample) != 2 || job.Report.Sample[0].Key != "IMP-2" {
		t.Fatalf("the sample: %+v", job.Report.Sample)
	}
	var count int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_issues`).Scan(&count)
	if count != 0 {
		t.Fatal("the dry run made issues")
	}

	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/run", nil, 202)
	deadline := time.Now().Add(30 * time.Second)
	for job.State != "done" && job.State != "failed" {
		if time.Now().After(deadline) {
			t.Fatalf("the import did not finish: %+v", job)
		}
		time.Sleep(100 * time.Millisecond)
		job = decode[ImportJob](t, h.call(admin, "GET", "/api/work/imports/"+job.ID, nil, 200))
	}
	if job.State != "done" || job.Report.Created != 2 {
		t.Fatalf("the run: %+v", job)
	}
	child := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/IMP-2", nil, 200))
	if child.Summary != "Child <b>story</b>" || child.AssigneeID != ann.id || child.Parent == nil || child.Parent.Key != "IMP-1" {
		t.Fatalf("the imported issue: %+v", child)
	}
	// Imported comments are internal, never shown to customers.
	if cs := decode[[]Comment](t, h.call(ann, "GET", "/api/work/issues/IMP-2/comments", nil, 200)); len(cs) != 1 || cs[0].Visibility != "internal" || cs[0].AuthorName != "bob (imported by ada)" {
		t.Fatalf("an imported comment is public: %+v", cs)
	}
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/run", nil, 409)

	// Old keys resolve for those who may browse.
	if res := decode[ImportResolved](t, h.call(ann, "GET", "/api/work/imports/resolve?from=abc-2", nil, 200)); res.Key != "IMP-2" {
		t.Fatalf("resolve: %+v", res)
	}
	h.call(outsider, "GET", "/api/work/imports/resolve?from=ABC-2", nil, 404)
	h.call(ann, "GET", "/api/work/imports/resolve?from=ABC-99", nil, 404)
	h.call(ann, "GET", "/api/work/imports/resolve?from=", nil, 400)

	// Closing a finished job drops its data; the issues stay.
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/close", nil, 200)
	var kept []byte
	_ = h.m.DB.QueryRow(h.ctx, `SELECT data FROM work_import_jobs WHERE id::text=$1`, job.ID).Scan(&kept)
	if kept != nil {
		t.Fatal("a closed job keeps its data")
	}
	h.call(admin, "GET", "/api/work/issues/IMP-1", nil, 200)

	// A second import into a project with issues cannot keep numbers.
	j2 := h.uploaded(admin, up, csv)
	j2 = decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/"+j2.ID+"/check", ImportMapping{KeepNumbers: true}, 200))
	if j2.Mapping.KeepNumbers || len(j2.Report.Problems) == 0 {
		t.Fatalf("numbers kept in a used project: %+v", j2.Report)
	}
	if list := decode[[]ImportJob](t, h.call(admin, "GET", "/api/work/imports", nil, 200)); len(list) != 3 {
		t.Fatalf("the list: %d", len(list))
	}
}

// TestImportGitLab reads a GitLab project through its API: the token is
// sent as a header, sealed while kept, and dropped when the import is
// done; uploads of allowed types are copied, merge requests linked.
func TestImportGitLab(t *testing.T) {
	h := newHarness(t)
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	h.m.Vault = vault
	importDialLoopback = true
	defer func() { importDialLoopback = false }()
	admin := h.person("ada", "admin", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "GLI", Name: "From GitLab", Template: "software"}, 201)
	upload := "/uploads/0123456789abcdef0123456789abcdef/notes.txt"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "glpat-test" {
			w.WriteHeader(401)
			return
		}
		p := r.URL.Path
		var out any = []any{}
		switch {
		case strings.HasSuffix(p, "/milestones"):
			out = []map[string]any{{"title": "M1", "due_date": "2025-03-01", "state": "active"}}
		case strings.HasSuffix(p, "/issues"):
			out = []map[string]any{{"iid": 3, "title": "From GitLab", "description": "See [notes](" + upload + ")", "state": "opened", "labels": []string{"bug"},
				"author": map[string]any{"username": "ada"}, "created_at": "2025-01-02T10:00:00Z", "web_url": srv.URL + "/group/app/-/issues/3", "milestone": map[string]any{"title": "M1"}}}
		case strings.HasSuffix(p, "/notes"):
			out = []map[string]any{{"body": "A note", "author": map[string]any{"username": "ada"}, "created_at": "2025-01-03T10:00:00Z"}, {"body": "changed the title", "system": true}}
		case strings.HasSuffix(p, "/related_merge_requests"):
			out = []map[string]any{{"iid": 8, "title": "Fix it", "web_url": srv.URL + "/group/app/-/merge_requests/8"}}
		case strings.Contains(p, "/uploads/"):
			_, _ = w.Write([]byte("plain notes"))
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	h.call(admin, "POST", "/api/work/imports/gitlab", ImportGitLabInput{ProjectID: "GLI", BaseURL: "ftp://x", Path: "group/app", Token: "glpat-test"}, 400)
	h.call(admin, "POST", "/api/work/imports/gitlab", ImportGitLabInput{ProjectID: "GLI", BaseURL: srv.URL, Path: "../etc", Token: "glpat-test"}, 400)
	job := decode[ImportJob](t, h.call(admin, "POST", "/api/work/imports/gitlab", ImportGitLabInput{ProjectID: "GLI", BaseURL: srv.URL, Path: "group/app", Token: "glpat-test"}, 202))
	wait := func(states ...string) {
		deadline := time.Now().Add(30 * time.Second)
		for !slicesContains(states, job.State) {
			if time.Now().After(deadline) {
				t.Fatalf("the job: %+v", job)
			}
			time.Sleep(100 * time.Millisecond)
			job = decode[ImportJob](t, h.call(admin, "GET", "/api/work/imports/"+job.ID, nil, 200))
		}
	}
	wait("ready", "failed")
	if job.State != "ready" || job.Total != 1 {
		t.Fatalf("the read: %+v", job)
	}
	var sealed string
	_ = h.m.DB.QueryRow(h.ctx, `SELECT secret FROM work_import_jobs WHERE id::text=$1`, job.ID).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "glpat-test") {
		t.Fatal("the token is not sealed")
	}
	if strings.Contains(string(h.call(admin, "GET", "/api/work/imports/"+job.ID, nil, 200)), "glpat") {
		t.Fatal("the job shows the token")
	}
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/check", ImportMapping{KeepNumbers: true, Attachments: true}, 200)
	h.call(admin, "POST", "/api/work/imports/"+job.ID+"/run", nil, 202)
	wait("done", "failed")
	if job.State != "done" || job.Report.Created != 1 || job.Report.Copied != 1 {
		t.Fatalf("the run: %+v", job)
	}
	is := decode[Issue](t, h.call(admin, "GET", "/api/work/issues/GLI-3", nil, 200))
	if len(is.Labels) != 1 || is.Labels[0] != "bug" {
		t.Fatalf("the issue: %+v", is)
	}
	var refs, files int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_refs WHERE kind='merge_request'`).Scan(&refs)
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_attachments`).Scan(&files)
	if refs != 1 || files != 1 {
		t.Fatalf("merge requests %d, files %d", refs, files)
	}
	_ = h.m.DB.QueryRow(h.ctx, `SELECT secret FROM work_import_jobs WHERE id::text=$1`, job.ID).Scan(&sealed)
	if sealed != "" {
		t.Fatal("a finished import keeps the token")
	}
	if res := decode[ImportResolved](t, h.call(admin, "GET", "/api/work/imports/resolve?from="+url.QueryEscape(srv.URL+"/group/app/-/issues/3"), nil, 200)); res.Key != "GLI-3" {
		t.Fatalf("resolve by address: %+v", res)
	}
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// TestIssuePanel runs a plugin's issue panel only for people who may
// browse the issue, and gives it no description or comments.
func TestIssuePanel(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	outsider := h.person("sam", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "PAN", Name: "Panels", Template: "software"}, 201)
	ty := decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200))[0].ID
	h.call(admin, "POST", "/api/work/issues", IssueInput{ProjectID: "PAN", TypeID: ty, Summary: "Visible", Description: "Private details", Labels: []string{"ops"}}, 201)
	h.call(admin, "POST", "/api/work/issues/PAN-1/plugin-panels/demo", IssuePanelInput{}, 404)
	var got map[string]any
	h.m.IssuePanel = func(w http.ResponseWriter, r *http.Request, plugin, conn string, args map[string]any) {
		got = args
		platform.JSON(w, 200, map[string]any{"result": []any{}})
	}
	h.call(outsider, "POST", "/api/work/issues/PAN-1/plugin-panels/demo", IssuePanelInput{}, 404)
	if got != nil {
		t.Fatal("a panel ran for someone who may not browse the issue")
	}
	h.grantPanel(admin, "demo")
	h.call(admin, "PUT", "/api/work/projects/PAN/plugin-panels", PluginPanelsSetting{Mode: "on"}, 200)
	h.call(admin, "POST", "/api/work/issues/PAN-1/plugin-panels/demo", IssuePanelInput{}, 200)
	if got["issueKey"] != "PAN-1" || got["projectKey"] != "PAN" || got["summary"] != "Visible" || got["description"] != nil {
		t.Fatalf("the panel's arguments: %+v", got)
	}
}

// TestConfigYAML exports a project and a workflow as YAML and imports
// them again: names, not IDs; webhook addresses left out; a check writes
// nothing; only administrators bring new workflows.
func TestConfigYAML(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SRC", Name: "Source", Template: "kanban", LeadID: lead.id}, 201)
	h.call(admin, "POST", "/api/work/projects/SRC/components", ComponentInput{Name: "API", Description: "The API"}, 201)
	wf := decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows", WorkflowInput{Name: "Review Flow"}, 201))
	def := wf.Draft
	def.Transitions[0].Actions = []Step{{Type: "webhook", URL: "https://hooks.example.com/secret-token"}}
	wf = decode[Workflow](t, h.call(admin, "PUT", "/api/work/workflows/"+wf.ID+"/draft", DraftInput{Definition: *def, Version: wf.Version}, 200))
	wf = decode[Workflow](t, h.call(admin, "POST", "/api/work/workflows/"+wf.ID+"/publish", PublishInput{Version: wf.Version}, 200))
	h.call(admin, "PUT", "/api/work/projects/SRC/workflows", ProjectWorkflows{Default: wf.ID}, 200)

	y := string(h.call(admin, "GET", "/api/work/workflows/"+wf.ID+"/yaml", nil, 200))
	if strings.Contains(y, "secret-token") || strings.Contains(y, wf.Definition.Initial) || !strings.Contains(y, "kind: workflow") {
		t.Fatalf("the workflow file: %s", y)
	}
	h.call(lead, "GET", "/api/work/projects/SRC/config", nil, 200)
	py := string(h.call(admin, "GET", "/api/work/projects/SRC/config", nil, 200))
	if !strings.Contains(py, "Review Flow") || !strings.Contains(py, "name: API") || strings.Contains(py, lead.id) {
		t.Fatalf("the project file: %s", py)
	}
	// A workflow of the same name is refused; renamed, it becomes a draft.
	h.call(admin, "POST", "/api/work/workflows/import", []byte(y), 409)
	renamed := []byte(strings.Replace(y, "name: Review Flow", "name: Review Flow Copy", 1))
	h.call(lead, "POST", "/api/work/workflows/import", renamed, 403)
	h.call(admin, "POST", "/api/work/workflows/import?check=true", renamed, 200)
	if n := len(decode[[]Workflow](t, h.call(admin, "GET", "/api/work/workflows", nil, 200))); n == 0 {
		t.Fatal("no workflows")
	}
	h.call(admin, "POST", "/api/work/workflows/import", []byte("kind: workflow\nversion: 1\nname: Bad\nstatuses: [Nowhere]\ntransitions: []\n"), 400)
	h.call(admin, "POST", "/api/work/workflows/import", []byte("kind: workflow\nversion: 1\nname: X\nsurprise: 1\n"), 400)
	made := decode[ConfigImportResult](t, h.call(admin, "POST", "/api/work/workflows/import", renamed, 201))
	if len(made.Workflows) != 1 {
		t.Fatalf("the import: %+v", made)
	}

	// A project from the file: a check writes nothing; the import reuses
	// the published workflow of the same name.
	res := decode[ConfigImportResult](t, h.call(lead, "POST", "/api/work/projects/import?check=true&key=DST", []byte(py), 200))
	if res.Project != "DST" || len(res.Reused) != 1 || len(res.Workflows) != 0 {
		t.Fatalf("the check: %+v", res)
	}
	h.call(admin, "GET", "/api/work/projects/DST", nil, 404)
	h.call(lead, "POST", "/api/work/projects/import?key=SRC", []byte(py), 409)
	res = decode[ConfigImportResult](t, h.call(lead, "POST", "/api/work/projects/import?key=DST&name=Copied", []byte(py), 201))
	if len(res.Reused) != 1 {
		t.Fatalf("the import: %+v", res)
	}
	if comps := decode[[]Component](t, h.call(admin, "GET", "/api/work/projects/DST/components", nil, 200)); len(comps) != 1 || comps[0].Name != "API" {
		t.Fatalf("components: %+v", comps)
	}
	if pw := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/DST/workflows", nil, 200)); pw.Default != wf.ID {
		t.Fatalf("workflows: %+v", pw)
	}
	// New workflows in a project file need an administrator.
	other := []byte(strings.ReplaceAll(py, "Review Flow", "Brand New Flow"))
	h.call(lead, "POST", "/api/work/projects/import?key=NEW1", other, 403)
	res = decode[ConfigImportResult](t, h.call(admin, "POST", "/api/work/projects/import?key=NEW2", other, 201))
	if len(res.Workflows) != 1 {
		t.Fatalf("a new workflow: %+v", res)
	}
	if pw := decode[ProjectWorkflows](t, h.call(admin, "GET", "/api/work/projects/NEW2/workflows", nil, 200)); pw.Default == wf.ID || pw.Default == "" {
		t.Fatalf("the new project's workflow: %+v", pw)
	}
}

// uploaded sends an export and waits until it is read.
func (h *harness) uploaded(p person, path, body string) ImportJob {
	h.t.Helper()
	job := decode[ImportJob](h.t, h.call(p, "POST", path, []byte(body), 202))
	deadline := time.Now().Add(30 * time.Second)
	for job.State == "fetching" {
		if time.Now().After(deadline) {
			h.t.Fatalf("the read did not finish: %+v", job)
		}
		time.Sleep(50 * time.Millisecond)
		job = decode[ImportJob](h.t, h.call(p, "GET", "/api/work/imports/"+job.ID, nil, 200))
	}
	return job
}

// grantPanel lets a plugin show a panel on Work issues.
func (h *harness) grantPanel(admin person, plugin string) {
	h.t.Helper()
	s := decode[Settings](h.t, h.call(admin, "GET", "/api/work/settings", nil, 200))
	in := SettingsInput{CreateRole: s.CreateRole, MaxAttachmentMb: s.MaxAttachmentMb, AttachmentTypes: s.AttachmentTypes, MaxLevel: s.MaxLevel,
		AbsenceVisibility: s.AbsenceVisibility, ImportKeepDays: s.ImportKeepDays, PanelPlugins: append(s.PanelPlugins, plugin), Version: s.Version}
	h.call(admin, "PUT", "/api/work/settings", in, 200)
}
