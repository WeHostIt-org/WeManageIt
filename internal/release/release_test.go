package release

import (
	"strings"
	"testing"
)

var code = []string{"internal/modules/containers/volumes.go"}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		subject, body string
		files         []string
		kind          Kind
		bump          Bump
	}{
		{"Add Docker volume management", "", code, Feature, Minor},
		{"Implement webhooks", "", code, Feature, Minor},
		{"feat(api): list volumes", "", code, Feature, Minor},
		{"Fix the container editor", "", code, Fix, Patch},
		{"fix: retry pulls", "", code, Fix, Patch},
		{"Update dependencies", "", []string{"go.sum"}, Fix, Patch},
		{"Rework settings", "BREAKING CHANGE: the settings API moved", code, Breaking, Major},
		{"feat!: drop API v0", "", code, Breaking, Major},
		{"refactor(api)!: rename fields", "", code, Breaking, Major},
		{"Breaking: remove legacy agents", "", code, Breaking, Major},
		{"Rename a setting [major]", "", code, Breaking, Major},
		{"Tidy the editor [minor]", "", code, Feature, Minor},
		{"Add a feature flag [patch]", "", code, Fix, Patch},
		{"docs: explain volumes", "", code, Other, Patch},
		// Commits that change nothing shipped never bump.
		{"Add volume docs", "", []string{"docs/VOLUMES.md"}, Other, None},
		{"Add tests", "", []string{"internal/server/volumes_test.go", "web/tests/volumes.mjs"}, Other, None},
		{"Add the release pipeline", "", []string{".gitlab-ci.yml", "cmd/release/main.go", "internal/release/release.go"}, Other, None},
		{"Fix the server image", "", []string{"Dockerfile"}, Fix, Patch},
		{"Fix the entrypoint", "", []string{"scripts/wmi-entrypoint.sh"}, Fix, Patch},
		{"Fix the smoke test", "", []string{"scripts/smoke-image.sh"}, Other, None},
		{"Add a page", "", []string{"web/src/App.tsx"}, Feature, Minor},
	} {
		kind, bump := Classify(Commit{Subject: c.subject, Body: c.body, Files: c.files})
		if kind != c.kind || bump != c.bump {
			t.Errorf("%q: got %v %v, want %v %v", c.subject, kind, bump, c.kind, c.bump)
		}
	}
}

func TestPlan(t *testing.T) {
	v := func(s string) *Version { x, _ := Parse(s); return &x }
	fix := Commit{SHA: "a1", Subject: "Fix a crash", Files: code}
	feature := Commit{SHA: "b2", Subject: "Add volumes", Files: code}
	breaking := Commit{SHA: "c3", Subject: "feat!: new auth", Files: code}
	docs := Commit{SHA: "d4", Subject: "Document volumes", Files: []string{"README.md"}}
	skipped := Commit{SHA: "e5", Subject: "Add an experiment [skip release]", Files: code}
	for _, c := range []struct {
		previous *Version
		commits  []Commit
		force    Bump
		want     string
		skip     bool
	}{
		{nil, []Commit{fix}, None, "1.0.0", false},
		{nil, nil, None, "1.0.0", false},
		{v("1.0.0"), []Commit{fix}, None, "1.0.1", false},
		{v("1.0.1"), []Commit{fix, feature}, None, "1.1.0", false},
		{v("1.4.2"), []Commit{fix, feature, breaking}, None, "2.0.0", false},
		{v("1.0.0"), []Commit{docs}, None, "1.0.0", true},
		{v("1.0.0"), nil, None, "1.0.0", true},
		{v("1.0.0"), []Commit{skipped}, None, "1.0.0", true},
		{v("1.0.0"), []Commit{docs}, Patch, "1.0.1", false},
		{v("1.2.3"), []Commit{fix}, Major, "2.0.0", false},
	} {
		r := Plan(c.previous, c.commits, c.force)
		if r.Version.String() != c.want || r.Skip != c.skip {
			t.Errorf("%v %v: got %s skip=%v (%s)", c.previous, c.commits, r.Version, r.Skip, r.Reason)
		}
	}
}

func TestNotes(t *testing.T) {
	previous := Version{1, 2, 0}
	r := Plan(&previous, []Commit{
		{SHA: "0123456789abcdef", Subject: "Add Docker volume management", Files: code},
		{SHA: "1111111111111111", Subject: "fix(ui): wrap long names", Files: []string{"web/src/App.tsx"}},
		{SHA: "2222222222222222", Subject: "Document volumes", Files: []string{"docs/VOLUMES.md"}},
	}, None)
	notes := r.Notes("2026-10-08", "https://git.example/p/-/commit/", []string{"registry.example/wmi/server", "registry.example/wmi/agent"})
	for _, want := range []string{
		"WeManageIt 1.3.0 is a minor release since 1.2.0, with 1 new feature, 1 fix or improvement. It adds features and stays compatible with 1.2.0.",
		"- `registry.example/wmi/server:1.3.0`",
		"also tagged `1.3`, `1` and `latest`",
		"### Features\n\n- Add Docker volume management ([`01234567`](https://git.example/p/-/commit/0123456789abcdef))",
		"### Fixes and improvements\n\n- wrap long names",
		"### Documentation, tests and tooling\n\n- Document volumes",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes lack %q:\n%s", want, notes)
		}
	}
	if strings.Contains(notes, "## 1.3.0") || strings.Contains(notes, "Back up") {
		t.Errorf("notes:\n%s", notes)
	}
	major := Plan(&previous, []Commit{{SHA: "3", Subject: "feat!: x", Files: code}}, None)
	if n := major.Notes("d", "", nil); !strings.Contains(n, "not fully backwards compatible") || !strings.Contains(n, "Back up the database") {
		t.Errorf("major notes:\n%s", n)
	}
	if first := Plan(nil, nil, None); !strings.Contains(first.Summary(), "first versioned release") {
		t.Error(first.Summary())
	}
}

func TestVersions(t *testing.T) {
	if v := Latest([]string{"v1.9.0", "v1.10.0", "v1.2.3", "nightly", "v2.0.0-rc1"}); v == nil || v.String() != "1.10.0" {
		t.Fatal(v)
	}
	if Latest(nil) != nil {
		t.Fatal("latest of nothing")
	}
	if s := Sorted([]string{"v2.0.0", "v1.0.1", "v1.0.0"}); len(s) != 3 || s[0].String() != "1.0.0" || s[2].String() != "2.0.0" {
		t.Fatal(s)
	}
	for _, bad := range []string{"1.2", "01.2.3", "v1.2.3.4", ""} {
		if _, ok := Parse(bad); ok {
			t.Errorf("parsed %q", bad)
		}
	}
}
