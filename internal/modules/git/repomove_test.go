package git

import (
	"slices"
	"testing"

	"wemanageit/internal/modules/stacks"
)

func TestNormalizeRemote(t *testing.T) {
	same := []string{
		"https://git.example.org/team/compose.git",
		"https://git.example.org/team/compose",
		"https://git.example.org/team/compose/",
		"https://reader:secret@git.example.org/team/compose.git",
		"HTTPS://Git.Example.org:443/team/compose.git",
		"http://git.example.org/team/compose",
		"ssh://git@git.example.org/team/compose.git",
		"ssh://git@git.example.org:22/team/compose.git",
		"git@git.example.org:team/compose.git",
		"git.example.org:team/compose",
		"git://git.example.org/team/compose.git",
		"  https://git.example.org/team/compose.git  ",
	}
	for _, raw := range same {
		if got := NormalizeRemote(raw); got != "git.example.org/team/compose" {
			t.Errorf("NormalizeRemote(%q) = %q", raw, got)
		}
	}
	for raw, want := range map[string]string{
		"https://git.example.org:8443/team/compose.git": "git.example.org:8443/team/compose",
		"ssh://git@git.example.org:2222/team/compose":   "git.example.org:2222/team/compose",
		"https://git.example.org/Team/Compose.git":      "git.example.org/Team/Compose",
		"":                          "",
		"not a url":                 "",
		"/srv/git/compose.git":      "",
		"https://git.example.org/":  "",
		"https:///team/compose.git": "",
	} {
		if got := NormalizeRemote(raw); got != want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", raw, got, want)
		}
	}
	if !SameRemote("git@git.example.org:team/compose.git", "https://git.example.org/team/compose") {
		t.Error("the SSH and HTTPS forms of one remote differ")
	}
	if SameRemote("https://git.example.org/team/compose", "https://git.example.org/team/compose-old") ||
		SameRemote("https://git.example.org/team/compose", "https://git.example.com/team/compose") ||
		SameRemote("", "") || SameRemote("not a url", "not a url") {
		t.Error("different or unreadable remotes compare equal")
	}
}

func TestMovePreviewChecks(t *testing.T) {
	heads := map[string]bool{"main": true, "production": true}
	for _, c := range []struct{ asked, current, def, want, reason string }{
		{"", "production", "main", "production", ""},
		{"", "staging", "main", "main", ""},
		{"production", "staging", "main", "production", ""},
		{"release", "main", "main", "", "Branch release is not in the repository"},
	} {
		got, reason := chooseBranch(c.asked, c.current, c.def, heads)
		if got != c.want || reason != c.reason {
			t.Errorf("chooseBranch(%q, %q) = %q %q", c.asked, c.current, got, reason)
		}
	}
	config := stacks.Configuration{Git: &stacks.GitSource{FilePaths: []string{"compose.yaml", "compose.prod.yaml"}},
		AdditionalEnvFiles: []stacks.EnvFileRef{{Path: "shared.env"}}}
	need := stackFiles(config, "apps/blog")
	if !slices.Equal(need, []string{"apps/blog/compose.yaml", "apps/blog/compose.prod.yaml", "apps/blog/shared.env"}) {
		t.Fatalf("stackFiles %v", need)
	}
	if root := stackFiles(config, ""); root[0] != "compose.yaml" {
		t.Fatalf("stackFiles at the root %v", root)
	}
	tree := map[string]treeBlob{"apps/blog/compose.yaml": {sha: "a"}, "apps/blog/shared.env": {sha: "b"}, "blog/compose.prod.yaml": {sha: "c"}}
	if missing := missingFiles(need, tree); !slices.Equal(missing, []string{"apps/blog/compose.prod.yaml"}) {
		t.Fatalf("missingFiles %v", missing)
	}
	tree["apps/blog/compose.prod.yaml"] = treeBlob{sha: "d"}
	if missing := missingFiles(need, tree); len(missing) != 0 {
		t.Fatalf("missingFiles with every file %v", missing)
	}
}
