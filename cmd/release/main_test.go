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

	"wemanageit/internal/release"
)

// TestPlanAndPublish runs plan against a scratch repository through three
// releases, then publishes to a fake GitLab.
func TestPlanAndPublish(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	// GitLab CI sets these for every job; the test sets them itself where it
	// needs them, so start from none.
	for _, k := range []string{"CI_DEFAULT_BRANCH", "RELEASE_TOKEN", "RELEASE_BUMP"} {
		t.Setenv(k, "")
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
	// The repository side: the branch's CHANGELOG.md and the commits made.
	var stored *string
	var commitsMade []map[string]any
	commitStatus := 201
	gitlab := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v4/projects/42/repository/files/CHANGELOG.md/raw" && r.Method == "GET":
			if r.Header.Get("PRIVATE-TOKEN") != "pat" || r.URL.Query().Get("ref") != "main" {
				t.Errorf("file read %s %v", r.URL, r.Header)
			}
			if stored == nil {
				w.WriteHeader(404)
				return
			}
			w.Write([]byte(*stored))
			return
		case r.URL.Path == "/api/v4/projects/42/repository/commits" && r.Method == "POST":
			var c map[string]any
			json.NewDecoder(r.Body).Decode(&c)
			commitsMade = append(commitsMade, c)
			if commitStatus == 201 {
				content := c["actions"].([]any)[0].(map[string]any)["content"].(string)
				stored = &content
			}
			w.WriteHeader(commitStatus)
			return
		}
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
	// With RELEASE_TOKEN the changelog is committed to the default branch:
	// created when the branch has none, and left out of CI and releases.
	if len(commitsMade) != 0 {
		t.Fatalf("committed without a default branch: %v", commitsMade)
	}
	t.Setenv("CI_DEFAULT_BRANCH", "main")
	commitStatus = 403
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil || len(commitsMade) != 1 {
		t.Fatal("a refused changelog commit failed the release, or was not tried:", err, commitsMade)
	}
	commitStatus = 201
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil {
		t.Fatal(err)
	}
	action := func(c map[string]any) map[string]any { return c["actions"].([]any)[0].(map[string]any) }
	last := commitsMade[len(commitsMade)-1]
	if len(commitsMade) != 2 || last["branch"] != "main" || last["commit_message"] != "Update the changelog for WeManageIt 1.1.0 [skip ci] [skip release]" ||
		action(last)["action"] != "create" || action(last)["file_path"] != "CHANGELOG.md" || action(last)["content"] != changelog {
		t.Fatalf("changelog commit %v", commitsMade)
	}
	// Publishing again finds it up to date; an older file is updated.
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil || len(commitsMade) != 2 {
		t.Fatal(err, len(commitsMade))
	}
	older := "# Changelog\n"
	stored = &older
	if err := publish([]string{"-dir", out}, gitlab.Client()); err != nil || len(commitsMade) != 3 || action(commitsMade[2])["action"] != "update" || *stored != changelog {
		t.Fatal(err, commitsMade)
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

// A changelog file describes the commit that adds it, or the one it is named
// after, also once that commit is released.
func TestPlanReadsChangelogFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	t.Setenv("RELEASE_BUMP", "")
	repo := t.TempDir()
	t.Chdir(repo)
	run := func(args ...string) string {
		t.Helper()
		out, err := git(append([]string{"-c", "user.name=t", "-c", "user.email=t@example.org", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	write := func(file, text string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(subject string) string {
		t.Helper()
		run("add", "-A")
		run("commit", "-q", "-m", subject)
		return run("rev-parse", "HEAD")
	}
	run("init", "-q", "-b", "main")
	write("internal/a.go", "a")
	first := commit("Add the server and the rest")
	run("tag", "v1.0.0")
	write("internal/b.go", "b")
	write("changelog/pages.md", "### Features\n\n- Add a page\n- Add another page\n")
	commit("Improve many pages")
	// Correcting a file later does not list it again.
	write("internal/c.go", "c")
	write("changelog/pages.md", "### Features\n\n- Add a page\n- Add a second page\n")
	write("changelog/"+first[:8]+".md", "### Features\n\n- Add the server\n- Add the agent\n")
	write("changelog/00000000.md", "### Features\n\n- Of no commit\n")
	write("changelog/broken.md", "Just text\n")
	commit("Fix a crash")
	if err := plan([]string{"-out", "out"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile("out/CHANGELOG.md")
	changelog := string(raw)
	for text, want := range map[string]int{"## 1.1.0 — ": 1, "- Add a page (": 1, "- Add a second page (": 1, "- Fix a crash (": 1, "- Add the server (": 1, "- Add the agent (": 1,
		"another page": 0, "Improve many pages": 0, "and the rest": 0, "Of no commit": 0, "Just text": 0} {
		if got := strings.Count(changelog, text); got != want {
			t.Errorf("%q is there %d times, want %d:\n%s", text, got, want, changelog)
		}
	}
}

// Every file in changelog/ can be read, so no release leaves one out.
func TestChangelogFiles(t *testing.T) {
	files, err := filepath.Glob("../../changelog/*")
	if err != nil || len(files) == 0 {
		t.Fatal("no changelog files", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(file) != ".md" {
			t.Errorf("%s: the name must end in .md", file)
		}
		if _, err = release.ParseNotes(string(raw)); err != nil {
			t.Errorf("%s: %v", file, err)
		}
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
