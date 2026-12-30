// Package redact masks what looks like a credential in free text and in
// configuration files. Agents use it too, so it imports nothing of Core's.
package redact

import (
	"regexp"
	"strings"

	"wemanageit/internal/secretscan"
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

// Text masks what looks like a credential in free text, keeping the
// rest readable.
func Text(s string) string {
	return mask(s, 0)
}

// mask applies the patterns from one on.
func mask(s string, from int) string {
	out := s
	last := len(secretish) - 1
	for i, p := range secretish {
		if i < from {
			continue
		}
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

// secretName matches a setting whose name says its value is a secret, up
// to that value: "name = value" and "name: value" as in environment, INI
// and YAML files, and "name value" as in nginx, HAProxy or sshd.
var secretName = regexp.MustCompile(`(?i)(?:[A-Za-z0-9_.-]*(?:pass(?:word|wd|phrase|wort)?|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth(?:orization)?|cookie|session|credentials?|community)[A-Za-z0-9_.-]*["']?[ \t]*[:=][ \t]*|[A-Za-z0-9_.-]*(?:password|passwd|passphrase|requirepass|masterauth|secret|token|api[_-]?key|authorization)[A-Za-z0-9_.-]*["']?[ \t]+|\bstats[ \t]+auth[ \t]+)`)

// plainValues are what a setting whose name sounds secret may say without
// being one: sshd's PasswordAuthentication no.
var plainValues = map[string]bool{"yes": true, "no": true, "on": true, "off": true, "true": true, "false": true, "none": true, "{": true, "": true}

// Config masks the secrets of a configuration file, line by line and
// stricter than Text: where a setting's name says that its value is a
// secret, the whole rest of the line goes, because such values may hold
// spaces and quotes. Lines keep their number.
func Config(s string) string {
	// Whole-text patterns first: a private key spans lines.
	whole := s
	s, _ = secretscan.MaskWith(whole, func(m secretscan.Match, v string) string {
		if strings.HasSuffix(strings.TrimRight(whole[:m.Start], " \t"), "NOPASSWD:") {
			return v
		}
		return secretscan.Redaction + strings.Repeat("\n", strings.Count(v, "\n"))
	})
	out := strings.Split(s, "\n")
	for i, l := range out {
		out[i] = configLine(l)
	}
	return strings.Join(out, "\n")
}

func configLine(l string) string {
	at := 0
	for at < len(l) {
		m := secretName.FindStringIndex(l[at:])
		if m == nil {
			break
		}
		name, rest := l[at+m[0]:at+m[1]], l[at+m[1]:]
		value, tail, _ := strings.Cut(strings.TrimSpace(rest), " ")
		tail = strings.TrimSpace(tail)
		switch {
		case plainValues[strings.ToLower(strings.Trim(value, `;,"'`))] && (tail == "" || tail[0] == '#'),
			// sudo's NOPASSWD tag names no password.
			strings.HasPrefix(name, "NOPASSWD:"):
			at += m[1]
			continue
		}
		return mask(l[:at+m[1]], 1) + secretscan.Redaction
	}
	return mask(l, 1)
}
