package search

import (
	"regexp"
	"strings"
)

// secretish matches values that look like credentials when someone pastes
// them into a search or a record is copied into a Case: assignments to
// secret-looking names (also inside longer names such as DB_PASSWORD or
// PGPASSWORD, and after an auth scheme such as Basic), passwords in URLs
// and on command lines, bearer tokens, JWTs, AWS access keys, private keys,
// and long opaque strings. Each keeps what its repl names ($1 is a prefix
// kept as it is); an empty repl replaces the whole match.
var secretish = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:pass(?:word)?|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|auth(?:orization)?|cookie|session|credentials?)(?:[_.-][A-Za-z0-9]+)*["']?\s*[:=]\s*(?:(?:basic|bearer|digest|token|negotiate)\s+)?)("[^"]*"|'[^']*'|\S+)`), "${1}[redacted]"},
	// scheme://user:password@host
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^/\s:@]*:)[^@\s/]+@`), "${1}[redacted]@"},
	// --password value, -password value, mysql -pvalue
	{regexp.MustCompile(`(?i)((?:^|\s)--?(?:password|passwd|pass|pwd|secret|token|api-key|access-key)\s+)("[^"]*"|'[^']*'|\S+)`), "${1}[redacted]"},
	{regexp.MustCompile(`(?i)(\bmysql(?:dump|admin)?\b[^\n]*?\s-p)([^\s-]\S*)`), "${1}[redacted]"},
	{regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`), ""},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{6,}\b`), ""},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`), ""},
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`), ""},
	{regexp.MustCompile(`\b(?:gh[pousr]_|glpat-|xox[abprs]-|sk-|sk_live_|rk_live_|wmi_)[A-Za-z0-9_-]{10,}\b`), ""},
	{regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`), ""},
}

// RedactText masks what looks like a credential in free text, keeping the
// rest readable.
func RedactText(s string) string {
	out := s
	last := len(secretish) - 1
	for i, p := range secretish {
		if p.repl != "" {
			out = p.re.ReplaceAllString(out, p.repl)
			continue
		}
		out = p.re.ReplaceAllStringFunc(out, func(v string) string {
			// Plain words and paths of letters only are not opaque.
			if i == last && !strings.ContainsAny(v, "0123456789") {
				return v
			}
			return "[redacted]"
		})
	}
	return out
}
