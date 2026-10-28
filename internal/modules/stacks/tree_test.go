package stacks

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

// TestTreeComposeHelper stands in for docker: it prints its arguments and
// working directory, and the relative file the Compose file mounts.
func TestTreeComposeHelper(t *testing.T) {
	index := -1
	for i, arg := range os.Args {
		if arg == "--wmi-tree-helper" {
			index = i + 1
		}
	}
	if index < 0 {
		return
	}
	// The check for moved bind mounts lists and inspects the project's
	// containers: --wmi-fake-containers holds a docker inspect answer.
	fake := ""
	for _, arg := range os.Args {
		if v, ok := strings.CutPrefix(arg, "--wmi-fake-containers="); ok {
			fake = v
		}
	}
	switch os.Args[index] {
	case "ps":
		if fake != "" {
			fmt.Println("c1")
		}
		os.Exit(0)
	case "inspect":
		fmt.Print(fake)
		os.Exit(0)
	}
	// compose ... config --format json: a rendered configuration.
	if n := len(os.Args); n > 2 && os.Args[n-3] == "config" && os.Args[n-1] == "json" {
		fmt.Print(`{"name":"blog","services":{"web":{"image":"nginx:1.27","environment":{"PASSWORD":"hunter2","TAG":"2"},"labels":["tag=2"]}}}`)
		os.Exit(0)
	}
	cwd, _ := os.Getwd()
	b, _ := os.ReadFile(filepath.Join(cwd, "conf", "site.conf"))
	fmt.Printf("ARGS %s\nCWD %s\nCONF %s\n", strings.Join(os.Args[index:], "|"), cwd, b)
	os.Exit(0)
}

func tarOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, body := range files {
		w.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		w.Write([]byte(body))
	}
	w.Close()
	f := filepath.Join(t.TempDir(), "commit.tar")
	os.WriteFile(f, buf.Bytes(), 0600)
	return f
}

// TestRepositoryFiles deploys a commit with its files: Compose runs in a
// persistent project directory, files update in place, files deleted
// upstream go, and files the containers made stay.
func TestRepositoryFiles(t *testing.T) {
	projects := t.TempDir()
	m := &Module{ProjectsDir: projects, command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestTreeComposeHelper", "--", "--wmi-tree-helper"}, args...)...)
	}}
	compose := "services:\n  web:\n    image: nginx\n    volumes: [./conf/site.conf:/etc/nginx/conf.d/site.conf]\n"
	env := environments.Environment{ID: "env-1", Name: "lab", Endpoint: "unix:///var/run/docker.sock"}
	first := tarOf(t, map[string]string{"deploy/compose.yaml": compose, "deploy/conf/site.conf": "v1", "deploy/old.txt": "old", "README.md": "readme"})
	var out jobs.Output
	if err := m.ExecuteTree(context.Background(), "deploy", "site", compose, "deploy/compose.yaml", "aaaaaaaaaaaa1", first, env, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	dir := filepath.Join(projects, "env-1", "site")
	got := out.String()
	for _, want := range []string{"Project files written to " + dir, "--file|" + filepath.Join(dir, "deploy", "compose.yaml"), "CWD " + filepath.Join(dir, "deploy"), "CONF v1", "up|-d|--remove-orphans"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lacks %q:\n%s", want, got)
		}
	}
	// A container writes a file; the next commit changes one file and
	// deletes another.
	os.WriteFile(filepath.Join(dir, "deploy", "data.db"), []byte("state"), 0600)
	conf := filepath.Join(dir, "deploy", "conf", "site.conf")
	before, _ := os.Stat(conf)
	second := tarOf(t, map[string]string{"deploy/compose.yaml": compose, "deploy/conf/site.conf": "v2", "README.md": "readme"})
	out = jobs.Output{}
	if err := m.ExecuteTree(context.Background(), "deploy", "site", compose, "deploy/compose.yaml", "bbbbbbbbbbbb2", second, env, nil, &out); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), "updated from aaaaaaaaaaaa to bbbbbbbbbbbb (3 files, 1 removed)") || !strings.Contains(out.String(), "CONF v2") {
		t.Fatalf("update:\n%s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "deploy", "old.txt")); err == nil {
		t.Fatal("file deleted upstream kept")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "deploy", "data.db")); string(b) != "state" {
		t.Fatal("container file removed")
	}
	// Rewritten in place, so a bind mount of the file sees the change.
	if after, _ := os.Stat(conf); !os.SameFile(before, after) {
		t.Fatal("file replaced instead of rewritten")
	}

	// Refusals: no projects directory, a missing or escaping Compose file,
	// a remote engine, and restrictions using the project's .env.
	bad := []struct {
		m    *Module
		file string
		env  environments.Environment
		want string
	}{
		{&Module{command: m.command}, "deploy/compose.yaml", env, "-projects"},
		{m, "deploy/missing.yaml", env, "not a regular file"},
		{m, "../escape.yaml", env, "Invalid Compose file path"},
		{m, "deploy/compose.yaml", environments.Environment{ID: "e2", Endpoint: "https://remote:2376"}, "agent"},
	}
	for _, c := range bad {
		err := c.m.ExecuteTree(context.Background(), "deploy", "site", compose, c.file, "c", second, c.env, nil, &jobs.Output{})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.file, err)
		}
	}
	restricted := env
	restricted.Security = environments.Security{DenyBindMounts: true}
	variable := "services:\n  web:\n    image: nginx\n    volumes: [\"${DATA}:/data\"]\n"
	third := tarOf(t, map[string]string{"compose.yaml": variable, ".env": "DATA=/srv/data\n"})
	err := m.ExecuteTree(context.Background(), "deploy", "vars", variable, "compose.yaml", "c", third, restricted, nil, &jobs.Output{})
	if err == nil || !strings.Contains(err.Error(), "bind mounts") {
		t.Fatalf("restriction with .env: %v", err)
	}
}
