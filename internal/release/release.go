// Package release decides the next semantic version from the commits since
// the last release and writes its changelog and description.
//
// The first release is 1.0.0. After that:
//   - major (2.0.0) for an explicit breaking change: "BREAKING CHANGE" in a
//     commit message, a Conventional Commits "!" (feat!: …), a "Breaking:"
//     subject or a [major] tag;
//   - minor (1.1.0) for a new feature: a subject starting with Add,
//     Implement, Introduce, Support, Enable or Allow, a "feat:" prefix or a
//     [minor] tag;
//   - patch (1.0.1) for anything else that changes what ships.
//
// Only commits that change shipped files (the server, agent, CLI, web app
// or images) count. Documentation, tests, CI and deployment examples alone
// do not produce a release. [skip release] leaves a commit out entirely.
//
// A commit that holds several changes brings a file in changelog/ that lists
// them (see ParseNotes). Its lines then stand in the changelog in place of the
// commit's subject.
package release

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Version is a semantic version without pre-release parts.
type Version struct{ Major, Minor, Patch int }

var semver = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// Parse reads 1.2.3 or v1.2.3.
func Parse(s string) (Version, bool) {
	m := semver.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return Version{a, b, c}, true
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Less orders versions.
func (v Version) Less(o Version) bool {
	if v.Major != o.Major {
		return v.Major < o.Major
	}
	if v.Minor != o.Minor {
		return v.Minor < o.Minor
	}
	return v.Patch < o.Patch
}

// Bump is the size of a change.
type Bump int

const (
	None Bump = iota
	Patch
	Minor
	Major
)

func (b Bump) String() string { return [...]string{"none", "patch", "minor", "major"}[b] }

// ParseBump reads patch, minor or major.
func ParseBump(s string) (Bump, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "patch":
		return Patch, true
	case "minor":
		return Minor, true
	case "major":
		return Major, true
	}
	return None, false
}

// Next applies a bump.
func (v Version) Next(b Bump) Version {
	switch b {
	case Major:
		return Version{v.Major + 1, 0, 0}
	case Minor:
		return Version{v.Major, v.Minor + 1, 0}
	case Patch:
		return Version{v.Major, v.Minor, v.Patch + 1}
	}
	return v
}

// Commit is one non-merge commit with the files it changed.
type Commit struct {
	SHA     string
	Subject string
	Body    string
	Files   []string
	// Notes are the commit's own changelog lines, when it has any.
	Notes []Note
}

// Kind groups a commit in the changelog.
type Kind int

const (
	Other Kind = iota
	Fix
	Feature
	Breaking
)

// groups are the changelog's headings, in their order.
var groups = []struct {
	kind  Kind
	title string
}{{Breaking, "Breaking changes"}, {Feature, "Features"}, {Fix, "Fixes and improvements"}, {Other, "Documentation, tests and tooling"}}

// Note is one line of a changelog file. Area, which may be empty, is the part
// of the product it belongs to.
type Note struct {
	Kind Kind
	Area string
	Text string
}

// ParseNotes reads a changelog file: the changelog's own headings (###), an
// area below one where that helps (####), and a list item for every change. An
// item may go on over indented lines.
//
//	### Features
//
//	#### Cloud
//
//	- Import a provider's invoices from a CSV file.
func ParseNotes(text string) ([]Note, error) {
	var out []Note
	kind, area, known, item := Other, "", false, false
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			item = false
		case strings.HasPrefix(line, "### "):
			known, item, area = false, false, ""
			for _, g := range groups {
				if strings.EqualFold(g.title, strings.TrimSpace(line[4:])) {
					kind, known = g.kind, true
				}
			}
			if !known {
				return nil, fmt.Errorf("line %d: %q is not a heading of the changelog", i+1, trimmed)
			}
		case strings.HasPrefix(line, "#### ") && known:
			area, item = strings.TrimSpace(line[5:]), false
		case strings.HasPrefix(line, "- ") && known && len(trimmed) > 2:
			out, item = append(out, Note{Kind: kind, Area: area, Text: strings.TrimSpace(line[2:])}), true
		case item && strings.HasPrefix(line, "  "):
			out[len(out)-1].Text += " " + trimmed
		default:
			return nil, fmt.Errorf("line %d: %q is neither a heading nor a list item below one", i+1, trimmed)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("it lists no changes")
	}
	return out, nil
}

