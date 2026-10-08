// Package migrate converts other tools' configuration into WeManageIt
// Resource Sync TOML. Nothing is changed in WeManageIt: the output is meant
// to be reviewed, committed to Git and applied through a Resource Sync's
// reviewed plan. Anything that cannot be carried over is reported.
package migrate

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// Document mirrors the Resource Sync format (see docs/GITOPS.md).
type Document struct {
	Repositories []Repository `toml:"repository,omitempty"`
	Deployments  []Deployment `toml:"deployment,omitempty"`
	Stacks       []Stack      `toml:"stack,omitempty"`
}

type Repository struct {
	Name     string `toml:"name"`
	URL      string `toml:"url"`
	Provider string `toml:"provider"`
	Account  string `toml:"account,omitempty"`
	Branch   string `toml:"branch,omitempty"`
	Commit   string `toml:"commit,omitempty"`
}

type Stack struct {
	Name        string `toml:"name"`
	Project     string `toml:"project,omitempty"`
	Environment string `toml:"environment"`
	Compose     string `toml:"compose,multiline,omitempty"`
	File        string `toml:"file,omitempty"`
	Repository  string `toml:"repository,omitempty"`
	Deploy      *bool  `toml:"deploy,omitempty"`
}

type Deployment struct {
	Name        string            `toml:"name"`
	Container   string            `toml:"container,omitempty"`
	Environment string            `toml:"environment"`
	Image       string            `toml:"image"`
	Restart     string            `toml:"restart,omitempty"`
	Network     string            `toml:"network,omitempty"`
	Env         []string          `toml:"env,omitempty"`
	Command     []string          `toml:"command,omitempty"`
	Labels      map[string]string `toml:"labels,omitempty"`
	Ports       []Port            `toml:"ports,omitempty"`
	Mounts      []Mount           `toml:"mounts,omitempty"`
	Start       *bool             `toml:"start,omitempty"`
}

type Port struct {
	Host      int    `toml:"host"`
	Container int    `toml:"container"`
	Protocol  string `toml:"protocol,omitempty"`
	Bind      string `toml:"bind,omitempty"`
}

type Mount struct {
	Type     string `toml:"type,omitempty"`
	Source   string `toml:"source"`
	Target   string `toml:"target"`
	ReadOnly bool   `toml:"read_only,omitempty"`
}

// Result is a converted document and what needs attention.
type Result struct {
	Document Document
	// Notes say what was skipped or needs a manual step.
	Notes []string
}

func (r *Result) note(format string, args ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, args...))
}

// Encode renders a document as Resource Sync TOML with a review header.
func Encode(doc Document, source string) (string, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# Converted from %s by `wmi import`. Review it, commit it to Git and apply it\n# through a Resource Sync, which shows a plan before changing anything.\n\n", source)
	if err := toml.NewEncoder(&b).Encode(doc); err != nil {
		return "", err
	}
	return b.String(), nil
}

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// name turns a foreign name into a valid stack, deployment or repository
// name, noting the change.
func (r *Result) name(kind, original string) string {
	if projectName.MatchString(original) {
		return original
	}
	n := strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_':
			return c
		case c >= 'A' && c <= 'Z':
			return c + 32
		}
		return '-'
	}, original)
	n = strings.Trim(n, "-_")
	if len(n) > 63 {
		n = n[:63]
	}
	if n == "" {
		n = kind
	}
	r.note("%s %q is named %q in WeManageIt", kind, original, n)
	return n
}

// environment maps a source server or endpoint name to a WeManageIt
// environment name: explicitly, or by the same name.
func environment(mapping map[string]string, source string) string {
	if e, ok := mapping[source]; ok {
		return e
	}
	return source
}

// provider guesses the WeManageIt provider of a Git host.
func provider(host string) string {
	switch {
	case strings.Contains(host, "github"):
		return "github"
	case strings.Contains(host, "gitlab"):
		return "gitlab"
	case strings.Contains(host, "bitbucket"):
		return "bitbucket"
	case strings.Contains(host, "gitea"):
		return "gitea"
	case strings.Contains(host, "codeberg"), strings.Contains(host, "forgejo"):
		return "forgejo"
	}
	return "generic"
}

// repository adds a repository once per URL and branch and returns its name.
func (r *Result) repository(url, host, branch, commit, account string) string {
	for _, existing := range r.Document.Repositories {
		if existing.URL == url && existing.Branch == branch && existing.Commit == commit {
			return existing.Name
		}
	}
	base := r.name("repository", strings.TrimSuffix(path.Base(url), ".git"))
	name := base
	for i := 2; r.taken(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	r.Document.Repositories = append(r.Document.Repositories, Repository{Name: name, URL: url, Provider: provider(host), Account: account, Branch: branch, Commit: commit})
	if account != "" {
		r.note("repository %s uses the Git account %q: save an account with that name under Git repositories → Accounts before applying", name, account)
	}
	return name
}

func (r *Result) taken(name string) bool {
	for _, existing := range r.Document.Repositories {
		if existing.Name == name {
			return true
		}
	}
	return false
}

// lines splits newline- or comma-separated settings, dropping comments.
func lines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// port parses Docker's [ip:]host:container[/protocol].
func port(spec string) (Port, bool) {
	p := Port{}
	if i := strings.LastIndex(spec, "/"); i > 0 {
		p.Protocol, spec = spec[i+1:], spec[:i]
	}
	parts := strings.Split(spec, ":")
	if len(parts) == 3 {
		p.Bind, parts = parts[0], parts[1:]
	}
	if len(parts) != 2 {
		return p, false
	}
	var err1, err2 error
	p.Host, err1 = strconv.Atoi(parts[0])
	p.Container, err2 = strconv.Atoi(parts[1])
	return p, err1 == nil && err2 == nil && p.Host > 0 && p.Container > 0 && (p.Protocol == "" || p.Protocol == "tcp" || p.Protocol == "udp")
}

// mount parses Docker's source:target[:ro].
func mount(spec string) (Mount, bool) {
	parts := strings.Split(spec, ":")
	if len(parts) < 2 || len(parts) > 3 || !strings.HasPrefix(parts[1], "/") {
		return Mount{}, false
	}
	m := Mount{Source: parts[0], Target: parts[1], ReadOnly: len(parts) == 3 && parts[2] == "ro"}
	if strings.HasPrefix(m.Source, "/") {
		m.Type = "bind"
	}
	return m, len(parts) == 2 || parts[2] == "ro" || parts[2] == "rw"
}
