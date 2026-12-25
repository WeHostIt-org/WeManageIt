package intake

import (
	"regexp"
	"slices"
	"strings"
)

// Plain keeps text from being read as markup or a mention by a chat service
// or an email program.
func Plain(s string) string {
	return strings.ReplaceAll(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || strings.ContainsRune("*`[]<>|\\~@", r) {
			return ' '
		}
		return r
	}, s), "://", ": //")
}

// Quote is Plain for text an outsider wrote. It also takes host names apart
// (example .com), which most programs would make a link of: a message about
// what somebody sent must not send its reader where that somebody wants.
func Quote(s string) string {
	s = Plain(s)
	var b strings.Builder
	from := 0
	for _, at := range hostText.FindAllStringSubmatchIndex(s, -1) {
		dot, last := at[2], strings.ToLower(s[at[4]:at[5]])
		if slices.Contains(extensions, last) && !strings.HasPrefix(s[at[1]:], "/") && !strings.HasPrefix(strings.ToLower(s[at[0]:at[1]]), "www.") {
			continue
		}
		b.WriteString(s[from:dot])
		b.WriteByte(' ')
		from = dot
	}
	b.WriteString(s[from:])
	return b.String()
}

// hostText matches names that end as host names do; extensions are the
// endings that are far more often a file's in an error's text.
var (
	hostText   = regexp.MustCompile(`(?i)\b[\p{L}\p{N}](?:[\p{L}\p{N}.-]*[\p{L}\p{N}])?(\.)(com|net|org|info|biz|edu|gov|mil|app|dev|page|site|online|shop|store|xyz|top|club|live|link|click|icu|vip|pro|cloud|tech|website|space|fun|zip|mov|xn--[a-z0-9-]+|[a-z]{2})\b`)
	extensions = []string{"js", "ts", "go", "rs", "py", "rb", "cs", "kt", "sh", "pl", "cc", "md", "mm", "so", "vb", "ml", "hs", "ex", "fs", "zip"}
)