var (
	conventional = regexp.MustCompile(`^([a-zA-Z]+)(\([^)]*\))?(!)?:\s*`)
	featureVerbs = map[string]bool{"add": true, "adds": true, "added": true, "implement": true, "implements": true, "introduce": true, "introduces": true,
		"support": true, "supports": true, "enable": true, "enables": true, "allow": true, "allows": true, "new": true}
)

// Classify returns a commit's group and the bump it asks for. Commits that
// change no shipped files ask for no bump.
func Classify(c Commit) (Kind, Bump) {
	subject := strings.TrimSpace(c.Subject)
	lower := strings.ToLower(subject)
	text := subject + "\n" + c.Body
	kind := Fix
	switch m := conventional.FindStringSubmatch(subject); {
	case strings.Contains(text, "BREAKING CHANGE") || strings.Contains(text, "BREAKING-CHANGE") || strings.Contains(lower, "[major]") ||
		strings.HasPrefix(lower, "breaking:") || (m != nil && m[3] == "!"):
		kind = Breaking
	case strings.Contains(lower, "[minor]"):
		kind = Feature
	case strings.Contains(lower, "[patch]"):
		kind = Fix
	case m != nil:
		switch strings.ToLower(m[1]) {
		case "feat", "feature":
			kind = Feature
		case "docs", "test", "tests", "ci", "chore", "style", "build":
			kind = Other
		}
	default:
		if featureVerbs[strings.ToLower(strings.Fields(subject + " x")[0])] {
			kind = Feature
		}
	}
	if !Shipped(c.Files) {
		return Other, None
	}
	return kind, bumps[kind]
}

var bumps = map[Kind]Bump{Other: Patch, Fix: Patch, Feature: Minor, Breaking: Major}

// Shipped reports whether any file ends up in a released binary or image.
func Shipped(files []string) bool {
	for _, f := range files {
		f = strings.TrimPrefix(f, "./")
		if strings.HasSuffix(f, "_test.go") || strings.Contains(f, "/testdata/") || strings.HasPrefix(f, "web/tests/") {
			continue
		}
		switch {
		case strings.HasPrefix(f, "cmd/") && !strings.HasPrefix(f, "cmd/release/") && !strings.HasPrefix(f, "cmd/clients/") && !strings.HasPrefix(f, "cmd/openapi/"),
			strings.HasPrefix(f, "internal/") && !strings.HasPrefix(f, "internal/release/"),
			strings.HasPrefix(f, "web/src/"), strings.HasPrefix(f, "web/public/"),
			f == "web/index.html", f == "web/package.json", f == "web/package-lock.json", f == "web/vite.config.ts",
			f == "go.mod", f == "go.sum", f == "Dockerfile", f == "Dockerfile.agent", f == ".dockerignore", f == "scripts/wmi-entrypoint.sh":
			return true
		}
	}
	return false
}

// Entry is one changelog line.
type Entry struct {
	Kind    Kind
	Area    string
	SHA     string
	Subject string
}

// Release is a planned release.
type Release struct {
	Version  Version
	Previous *Version
	Bump     Bump
	Entries  []Entry
	// Skip is set, with Reason, when nothing shipped changed.
	Skip   bool
	Reason string
}

var skip = regexp.MustCompile(`(?i)\[(skip release|no release|release skip)\]`)

// Plan decides the next release from the commits since previous (nil for
// the first release). force, when not None, replaces the decided bump.
func Plan(previous *Version, commits []Commit, force Bump) Release {
	r := Release{Previous: previous}
	for _, c := range commits {
		if skip.MatchString(c.Subject + "\n" + c.Body) {
			continue
		}
		kind, bump := Classify(c)
		// A file's features and breaking changes count, whatever the subject says.
		if bump != None {
			for _, n := range c.Notes {
				bump = max(bump, bumps[n.Kind])
			}
		}
		r.Bump = max(r.Bump, bump)
		if len(c.Notes) > 0 {
			for _, n := range c.Notes {
				r.Entries = append(r.Entries, Entry{Kind: n.Kind, Area: n.Area, SHA: c.SHA, Subject: n.Text})
			}
			continue
		}
		r.Entries = append(r.Entries, Entry{Kind: kind, SHA: c.SHA, Subject: strings.TrimSpace(conventional.ReplaceAllString(c.Subject, ""))})
	}
	if force != None {
		r.Bump = force
	}
	switch {
	case previous == nil:
		// The first release starts the 1.x line whatever the commits say.
		r.Version, r.Bump = Version{1, 0, 0}, Major
	case r.Bump == None:
		r.Version, r.Skip = *previous, true
		r.Reason = "No shipped files changed since " + previous.String()
		if len(r.Entries) == 0 {
			r.Reason = "No commits since " + previous.String()
		}
	default:
		r.Version = previous.Next(r.Bump)
	}
	return r
}

