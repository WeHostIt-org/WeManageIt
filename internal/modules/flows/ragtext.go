package flows

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// Text for the RAG nodes: Document Loader turns a field's content into
// plain text by its format, and Text Splitter cuts documents into chunks
// small enough to embed, overlapping so a passage cut in two still reads
// whole in one of them.

// Document formats.
var docFormats = []string{"auto", "text", "markdown", "html", "json", "csv"}

// sniffFormat guesses a document's format from its content.
func sniffFormat(s string) string {
	t := strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(t, "{") || strings.HasPrefix(t, "["):
		if json.Valid([]byte(t)) {
			return "json"
		}
	case strings.HasPrefix(strings.ToLower(t), "<!doctype html") || strings.HasPrefix(strings.ToLower(t), "<html"):
		return "html"
	}
	if mdHeading.MatchString(t) {
		return "markdown"
	}
	return "text"
}

var mdHeading = regexp.MustCompile(`(?m)^#{1,6} \S`)

// htmlText is an HTML page's readable text: block elements become line
// breaks, and scripts, styles and other non-content are dropped.
func htmlText(s string) (text, title string) {
	z := html.NewTokenizer(strings.NewReader(s))
	var b strings.Builder
	skip := 0
	inTitle := false
	block := map[string]bool{"p": true, "div": true, "br": true, "li": true, "tr": true, "h1": true, "h2": true, "h3": true, "h4": true,
		"h5": true, "h6": true, "section": true, "article": true, "pre": true, "blockquote": true, "table": true, "ul": true, "ol": true, "hr": true}
	hidden := map[string]bool{"script": true, "style": true, "noscript": true, "template": true, "svg": true}
	for {
		switch z.Next() {
		case html.ErrorToken:
			return tidyLines(b.String()), strings.TrimSpace(title)
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if hidden[tag] {
				skip++
			}
			if tag == "title" {
				inTitle = true
			}
			if block[tag] {
				b.WriteString("\n")
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			tag := string(name)
			if hidden[tag] && skip > 0 {
				skip--
			}
			if tag == "title" {
				inTitle = false
			}
			if block[tag] {
				b.WriteString("\n")
			}
		case html.TextToken:
			t := string(z.Text())
			switch {
			case inTitle:
				title += t
			case skip == 0:
				b.WriteString(t)
			}
		}
	}
}

// tidyLines trims each line and keeps at most one blank line in a row.
func tidyLines(s string) string {
	var out []string
	blank := false
	for _, line := range strings.Split(s, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// csvDocs are a CSV's rows as documents of "column: value" lines.
func csvDocs(s string) ([]string, error) {
	r := csv.NewReader(strings.NewReader(s))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("the CSV does not read: %w", err)
	}
	if len(rows) < 2 {
		return nil, nil
	}
	head := rows[0]
	out := make([]string, 0, len(rows)-1)
	for _, row := range rows[1:] {
		var b strings.Builder
		for i, v := range row {
			name := fmt.Sprintf("column %d", i+1)
			if i < len(head) && strings.TrimSpace(head[i]) != "" {
				name = strings.TrimSpace(head[i])
			}
			if strings.TrimSpace(v) != "" {
				fmt.Fprintf(&b, "%s: %s\n", name, strings.TrimSpace(v))
			}
		}
		if b.Len() > 0 {
			out = append(out, strings.TrimSpace(b.String()))
		}
	}
	return out, nil
}

// indentJSON is JSON as indented text.
func indentJSON(s string) string {
	var buf bytes.Buffer
	if json.Indent(&buf, []byte(strings.TrimSpace(s)), "", "  ") == nil {
		return buf.String()
	}
	return s
}

// docID is a document's ID when none is given: a digest of its content,
// so loading the same text again upserts the same document.
func docID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// Split methods.
var splitMethods = []string{"recursive", "character", "markdown"}

// splitter cuts text into chunks of at most size characters, each starting
// with up to overlap characters of the one before.
type splitter struct {
	size, overlap int
	// separators are tried in order: the first that occurs splits, and
	// pieces still too long are split by the next.
	separators []string
}

// recursiveSeparators split at paragraphs, then lines, sentences and
// words, and as a last resort anywhere.
var recursiveSeparators = []string{"\n\n", "\n", ". ", "? ", "! ", "; ", ", ", " ", ""}

func runes(s string) int { return utf8.RuneCountInString(s) }

// split cuts text into chunks.
func (sp splitter) split(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	pieces := sp.pieces(text, sp.separators)
	return sp.merge(pieces)
}

// pieces are text's smallest parts at the first separator that splits it,
// each with its separator still on its end, none longer than the size.
func (sp splitter) pieces(text string, seps []string) []string {
	if runes(text) <= sp.size {
		return []string{text}
	}
	for i, sep := range seps {
		if sep == "" {
			return hardSplit(text, sp.size)
		}
		if !strings.Contains(text, sep) {
			continue
		}
		var out []string
		parts := strings.SplitAfter(text, sep)
		for _, p := range parts {
			if p == "" {
				continue
			}
			if runes(p) > sp.size {
				out = append(out, sp.pieces(p, seps[i+1:])...)
			} else {
				out = append(out, p)
			}
		}
		return out
	}
	return hardSplit(text, sp.size)
}

// hardSplit cuts text every size characters.
func hardSplit(text string, size int) []string {
	r := []rune(text)
	var out []string
	for len(r) > 0 {
		n := min(size, len(r))
		out = append(out, string(r[:n]))
		r = r[n:]
	}
	return out
}

// merge joins pieces into chunks up to the size, carrying the last pieces
// of each chunk, up to the overlap, into the next.
func (sp splitter) merge(pieces []string) []string {
	var out []string
	var cur []string
	length := 0
	flush := func() {
		if s := strings.TrimSpace(strings.Join(cur, "")); s != "" {
			out = append(out, s)
		}
	}
	for _, p := range pieces {
		n := runes(p)
		if length+n > sp.size && len(cur) > 0 {
			flush()
			// Keep the tail that fits the overlap and leaves room for p.
			for len(cur) > 0 && (length > sp.overlap || length+n > sp.size) {
				length -= runes(cur[0])
				cur = cur[1:]
			}
		}
		cur = append(cur, p)
		length += n
	}
	flush()
	return out
}

// mdSection is a Markdown document's part under one heading.
type mdSection struct {
	headings []string
	text     string
}

// mdSections cuts Markdown at its headings, keeping each section's heading
// path (outside fenced code, where # is not a heading).
func mdSections(text string) []mdSection {
	var out []mdSection
	var path []string
	var b strings.Builder
	fenced := false
	emit := func() {
		if s := strings.TrimSpace(b.String()); s != "" {
			out = append(out, mdSection{headings: append([]string(nil), path...), text: s})
		}
		b.Reset()
	}
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
		}
		if !fenced {
			level := 0
			for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
				level++
			}
			if level > 0 && len(trimmed) > level && trimmed[level] == ' ' {
				emit()
				if len(path) >= level {
					path = path[:level-1]
				}
				for len(path) < level-1 {
					path = append(path, "")
				}
				path = append(path, strings.TrimSpace(trimmed[level:]))
			}
		}
		b.WriteString(line)
	}
	emit()
	return out
}

// headingPath is a section's headings, joined for metadata.
func headingPath(h []string) string {
	var kept []string
	for _, s := range h {
		if s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, " > ")
}
