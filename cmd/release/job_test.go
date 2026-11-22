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
	// docker logs its arguments and, like buildx, writes the digest a build
	// produced to --metadata-file: a…a for linux/amd64, b…b for the others.
	write("bin/docker", `#!/bin/sh
meta= plat= prev=
for a; do
	case $prev in --metadata-file) meta=$a ;; --platform) plat=$a ;; esac
	prev=$a
done
if [ -n "$meta" ]; then
	case $plat in linux/amd64) c=a ;; *) c=b ;; esac
	printf '{\n  "buildx.build.ref": "wmi/wmi0/x",\n  "containerimage.digest": "sha256:%s",\n  "image.name": "x"\n}\n' "$(printf '%064d' 0 | tr 0 $c)" >"$meta"
fi
echo "docker $*" >>docker.log
cat >/dev/null 2>&1 || true
`)
	write("bin/sleep", "#!/bin/sh\n")
	write("scripts/smoke-image.sh", "")
	write("scripts/release-desktop.sh", "set -u\necho \"desktop $VERSION\"\n")
	// The index check prints the index digest it checked: 0…1 for the
	// server, 0…2 for the agent.
	write("scripts/release-check-index.sh", "echo \"check $*\" >&2\ncase $1 in *server*) printf 'sha256:%064d\\n' 1 ;; *runner*) printf 'sha256:%064d\\n' 3 ;; *) printf 'sha256:%064d\\n' 2 ;; esac\n")
	write("scripts/release-sign.sh", "set -u\necho \"signing $VERSION $SERVER_IMAGE $AGENT_IMAGE $RUNNER_IMAGE $SERVER_DIGEST $AGENT_DIGEST $RUNNER_DIGEST\"\n")

	script := "set -e\n" + strings.Join(lines[start:end+1], "\n") + "\n"
	cmd := exec.Command(sh, "-c", script)
	cmd.Dir = dir
	cmd.Env = releaseJobEnv("PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SERVER_IMAGE=registry.example.org/wmi/server", "AGENT_IMAGE=registry.example.org/wmi/agent", "RUNNER_IMAGE=registry.example.org/wmi/runner",
		"REGISTRY=registry.example.org", "CI_REGISTRY=registry.example.org", "IMAGE_PLATFORMS=linux/amd64,linux/arm64")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("release job: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "signing 1.19.0 registry.example.org/wmi/server registry.example.org/wmi/agent registry.example.org/wmi/runner") {
		t.Fatalf("the signing script did not get the release version and images:\n%s", out)
	}
	// The desktop section is written before signing, which includes it.
	if i, j := strings.Index(string(out), "desktop 1.19.0"), strings.Index(string(out), "signing 1.19.0"); i < 0 || i > j {
		t.Fatalf("scripts/release-desktop.sh did not run with the version before signing:\n%s", out)
	}

	// L-20: the index is made from the digests the builds reported, checked
	// against them, and the checked digests are what signing gets.
	a, b := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	one, two, three := "sha256:"+strings.Repeat("0", 63)+"1", "sha256:"+strings.Repeat("0", 63)+"2", "sha256:"+strings.Repeat("0", 63)+"3"
	for _, want := range []string{
		"check registry.example.org/wmi/server:1.19.0 " + a + " " + b,
		"check registry.example.org/wmi/agent:1.19.0 " + a + " " + b,
		"check registry.example.org/wmi/runner:1.19.0 " + a + " " + b,
		"signing 1.19.0 registry.example.org/wmi/server registry.example.org/wmi/agent registry.example.org/wmi/runner " + one + " " + two + " " + three,
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("missing %q in the release job's output:\n%s", want, out)
		}
	}
	log, err := os.ReadFile(filepath.Join(dir, "docker.log"))
	if err != nil {
		t.Fatal(err)
	}
	var creates int
	for _, l := range strings.Split(string(log), "\n") {
		if !strings.Contains(l, "imagetools create") {
			continue
		}
		creates++
		repo := "registry.example.org/wmi/agent"
		if strings.Contains(l, "/server:") {
			repo = "registry.example.org/wmi/server"
		}
		if strings.Contains(l, "/runner:") {
			repo = "registry.example.org/wmi/runner"
		}
		if !strings.HasSuffix(l, " "+repo+"@"+a+" "+repo+"@"+b) {
			t.Errorf("the index is not made from the built digests: %s", l)
		}
	}
	if creates != 3 {
		t.Fatalf("want three indexes created (server, agent, runner), got %d:\n%s", creates, log)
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
	for _, missing := range []string{"VERSION", "SERVER_IMAGE", "AGENT_IMAGE", "RUNNER_IMAGE", "RUNNER_DIGEST"} {
		env := releaseJobEnv("COSIGN_PRIVATE_KEY=unused")
		for _, kv := range []string{"VERSION=1.19.0", "SERVER_IMAGE=registry.example.org/wmi/server", "AGENT_IMAGE=registry.example.org/wmi/agent", "RUNNER_IMAGE=registry.example.org/wmi/runner",
			"SERVER_DIGEST=sha256:" + strings.Repeat("1", 64), "AGENT_DIGEST=sha256:" + strings.Repeat("2", 64)} {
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
