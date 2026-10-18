package vulnerabilities

import (
	"slices"
	"testing"
)

// TestNewerTags checks which tags count as updates of a versioned tag: the
// same form (prefix, parts, suffix family), newer, within reach and not a
// pre-release, newest patch first.
func TestNewerTags(t *testing.T) {
	tags := []string{"1.27.0", "1.27.1", "1.27.2", "1.27.4", "1.27.5-rc1", "1.28.0", "1.28.3", "2.0.0", "1.27", "latest", "1.27.4-alpine3.20", "1.27.4-alpine3.21", "1.27.4-bookworm"}
	cases := []struct {
		current, reach string
		limit          int
		tags           []string
		want           []TagCandidate
	}{
		{"1.27.1", "minor", 3, tags, []TagCandidate{{"1.27.4", "patch"}, {"1.28.3", "minor"}}},
		{"1.27.1", "major", 3, tags, []TagCandidate{{"1.27.4", "patch"}, {"1.28.3", "minor"}, {"2.0.0", "major"}}},
		{"1.27.1", "patch", 3, tags, []TagCandidate{{"1.27.4", "patch"}}},
		{"1.27.1", "major", 1, tags, []TagCandidate{{"1.27.4", "patch"}}},
		{"1.28.3", "minor", 3, tags, []TagCandidate{}},
		// Suffix families: a newer Alpine release is the same track.
		{"1.27.1-alpine3.20", "minor", 3, tags, []TagCandidate{{"1.27.4-alpine3.21", "patch"}}},
		{"1.27.1-bookworm", "minor", 3, tags, []TagCandidate{{"1.27.4-bookworm", "patch"}}},
		{"v3.0.4", "minor", 3, []string{"v3.0.6", "3.0.7", "v3.1.0-beta.1", "v3.1.0"}, []TagCandidate{{"v3.0.6", "patch"}, {"v3.1.0", "minor"}}},
		// Package revisions, as Mailcow tags its images.
		{"2.3.21-1", "minor", 3, []string{"2.3.21-2", "2.3.22-1", "2.4-1"}, []TagCandidate{{"2.3.22-1", "patch"}}},
		{"1.27", "minor", 3, tags, []TagCandidate{}},
		// Floating tags follow their tag; dates move forward.
		{"16", "major", 3, []string{"17", "16"}, []TagCandidate{}},
		{"latest", "major", 3, tags, []TagCandidate{}},
		{"20240605", "minor", 3, []string{"20240512", "20240701", "20240702-rc1"}, []TagCandidate{{"20240701", "patch"}}},
		{"1.27.5-rc1", "minor", 3, tags, []TagCandidate{}},
	}
	for _, c := range cases {
		if got := newerTags(c.current, c.tags, c.reach, c.limit); !slices.Equal(got, c.want) {
			t.Errorf("newerTags(%s, %s, %d) = %v, want %v", c.current, c.reach, c.limit, got, c.want)
		}
	}
	if got := newerTags("1.27", []string{"1.28", "1.27"}, "minor", 3); !slices.Equal(got, []TagCandidate{{"1.28", "minor"}}) {
		t.Errorf("two-part tags: %v", got)
	}
}

func TestSplitImage(t *testing.T) {
	for ref, want := range map[string][3]string{
		"nginx":                            {"nginx", "", ""},
		"nginx:1.27":                       {"nginx", "1.27", ""},
		"registry:5000/team/app:2":         {"registry:5000/team/app", "2", ""},
		"registry:5000/team/app":           {"registry:5000/team/app", "", ""},
		"ghcr.io/team/app:1@sha256:abc":    {"ghcr.io/team/app", "1", "sha256:abc"},
		"ghcr.io/team/app@sha256:abc":      {"ghcr.io/team/app", "", "sha256:abc"},
		"localhost:5000/app:1.0-alpine3.2": {"localhost:5000/app", "1.0-alpine3.2", ""},
	} {
		name, tag, digest := splitImage(ref)
		if [3]string{name, tag, digest} != want {
			t.Errorf("splitImage(%s) = %s %s %s", ref, name, tag, digest)
		}
	}
}
