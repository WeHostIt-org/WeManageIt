// Package secretscan finds credentials in text: private keys, cloud and
// Git hosting keys, bearer and basic authorization, JWTs, passwords in
// addresses and on command lines, values given to secret-looking names,
// and long random-looking strings (by their entropy). Security analytics'
// log scanner (docs/SECRET-SCANNING.md), Observe's optional masking at
// ingest and the Flows Secret Scan node use it.
//
// It reports where a secret is and of what kind; callers keep only a
// masked copy of the text and, where they need to recognise the same
// secret again, a keyed fingerprint. The value itself is never returned to
// a person or stored.
package secretscan

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Kinds of secret, as Find names them.
const (
	PrivateKey    = "private_key"
	CloudKey      = "cloud_key"
	GitToken      = "git_token"
	ChatToken     = "chat_token"
	PaymentKey    = "payment_key"
	APIKey        = "api_key"
	JWT           = "jwt"
	Bearer        = "bearer_token"
	BasicAuth     = "basic_auth"
	URLPassword   = "url_password"
	Password      = "password"
	HighEntropy   = "high_entropy"
	PlatformToken = "platform_token"
)

// Kinds lists every kind, for filters and labels.
var Kinds = []string{PrivateKey, CloudKey, GitToken, ChatToken, PaymentKey, APIKey, JWT, Bearer, BasicAuth, URLPassword, Password, HighEntropy, PlatformToken}

// Match is one secret found: its kind and where its value is in the text
// (bytes [Start, End)).
type Match struct {
	Kind       string
	Start, End int
}

// MaxText is the most of one text Find reads; the rest is not looked at.
const MaxText = 64 << 10

type pattern struct {
	kind string
	re   *regexp.Regexp
	// group is the submatch holding the value (0 for the whole match).
	group int
	// check, when set, must accept the value.
	check func(string) bool
	// need lists lower-case text one of which the pattern's matches always
	// hold: without any of them the pattern is not run (most lines hold
	// none, and each pattern skipped is a pass over the text saved).
	need []string
}

