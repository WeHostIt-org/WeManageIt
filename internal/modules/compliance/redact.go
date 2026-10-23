package compliance

import (
	"regexp"

	"wemanageit/internal/platform"
)

var (
	userinfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`)
	tokens   = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|api[_-]?key|access[_-]?key|private[_-]?key)(["']?\s*[=:]\s*["']?)([^&\s"',}]+)`)
	// secretKeys are keys whose values are credentials whatever they hold
	// (registry-auth, a TLS key), beyond the audit trail's own list.
	secretKeys = regexp.MustCompile(`(?i)(^|[-_.])(auth|token|password|passwd|secret|credentials?|private[-_]?key|api[-_]?key|tlskey)($|[-_.])`)
)

// redactString removes credentials in URLs and key=value pairs.
func redactString(s string) string {
	s = userinfo.ReplaceAllString(s, "${1}[redacted]@")
	return tokens.ReplaceAllString(s, "${1}${2}[redacted]")
}

// redactValue redacts secret-looking keys (as the audit trail does) and
// credentials inside strings, anywhere in a JSON-like value.
func redactValue(v any) any {
	v = platform.Redact(v)
	switch t := v.(type) {
	case string:
		return redactString(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			if secretKeys.MatchString(k) {
				out[k] = "[redacted]"
				continue
			}
			out[k] = redactValue(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = redactValue(x)
		}
		return out
	}
	return v
}
