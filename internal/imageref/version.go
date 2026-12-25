// Package imageref reads container image references: their parts, their
// tags as versions, and where files (Compose files, Dockerfiles, Kubernetes
// manifests, Helm values) pin them, so a pin can be changed in place.
// Everything it reads (files of a repository, tags of a registry) is
// untrusted: nothing is run, and anything that is not strictly an image
// reference is refused.
package imageref

import (
	"regexp"
	"strconv"
	"strings"
)

// Version is an image tag read as a version: an optional v, numbers
// separated by dots, and a suffix such as -alpine3.20 or -1.
type Version struct {
	Tag    string
	Prefix string
	Nums   []int
	Suffix string
	// Family is the suffix without its numbers, so -alpine3.19 and
	// -alpine3.20 are on the same track; Rev are the suffix's numbers.
	Family string
	Rev    []int
}

var (
	tagPattern  = regexp.MustCompile(`^(v?)(\d{1,9}(?:\.\d{1,9}){0,3})([-_+.][A-Za-z0-9._+-]*)?$`)
	suffixNums  = regexp.MustCompile(`\d{1,9}`)
	prerelease  = regexp.MustCompile(`(?i)(^|[-_.+])(rc|beta|alpha|dev|pre|preview|snapshot|nightly|edge|canary|next|test|unstable)\d*([-_.+]|$)`)
	dateVersion = regexp.MustCompile(`^\d{8}$`)
	validTag    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	validDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	validName   = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(?::\d{1,5})?/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
)

// Parse reads a tag as a version, or reports that it is not one (such as
// latest or main).
func Parse(tag string) (Version, bool) {
	m := tagPattern.FindStringSubmatch(tag)
	if m == nil {
		return Version{}, false
	}
	v := Version{Tag: tag, Prefix: m[1], Suffix: m[3]}
	for _, n := range strings.Split(m[2], ".") {
		i, _ := strconv.Atoi(n)
		v.Nums = append(v.Nums, i)
	}
	v.Family = suffixNums.ReplaceAllString(v.Suffix, "")
	for _, n := range suffixNums.FindAllString(v.Suffix, 4) {
		i, _ := strconv.Atoi(n)
		v.Rev = append(v.Rev, i)
	}
	return v, true
}

