package git

import (
	"net/url"
	"strings"
)

// NormalizeRemote reduces a repository address to host/path, so two
// records of the same remote compare equal however they were written:
// scheme (https, http, ssh, git), user and password, the SSH scp form
// git@host:group/repo, a default port, the case of the host, a trailing
// slash and the .git suffix are all left out. The path keeps its case, as
// some Git servers tell paths apart by case. It returns "" for an address
// it cannot read.
func NormalizeRemote(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var host, path string
	if i := strings.Index(s, "://"); i >= 0 {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return ""
		}
		host, path = u.Hostname(), u.Path
		if port := u.Port(); port != "" && !(port == "22" || port == "443" || port == "80" || port == "9418") {
			host += ":" + port
		}
	} else {
		// scp form: [user@]host:path (no scheme; a colon before any slash).
		colon := strings.Index(s, ":")
		slash := strings.Index(s, "/")
		if colon <= 0 || (slash >= 0 && slash < colon) {
			return ""
		}
		host, path = s[:colon], s[colon+1:]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")
	if host == "" || path == "" {
		return ""
	}
	return host + "/" + path
}

// SameRemote reports whether two addresses name the same repository.
func SameRemote(a, b string) bool {
	na, nb := NormalizeRemote(a), NormalizeRemote(b)
	return na != "" && na == nb
}
