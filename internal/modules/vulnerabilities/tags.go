package vulnerabilities

import (
	"strings"

	"wemanageit/internal/imageref"
	"wemanageit/internal/pluginkit"
)

// Tags are read as versions by internal/imageref, which update proposals
// use too, so both offer the same versions.

// TagCandidate is a newer tag on the same track as the one a container
// runs, with the size of the change.
type TagCandidate struct {
	Tag    string `json:"tag"`
	Change string `json:"change"`
}

// newerTags picks the tags a versioned tag could move to (imageref.Newer).
func newerTags(current string, tags []string, reach string, limit int) []TagCandidate {
	out := []TagCandidate{}
	for _, c := range imageref.Newer(current, tags, reach, limit) {
		out = append(out, TagCandidate(c))
	}
	return out
}

// splitImage splits a reference into its name (with registry), tag and
// digest; the tag is empty when the reference has none.
func splitImage(ref string) (name, tag, digest string) { return imageref.Split(ref) }

// compareVersions orders release versions: numeric parts first (so
// Mailcow's 2025-09 is newer than 2025-03 and 2025-09a), then as the plugin
// kit compares them, then as text.
func compareVersions(a, b string) int {
	va, okA := imageref.Parse(a)
	vb, okB := imageref.Parse(b)
	if okA && okB && va.Prefix == vb.Prefix {
		if c := va.Compare(vb); c != 0 {
			return c
		}
	}
	if c := pluginkit.CompareVersions(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}
