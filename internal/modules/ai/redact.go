package ai

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The redaction pipeline (docs/AI-ASSISTANT.md#redaction): before text
// leaves for a cloud provider, secrets, tokens, IP addresses, host names,
// email addresses and an administrator's own patterns are replaced by
// placeholders. Placeholders are kept per conversation, so the same value
// gets the same placeholder on every turn; the model's reply, and the
// arguments of the tools it calls, are restored before a person or a tool
// sees them. Secrets and tokens are never restored: a reply shows
// "[secret-1]".
//
// Redaction always runs on whole texts, before anything is cut to size,
// so a secret that straddles a cut, or arrives split over several reads,
// is still masked as a whole. Every pattern is a Go (RE2) regular
// expression, so the work is linear in the text's length.

// Placeholder kinds, in the order their matches win when they overlap.
const (
	kindSecret  = "secret"
	kindToken   = "token"
	kindEmail   = "email"
	kindIP      = "ip"
	kindHost    = "host"
	kindPattern = "pattern"
)

var (
	rePEM      = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reSecretKV = regexp.MustCompile(`(?i)\b(?:pass(?:word|wd|phrase)?|pwd|secret|client[_-]?secret|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|private[_-]?key|auth[_-]?token|access[_-]?token|refresh[_-]?token|token|credentials?|session[_-]?id)\b["']?\s*[:=]\s*["']?([^\s"',;&]{3,})`)
	reURLCreds = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s:/@]+:([^\s@/]+)@`)
	reTokens   = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-)?[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|wmi[ko]?_[A-Za-z0-9_-]{16,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`)
	reBearer   = regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]{12,})`)
	reEmail    = regexp.MustCompile(`[A-Za-z0-9._%+-]+@(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]{2,24}`)
	reIPv4     = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	reIPv6     = regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}(?:%[0-9a-z]+)?`)
	reHost     = regexp.MustCompile(`\b(?:[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+([a-z]{2,24})\b`)
	// rePlaceholder finds placeholders in a model's text, to restore them.
	rePlaceholder = regexp.MustCompile(`host-(\d+)\.example\.invalid|person-(\d+)@example\.invalid|\bip-(\d+)\b|\[masked-(\d+)\]`)
)

// fileSuffixes are endings of file names, never host names.
var fileSuffixes = map[string]bool{
	"yml": true, "yaml": true, "json": true, "go": true, "js": true, "ts": true, "tsx": true, "jsx": true, "md": true, "txt": true,
	"log": true, "conf": true, "cfg": true, "py": true, "sh": true, "toml": true, "ini": true, "xml": true, "html": true, "htm": true,
	"css": true, "rs": true, "sql": true, "env": true, "lock": true, "pem": true, "crt": true, "key": true, "service": true, "socket": true,
	"timer": true, "tar": true, "gz": true, "zip": true, "tgz": true, "png": true, "jpg": true, "jpeg": true, "svg": true, "gif": true,
	"csv": true, "rb": true, "php": true, "java": true, "kt": true, "swift": true, "mjs": true, "cjs": true, "vue": true, "proto": true,
	"tf": true, "hcl": true, "nix": true, "ps": true, "bat": true, "exe": true, "dll": true, "so": true, "bak": true, "old": true, "tmp": true,
	"pid": true, "db": true, "sqlite": true, "dockerfile": true, "mod": true, "sum": true,
}

// Redactor masks one conversation's text with stable placeholders.
type Redactor struct {
	rules Redaction
	// custom are the administrator's own patterns.
	custom []*regexp.Regexp
	// By maps a value to its placeholder; Back maps a restorable
	// placeholder number of each kind to its value.
	By   map[string]string `json:"by"`
	Back map[string]string `json:"back"`
	Next map[string]int    `json:"next"`
	// Counts are how many values of each kind were masked, for the audit
	// trail; never the values.
	Counts map[string]int `json:"-"`
}

// maxPlaceholders bounds a conversation's placeholder map.
const maxPlaceholders = 5000

