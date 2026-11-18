package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPlanAndPublish runs plan against a scratch repository through three
// releases, then publishes to a fake GitLab.
func TestPlanAndPublish(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.org", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.org", "GIT_CONFIG_GLOBAL="+filepath.Join(repo, ".none"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	commit := func(file, subject string) {
		t.Helper()
		p := filepath.Join(repo, file)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(subject), 0o644)
		run("add", "-A")
		run("commit", "-q", "-m", subject)
	}
	run("init", "-q", "-b", "main")
	commit("internal/a.go", "Add the server")
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(repo)
	out := filepath.Join(repo, "out")
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(out, name)); return string(b) }
	step := func(want string) {
		t.Helper()
		if err := plan([]string{"-out", out, "-images", "reg/wmi/server,reg/wmi/agent"}); err != nil {
			t.Fatal(err)
		}
		if env := read("release.env"); !strings.Contains(env, want) {
			t.Fatalf("release.env lacks %q:\n%s", want, env)
		}
	}
	step("RELEASE=true\nRELEASE_REASON=\nVERSION=1.0.0\nPREVIOUS_VERSION=\nBUMP=major\nVERSION_MAJOR=1\nVERSION_MINOR=1.0\n")
	run("tag", "v1.0.0")
	commit("docs/x.md", "Document the server")
	step("RELEASE=false\nRELEASE_REASON=No shipped files changed since 1.0.0\nVERSION=1.0.0")
	commit("internal/b.go", "Fix a crash")
	step("VERSION=1.0.1\nPREVIOUS_VERSION=1.0.0\nBUMP=patch")
	run("tag", "v1.0.1")
	commit("web/src/App.tsx", "Add a page")
	run("checkout", "-q", "-b", "side")
	commit("internal/c.go", "feat!: replace the API")
	step("VERSION=2.0.0\nPREVIOUS_VERSION=1.0.1\nBUMP=major\nVERSION_MAJOR=2")
	t.Setenv("RELEASE_BUMP", "minor")
	step("VERSION=1.1.0\nPREVIOUS_VERSION=1.0.1\nBUMP=minor")
	t.Setenv("RELEASE_BUMP", "")
	run("checkout", "-q", "main")
	step("VERSION=1.1.0\nPREVIOUS_VERSION=1.0.1\nBUMP=minor")
	changelog := read("CHANGELOG.md")
	for _, want := range []string{"## 1.1.0 — ", "### Features\n\n- Add a page", "## 1.0.1 — ", "### Fixes and improvements\n\n- Fix a crash", "## 1.0.0 — ", "- Add the server", "- Document the server"} {
		if !strings.Contains(changelog, want) {
			t.Fatalf("changelog lacks %q:\n%s", want, changelog)
		}
	}
	if strings.Index(changelog, "## 1.1.0") > strings.Index(changelog, "## 1.0.1") || strings.Index(changelog, "## 1.0.1") > strings.Index(changelog, "## 1.0.0") {
		t.Fatalf("order:\n%s", changelog)
	}
	if notes := read("RELEASE_NOTES.md"); !strings.Contains(notes, "minor release since 1.0.1") || !strings.Contains(notes, "`reg/wmi/agent:1.1.0`") {
		t.Fatalf("notes:\n%s", notes)
	}
	// A release tagged by a newer pipeline is not repeated.
	run("tag", "v1.1.0", "side")
	step("RELEASE=false\nRELEASE_REASON=v1.1.0 already exists; a newer pipeline released it")
	run("tag", "-d", "v1.1.0")
	step("RELEASE=true")

	// Publishing.
	var got map[string]string
	var auth string
	status := 201
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v4/projects/42/releases" || r.Method != "POST" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		auth = r.Header.Get("JOB-TOKEN") + "|" + r.Header.Get("PRIVATE-TOKEN")
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		w.Write([]byte(`{"message":"x"}`))
	}))
	defer gitlab.Close()
	t.Setenv("CI_API_V4_URL", gitlab.URL+"/api/v4")
	t.Setenv("CI_PROJECT_ID", "42")
	t.Setenv("CI_COMMIT_SHA", "abc")
	t.Setenv("CI_JOB_TOKEN", "job")
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil {
		t.Fatal(err)
	}
	if got["tag_name"] != "v1.1.0" || got["ref"] != "abc" || got["name"] != "WeManageIt 1.1.0" || !strings.Contains(got["description"], "### Features") || auth != "job|" {
		t.Fatalf("published %v %s", got, auth)
	}
	t.Setenv("RELEASE_TOKEN", "pat")
	status = 409
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil || auth != "|pat" {
		t.Fatal(err, auth)
	}
	status = 403
	if err := publish([]string{"-dir", out}, gitlab.Client()); err == nil || !strings.Contains(err.Error(), "RELEASE_TOKEN") {
		t.Fatal(err)
	}
	// Nothing is published when plan decided against a release.
	os.WriteFile(filepath.Join(out, "release.env"), []byte("RELEASE=false\nRELEASE_REASON=none\n"), 0o644)
	got = nil
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil || got != nil {
		t.Fatal(err, got)
	}
}

