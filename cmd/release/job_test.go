package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// releaseJobEnv is the environment for running parts of the release job:
// the test's own, minus anything release.env sets, so a variable only
// reaches a child process if the job passes it on.
func releaseJobEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "RELEASE", "RELEASE_REASON", "VERSION", "PREVIOUS_VERSION", "BUMP", "VERSION_MAJOR", "VERSION_MINOR":
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

// TestReleaseJobPassesVersionToSigning runs the release job's script in
// .gitlab-ci.yml, from sourcing release.env through signing, with docker and
// the scripts stubbed, and checks that the signing script sees the version.
// Sourcing release.env sets shell variables only; the 1.19.0 release failed
// because they were not exported.
func TestReleaseJobPassesVersionToSigning(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh required")
	}
	raw, err := os.ReadFile("../../.gitlab-ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	var ci struct {
		Release struct {
			Script []string `yaml:"script"`
		} `yaml:"release"`
	}
	if err := yaml.Unmarshal(raw, &ci); err != nil {
		t.Fatal(err)
	}
	lines := ci.Release.Script
	start, end := -1, -1
	for i, l := range lines {
		if strings.TrimSpace(l) == ". release/release.env" {
			start = i
		}
		if strings.Contains(l, "scripts/release-sign.sh") {
			end = i
		}
	}
	if start < 0 || end < start {
		t.Fatalf("the release job no longer sources release/release.env before scripts/release-sign.sh:\n%s", strings.Join(lines, "\n"))
	}

	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// As plan writes it for a release (RELEASE_REASON is empty then).
	write("release/release.env", "RELEASE=true\nRELEASE_REASON=\nVERSION=1.19.0\nPREVIOUS_VERSION=1.18.2\nBUMP=minor\nVERSION_MAJOR=1\nVERSION_MINOR=1.19\n")
	write("bin/docker", "#!/bin/sh\ncat >/dev/null 2>&1 || true\n")
	write("bin/sleep", "#!/bin/sh\n")
	write("scripts/smoke-image.sh", "")
	write("scripts/release-sign.sh", "set -u\necho \"signing $VERSION $SERVER_IMAGE $AGENT_IMAGE\"\n")

	script := "set -e\n" + strings.Join(lines[start:end+1], "\n") + "\n"
	cmd := exec.Command(sh, "-c", script)
	cmd.Dir = dir
	cmd.Env = releaseJobEnv("PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SERVER_IMAGE=registry.example.org/wmi/server", "AGENT_IMAGE=registry.example.org/wmi/agent",
		"REGISTRY=registry.example.org", "CI_REGISTRY=registry.example.org", "IMAGE_PLATFORMS=linux/amd64,linux/arm64")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("release job: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "signing 1.19.0 registry.example.org/wmi/server registry.example.org/wmi/agent") {
		t.Fatalf("the signing script did not get the release version and images:\n%s", out)
	}
}

// TestReleaseSignNamesMissingVariable checks that the signing script stops
// before downloading anything and names a variable the job did not pass.
func TestReleaseSignNamesMissingVariable(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh required")
	}
	for _, missing := range []string{"VERSION", "SERVER_IMAGE", "AGENT_IMAGE"} {
		env := releaseJobEnv("COSIGN_PRIVATE_KEY=unused")
		for _, kv := range []string{"VERSION=1.19.0", "SERVER_IMAGE=registry.example.org/wmi/server", "AGENT_IMAGE=registry.example.org/wmi/agent"} {
			if !strings.HasPrefix(kv, missing+"=") {
				env = append(env, kv)
			}
		}
		var kept []string
		for _, kv := range env {
			if !strings.HasPrefix(kv, missing+"=") {
				kept = append(kept, kv)
			}
		}
		cmd := exec.Command(sh, "scripts/release-sign.sh", t.TempDir())
		cmd.Dir = "../.."
		cmd.Env = kept
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), missing) || strings.Contains(string(out), "cosign") {
			t.Fatalf("without %s: err %v, output:\n%s", missing, err, out)
		}
	}
}
