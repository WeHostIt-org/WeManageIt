package agent

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"wemanageit/internal/agentprotocol"
)

var (
	repoURL     = regexp.MustCompile(`(?:https?|ftp|file|mirror\+https?)://[^\s'"\]|]+`)
	repoQuoted  = regexp.MustCompile(`'([^']+)'`)
	repoBracket = regexp.MustCompile(`\[([^|\]]+)\|([^\]]+)\]`)
)

// repositoryProblems reads which repositories a metadata refresh could
// not read (errors) or warned about, from what the package manager
// printed: apt's E: and W: lines, dnf's repository IDs, apk's WARNING and
// ERROR lines and zypper's repository names. apt repositories are named
// by the sources file under the host root that lists them.
func repositoryProblems(manager, text, hostRoot string) []agentprotocol.RepositoryProblem {
	out := []agentprotocol.RepositoryProblem{}
	seen := map[string]bool{}
	add := func(p agentprotocol.RepositoryProblem) {
		key := p.URL + "\x00" + p.Name + "\x00" + p.Message
		if seen[key] || len(out) >= 20 {
			return
		}
		seen[key] = true
		out = append(out, p)
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		var p agentprotocol.RepositoryProblem
		switch manager {
		case "apt":
			switch {
			case strings.HasPrefix(line, "E: "):
				p.Error, p.Message = true, strings.TrimPrefix(line, "E: ")
			case strings.HasPrefix(line, "W: "):
				p.Message = strings.TrimPrefix(line, "W: ")
			default:
				continue
			}
			// "The repository 'URL suite Release' ...": the URL and suite.
			if m := repoQuoted.FindStringSubmatch(p.Message); m != nil && repoURL.MatchString(m[1]) {
				f := strings.Fields(m[1])
				p.URL = f[0]
				if len(f) > 1 {
					p.URL += " " + f[1]
				}
			} else if u := repoURL.FindString(p.Message); u != "" {
				p.URL = aptBase(u)
			} else if p.Error {
				// Errors that are not about one repository say so alone.
				add(p)
				continue
			} else {
				continue
			}
			p.Name = aptSource(hostRoot, strings.Fields(p.URL)[0])
		case "dnf":
			lower := strings.ToLower(line)
			if !strings.Contains(lower, "repo") || !(strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "cannot")) {
				continue
			}
			m := repoQuoted.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			p.Name, p.Message, p.Error = m[1], strings.TrimPrefix(line, "Error: "), true
			for _, next := range lines[i:min(i+4, len(lines))] {
				if u := repoURL.FindString(next); u != "" {
					p.URL = u
					break
				}
			}
		case "apk":
			switch {
			case strings.HasPrefix(line, "ERROR: "):
				p.Error, p.Message = true, strings.TrimPrefix(line, "ERROR: ")
			case strings.HasPrefix(line, "WARNING: "):
				p.Message = strings.TrimPrefix(line, "WARNING: ")
			default:
				continue
			}
			if p.URL = strings.TrimSuffix(repoURL.FindString(p.Message), ":"); p.URL == "" {
				continue
			}
			p.Name = path.Base(p.URL)
		case "zypper":
			m := repoBracket.FindStringSubmatch(line)
			q := repoQuoted.FindStringSubmatch(line)
			lower := strings.ToLower(line)
			switch {
			case m != nil:
				p.Name, p.URL = m[1], m[2]
			case q != nil && strings.Contains(lower, "repositor"):
				p.Name = q[1]
			default:
				continue
			}
			if !(strings.Contains(lower, "invalid") || strings.Contains(lower, "problem") || strings.Contains(lower, "error") || strings.Contains(lower, "not found") || strings.Contains(lower, "failed")) {
				continue
			}
			p.Message, p.Error = line, true
		default:
			return out
		}
		add(p)
	}
	return out
}

// aptBase is a repository's base URL from a file URL in it, such as
// .../debian/dists/trixie/InRelease.
func aptBase(u string) string {
	if i := strings.Index(u, "/dists/"); i > 0 {
		return u[:i]
	}
	return u
}

// aptSource names the sources file (sources.list, or one in
// sources.list.d) that lists a repository URL, or the URL's host.
func aptSource(hostRoot, url string) string {
	want := strings.TrimSuffix(strings.TrimPrefix(url, "mirror+"), "/")
	files := []string{filepath.Join(hostRoot, "etc", "apt", "sources.list")}
	more, _ := filepath.Glob(filepath.Join(hostRoot, "etc", "apt", "sources.list.d", "*"))
	files = append(files, more...)
	for _, f := range files {
		if !strings.HasSuffix(f, ".list") && !strings.HasSuffix(f, ".sources") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil || len(b) > 1<<20 {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, "#") {
				continue
			}
			for _, u := range repoURL.FindAllString(line, -1) {
				if strings.TrimSuffix(u, "/") == want {
					return filepath.Base(f)
				}
			}
		}
	}
	host := strings.TrimPrefix(strings.TrimPrefix(want, "https://"), "http://")
	if i := strings.Index(host, "/"); i > 0 {
		host = host[:i]
	}
	return host
}
