package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestComposeTreeThroughAgent sends a commit's files to a real agent: it is
// refused without -projects, then synced into the projects directory, where
// Compose runs. Whether docker itself is installed here does not matter:
// the files are checked, not the deployment.
func TestComposeTreeThroughAgent(t *testing.T) {
	ctx, core, client, _ := startAgent(t)
	id := client.identity.ID
	f := filepath.Join(t.TempDir(), "commit.tar")
	os.WriteFile(f, archive(t,
		entry{name: "deploy/compose.yaml", body: "services:\n  web:\n    image: nginx\n    volumes: [./site.conf:/etc/site.conf]\n"},
		entry{name: "deploy/site.conf", body: "listen 80"},
	), 0600)
	var out bytes.Buffer
	err := core.ComposeTree(ctx, id, "validate", "site", "deploy/compose.yaml", strings.Repeat("c", 40), f, nil, nil, &out)
	if err == nil || !strings.Contains(err.Error(), "-projects") {
		t.Fatalf("disabled: %v", err)
	}
	projects := filepath.Join(t.TempDir(), "projects")
	client.config.Projects = projects
	out.Reset()
	_ = core.ComposeTree(ctx, id, "validate", "site", "deploy/compose.yaml", strings.Repeat("c", 40), f, []byte(`{"auths":{}}`), nil, &out)
	if !strings.Contains(out.String(), "Project files written to "+filepath.Join(projects, "site")) {
		t.Fatalf("output:\n%s", out.String())
	}
	if b, _ := os.ReadFile(filepath.Join(projects, "site", "deploy", "site.conf")); string(b) != "listen 80" {
		t.Fatalf("project file %q", b)
	}
	out.Reset()
	if err := core.ComposeTree(ctx, id, "validate", "../escape", "deploy/compose.yaml", "c", f, nil, nil, &out); err == nil || !strings.Contains(err.Error(), "Invalid Compose task") {
		t.Fatalf("project name: %v", err)
	}
	if err := core.ComposeTree(ctx, id, "validate", "site", "../../compose.yaml", "c", f, nil, nil, &out); err == nil || !strings.Contains(err.Error(), "Invalid Compose file path") {
		t.Fatalf("file path: %v", err)
	}
}
