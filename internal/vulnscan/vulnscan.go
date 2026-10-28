// Package vulnscan generates SBOMs and matches them against vulnerability
// advisories through scanner adapters. Scanners are external programs whose
// version and advisory database are recorded with every report; Trivy is the
// adapter shipped with Core.
package vulnscan

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// DB describes a scanner's advisory database: where it came from and how
// current it is.
type DB struct {
	Version      string     `json:"version"`
	UpdatedAt    *time.Time `json:"updatedAt"`
	NextUpdate   *time.Time `json:"nextUpdate"`
	DownloadedAt *time.Time `json:"downloadedAt"`
	Source       string     `json:"source"`
}

// Finding is one advisory for one package, as a scanner reports it.
type Finding struct {
	Advisory string   `json:"advisory"`
	Aliases  []string `json:"aliases"`
	Package  string   `json:"package"`
	// SourcePackage is the distribution source package the binary package
	// was built from (Debian's linux for linux-image-*), when the scanner
	// says; one advisory of one source package counts once.
	SourcePackage string     `json:"sourcePackage,omitempty"`
	Ecosystem     string     `json:"ecosystem"`
	PURL          string     `json:"purl"`
	Installed     string     `json:"installed"`
	Fixed         string     `json:"fixed"`
	Status        string     `json:"status"`
	Severity      string     `json:"severity"`
	Score         float64    `json:"score"`
	Title         string     `json:"title"`
	URL           string     `json:"url"`
	Source        string     `json:"source"`
	SourceURL     string     `json:"sourceUrl"`
	Published     *time.Time `json:"published"`
}

// Report is a scanner's answer for one SBOM. Coverage is supported, eosl
// (the operating system is past its end of support, so advisories may be
// missing) or unsupported (nothing the scanner understands was found);
// Notes explain it.
type Report struct {
	Scanner    string    `json:"scanner"`
	Version    string    `json:"version"`
	Adapter    string    `json:"adapter"`
	DB         DB        `json:"db"`
	OS         string    `json:"os"`
	Coverage   string    `json:"coverage"`
	Notes      []string  `json:"notes"`
	Packages   int       `json:"packages"`
	Ecosystems []string  `json:"ecosystems"`
	Findings   []Finding `json:"findings"`
}

var (
	cvePattern  = regexp.MustCompile(`^CVE-\d{4}-\d{4,}$`)
	ghsaPattern = regexp.MustCompile(`^GHSA(-[23456789cfghjmpqrvwx]{4}){3}$`)
)

// Key is the identifier findings are merged under: the CVE among an
// advisory's IDs when there is one, otherwise a GHSA, otherwise the
// smallest ID.
func Key(advisory string, aliases []string) string {
	ids := append([]string{advisory}, aliases...)
	sort.Strings(ids)
	for _, match := range []*regexp.Regexp{cvePattern, ghsaPattern} {
		for _, id := range ids {
			if match.MatchString(id) {
				return id
			}
		}
	}
	return ids[0]
}

// Provisional reports whether an ID is a placeholder rather than a
// published advisory, such as Debian's TEMP- entries.
func Provisional(id string) bool {
	return !cvePattern.MatchString(id) && !ghsaPattern.MatchString(id) && strings.HasPrefix(id, "TEMP-")
}

// Normalize merges findings that are the same advisory for the same package
// and version under different IDs, keeping every alias.
func Normalize(in []Finding) []Finding {
	out := []Finding{}
	index := map[string]int{}
	for _, f := range in {
		f.Aliases = aliases(f.Advisory, f.Aliases)
		key := Key(f.Advisory, f.Aliases)
		f.Aliases = aliases(key, append(f.Aliases, f.Advisory))
		f.Advisory = key
		id := key + "\x00" + f.Package + "\x00" + f.Installed
		if i, ok := index[id]; ok {
			kept := &out[i]
			kept.Aliases = aliases(kept.Advisory, append(kept.Aliases, f.Aliases...))
			if kept.Fixed == "" {
				kept.Fixed = f.Fixed
			}
			if kept.SourcePackage == "" {
				kept.SourcePackage = f.SourcePackage
			}
			if rank(f.Severity) > rank(kept.Severity) {
				kept.Severity = f.Severity
			}
			if f.Score > kept.Score {
				kept.Score = f.Score
			}
			continue
		}
		index[id] = len(out)
		out = append(out, f)
	}
	return out
}

func aliases(primary string, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if id != "" && id != primary && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// Severities from most to least severe.
var Severities = []string{"CRITICAL", "HIGH", "MEDIUM", "LOW", "UNKNOWN"}

func rank(s string) int {
	i := slices.Index(Severities, s)
	if i < 0 {
		return 0
	}
	return len(Severities) - i
}