// The desktop installers are listed under the release's Assets.
func TestPublishLinksDesktopInstallers(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "release.env"), []byte("RELEASE=true\nVERSION=1.4.0\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "RELEASE_NOTES.md"), []byte("notes"), 0o640)
	var got struct {
		TagName string `json:"tag_name"`
		Assets  struct {
			Links []map[string]string
		}
	}
	var raw map[string]json.RawMessage
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got.Assets.Links, raw = nil, nil
		json.Unmarshal(body, &got)
		json.Unmarshal(body, &raw)
		w.WriteHeader(201)
	}))
	defer gitlab.Close()
	t.Setenv("CI_API_V4_URL", gitlab.URL+"/api/v4")
	t.Setenv("CI_PROJECT_ID", "42")
	t.Setenv("CI_COMMIT_SHA", "abc")
	t.Setenv("CI_JOB_TOKEN", "job")

	// Without a desktop section the release has no assets of its own.
	if err := publish([]string{"-dir", dir}, gitlab.Client()); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["assets"]; ok || got.TagName != "v1.4.0" {
		t.Fatalf("release without installers: %s", raw)
	}

	base := "https://git.example.com/api/v4/projects/42/packages/generic/wemanageit-desktop/1.4.0/"
	os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"version":"0.1.0","files":{"windows-x86_64-msi":{"name":"WeManageIt-Desktop-0.1.0-x64.msi","url":"`+base+`WeManageIt-Desktop-0.1.0-x64.msi","sha256":"aa"},"linux-x86_64-appimage":{"name":"WeManageIt-Desktop-0.1.0-x86_64.AppImage","url":"`+base+`WeManageIt-Desktop-0.1.0-x86_64.AppImage","sha256":"bb"}}}`), 0o640)
	if err := publish([]string{"-dir", dir}, gitlab.Client()); err != nil {
		t.Fatal(err)
	}
	links := got.Assets.Links
	if len(links) != 2 || links[0]["name"] != "WeManageIt-Desktop-0.1.0-x86_64.AppImage" || links[1]["name"] != "WeManageIt-Desktop-0.1.0-x64.msi" ||
		links[1]["url"] != base+"WeManageIt-Desktop-0.1.0-x64.msi" || links[1]["link_type"] != "package" || links[1]["direct_asset_path"] != "/desktop/WeManageIt-Desktop-0.1.0-x64.msi" {
		t.Fatalf("links %v", links)
	}

	// A section that names no address is refused, not published half-linked.
	os.WriteFile(filepath.Join(dir, "desktop.json"), []byte(`{"version":"0.1.0","files":{"windows-x86_64-msi":{"name":"a.msi","url":"","sha256":"aa"}}}`), 0o640)
	if err := publish([]string{"-dir", dir}, gitlab.Client()); err == nil || !strings.Contains(err.Error(), "windows-x86_64-msi") {
		t.Fatalf("bad section: %v", err)
	}
}
