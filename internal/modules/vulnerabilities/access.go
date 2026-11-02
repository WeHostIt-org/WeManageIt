package vulnerabilities

import (
	"context"
	"net/http"
	"regexp"
	"slices"

	"wemanageit/internal/platform"
)

// scope is what a user may see: every server (all), or the servers in
// envs and what is linked to them.
type scope struct {
	all  bool
	envs []string
}

// scopeOf reads a user's server scope from the policy. Administrators and
// users the policy does not list see everything.
func (m *Module) scopeOf(ctx context.Context, u platform.User) (scope, error) {
	if u.Role == "admin" {
		return scope{all: true}, nil
	}
	g, err := m.governance(ctx)
	if err != nil {
		return scope{}, err
	}
	envs, ok := g.Access[u.ID]
	if !ok {
		return scope{all: true}, nil
	}
	if envs == nil {
		envs = []string{}
	}
	return scope{envs: envs}, nil
}

func (m *Module) requestScope(w http.ResponseWriter, r *http.Request) (scope, bool) {
	s, err := m.scopeOf(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not load access rules")
		return s, false
	}
	return s, true
}

// artifactClause limits rows to artifacts linked to the scope's servers;
// column is the artifact ID column and arg adds a query argument.
func (s scope) artifactClause(column string, arg func(any) string) string {
	if s.all {
		return "true"
	}
	return "EXISTS(SELECT 1 FROM vuln_links sl WHERE sl.artifact_id=" + column + " AND sl.environment_id::text=ANY(" + arg(s.envs) + "))"
}

// environment reports whether a server is in scope.
func (s scope) environment(id string) bool {
	return s.all || slices.Contains(s.envs, id)
}

// artifact reports whether an artifact is in scope.
func (m *Module) artifactVisible(ctx context.Context, s scope, id string) bool {
	if s.all {
		return true
	}
	var ok bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM vuln_links WHERE artifact_id::text=$1 AND environment_id::text=ANY($2))`, id, s.envs).Scan(&ok)
	return ok
}

var (
	userinfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`)
	tokens   = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|api[_-]?key|access[_-]?key)=([^&\s"']+)`)
)

// redact removes credentials that can appear in references and URLs:
// user:password@ parts and token-like query parameters.
func redact(s string) string {
	s = userinfo.ReplaceAllString(s, "${1}[redacted]@")
	return tokens.ReplaceAllString(s, "${1}=[redacted]")
}

// ServerScope reports the servers u may see in vulnerability data, for
// modules that read it (the software inventory).
func (m *Module) ServerScope(ctx context.Context, u platform.User) (all bool, envs []string, err error) {
	s, err := m.scopeOf(ctx, u)
	return s.all, s.envs, err
}