// Count returns the number of entries of a kind.
func (r Release) Count(k Kind) int {
	n := 0
	for _, e := range r.Entries {
		if e.Kind == k {
			n++
		}
	}
	return n
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Summary is the release's one-paragraph description.
func (r Release) Summary() string {
	if r.Previous == nil {
		return fmt.Sprintf("WeManageIt %s is the first versioned release of the server and agent images.", r.Version)
	}
	parts := []string{}
	if n := r.Count(Breaking); n > 0 {
		parts = append(parts, plural(n, "breaking change", "breaking changes"))
	}
	if n := r.Count(Feature); n > 0 {
		parts = append(parts, plural(n, "new feature", "new features"))
	}
	if n := r.Count(Fix); n > 0 {
		parts = append(parts, plural(n, "fix or improvement", "fixes and improvements"))
	}
	counts := ""
	if len(parts) > 0 {
		counts = ", with " + strings.Join(parts, ", ")
	}
	why := map[Bump]string{
		Major: "It is not fully backwards compatible: read the breaking changes before upgrading.",
		Minor: "It adds features and stays compatible with " + r.Previous.String() + ".",
		Patch: "It fixes problems and stays compatible with " + r.Previous.String() + ".",
	}[r.Bump]
	return fmt.Sprintf("WeManageIt %s is a %s release since %s%s. %s", r.Version, r.Bump, r.Previous, counts, why)
}

// Section renders the changelog section for this release. commitURL, when
// not empty, links each commit (it is followed by the SHA).
func (r Release) Section(date, commitURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s — %s\n\n", r.Version, date)
	any := false
	for _, g := range groups {
		// Lines without an area come first, then each area in the order it appears.
		areas, lines := []string{""}, map[string][]string{}
		for _, e := range r.Entries {
			if e.Kind != g.kind {
				continue
			}
			short := e.SHA
			if len(short) > 8 {
				short = short[:8]
			}
			ref := "`" + short + "`"
			if commitURL != "" {
				ref = "[`" + short + "`](" + commitURL + e.SHA + ")"
			}
			if e.Area != "" && lines[e.Area] == nil {
				areas = append(areas, e.Area)
			}
			lines[e.Area] = append(lines[e.Area], "- "+e.Subject+" ("+ref+")")
		}
		if len(lines) == 0 {
			continue
		}
		any = true
		fmt.Fprintf(&b, "### %s\n\n", g.title)
		for _, area := range areas {
			if len(lines[area]) == 0 {
				continue
			}
			if area != "" {
				fmt.Fprintf(&b, "#### %s\n\n", area)
			}
			b.WriteString(strings.Join(lines[area], "\n") + "\n\n")
		}
	}
	if !any {
		b.WriteString("No recorded changes.\n\n")
	}
	return b.String()
}

// Notes is the GitLab release description: the summary, the images, upgrade
// steps and the changelog section.
func (r Release) Notes(date, commitURL string, images []string) string {
	var b strings.Builder
	b.WriteString(r.Summary() + "\n\n")
	if len(images) > 0 {
		b.WriteString("### Images\n\n")
		for _, img := range images {
			fmt.Fprintf(&b, "- `%s:%s`\n", img, r.Version)
		}
		fmt.Fprintf(&b, "\nThe same images are also tagged `%d.%d`, `%d` and `latest`.\n\n", r.Version.Major, r.Version.Minor, r.Version.Major)
	}
	b.WriteString("### Upgrading\n\nPull the new server image and restart it; database changes are applied on start. Update agents to the same version.")
	if r.Bump == Major && r.Previous != nil {
		b.WriteString(" Back up the database and the data volume first, and read the breaking changes below.")
	}
	b.WriteString("\n\n")
	section := r.Section(date, commitURL)
	// The release title already names the version.
	b.WriteString(strings.Replace(section, "## "+r.Version.String()+" — "+date+"\n\n", "", 1))
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// Latest returns the highest version among tags, or nil.
func Latest(tags []string) *Version {
	var out *Version
	for _, t := range tags {
		if v, ok := Parse(t); ok && (out == nil || out.Less(v)) {
			v := v
			out = &v
		}
	}
	return out
}

// Sorted returns the versions among tags in ascending order.
func Sorted(tags []string) []Version {
	out := []Version{}
	for _, t := range tags {
		if v, ok := Parse(t); ok {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	return out
}
