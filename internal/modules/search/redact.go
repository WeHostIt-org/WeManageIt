package search

import (
	"regexp"
	"strings"
)

// secretish matches values that look like credentials when someone pastes
// them into a search: assignments to secret-looking names, bearer tokens,
// JWTs, AWS access keys, private keys, and long opaque strings.
var secretish = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b((?:pass(?:word)?|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|auth(?:orization)?|cookie|session)\s*[:=]\s*)("[^"]*"|'[^']*'|\S+)`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{6,}\b`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`\b(?:gh[pousr]_|glpat-|xox[abprs]-|sk-|wmi_)[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`[A-Za-z0-9+/_-]{32,}={0,2}`),
}

// RedactText masks what looks like a credential in free text, keeping the
// rest readable.
func RedactText(s string) string {
	out := s
	for i, re := range secretish {
		if i == 0 {
			out = re.ReplaceAllString(out, "${1}[redacted]")
			continue
		}
		out = re.ReplaceAllStringFunc(out, func(v string) string {
			// Plain words and paths of letters only are not opaque.
			if i == len(secretish)-1 && !strings.ContainsAny(v, "0123456789") {
				return v
			}
			return "[redacted]"
		})
	}
	return out
}