// CompareInts orders two lists of numbers.
func CompareInts(a, b []int) int {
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

// Compare orders two versions on the same track.
func (v Version) Compare(o Version) int {
	if c := CompareInts(v.Nums, o.Nums); c != 0 {
		return c
	}
	return CompareInts(v.Rev, o.Rev)
}

// IsDate reports a tag that is one eight-digit number (20240605).
func (v Version) IsDate() bool {
	return len(v.Nums) == 1 && dateVersion.MatchString(strconv.Itoa(v.Nums[0]))
}

// Prerelease reports a release candidate, beta, nightly and the like.
func (v Version) Prerelease() bool { return prerelease.MatchString(v.Suffix) }

// Change classifies moving from v to a newer o: patch, minor or major. A
// date tag moves by patch.
func (v Version) Change(o Version) string {
	switch {
	case v.IsDate():
		return Patch
	case v.Nums[0] != o.Nums[0]:
		return Major
	case len(v.Nums) >= 2 && v.Nums[1] != o.Nums[1]:
		return Minor
	}
	return Patch
}

// Sizes of a change. Digest is the same tag serving another image.
const (
	Digest = "digest"
	Patch  = "patch"
	Minor  = "minor"
	Major  = "major"
)

var changeRank = map[string]int{Digest: 0, Patch: 1, Minor: 2, Major: 3}

// Within reports whether a change is no bigger than reach. An unknown
// change is within nothing.
func Within(change, reach string) bool {
	c, ok := changeRank[change]
	r, ok2 := changeRank[reach]
	return ok && ok2 && c <= r
}

// Candidate is a newer tag on the same track as the one in use, with the
// size of the change.
type Candidate struct {
	Tag    string `json:"tag"`
	Change string `json:"change"`
}

// Newer picks the tags a versioned tag could move to: newer tags of the
// same form (v prefix, number of parts, suffix family, no pre-releases),
// within reach (patch, minor or major; minor when unknown), at most limit
// of them: the newest patch, then the newest minor, then the newest major.
// Floating tags (latest, 16, bookworm) get none; they follow their tag.
func Newer(current string, tags []string, reach string, limit int) []Candidate {
	out := []Candidate{}
	cur, ok := Parse(current)
	if !ok || cur.Prerelease() || (len(cur.Nums) == 1 && !cur.IsDate()) {
		return out
	}
	if reach != Patch && reach != Major {
		reach = Minor
	}
	best := map[string]Version{}
	for _, tag := range tags {
		v, ok := Parse(tag)
		if !ok || !validTag.MatchString(tag) || v.Prefix != cur.Prefix || len(v.Nums) != len(cur.Nums) || v.Family != cur.Family || len(v.Rev) != len(cur.Rev) || v.Prerelease() {
			continue
		}
		// 20240605 and 7 are not on the same track.
		if v.IsDate() != cur.IsDate() || v.Compare(cur) <= 0 {
			continue
		}
		change := cur.Change(v)
		if !Within(change, reach) {
			continue
		}
		if b, ok := best[change]; !ok || v.Compare(b) > 0 {
			best[change] = v
		}
	}
	for _, change := range []string{Patch, Minor, Major} {
		if v, ok := best[change]; ok && len(out) < limit {
			out = append(out, Candidate{Tag: v.Tag, Change: change})
		}
	}
	return out
}

// Split splits a reference into its name (with registry), tag and digest;
// the tag is empty when the reference has none.
func Split(ref string) (name, tag, digest string) {
	name = ref
	if i := strings.Index(name, "@"); i >= 0 {
		name, digest = name[:i], name[i+1:]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	return name, tag, digest
}

// Join is Split's reverse.
func Join(name, tag, digest string) string {
	if tag != "" {
		name += ":" + tag
	}
	if digest != "" {
		name += "@" + digest
	}
	return name
}

// Valid reports whether ref is strictly an image reference: a name of at
// most 255 characters, an optional tag and an optional sha256 digest.
func Valid(ref string) bool {
	if len(ref) > 512 {
		return false
	}
	name, tag, digest := Split(ref)
	return len(name) <= 255 && validName.MatchString(name) &&
		(tag == "" && !strings.HasSuffix(strings.SplitN(ref, "@", 2)[0], ":") || validTag.MatchString(tag)) &&
		(digest == "" && !strings.Contains(ref, "@") || validDigest.MatchString(digest))
}

// ValidTag and ValidDigest check a tag and a digest a registry answered.
func ValidTag(tag string) bool       { return validTag.MatchString(tag) }
func ValidDigest(digest string) bool { return validDigest.MatchString(digest) }

// Host is the registry a reference names, in its one canonical spelling;
// docker.io when it names none.
func Host(ref string) string {
	first, _, ok := strings.Cut(ref, "/")
	if !ok || !isHost(first) {
		return "docker.io"
	}
	return CanonicalHost(first)
}

// isHost tells a registry from the first part of a Docker Hub name, the way
// engines do: a dot, a port, upper case, or localhost.
func isHost(first string) bool {
	return strings.ContainsAny(first, ".:") || first == "localhost" || strings.ToLower(first) != first
}

// CanonicalHost spells a registry's address one way: lower case, no closing
// dot, no zeros before the port and no port when it is HTTPS's own, and
// docker.io for every address of Docker Hub.
func CanonicalHost(host string) string {
	host = strings.ToLower(host)
	port := ""
	if i := strings.LastIndex(host, ":"); i >= 0 && !strings.HasSuffix(host, "]") {
		host, port = host[:i], strings.TrimLeft(host[i+1:], "0")
	}
	host = strings.TrimRight(host, ".")
	if port != "" && port != "443" {
		return host + ":" + port
	}
	switch host {
	case "index.docker.io", "registry-1.docker.io", "registry.docker.io", "www.docker.io", "registry.hub.docker.com", "hub.docker.com":
		return "docker.io"
	}
	return host
}

// Floating reports a tag that moves between releases by design: none,
// latest, a channel or code name, or a bare major version.
func Floating(tag string) bool {
	v, ok := Parse(tag)
	return !ok || (len(v.Nums) == 1 && !v.IsDate())
}
