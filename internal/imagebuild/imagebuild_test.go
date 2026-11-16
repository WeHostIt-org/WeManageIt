package imagebuild

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestHelperProcess stands in for docker and sh: it appends its arguments
// and docker-related environment to a log and fails when asked.
func TestHelperProcess(t *testing.T) {
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 3 {
		return
	}
	log, rest := args[1], args[2:]
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	fmt.Fprintf(f, "CMD %s\n", strings.Join(rest, " "))
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "WMI_") || strings.HasPrefix(e, "DOCKER_") {
			fmt.Fprintf(f, "ENV %s\n", e)
		}
	}
	f.Close()
	fmt.Println("step output")
	if strings.Contains(strings.Join(rest, " "), "fail-me") {
		os.Exit(3)
	}
	os.Exit(0)
}

func fake(log string) Command {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestHelperProcess", "--", log, name}, args...)...)
	}
}

func source(t *testing.T) string {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "app"), 0700)
	os.WriteFile(filepath.Join(dir, "app", "Dockerfile"), []byte("FROM alpine\n"), 0600)
	return dir
}

func TestBuildxPush(t *testing.T) {
	src, log := source(t), filepath.Join(t.TempDir(), "log")
	var out bytes.Buffer
	spec := Spec{Context: "app", Dockerfile: "Dockerfile", Args: map[string]string{"VERSION": "1.2"}, Secrets: map[string]string{"npm": "s3cret"},
		Labels: map[string]string{"team": "web"}, Flags: []string{"--platform=linux/amd64"}, PreBuild: "make assets",
		Images: []string{"registry.example.org/team/app:1.2", "registry.example.org/team/app:latest"}, Push: true}
	if err := Run(context.Background(), spec, src, append(BaseEnv(t.TempDir()), "DOCKER_HOST=unix:///x.sock"), fake(log), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	dir := filepath.Join(src, "app")
	for _, want := range []string{
		"CMD sh -c make assets",
		"CMD docker buildx build --progress plain --file " + filepath.Join(dir, "Dockerfile") + " --tag registry.example.org/team/app:1.2 --tag registry.example.org/team/app:latest --build-arg VERSION=1.2 --label team=web --secret id=npm,env=WMI_BUILD_SECRET_0 --push --platform=linux/amd64 " + dir,
		"ENV WMI_BUILD_SECRET_0=s3cret",
		"ENV DOCKER_HOST=unix:///x.sock",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "s3cret") != 1 || strings.Contains(out.String(), "s3cret") {
		t.Fatalf("secret leaked:\n%s\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "Pushed registry.example.org/team/app:1.2") {
		t.Fatal(out.String())
	}
}

func TestDockerBuilderInlineDockerfile(t *testing.T) {
	src, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	var out bytes.Buffer
	spec := Spec{Builder: "docker", Context: ".", DockerfileContent: "FROM busybox\n", Images: []string{"app:1", "app:latest"}, Push: true}
	if err := Run(context.Background(), spec, src, BaseEnv(t.TempDir()), fake(log), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	for _, want := range []string{"CMD docker build --progress plain --file ", "ENV DOCKER_BUILDKIT=1", "CMD docker push app:1", "CMD docker push app:latest"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "--push") || strings.Contains(got, "--load") || strings.Contains(got, filepath.Join(src, "Dockerfile")) {
		t.Fatalf("unexpected arguments:\n%s", got)
	}
}

// TestLegacyBuild is how builds run on Podman: docker build with BuildKit
// off, pushing each tag afterwards, and no build secrets.
func TestLegacyBuild(t *testing.T) {
	src, log := source(t), filepath.Join(t.TempDir(), "log")
	var out bytes.Buffer
	spec := Spec{Builder: "buildx", Legacy: true, Context: "app", Dockerfile: "Dockerfile", Images: []string{"app:1"}, Push: true}
	if err := Run(context.Background(), spec, src, BaseEnv(t.TempDir()), fake(log), &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	for _, want := range []string{"CMD docker build --file ", "ENV DOCKER_BUILDKIT=0", "CMD docker push app:1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "buildx") || strings.Contains(got, "--progress") || strings.Contains(got, "--push") {
		t.Fatalf("unexpected arguments:\n%s", got)
	}
	spec.Secrets = map[string]string{"npm": "x"}
	if err := Validate(spec); err == nil || !strings.Contains(err.Error(), "BuildKit") {
		t.Fatalf("legacy secrets: %v", err)
	}
}

func TestFailuresAndValidation(t *testing.T) {
	src := source(t)
	var out bytes.Buffer
	err := Run(context.Background(), Spec{Context: "app", Dockerfile: "Dockerfile", Flags: []string{"--target=fail-me"}, Images: []string{"app:1"}}, src, BaseEnv(t.TempDir()), fake(filepath.Join(t.TempDir(), "log")), &out)
	if err == nil || !strings.Contains(err.Error(), "The build failed: exit status 3") {
		t.Fatalf("failure: %v", err)
	}
	if err := Run(context.Background(), Spec{Context: "missing", Dockerfile: "Dockerfile", Images: []string{"app:1"}}, src, nil, fake("x"), &out); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing context: %v", err)
	}
	for _, bad := range []Spec{
		{Builder: "kaniko", Images: []string{"app:1"}},
		{Context: "../etc", Images: []string{"app:1"}},
		{Context: "app", Dockerfile: "/etc/passwd", Images: []string{"app:1"}},
		{HostContext: true, Context: "relative", Images: []string{"app:1"}},
		{Images: []string{"App:1"}},
		{Images: []string{"app"}},
		{Images: []string{"app:1"}, Flags: []string{"--push"}},
		{Images: []string{"app:1"}, Flags: []string{"--output=type=local,dest=/"}},
		{Images: []string{"app:1"}, Flags: []string{"not-a-flag"}},
		// Attached and combined short flags, host contexts and caches
		// (security record 17, I-3).
		{Images: []string{"app:1"}, Flags: []string{"-otype=local,dest=/"}},
		{Images: []string{"app:1"}, Flags: []string{"-qo"}},
		{Images: []string{"app:1"}, Flags: []string{"-fother.Dockerfile"}},
		{Images: []string{"app:1"}, Flags: []string{"--build-context=h=/"}},
		{Images: []string{"app:1"}, Flags: []string{"--cache-to=type=local,dest=/etc"}},
		{Images: []string{"app:1"}, Flags: []string{"--cache-from=type=local,src=/root"}},
		{Images: []string{"app:1"}, Flags: []string{"--ssh=default"}},
		{Images: []string{"app:1"}, Args: map[string]string{"BAD NAME": "x"}},
		{Images: []string{"app:1"}, Secrets: map[string]string{"id with space": "x"}},
		{Images: nil},
	} {
		if Validate(bad) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err := Validate(Spec{HostContext: true, Context: "/srv/app", Dockerfile: "Dockerfile", Images: []string{"localhost:5000/team/app:v1.0"}}); err != nil {
		t.Fatal(err)
	}
}