var patterns = []pattern{
	{PrivateKey, regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----|$)`), 0, nil, []string{"private key"}},
	{CloudKey, regexp.MustCompile(`\b((?:AKIA|ASIA|AGPA|AIDA|AROA|ANPA)[A-Z0-9]{16})\b`), 1, nil, []string{"akia", "asia", "agpa", "aida", "aroa", "anpa"}},
	{CloudKey, regexp.MustCompile(`\b(AIza[0-9A-Za-z_-]{35})\b`), 1, nil, []string{"aiza"}},
	{GitToken, regexp.MustCompile(`\b((?:gh[pousr]_[A-Za-z0-9]{30,})|(?:github_pat_[A-Za-z0-9_]{40,})|(?:glpat-[A-Za-z0-9_-]{20,})|(?:gl(?:dt|rt|cbt|ptt|ft|imt|agent|oas|soat)-[A-Za-z0-9_-]{20,}))\b`), 1, nil, []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "glpat-", "gldt-", "glrt-", "glcbt-", "glptt-", "glft-", "glimt-", "glagent-", "gloas-", "glsoat-"}},
	{ChatToken, regexp.MustCompile(`\b(xox[abposr]-[A-Za-z0-9-]{10,})\b`), 1, nil, []string{"xox"}},
	{ChatToken, regexp.MustCompile(`(https://hooks\.slack\.com/services/[A-Za-z0-9/_-]{20,})`), 1, nil, []string{"hooks.slack.com"}},
	{PaymentKey, regexp.MustCompile(`\b((?:sk|rk)_live_[A-Za-z0-9]{20,})\b`), 1, nil, []string{"_live_"}},
	{APIKey, regexp.MustCompile(`\b(sk-(?:proj-|ant-[a-z0-9]+-)?[A-Za-z0-9_-]{32,})\b`), 1, nil, []string{"sk-"}},
	{PlatformToken, regexp.MustCompile(`\b(wmi_[A-Za-z0-9_-]{16,})\b`), 1, nil, []string{"wmi_"}},
	{JWT, regexp.MustCompile(`\b(eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{16,})\b`), 1, nil, []string{"eyj"}},
	{Bearer, regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]{16,})`), 1, opaque, []string{"bearer"}},
	// OAuth codes and tokens, and request signatures, in a URL query or
	// fragment (?code=, &access_token=, #id_token=, X-Amz-Signature=).
	{Bearer, regexp.MustCompile(`(?i)[?&#;\s](?:code|access_token|id_token|refresh_token|client_secret|x-amz-signature|x-goog-signature|signature|sig)=([A-Za-z0-9._~%+/=-]{8,})`), 1, realValue, []string{"code=", "token=", "secret=", "signature=", "sig="}},
	{BasicAuth, regexp.MustCompile(`(?i)\bauthorization\s*[:=]\s*["']?basic\s+([A-Za-z0-9+/=]{8,})`), 1, nil, []string{"authorization"}},
	{URLPassword, regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]{1,20}://[^/\s:@"']{1,128}:([^@\s/"']{1,256})@`), 1, realValue, []string{"://"}},
	{Password, regexp.MustCompile(`(?i)(?:^|\s)--?(?:password|passwd|pass|pwd|secret|token|api-key|access-key|client-secret)(?:\s+|=)("[^"]{4,}"|'[^']{4,}'|[^\s"'-][^\s"']{3,})`), 1, realValue, []string{"pass", "pwd", "secret", "token", "api-key", "access-key"}},
	{Password, regexp.MustCompile(`(?i)\bmysql(?:dump|admin)?\b[^\n]*?\s-p([^\s-][^\s]{3,})`), 1, realValue, []string{"mysql"}},
	{Password, regexp.MustCompile(`(?i)\b[A-Za-z0-9_.-]*(?:password|passwd|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret|credentials?)["']?\s*[:=]\s*("[^"\n]{4,}"|'[^'\n]{4,}'|[^\s,;"'}\]][^\s,;"'}\]]{3,})`), 1, realValue, []string{"pass", "pwd", "secret", "token", "key", "credential"}},
}

// tokenRuns finds long runs of token characters, for the entropy check: as
// the expression [A-Za-z0-9+/_=-]{32,512} would, at most n of them (all
// when n is negative), in one
// pass (a counted repetition of 512 makes the expression itself slow).
func tokenRuns(text string, n int) [][2]int {
	var out [][2]int
	for i := 0; i < len(text) && (n < 0 || len(out) < n); {
		if !isTokenByte(text[i]) {
			i++
			continue
		}
		j := i
		for j < len(text) && isTokenByte(text[j]) {
			j++
		}
		for s := i; j-s >= 32 && (n < 0 || len(out) < n); {
			e := min(j, s+512)
			out = append(out, [2]int{s, e})
			s = e
		}
		i = j
	}
	return out
}

func isTokenByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '_' || c == '=' || c == '-'
}

// containsAny says whether s holds one of subs; none listed is always.
func containsAny(s string, subs []string) bool {
	if len(subs) == 0 {
		return true
	}
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

// placeholders are values that are not secrets: masked, empty or
// templated.
var placeholder = regexp.MustCompile(`(?i)^(?:\*+|x+|\.+|-+|_+|#+|null|nil|none|true|false|undefined|empty|changeme|change_me|password|secret|token|example|sample|dummy|test|redacted|\[redacted\]|<[^>]*>|\$\{[^}]*\}|\$[A-Z_][A-Z0-9_]*|\{\{[^}]*\}\}|%[a-z]|%\([^)]*\)s|\(hidden\)|\(sensitive\)|masked|\*\*\*[^*]*\*\*\*)$`)

// realValue refuses placeholders and values that are only a reference.
func realValue(v string) bool {
	v = strings.Trim(v, `"'`)
	if len(v) < 4 || placeholder.MatchString(v) || strings.Contains(v, "[redacted") {
		return false
	}
	// References to a value elsewhere: ${VAR}, $VAR, $(cmd), <your key>,
	// {{ template }}, %(name)s.
	for _, p := range []string{"$", "<", "{{", "%(", "%s"} {
		if strings.HasPrefix(v, p) {
			return false
		}
	}
	// A value of one repeated character is a mask, not a secret.
	same := true
	for i := 1; i < len(v); i++ {
		if v[i] != v[0] {
			same = false
			break
		}
	}
	return !same
}

// opaque accepts a token with letters and digits, not a plain word.
func opaque(v string) bool {
	return realValue(v) && strings.ContainsAny(v, "0123456789") && strings.IndexFunc(v, func(r rune) bool { return r >= 'A' && r <= 'z' }) >= 0
}

// Entropy is a string's Shannon entropy in bits per character.
func Entropy(s string) float64 {
	if s == "" {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	n := float64(len(s))
	e := 0.0
	for _, c := range counts {
		if c > 0 {
			p := float64(c) / n
			e -= p * math.Log2(p)
		}
	}
	return e
}

// randomLooking says whether a long token looks like a random secret rather
// than a hash, an ID or a word: mixed case and digits, high entropy, not
// only hexadecimal (hashes and container IDs) and not a UUID.
func randomLooking(v string) bool {
	t := strings.TrimRight(v, "=")
	if len(t) < 32 {
		return false
	}
	var lower, upper, digit, other bool
	hexOnly := true
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
			if c > 'f' {
				hexOnly = false
			}
		case c >= 'A' && c <= 'Z':
			upper = true
			if c > 'F' {
				hexOnly = false
			}
		case c >= '0' && c <= '9':
			digit = true
		default:
			other = true
			hexOnly = false
		}
	}
	if hexOnly || !(lower && upper && digit) {
		return false
	}
	// Paths and dotted names are not tokens.
	if strings.Count(t, "/") > 2 || strings.Count(t, "-") > 4 {
		return false
	}
	_ = other
	return Entropy(t) >= 4.3
}

