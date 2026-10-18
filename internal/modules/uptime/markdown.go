package uptime

import (
	"html"
	"html/template"
	"net/url"
	"strconv"
	"strings"
)

// Markdown renders the small Markdown subset status pages use: paragraphs,
// line breaks, **strong**, *em*, `code`, fenced code blocks, links to
// http, https and mailto addresses, and bullet and numbered lists. Every
// other character is escaped, so raw HTML is shown as text.
func Markdown(src string) template.HTML {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(src, "\r\n", "\n"), "\r", "\n"), "\n")
	var b strings.Builder
	var para []string
	flush := func() {
		if len(para) == 0 {
			return
		}
		b.WriteString("<p>")
		for i, l := range para {
			if i > 0 {
				b.WriteString("<br>\n")
			}
			b.WriteString(inlineMarkdown(strings.TrimSpace(l), true))
		}
		b.WriteString("</p>\n")
		para = nil
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~"):
			flush()
			fence := trimmed[:3]
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
				code = append(code, lines[i])
			}
			b.WriteString("<pre><code>" + html.EscapeString(strings.Join(code, "\n")) + "</code></pre>\n")
		case trimmed == "":
			flush()
		case listItem(trimmed) != "":
			flush()
			kind := listItem(trimmed)
			tag := "ul"
			start := ""
			if kind == "ol" {
				tag = "ol"
				if n, _ := strconv.Atoi(trimmed[:strings.IndexAny(trimmed, ".)")]); n != 1 {
					start = ` start="` + strconv.Itoa(n) + `"`
				}
			}
			var items []string
			for ; i < len(lines); i++ {
				t := strings.TrimSpace(lines[i])
				if listItem(t) == kind {
					items = append(items, inlineMarkdown(listText(t), true))
					continue
				}
				// An indented line continues the item before it.
				if t != "" && (strings.HasPrefix(lines[i], "  ") || strings.HasPrefix(lines[i], "\t")) {
					items[len(items)-1] += "<br>\n" + inlineMarkdown(t, true)
					continue
				}
				i--
				break
			}
			b.WriteString("<" + tag + start + ">\n")
			for _, it := range items {
				b.WriteString("<li>" + it + "</li>\n")
			}
			b.WriteString("</" + tag + ">\n")
		default:
			para = append(para, line)
		}
	}
	flush()
	return template.HTML(strings.TrimSuffix(b.String(), "\n"))
}

// listItem says whether a line starts a bullet (ul) or numbered (ol) item.
func listItem(t string) string {
	if len(t) >= 2 && (t[0] == '-' || t[0] == '*' || t[0] == '+') && t[1] == ' ' {
		return "ul"
	}
	n := 0
	for n < len(t) && n < 9 && t[n] >= '0' && t[n] <= '9' {
		n++
	}
	if n > 0 && n+1 < len(t) && (t[n] == '.' || t[n] == ')') && t[n+1] == ' ' {
		return "ol"
	}
	return ""
}

func listText(t string) string {
	if listItem(t) == "ul" {
		return strings.TrimSpace(t[2:])
	}
	return strings.TrimSpace(t[strings.IndexAny(t, ".)")+1:])
}

// SafeLink returns u when it is an http, https or mailto address, or "".
func SafeLink(u string) string {
	u = strings.TrimSpace(u)
	if u == "" || len(u) > 2000 || strings.ContainsAny(u, " \t\n\r\x00<>\"'`\\") {
		return ""
	}
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	switch strings.ToLower(p.Scheme) {
	case "http", "https":
		if p.Host == "" {
			return ""
		}
		return u
	case "mailto":
		return u
	}
	return ""
}

const linkRel = `rel="noopener noreferrer nofollow"`

// inlineMarkdown renders code spans, strong, emphasis and (when links)
// links in one line of text, escaping everything else.
func inlineMarkdown(s string, links bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && strings.IndexByte("\\`*_[]()#+-.!>", s[i+1]) >= 0:
			b.WriteString(html.EscapeString(s[i+1 : i+2]))
			i += 2
			continue
		case c == '`':
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				b.WriteString("<code>" + html.EscapeString(s[i+1:i+1+end]) + "</code>")
				i += end + 2
				continue
			}
		case strings.HasPrefix(s[i:], "**"):
			if end := strings.Index(s[i+2:], "**"); end > 0 {
				b.WriteString("<strong>" + inlineMarkdown(s[i+2:i+2+end], links) + "</strong>")
				i += end + 4
				continue
			}
		case c == '*' || c == '_':
			if i+1 < len(s) && s[i+1] != ' ' && (c == '*' || i == 0 || !isWordByte(s[i-1])) {
				if end := closingEmphasis(s[i+1:], c); end > 0 {
					b.WriteString("<em>" + inlineMarkdown(s[i+1:i+1+end], links) + "</em>")
					i += end + 2
					continue
				}
			}
		case c == '[' && links:
			if mid := strings.Index(s[i:], "]("); mid > 0 {
				if end := strings.IndexByte(s[i+mid+2:], ')'); end >= 0 {
					text := s[i+1 : i+mid]
					target := s[i+mid+2 : i+mid+2+end]
					if safe := SafeLink(target); safe != "" && !strings.Contains(text, "[") {
						b.WriteString(`<a href="` + html.EscapeString(safe) + `" ` + linkRel + `>` + inlineMarkdown(text, false) + "</a>")
						i += mid + 3 + end
						continue
					}
				}
			}
		}
		// Copy one whole UTF-8 sequence.
		n := 1
		for n < 4 && i+n < len(s) && s[i+n]&0xC0 == 0x80 {
			n++
		}
		b.WriteString(html.EscapeString(s[i : i+n]))
		i += n
	}
	return b.String()
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// closingEmphasis finds the closing marker of *em* or _em_ in s.
func closingEmphasis(s string, c byte) int {
	for j := 1; j < len(s); j++ {
		if s[j] == c && s[j-1] != ' ' && (j+1 >= len(s) || s[j+1] != c) {
			if c == '_' && j+1 < len(s) && isWordByte(s[j+1]) {
				continue
			}
			return j
		}
	}
	return -1
}
