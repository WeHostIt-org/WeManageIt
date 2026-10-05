package git

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

func TestWebhookDeployUsesEventCommitAndProjectLock(t *testing.T) {
	m, h, u := fixture(t)
	ctx := context.Background()
	env := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'host','unix:///var/run/docker.sock')`, env); err != nil {
		t.Fatal(err)
	}
	r := repository("")
	r.EnvironmentID = env
	r.Project = "web"
	id := idFrom(request(t, h, u, "POST", "/api/git/repositories", r, 200))
	sha := strings.Repeat("e", 40)
	p, _, err := m.PrepareWebhook(ctx, id, "git.deploy", sha, "", u)
	if err != nil {
		t.Fatal(err)
	}
	if p.Resource != "compose:unix:///var/run/docker.sock:web" {
		t.Fatal(p.Resource)
	}
	var in execution
	json.Unmarshal(p.Payload, &in)
	if in.Repo.Commit != sha || !in.Deploy {
		t.Fatal(in)
	}
	m.fetch = func(ctx context.Context, r Repo, c Credential) (string, string, error) {
		if r.Commit != sha {
			t.Error("not pinned")
		}
		return sha, "services: {}", nil
	}
	deployed := false
	m.deploy = func(ctx context.Context, project, content string, e environments.Environment, tls *environments.TLSCredentials, out io.Writer) error {
		deployed = true
		if project != "web" || content != "services: {}" {
			t.Error("wrong deployment")
		}
		return nil
	}
	if err = m.execute(ctx, p.Payload, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !deployed {
		t.Fatal("not deployed")
	}
}