// Find lists the secrets in text, in order, without overlaps: a more
// specific pattern wins over a generic one for the same place. It reads
// at most MaxText bytes and reports at most 64 matches of each pattern.
func Find(text string) []Match {
	if len(text) > MaxText {
		text = text[:MaxText]
	}
	return find(text, 64)
}

// find is Find with a limit per pattern (none when limit is negative).
func find(text string, limit int) []Match {
	var out []Match
	// taken marks the bytes a match or a marker already holds, so each
	// check costs the match's length, not the number of matches.
	var taken []bool
	mark := func(s, e int) {
		if taken == nil {
			taken = make([]bool, len(text))
		}
		for i := s; i < e; i++ {
			taken[i] = true
		}
	}
	isTaken := func(s, e int) bool {
		if taken == nil {
			return false
		}
		for i := s; i < e; i++ {
			if taken[i] {
				return true
			}
		}
		return false
	}
	// What a mask already wrote ([redacted], [redacted:kind] and
	// [redacted:kind:fingerprint]) is not a secret: a fingerprint after a
	// kind such as api_key would otherwise read as its value.
	if strings.Contains(text, "[redacted") {
		for _, m := range anyMarker.FindAllStringIndex(text, -1) {
			mark(m[0], m[1])
		}
	}
	lower := strings.ToLower(text)
	for _, p := range patterns {
		if !containsAny(lower, p.need) {
			continue
		}
		for _, loc := range p.re.FindAllStringSubmatchIndex(text, limit) {
			s, e := loc[2*p.group], loc[2*p.group+1]
			if s < 0 || e <= s {
				continue
			}
			v := text[s:e]
			if p.check != nil && !p.check(v) {
				continue
			}
			// Quotes around a value are not part of it.
			if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
				s, e = s+1, e-1
			}
			if !isTaken(s, e) {
				out = append(out, Match{Kind: p.kind, Start: s, End: e})
				mark(s, e)
			}
		}
	}
	for _, loc := range tokenRuns(text, limit) {
		s, e := loc[0], loc[1]
		// A token inside a longer word (such as a path) is not one.
		if s > 0 && isWordByte(text[s-1]) || e < len(text) && isWordByte(text[e]) {
			continue
		}
		if randomLooking(text[s:e]) && !isTaken(s, e) {
			out = append(out, Match{Kind: HighEntropy, Start: s, End: e})
			mark(s, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// FindAll lists every secret in text, however long, with no limit on
// matches: it reads overlapping windows of MaxText bytes, each starting
// half a window after the one before, and takes from each window the
// matches that start in its first half (all of them from the last), so
// a secret up to half a window long is always seen whole, wherever it
// falls. The work stays linear: each byte is read at most twice.
func FindAll(text string) []Match {
	if len(text) <= MaxText {
		return find(text, -1)
	}
	const step = MaxText / 2
	var out []Match
	end := 0
	for off := 0; off < len(text); off += step {
		last := off+MaxText >= len(text)
		part := text[off:min(len(text), off+MaxText)]
		for _, m := range find(part, -1) {
			if !last && m.Start >= step {
				continue
			}
			s, e := m.Start+off, m.End+off
			if s < end {
				continue
			}
			out = append(out, Match{Kind: m.Kind, Start: s, End: e})
			end = e
		}
		if last {
			break
		}
	}
	return out
}
func isWordByte(c byte) bool {
	return c == '.' || c == '\\' || c >= 0x80
}

// Redaction is what a masked secret is written as.
const Redaction = "[redacted]"

// Mask writes text with every secret Find finds replaced by [redacted]
// (and [redacted:<kind>] with kinds).
func Mask(text string, kinds bool) string {
	ms := Find(text)
	if len(ms) == 0 {
		if len(text) > MaxText {
			return text[:MaxText]
		}
		return text
	}
	if len(text) > MaxText {
		text = text[:MaxText]
	}
	var b strings.Builder
	last := 0
	for _, m := range ms {
		b.WriteString(text[last:m.Start])
		if kinds {
			b.WriteString("[redacted:" + m.Kind + "]")
		} else {
			b.WriteString(Redaction)
		}
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String()
}

// MaskWith writes text with every secret replaced by what with returns for
// it, keeping the whole text, however long (FindAll). It returns text
// itself and 0 when nothing was found.
func MaskWith(text string, with func(m Match, value string) string) (string, int) {
	ms := FindAll(text)
	if len(ms) == 0 {
		return text, 0
	}
	var b strings.Builder
	last := 0
	for _, m := range ms {
		b.WriteString(text[last:m.Start])
		b.WriteString(with(m, text[m.Start:m.End]))
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String(), len(ms)
}

// anyMarker matches every masked value: [redacted], [redacted:kind] and
// [redacted:kind:fingerprint].
var anyMarker = regexp.MustCompile(`\[redacted(?::[a-z_]{2,20}(?::[0-9a-f]{24})?)?\]`)

// markerPattern matches what MaskWith writes for Marker.
var markerPattern = regexp.MustCompile(`\[redacted:([a-z_]{2,20}):([0-9a-f]{24})\]`)

// Marker is a masked secret that still says its kind and fingerprint, so a
// scanner reading the masked text later records it without the value.
func Marker(kind, fingerprint string) string {
	return "[redacted:" + kind + ":" + fingerprint + "]"
}

// FindMarkers finds the masked secrets Marker wrote, as matches whose Kind
// is the kind; the fingerprint is returned beside each.
func FindMarkers(text string) ([]Match, []string) {
	if len(text) > MaxText {
		text = text[:MaxText]
	}
	var ms []Match
	var fps []string
	for _, loc := range markerPattern.FindAllStringSubmatchIndex(text, 50) {
		kind := text[loc[2]:loc[3]]
		if !slices.Contains(Kinds, kind) {
			continue
		}
		ms = append(ms, Match{Kind: kind, Start: loc[0], End: loc[1]})
		fps = append(fps, text[loc[4]:loc[5]])
	}
	return ms, fps
}

// Fingerprint is a keyed hash of a secret's value, so the same secret seen
// again is recognised without keeping it: 24 hexadecimal digits of
// HMAC-SHA-256 under key.
func Fingerprint(key []byte, kind, value string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write([]byte(value))
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// Inventory is the kind of a value Core keeps itself. Find does not report
// it: who knows the values looks for them.
const Inventory = "inventory"

// Label is a kind in words, for people.
func Label(kind string) string {
	switch kind {
	case Inventory:
		return "Secret from the inventory"
	case PrivateKey:
		return "Private key"
	case CloudKey:
		return "Cloud access key"
	case GitToken:
		return "Git hosting token"
	case ChatToken:
		return "Chat token or webhook"
	case PaymentKey:
		return "Payment key"
	case APIKey:
		return "API key"
	case JWT:
		return "JSON Web Token"
	case Bearer:
		return "Bearer token"
	case BasicAuth:
		return "Basic authorization"
	case URLPassword:
		return "Password in an address"
	case Password:
		return "Password or secret value"
	case HighEntropy:
		return "Random-looking string"
	case PlatformToken:
		return "WeManageIt token"
	}
	return kind
}
