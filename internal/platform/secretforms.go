package platform

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Redacted takes a secret's place in text.
const Redacted = "[REDACTED]"

// minLine is the shortest line of a value that is hidden on its own: a
// lone brace or "end" would take unrelated text with it.
const minLine = 6

// SecretForms are the ways a program may write a value it was given: as it
// is, and escaped for JSON, YAML, a shell, a URL or a Compose file, where a
// dollar sign is doubled. A value of several lines is also returned line
// by line, since YAML indents them. The longest is first, so that replacing
// them in order leaves no rest.
func SecretForms(value string) []string {
	if value == "" {
		return nil
	}
	out := []string{}
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	escaped := func(v string) {
		add(v)
		for _, html := range []bool{false, true} {
			var b bytes.Buffer
			e := json.NewEncoder(&b)
			e.SetEscapeHTML(html)
			if e.Encode(v) == nil {
				text := strings.TrimSuffix(b.String(), "\n")
				add(text[1 : len(text)-1])
			}
		}
		for _, quoted := range []string{strconv.Quote(v), strconv.QuoteToASCII(v)} {
			add(quoted[1 : len(quoted)-1])
			add(yamlEscapes.Replace(quoted[1 : len(quoted)-1]))
		}
		// YAML and SQL double a single quote; a shell closes the quotes
		// around it, and escapes four characters inside double quotes.
		add(strings.ReplaceAll(v, "'", "''"))
		add(strings.ReplaceAll(v, "'", `'\''`))
		add(strings.ReplaceAll(v, "'", `'"'"'`))
		add(shellDouble.Replace(v))
		add(shellBare(v))
		add(url.QueryEscape(v))
		add(url.PathEscape(v))
	}
	escaped(value)
	if strings.ContainsAny(value, "\r\n") {
		for _, line := range strings.FieldsFunc(value, func(r rune) bool { return r == '\r' || r == '\n' }) {
			if line = strings.TrimSpace(line); len(line) >= minLine {
				escaped(line)
			}
		}
	}
	// Escaping again covers a value inside a string inside a document,
	// such as an error message quoted in JSON.
	for _, s := range slices.Clone(out) {
		add(strings.ReplaceAll(s, "$", "$$"))
		if strings.ContainsAny(s, `"\`) {
			quoted := strconv.Quote(s)
			add(quoted[1 : len(quoted)-1])
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return len(b) - len(a) })
	return out
}

var shellDouble = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")

// yamlEscapes are the names YAML has for what Go writes as numbers.
var yamlEscapes = strings.NewReplacer(`\\`, `\\`, `\u2028`, `\L`, `\u2029`, `\P`, `\u0085`, `\N`, `\u00a0`, `\_`, `\x1b`, `\e`, `\x00`, `\0`)

// shellBare escapes a value the way a shell's %q does without quotes: a
// backslash before everything special.
func shellBare(v string) string {
	var b strings.Builder
	for _, r := range v {
		if r < 0x80 && r > 0x20 && !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:=@%+,", r)) || r == ' ' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// HideSecrets removes values from text, however they were escaped.
func HideSecrets(text string, values ...string) string {
	forms := []string{}
	for _, v := range values {
		forms = append(forms, SecretForms(v)...)
	}
	slices.SortStableFunc(forms, func(a, b string) int { return len(b) - len(a) })
	for _, f := range forms {
		text = strings.ReplaceAll(text, f, Redacted)
	}
	return text
}
