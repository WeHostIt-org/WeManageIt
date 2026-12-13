package vulnerabilities

import (
	"sort"
	"strings"
)

// versionCompare orders package versions for display, as Debian and RPM
// compare them closely enough to pick the highest of several fixes: runs
// of digits compare as numbers, other runs as text, and ~ sorts before
// everything, the end included.
func versionCompare(a, b string) int {
	for a != "" || b != "" {
		if strings.HasPrefix(a, "~") || strings.HasPrefix(b, "~") {
			switch {
			case !strings.HasPrefix(a, "~"):
				return 1
			case !strings.HasPrefix(b, "~"):
				return -1
			}
			a, b = a[1:], b[1:]
			continue
		}
		if a == "" {
			return -1
		}
		if b == "" {
			return 1
		}
		da, db := isDigit(a[0]), isDigit(b[0])
		if da != db {
			// Digits sort after letters and separators.
			if da {
				return 1
			}
			return -1
		}
		ra, rb := run(a, da), run(b, db)
		a, b = a[len(ra):], b[len(rb):]
		if da {
			ra, rb = strings.TrimLeft(ra, "0"), strings.TrimLeft(rb, "0")
			if len(ra) != len(rb) {
				if len(ra) < len(rb) {
					return -1
				}
				return 1
			}
		}
		if c := strings.Compare(ra, rb); c != 0 {
			return c
		}
	}
	return 0
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// run is the leading run of digits (or of other characters but ~) of s.
func run(s string, digits bool) string {
	i := 0
	for i < len(s) && isDigit(s[i]) == digits && (digits || s[i] != '~') {
		i++
	}
	return s[:i]
}

// highestFixes is, for each package and installed version of some findings,
// the highest version among their fixes, in the order the packages first
// appear.
func highestFixes(findings []PlanFinding) (keys []string, fixed map[string]string, name map[string][2]string) {
	fixed, name = map[string]string{}, map[string][2]string{}
	for _, f := range findings {
		k := f.Package + "\x00" + f.Installed
		if _, ok := name[k]; !ok {
			keys = append(keys, k)
			name[k] = [2]string{f.Package, f.Installed}
		}
		if versionCompare(f.Fixed, fixed[k]) > 0 {
			fixed[k] = f.Fixed
		}
	}
	return keys, fixed, name
}

// fixList lists findings' packages once each, as "package installed (fixed
// in version)" with the highest fixed version any of them needs.
func fixList(findings []PlanFinding) []string {
	keys, fixed, name := highestFixes(findings)
	out := []string{}
	for _, k := range keys {
		p := name[k][0] + " " + name[k][1]
		if fixed[k] != "" {
			p += " (fixed in " + fixed[k] + ")"
		}
		out = append(out, p)
	}
	return out
}

// sortedFixList is fixList by package name, for text that should read the
// same every time.
func sortedFixList(findings []PlanFinding) []string {
	out := fixList(findings)
	sort.Strings(out)
	return out
}