// NewRedactor prepares a redactor for rules, carrying a conversation's
// earlier placeholders when given. Patterns that do not compile are
// skipped; they were checked when saved.
func NewRedactor(rules Redaction, prior *Redactor) *Redactor {
	r := &Redactor{rules: rules, By: map[string]string{}, Back: map[string]string{}, Next: map[string]int{}, Counts: map[string]int{}}
	if prior != nil {
		for k, v := range prior.By {
			r.By[k] = v
		}
		for k, v := range prior.Back {
			r.Back[k] = v
		}
		for k, v := range prior.Next {
			r.Next[k] = v
		}
	}
	for _, p := range rules.Patterns {
		if re, err := regexp.Compile(p); err == nil {
			r.custom = append(r.custom, re)
		}
	}
	return r
}

// Active says the redactor masks anything at all.
func (r *Redactor) Active() bool {
	return r.rules.Secrets || r.rules.Tokens || r.rules.IPs || r.rules.Hostnames || r.rules.Emails || len(r.custom) > 0
}

type span struct {
	start, end int
	kind       string
	prio       int
}

// Mask replaces every sensitive value in text with its placeholder.
func (r *Redactor) Mask(text string) string {
	if text == "" || !r.Active() {
		return text
	}
	var spans []span
	add := func(start, end int, kind string, prio int) {
		if end > start {
			spans = append(spans, span{start, end, kind, prio})
		}
	}
	whole := func(re *regexp.Regexp, kind string, prio int) {
		for _, m := range re.FindAllStringIndex(text, -1) {
			add(m[0], m[1], kind, prio)
		}
	}
	group := func(re *regexp.Regexp, kind string, prio int) {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			if len(m) >= 4 && m[2] >= 0 {
				add(m[2], m[3], kind, prio)
			}
		}
	}
	if r.rules.Secrets {
		whole(rePEM, kindSecret, 0)
		group(reSecretKV, kindSecret, 1)
		group(reURLCreds, kindSecret, 1)
	}
	if r.rules.Tokens {
		whole(reTokens, kindToken, 2)
		group(reBearer, kindToken, 2)
	}
	if r.rules.Emails {
		for _, m := range reEmail.FindAllStringIndex(text, -1) {
			if !strings.HasSuffix(strings.ToLower(text[m[0]:m[1]]), "@example.invalid") {
				add(m[0], m[1], kindEmail, 3)
			}
		}
	}
	if r.rules.IPs {
		for _, m := range reIPv4.FindAllStringIndex(text, -1) {
			if _, err := netip.ParseAddr(text[m[0]:m[1]]); err == nil {
				add(m[0], m[1], kindIP, 4)
			}
		}
		for _, m := range reIPv6.FindAllStringIndex(text, -1) {
			s := text[m[0]:m[1]]
			// Not inside a word (std::vector), and with a digit somewhere.
			if (m[0] > 0 && isWordByte(text[m[0]-1])) || (m[1] < len(text) && isWordByte(text[m[1]])) || !strings.ContainsAny(s, "0123456789") {
				continue
			}
			if i := strings.IndexByte(s, '%'); i >= 0 {
				s = s[:i]
			}
			if strings.Count(s, ":") >= 2 {
				if _, err := netip.ParseAddr(s); err == nil {
					add(m[0], m[1], kindIP, 4)
				}
			}
		}
	}
	if r.rules.Hostnames {
		for _, m := range reHost.FindAllStringSubmatchIndex(text, -1) {
			if fileSuffixes[strings.ToLower(text[m[2]:m[3]])] {
				continue
			}
			s := text[m[0]:m[1]]
			if _, err := netip.ParseAddr(s); err == nil || strings.HasSuffix(strings.ToLower(s), "example.invalid") {
				// Placeholders are not masked again.
				continue
			}
			add(m[0], m[1], kindHost, 5)
		}
	}
	for _, re := range r.custom {
		whole(re, kindPattern, 6)
	}
	if len(spans) == 0 {
		return text
	}
	// Earliest first; at one start the stronger kind, then the longer.
	slices.SortFunc(spans, func(a, b span) int {
		if a.start != b.start {
			return a.start - b.start
		}
		if a.prio != b.prio {
			return a.prio - b.prio
		}
		return b.end - a.end
	})
	var b strings.Builder
	b.Grow(len(text))
	at := 0
	for _, s := range spans {
		if s.start < at {
			// Overlaps one already masked: extend it rather than leak a tail.
			continue
		}
		b.WriteString(text[at:s.start])
		b.WriteString(r.placeholder(s.kind, text[s.start:s.end]))
		at = s.end
	}
	b.WriteString(text[at:])
	return b.String()
}

