package work

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestDevelopmentPage: a Git connection of Delivery Metrics feeds the
// projects connected to it, and a project's Development page shows what
// names issues the reader sees.
func TestDevelopmentPage(t *testing.T) {
	h := newHarness(t)
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	vault, err := platform.NewVault([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	h.m.Vault = vault
	source, other := platform.ID(), platform.ID()
	h.m.GitSources = func(context.Context) ([]GitSource, error) {
		return []GitSource{{ID: source, Name: "Main GitLab", Kind: "gitlab", Enabled: true}, {ID: other, Name: "CI", Kind: "generic", Enabled: true}}, nil
	}
	admin := h.person("ada", "admin", "")
	lead := h.person("lea", "operator", "")
	reader := h.person("rita", "viewer", "")
	stranger := h.person("sven", "operator", "")
	tenant2 := h.person("tina", "admin", "2")
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "software"}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}},
		{PrincipalKind: "user", PrincipalID: lead.id, Permissions: []string{"browse", "edit", "administer"}}}}, 200)
	typeID := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" {
			typeID = x.ID
		}
	}
	add := func(summary string) Issue {
		t.Helper()
		return decode[Issue](t, h.call(admin, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": typeID, "summary": summary}, 201))
	}
	a, b := add("First"), add("Secret")
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_security_levels(tenant_id,id,project_id,name) SELECT 1,gen_random_uuid(),$1,'Hidden'`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE work_issues SET security_id=(SELECT id FROM work_security_levels LIMIT 1) WHERE key=$1`, b.Key); err != nil {
		t.Fatal(err)
	}

	hooks, sources, page := "/api/work/projects/ONE/hooks", "/api/work/projects/ONE/git-sources", "/api/work/projects/ONE/development"
	if got := decode[[]GitSource](t, h.call(admin, "GET", sources, nil, 200)); len(got) != 1 || got[0].ID != source {
		t.Fatalf("sources %+v", got)
	}
	if got := decode[[]GitSource](t, h.call(lead, "GET", sources, nil, 200)); len(got) != 0 {
		t.Fatalf("a project's administrator reads %+v", got)
	}
	h.call(reader, "GET", sources, nil, 403)
	h.call(lead, "POST", hooks, HookInput{Name: "x", SourceID: source, Enabled: true}, 403)
	h.call(admin, "POST", hooks, HookInput{Name: "x", SourceID: other, Enabled: true}, 400)
	if got := decode[Development](t, h.call(reader, "GET", page, nil, 200)); got.Connected || len(got.Items) != 0 {
		t.Fatalf("before %+v", got)
	}
	hook := decode[Hook](t, h.call(admin, "POST", hooks, HookInput{Name: "GitLab", SourceID: source, Enabled: true}, 201))
	if hook.Kind != "gitlab" || hook.SourceName != "Main GitLab" || hook.Secret != "" || hook.Endpoint != "" {
		t.Fatalf("hook %+v", hook)
	}
	h.call(admin, "POST", hooks, HookInput{Name: "Again", SourceID: source, Enabled: true}, 409)
	h.call(admin, "PUT", hooks+"/"+hook.ID, HookInput{Name: "GitLab", ActorID: hook.ActorID, Enabled: true, Rotate: true}, 400)

	send := func(id string, body map[string]any) {
		t.Helper()
		data, _ := json.Marshal(body)
		h.m.GitDelivery(h.ctx, source, "", id, data)
	}
	mr := func(iid int, title, action, repo string) map[string]any {
		return map[string]any{"object_kind": "merge_request", "object_attributes": map[string]any{"iid": iid, "title": title, "action": action, "source_branch": "x", "url": "https://git.example.com/" + repo + "/-/merge_requests/7"}}
	}
	send("1", mr(7, "Fix "+a.Key, "open", "app"))
	send("1", mr(7, "Changed "+a.Key, "close", "app")) // a repeat is taken once
	send("2", mr(7, "Hide "+b.Key, "open", "secret"))
	send("3", map[string]any{"object_kind": "deployment", "deployment_id": 9, "status": "success", "environment": "production", "ref": "main", "commit_title": "Ship " + a.Key, "deployable_url": "https://git.example.com/app/-/jobs/1"})
	h.m.GitDelivery(h.ctx, other, "", "4", []byte(`{}`))

	got := decode[Development](t, h.call(reader, "GET", page, nil, 200))
	if !got.Connected || got.Counts["merge_request"] != 1 || got.Counts["deployment"] != 1 || got.Counts["branch"] != 0 || len(got.Items) != 1 {
		t.Fatalf("reader %+v", got)
	}
	if x := got.Items[0]; x.State != "open" || x.Title != "!7 Fix "+a.Key || len(x.Issues) != 1 || x.Issues[0].Key != a.Key || x.Issues[0].StatusName == "" {
		t.Fatalf("entry %+v", x)
	}
	if len(got.Environments) != 1 || got.Environments[0].Name != "production" || !got.Environments[0].Succeeded {
		t.Fatalf("environments %+v", got.Environments)
	}
	if x := decode[Development](t, h.call(admin, "GET", page, nil, 200)); len(x.Items) != 2 {
		t.Fatalf("two repositories' merge request 7 are %d entries", len(x.Items))
	}
	if x := decode[Development](t, h.call(reader, "GET", page+"?kind=deployment", nil, 200)); len(x.Items) != 1 || x.Items[0].Environment != "production" || x.Items[0].State != "succeeded" {
		t.Fatalf("deployments %+v", x.Items)
	}
	for query, want := range map[string]int{"?state=merged": 0, "?state=open": 1, "?q=" + a.Key: 1, "?q=nothing": 0, "?q=fix": 1, "?offset=1": 0} {
		if x := decode[Development](t, h.call(reader, "GET", page+query, nil, 200)); len(x.Items) != want || x.Counts["merge_request"] != 1 {
			t.Fatalf("%s: %+v", query, x)
		}
	}
	// A merge later says how it stands now.
	send("5", mr(7, "Fix "+a.Key, "merge", "app"))
	if x := decode[Development](t, h.call(reader, "GET", page, nil, 200)); x.Items[0].State != "merged" {
		t.Fatalf("after the merge %+v", x.Items)
	}
	h.call(reader, "GET", page+"?kind=weather", nil, 400)
	h.call(stranger, "GET", page, nil, 404)
	h.call(tenant2, "GET", page, nil, 404)

	// One turned off takes nothing.
	h.call(lead, "PUT", hooks+"/"+hook.ID, HookInput{Name: "GitLab", ActorID: hook.ActorID}, 200)
	send("6", mr(8, "More "+a.Key, "open", "app"))
	if x := decode[Development](t, h.call(reader, "GET", page, nil, 200)); x.Connected || len(x.Items) != 1 {
		t.Fatalf("turned off %+v", x)
	}
}
