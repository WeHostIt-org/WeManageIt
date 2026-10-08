package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/imagebuild"
)

// TestAgentBuildHelperProcess stands in for docker on the agent.
func TestAgentBuildHelperProcess(t *testing.T) {
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 3 {
		return
	}
	log, rest := args[1], args[2:]
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	cwd, _ := os.Getwd()
	entries, _ := os.ReadDir(cwd)
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	fmt.Fprintf(f, "CMD %s\nCWD [%s]\n", strings.Join(rest, " "), strings.Join(names, " "))
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "DOCKER_HOST=") || strings.HasPrefix(e, "WMI_BUILD") {
			fmt.Fprintf(f, "ENV %s\n", e)
		}
		if dir, ok := strings.CutPrefix(e, "DOCKER_CONFIG="); ok {
			b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
			fmt.Fprintf(f, "CONFIG %s\n", b)
		}
	}
	f.Close()
	os.Exit(0)
}

// TestBuildsThroughAgent runs builds on a real enrolled agent: from an
// archive downloaded from Core, and from a context on the server.
func TestBuildsThroughAgent(t *testing.T) {
	log := filepath.Join(t.TempDir(), "docker.log")
	ctx, core, client, _ := startAgent(t)
	client.buildCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestAgentBuildHelperProcess", "--", log, name}, args...)...)
	}
	id := client.identity.ID
	spec, _ := json.Marshal(imagebuild.Spec{Context: "app", Dockerfile: "Dockerfile", Images: []string{"registry.example.org/app:1"}, Secrets: map[string]string{"token": "s3cret"}, Push: true})
	var tarball bytes.Buffer
	w := tar.NewWriter(&tarball)
	for name, body := range map[string]string{"app/Dockerfile": "FROM alpine\n", "app/main.go": "package main\n"} {
		w.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		w.Write([]byte(body))
	}
	w.Close()
	archive := filepath.Join(t.TempDir(), "source.tar")
	os.WriteFile(archive, tarball.Bytes(), 0600)
	config := []byte(`{"auths":{"registry.example.org":{"auth":"cm9ib3Q6eA=="}}}`)
	var out bytes.Buffer

	if err := core.Build(ctx, id, spec, config, archive, &out); err == nil || !strings.Contains(err.Error(), "-builds") {
		t.Fatalf("disabled builds: %v", err)
	}
	client.config.Builds = true
	if err := core.Build(ctx, id, spec, config, archive, &out); err != nil {
		t.Fatalf("build: %v\n%s", err, out.String())
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	for _, want := range []string{"CMD docker buildx build", "--tag registry.example.org/app:1", "--secret id=token,env=WMI_BUILD_SECRET_0 --push", "CWD [Dockerfile main.go]",
		"ENV DOCKER_HOST=unix://" + client.config.Socket, "ENV WMI_BUILD_SECRET_0=s3cret", `CONFIG {"auths":{"registry.example.org"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(out.String(), "Pushed registry.example.org/app:1") {
		t.Fatal(out.String())
	}

	// A context already on the server.
	os.Remove(log)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM alpine\n"), 0600)
	host, _ := json.Marshal(imagebuild.Spec{HostContext: true, Context: dir, Dockerfile: "Dockerfile", Images: []string{"local:dev"}})
	if err := core.Build(ctx, id, host, nil, "", &out); err != nil {
		t.Fatalf("host build: %v", err)
	}
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), " "+dir+"\n") || !strings.Contains(string(b), "--load") {
		t.Fatalf("host build log:\n%s", b)
	}
	// A host context with an archive, or a source without one, is refused.
	if err := core.Build(ctx, id, host, nil, archive, &out); err == nil {
		t.Fatal("host build with an archive accepted")
	}
	if err := core.Build(ctx, id, spec, nil, "", &out); err == nil {
		t.Fatal("source build without an archive accepted")
	}
}