// placeholder is a value's placeholder, made on first sight.
func (r *Redactor) placeholder(kind, value string) string {
	key := kind + "\x00" + value
	if p, ok := r.By[key]; ok {
		r.Counts[kind]++
		return p
	}
	r.Counts[kind]++
	if len(r.By) >= maxPlaceholders {
		// A full map still masks; the value is just not restored.
		return "[masked]"
	}
	r.Next[kind]++
	n := strconv.Itoa(r.Next[kind])
	var p string
	switch kind {
	case kindSecret, kindToken:
		p = "[" + kind + "-" + n + "]"
	case kindEmail:
		p = "person-" + n + "@example.invalid"
		r.Back["e"+n] = value
	case kindIP:
		p = "ip-" + n
		r.Back["i"+n] = value
	case kindHost:
		p = "host-" + n + ".example.invalid"
		r.Back["h"+n] = value
	default:
		p = "[masked-" + n + "]"
		r.Back["m"+n] = value
	}
	r.By[key] = p
	return p
}

// Restore puts real values back in place of restorable placeholders.
func (r *Redactor) Restore(text string) string {
	if len(r.Back) == 0 || text == "" {
		return text
	}
	return rePlaceholder.ReplaceAllStringFunc(text, func(m string) string {
		sub := rePlaceholder.FindStringSubmatch(m)
		for i, prefix := range []string{"h", "e", "i", "m"} {
			if sub[i+1] != "" {
				if v, ok := r.Back[prefix+sub[i+1]]; ok {
					return v
				}
			}
		}
		return m
	})
}

// RestoreValue restores placeholders in every string of a tool's
// arguments, so a tool acts on the real names.
func (r *Redactor) RestoreValue(v any) any {
	switch x := v.(type) {
	case string:
		return r.Restore(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, vv := range x {
			out[k] = r.RestoreValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, vv := range x {
			out[i] = r.RestoreValue(vv)
		}
		return out
	}
	return v
}

// Masked is the total number of values masked since the redactor was made.
func (r *Redactor) Masked() int {
	n := 0
	for _, c := range r.Counts {
		n += c
	}
	return n
}

// placeholderForms are the restorable placeholders' fixed parts: a stream
// holds back text that may be the start of one.
var placeholderForms = [][2]string{{"host-", ".example.invalid"}, {"person-", "@example.invalid"}, {"ip-", ""}, {"[masked-", "]"}}

// mayBePlaceholder says tail could still grow into a placeholder.
func mayBePlaceholder(tail string) bool {
	for _, f := range placeholderForms {
		prefix, suffix := f[0], f[1]
		if len(tail) <= len(prefix) {
			if strings.HasPrefix(prefix, tail) {
				return true
			}
			continue
		}
		if !strings.HasPrefix(tail, prefix) {
			continue
		}
		rest := tail[len(prefix):]
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		after := rest[i:]
		if after == "" {
			return true
		}
		if i > 0 && len(after) < len(suffix) && strings.HasPrefix(suffix, after) {
			return true
		}
	}
	return false
}

// Restorer restores a streamed reply: a placeholder split between two
// pieces of the stream is held back until it is whole.
type Restorer struct {
	r    *Redactor
	held string
}

// Write takes the next piece of the stream and returns what may be shown.
func (s *Restorer) Write(piece string) string {
	text := s.held + piece
	s.held = ""
	cut := strings.LastIndexAny(text, " \t\r\n\"'()<>,;!?`*|")
	tail := text[cut+1:]
	if tail != "" && len(tail) <= 48 && mayBePlaceholder(tail) {
		s.held = tail
		text = text[:cut+1]
	}
	return s.r.Restore(text)
}

// Flush returns whatever is held at the end of the stream.
func (s *Restorer) Flush() string {
	text := s.held
	s.held = ""
	return s.r.Restore(text)
}

// NewRestorer restores a stream with r's placeholders.
func (r *Redactor) NewRestorer() *Restorer { return &Restorer{r: r} }

// MaskThenCut masks text whole and only then cuts it to at most max bytes
// (on a rune boundary), so nothing sensitive can straddle the cut.
func (r *Redactor) MaskThenCut(text string, max int) (string, bool) {
	text = r.Mask(text)
	if len(text) <= max {
		return text, false
	}
	cut := max
	for cut > 0 && !utf8Start(text[cut]) {
		cut--
	}
	return text[:cut], true
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
