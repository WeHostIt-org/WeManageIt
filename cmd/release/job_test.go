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
	write("scripts/release-desktop.sh", "set -u\necho \"desktop $VERSION\"\n")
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
	// The desktop section is written before signing, which includes it.
	if i, j := strings.Index(string(out), "desktop 1.19.0"), strings.Index(string(out), "signing 1.19.0"); i < 0 || i > j {
		t.Fatalf("scripts/release-desktop.sh did not run with the version before signing:\n%s", out)
	}
}

// TestReleaseDesktopSection runs scripts/release-desktop.sh with curl
// stubbed: it uploads each platform's installer and writes the desktop
// section that signing includes, and writes none without installers.
func TestReleaseDesktopSection(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh required")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum required")
	}
	raw, err := os.ReadFile("../../desktop/Cargo.toml")
	if err != nil {
		t.Fatal(err)
	}
	app := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "version") {
			app = strings.Trim(strings.TrimSpace(strings.SplitN(line, "=", 2)[1]), `"`)
			break
		}
	}
	root, _ := filepath.Abs("../..")
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// curl records its arguments, minus the token's header file.
	write("bin/curl", "#!/bin/sh\nfor a; do case $a in @*) grep -q 'JOB-TOKEN: secret' \"${a#@}\" || exit 9 ;; *) printf '%s ' \"$a\" ;; esac; done >>\""+filepath.ToSlash(dir)+"/curl.log\"\necho >>\""+filepath.ToSlash(dir)+"/curl.log\"\n")
	write("release/RELEASE_NOTES.md", "Notes\n")
	run := func() string {
		t.Helper()
		cmd := exec.Command(sh, filepath.ToSlash(filepath.Join(root, "scripts/release-desktop.sh")), filepath.ToSlash(filepath.Join(dir, "release")), filepath.ToSlash(filepath.Join(dir, "dist")))
		cmd.Dir = root
		cmd.Env = releaseJobEnv("PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
			"VERSION=1.19.0", "CI_API_V4_URL=https://git.example/api/v4/", "CI_PROJECT_ID=7", "CI_JOB_TOKEN=secret")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("release-desktop.sh: %v\n%s", err, out)
		}
		if strings.Contains(string(out), "secret") {
			t.Fatalf("the job token reached the log:\n%s", out)
		}
		return string(out)
	}

	run()
	if _, err := os.Stat(filepath.Join(dir, "release/desktop.json")); !os.IsNotExist(err) {
		t.Fatalf("without installers there must be no desktop section (%v)", err)
	}

	write("dist/windows-x64/WeManageIt-Desktop-"+app+"-x64.msi", "hello")
	write("dist/linux-x86_64/WeManageIt-Desktop-"+app+"-x86_64.AppImage", "hello")
	run()
	got, err := os.ReadFile(filepath.Join(dir, "release/desktop.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := "https://git.example/api/v4/projects/7/packages/generic/wemanageit-desktop/1.19.0/"
	sum := "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	want := `{"version":"` + app + `","files":{` +
		`"windows-x86_64-msi":{"name":"WeManageIt-Desktop-` + app + `-x64.msi","url":"` + base + `WeManageIt-Desktop-` + app + `-x64.msi","sha256":"` + sum + `"},` +
		`"linux-x86_64-appimage":{"name":"WeManageIt-Desktop-` + app + `-x86_64.AppImage","url":"` + base + `WeManageIt-Desktop-` + app + `-x86_64.AppImage","sha256":"` + sum + `"}}}`
	if string(got) != want {
		t.Fatalf("desktop.json:\n%s\nwant:\n%s", got, want)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "curl.log"))
	if !strings.Contains(string(log), "--upload-file") || !strings.Contains(string(log), base+"WeManageIt-Desktop-"+app+"-x64.msi") {
		t.Fatalf("uploads:\n%s", log)
	}
	notes, _ := os.ReadFile(filepath.Join(dir, "release/RELEASE_NOTES.md"))
	if !strings.Contains(string(notes), sum+"  WeManageIt-Desktop-"+app+"-x64.msi") {
		t.Fatalf("release notes:\n%s", notes)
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
