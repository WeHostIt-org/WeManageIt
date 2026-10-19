package probe

import (
	"net/url"
	"strings"
)

// connSecrets lists the parts of a connection string that must not appear
// in a message: the string itself and any password in it.
func connSecrets(cs string) []string {
	out := []string{cs}
	if u, err := url.Parse(strings.TrimSpace(cs)); err == nil && u.User != nil {
		if p, set := u.User.Password(); set {
			out = append(out, p, url.QueryEscape(p), url.PathEscape(p))
		}
	}
	// key=value pairs (ADO, libpq keyword form).
	for _, part := range strings.FieldsFunc(cs, func(r rune) bool { return r == ';' || r == ' ' || r == '&' || r == '?' }) {
		k, v, found := strings.Cut(part, "=")
		k = strings.ToLower(strings.TrimSpace(k))
		if found && (strings.Contains(k, "password") || k == "pwd") {
			out = append(out, strings.Trim(strings.TrimSpace(v), `'"`))
		}
	}
	// user:pass@ forms the URL parser rejects (mysql DSN) and user/pass@.
	if at := strings.LastIndex(cs, "@"); at > 0 {
		cred := cs[:at]
		if i := strings.LastIndex(cred, "//"); i >= 0 {
			cred = cred[i+2:]
		}
		if _, p, found := strings.Cut(cred, ":"); found {
			out = append(out, p)
		}
		if _, p, found := strings.Cut(cred, "/"); found {
			out = append(out, p)
		}
	}
	return out
}

// redactSecrets replaces each secret (of three or more characters) in msg.
func redactSecrets(msg string, secrets ...string) string {
	for _, sec := range secrets {
		if len(sec) >= 3 {
			msg = strings.ReplaceAll(msg, sec, "***")
		}
	}
	return msg
}

func gamedigLastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for _, l := range lines {
		// Deno prints the error first, then the stack.
		if l = strings.TrimSpace(l); l != "" {
			return browserTrim(strings.TrimPrefix(l, "error: "), 200)
		}
	}
	return ""
}
