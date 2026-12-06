package stacks

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestAdoptedWorkingDirectories records the directory an adopted Git
// Stack's containers run from: when it is imported, and afterwards with
// Adopt Running Directories. It also keeps the last deploy records.
func TestAdoptedWorkingDirectories(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://test-agent' WHERE id=$1`, env); err != nil {
		t.Fatal(err)
	}
	m.GitRepository = func(context.Context, string) error { return nil }
	m.Environments.AgentTransport = engineTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"ApiVersion":"1.47"}`
		if strings.Contains(r.URL.Path, "containers/json") {
			body = `[{"Id":"p1","Names":["/pangolin-pangolin-1"],"State":"running","Labels":{"com.docker.compose.project":"pangolin","com.docker.compose.service":"pangolin","com.docker.compose.project.working_dir":"/etc/komodo/stacks/pangolin/deploy"}},
 {"Id":"b1","Names":["/blog-web-1"],"State":"running","Labels":{"com.docker.compose.project":"blog","com.docker.compose.service":"web","com.docker.compose.project.working_dir":"/etc/komodo/stacks/blog"}}]`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	git := func(run string) Configuration {
		return Configuration{Source: "git", Files: []ComposeFile{}, HostFiles: []string{}, Bindings: map[string]string{}, Arguments: map[string][]string{}, IgnoredServices: []string{},
			Git: &GitSource{RepositoryID: "0b6d3f0e-6f4e-4a52-9d55-8a3c1f0e2b11", RunDirectory: run, FilePaths: []string{"compose.yaml"}}}
	}
	save := func(name string, c Configuration, imported bool) string {
		var out map[string]any
		_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": name, "configuration": c, "import": imported}, 200), &out)
		return out["id"].(string)
	}
	// Importing a running Git Stack keeps the directory it runs from.
	pangolin := save("pangolin", git("deploy"), true)
	s, err := m.load(ctx, pangolin)
	if err != nil || s.Configuration.WorkingDirectory != "/etc/komodo/stacks/pangolin/deploy" {
		t.Fatalf("imported working directory %q %v", s.Configuration.WorkingDirectory, err)
	}
	// A Stack imported before keeps nothing until it is adopted.
	blog := save("blog", git(""), false)
	var rows []AdoptedDirectory
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks/working-directories", nil, 200), &rows)
	outcomes := map[string]AdoptedDirectory{}
	for _, r := range rows {
		outcomes[r.Name] = r
	}
	if outcomes["blog"].Outcome != "found" || outcomes["blog"].WorkingDirectory != "/etc/komodo/stacks/blog" || outcomes["pangolin"].Outcome != "unchanged" {
		t.Fatalf("preview %+v", rows)
	}
	if s, _ = m.load(ctx, blog); s.Configuration.WorkingDirectory != "" {
		t.Fatal("the preview changed the Stack")
	}
	// ids limits it to those Stacks (Deploy From Git asks about one).
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks/working-directories", map[string]any{"ids": []string{blog}}, 200), &rows)
	if len(rows) != 1 || rows[0].ID != blog || rows[0].Outcome != "found" {
		t.Fatalf("one Stack %+v", rows)
	}
	_ = json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks/working-directories", map[string]bool{"apply": true}, 200), &rows)
	if s, _ = m.load(ctx, blog); s.Configuration.WorkingDirectory != "/etc/komodo/stacks/blog" {
		t.Fatalf("adopted %+v", rows)
	}
	var audited int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='stack.working-directory' AND resource=$1`, blog).Scan(&audited)
	if audited != 1 {
		t.Fatalf("adoption audited %d times", audited)
	}

	// Deploy records: newest first, sealed, the last ten kept.
	c := git("deploy")
	c.EnvFile = "PASSWORD=hunter2\n"
	in := execution{StackID: pangolin, Options: &ExecutionOptions{Configuration: c}}
	for i := 0; i < KeptDeployments+2; i++ {
		capture := &configCapture{config: "services:\n  web:\n    image: nginx\n", found: i%2 == 1}
		m.recordDeployment(ctx, in, &GitCheckout{Commit: strings.Repeat(string(rune('a'+i)), 40), Branch: "main", Files: []string{"services: {web: {image: nginx}}\n"}, EnvFiles: []RecordFile{{Path: "deploy/common.env", Content: MaskEnv("TOKEN=x")}}}, capture)
	}
	records, err := m.Deployments(ctx, pangolin)
	if err != nil || len(records) != KeptDeployments {
		t.Fatalf("records %d %v", len(records), err)
	}
	newest := records[0]
	if newest.Commit != strings.Repeat("l", 40) || newest.Branch != "main" || !newest.Rendered || !strings.Contains(newest.Config, "image: nginx") ||
		len(newest.Files) != 1 || newest.Files[0].Path != "deploy/compose.yaml" || len(newest.Env) != 2 || strings.Contains(newest.Env[1].Content, "hunter2") {
		t.Fatalf("newest %+v", newest)
	}
	if records[1].Rendered || records[1].Config != "" || records[1].Files != nil {
		t.Fatalf("older records carry only their summary: %+v", records[1])
	}
	var sealed string
	_ = m.DB.QueryRow(ctx, `SELECT record FROM stack_deployments WHERE stack_id=$1 ORDER BY id DESC LIMIT 1`, pangolin).Scan(&sealed)
	if strings.Contains(sealed, "nginx") {
		t.Fatal("a deploy record is stored in plain text")
	}
}
