package vulnerabilities

import (
	"regexp"
	"strconv"
	"strings"

	"wemanageit/internal/pluginkit"
)

// tagVersion is an image tag read as a version: an optional v, numbers
// separated by dots, and a suffix such as -alpine3.20 or -1.
type tagVersion struct {
	tag    string
	prefix string
	nums   []int
	suffix string
	// family is the suffix without its numbers, so -alpine3.19 and
	// -alpine3.20 are on the same track; rev are the suffix's numbers.
	family string
	rev    []int
}

var (
	tagPattern  = regexp.MustCompile(`^(v?)(\d{1,9}(?:\.\d{1,9}){0,3})([-_+.][A-Za-z0-9._+-]*)?$`)
	suffixNums  = regexp.MustCompile(`\d+`)
	prerelease  = regexp.MustCompile(`(?i)(^|[-_.+])(rc|beta|alpha|dev|pre|preview|snapshot|nightly|edge|canary|next|test|unstable)\d*([-_.+]|$)`)
	dateVersion = regexp.MustCompile(`^\d{8}$`)
)

// parseTag reads a tag as a version, or reports that it is not one (such as
// latest or main).
func parseTag(tag string) (tagVersion, bool) {
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return tagVersion{}, false
	}
	v := tagVersion{tag: tag, prefix: m[1], suffix: m[3]}
	for _, n := range strings.Split(m[2], ".") {
		i, _ := strconv.Atoi(n)
		v.nums = append(v.nums, i)
	}
	v.family = suffixNums.ReplaceAllString(v.suffix, "")
	for _, n := range suffixNums.FindAllString(v.suffix, 4) {
		i, _ := strconv.Atoi(n)
		v.rev = append(v.rev, i)
	}
	return v, true
}

func compareInts(a, b []int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return len(a) - len(b)
}

// compare orders two versions on the same track.
func (v tagVersion) compare(o tagVersion) int {
	if c := compareInts(v.nums, o.nums); c != 0 {
		return c
	}
	return compareInts(v.rev, o.rev)
}

// change classifies moving from v to a newer o: patch, minor or major. A
// date tag (20240605) moves by patch.
func (v tagVersion) change(o tagVersion) string {
	switch {
	case len(v.nums) == 1 && dateVersion.MatchString(strconv.Itoa(v.nums[0])):
		return "patch"
	case v.nums[0] != o.nums[0]:
		return "major"
	case len(v.nums) >= 2 && v.nums[1] != o.nums[1]:
		return "minor"
	}
	return "patch"
}

var changeRank = map[string]int{"patch": 0, "minor": 1, "major": 2}

// TagCandidate is a newer tag on the same track as the one a container
// runs, with the size of the change.
type TagCandidate struct {
	Tag    string `json:"tag"`
	Change string `json:"change"`
}

// newerTags picks the tags a versioned tag could move to: newer tags of
// the same form (v prefix, number of parts, suffix family, no
// pre-releases), within reach (patch, minor or major), at most limit of
// them: the newest patch, then the newest minor, then the newest major.
// Floating tags (latest, 16, bookworm) get none; they follow their tag.
func newerTags(current string, tags []string, reach string, limit int) []TagCandidate {
	cur, ok := parseTag(current)
	if !ok || prerelease.MatchString(cur.suffix) {
		return []TagCandidate{}
	}
	if len(cur.nums) == 1 && !dateVersion.MatchString(strconv.Itoa(cur.nums[0])) {
		return []TagCandidate{}
	}
	maxRank, ok := changeRank[reach]
	if !ok {
		maxRank = changeRank["minor"]
	}
	best := map[string]tagVersion{}
	for _, tag := range tags {
		v, ok := parseTag(tag)
		if !ok || v.prefix != cur.prefix || len(v.nums) != len(cur.nums) || v.family != cur.family || len(v.rev) != len(cur.rev) || prerelease.MatchString(v.suffix) {
			continue
		}
		if v.compare(cur) <= 0 {
			continue
		}
		change := cur.change(v)
		if changeRank[change] > maxRank {
			continue
		}
		if b, ok := best[change]; !ok || v.compare(b) > 0 {
			best[change] = v
		}
	}
	out := []TagCandidate{}
	for _, change := range []string{"patch", "minor", "major"} {
		if v, ok := best[change]; ok && len(out) < limit {
			out = append(out, TagCandidate{Tag: v.tag, Change: change})
		}
	}
	return out
}

// splitImage splits a reference into its name (with registry), tag and
// digest; the tag is empty when the reference has none.
func splitImage(ref string) (name, tag, digest string) {
	name = ref
	if i := strings.Index(name, "@"); i >= 0 {
		name, digest = name[:i], name[i+1:]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	return name, tag, digest
}

// compareVersions orders release versions: numeric parts first (so
// Mailcow's 2025-09 is newer than 2025-03 and 2025-09a), then as the plugin
// kit compares them, then as text.
func compareVersions(a, b string) int {
	va, okA := parseTag(a)
	vb, okB := parseTag(b)
	if okA && okB && va.prefix == vb.prefix {
		if c := compareInts(va.nums, vb.nums); c != 0 {
			return c
		}
		if c := compareInts(va.rev, vb.rev); c != 0 {
			return c
		}
	}
	if c := pluginkit.CompareVersions(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}
