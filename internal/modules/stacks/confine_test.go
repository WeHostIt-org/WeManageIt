package stacks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// TestConfinedProjectFiles (Security 18, follow-up of 2026-11-17): an agent
// with -docker-restricted runs a project from its repository's files only
// when every Compose file it reads (given, included, extended, and the env
// files) is inside the project, and the configuration Compose resolves from
// them passes the restrictions. Anything it cannot check is refused.
func TestConfinedProjectFiles(t *testing.T) {
	modelFile := filepath.Join(t.TempDir(), "model.json")
	setModel := func(model string) {
		if err := os.WriteFile(modelFile, []byte(model), 0600); err != nil {
			t.Fatal(err)
		}
	}
	clean := `{"name":"site","services":{"web":{"image":"nginx","environment":{"A":"1"}},"db":{"image":"postgres"}}}`
	m := &Module{ProjectsDir: t.TempDir(), ConfineFiles: true, command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestResolvedHelper", "--", "--wmi-resolved-helper", modelFile}, args...)...)
	}}
	strict := environments.Security{DenyBindMounts: true, DenyPrivileged: true, DenyHostNamespaces: true, DenyDevices: true, DenyCapabilities: true}
	env := environments.Environment{Name: "This server (-docker-restricted)", Endpoint: "unix:///var/run/docker.sock", Security: strict}
	deploy := func(files map[string]string) (string, error) {
		var out jobs.Output
		err := m.ExecuteAgentTree(context.Background(), "deploy", "site", "app/compose.yaml", "c1", tarOf(t, files), nil, env, &out)
		return out.String(), err
	}
	base := map[string]string{
		"app/compose.yaml":      "include:\n  - db/compose.yaml\n  - path: [extra/one.yaml]\n    env_file: extra/extra.env\nservices:\n  web:\n    extends: {file: common.yaml, service: base}\n    env_file: [web.env, {path: optional.env, required: false}]\n",
		"app/db/compose.yaml":   "services:\n  db:\n    image: postgres\n    env_file: db.env\n",
		"app/db/db.env":         "POSTGRES_PASSWORD=x\n",
		"app/extra/one.yaml":    "services: {}\n",
		"app/extra/extra.env":   "B=2\n",
		"app/common.yaml":       "services:\n  base:\n    image: nginx\n",
		"app/web.env":           "A=1\n",
		"app/unrelated/x.yaml":  "include: [/etc/kubernetes/admin.conf]\n",
		"app/docs/readme.txt":   "not read",
		"app/extra/nested.yaml": "services: {}\n",
	}
	with := func(name, body string) map[string]string {
		files := map[string]string{}
		for k, v := range base {
			files[k] = v
		}
		files[name] = body
		return files
	}

	// Included, extended and env files inside the project: Compose runs.
	setModel(clean)
	out, err := deploy(base)
	if err != nil || !strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("confined project refused: %v\n%s", err, out)
	}
	// What Compose resolved from them is still checked.
	setModel(`{"name":"site","services":{"db":{"image":"postgres","privileged":true}}}`)
	out, err = deploy(base)
	if err == nil || !strings.Contains(err.Error(), "privileged") || strings.Contains(out, "COMPOSE RAN") {
		t.Fatalf("privileged included service: %v\n%s", err, out)
	}
	// A file Compose cannot render is refused.
	setModel("fail")
	if _, err = deploy(base); err == nil || !strings.Contains(err.Error(), "could not render") {
		t.Fatalf("unrenderable project: %v", err)
	}

	setModel(clean)
	for name, c := range map[string]struct{ file, body, want string }{
		"include outside":         {"app/db/compose.yaml", "include: [../../../../etc/kubernetes/admin.conf]\n", "outside the project"},
		"absolute include":        {"app/db/compose.yaml", "include: [/etc/kubernetes/admin.conf]\n", "outside the project"},
		"nested include outside":  {"app/extra/one.yaml", "include: [{path: ../../../x.yaml}]\n", "outside the project"},
		"extends outside":         {"app/common.yaml", "services:\n  base:\n    extends: {file: /etc/netplan/50.yaml, service: x}\n", "outside the project"},
		"env file outside":        {"app/db/compose.yaml", "services:\n  db:\n    image: postgres\n    env_file: /etc/shadow\n", "outside the project"},
		"long env file outside":   {"app/db/compose.yaml", "services:\n  db:\n    image: postgres\n    env_file: [{path: ../../../../../etc/shadow}]\n", "outside the project"},
		"label file outside":      {"app/db/compose.yaml", "services:\n  db:\n    image: postgres\n    label_file: /etc/shadow\n", "outside the project"},
		"include env outside":     {"app/compose.yaml", "include:\n  - path: db/compose.yaml\n    env_file: /etc/shadow\n", "outside the project"},
		"remote include":          {"app/compose.yaml", "include: [\"git@github.com:x/y.git\"]\n", "not in the repository"},
		"oci include":             {"app/compose.yaml", "include: [\"oci://registry/x\"]\n", "not in the repository"},
		"variable path":           {"app/compose.yaml", "include: [\"${DIR}/x.yaml\"]\n", "uses variables"},
		"missing include":         {"app/compose.yaml", "include: [nowhere.yaml]\n", "cannot be read"},
		"unreadable compose file": {"app/compose.yaml", "services: [\n", "could not be read"},
		"include of wrong shape":  {"app/compose.yaml", "include: {path: x}\n", "include that cannot be read"},
	} {
		out, err := deploy(with(c.file, c.body))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "-docker-restricted") || strings.Contains(out, "COMPOSE RAN") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}

	// Without ConfineFiles (Core's own engine, unrestricted agents) the
	// files are not followed.
	m.ConfineFiles = false
	if _, err = deploy(with("app/db/compose.yaml", "include: [/etc/kubernetes/admin.conf]\n")); err != nil {
		t.Fatalf("unconfined: %v", err)
	}
}

// TestConfinedLinks: a link in the repository may not lead out of the
// project, even through other links.
func TestConfinedLinks(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(project), "outside-"+filepath.Base(project)+".env")
	if err := os.WriteFile(outside, []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(outside)
	if err := os.Symlink(filepath.Join("..", "..", filepath.Base(outside)), filepath.Join(project, "app", "linked.env")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	compose := filepath.Join(project, "app", "compose.yaml")
	if err := os.WriteFile(compose, []byte("services:\n  web:\n    image: nginx\n    env_file: linked.env\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := confineProjectFiles(project, []string{"compose", "--file", compose})
	if err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("link out of the project: %v", err)
	}
	if err := os.WriteFile(compose, []byte("services:\n  web:\n    image: nginx\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := confineProjectFiles(project, []string{"compose", "--file", compose, "--env-file", filepath.Join(project, "app", "linked.env")}); err == nil {
		t.Fatal("--env-file through a link out of the project")
	}
	if err := confineProjectFiles(project, []string{"compose", "--file", filepath.Join(filepath.Dir(project), "x.yaml")}); err == nil {
		t.Fatal("--file outside the project")
	}
}
