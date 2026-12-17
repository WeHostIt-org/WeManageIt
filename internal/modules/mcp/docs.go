package mcp

import (
	"context"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// DirDocs searches the Markdown guides in a folder (the docs folder the
// server ships with). It reads them once, on first use. It is the built-in
// Docs source; the Docs workspace may replace it with its own.
type DirDocs struct {
	Dir string

	once     sync.Once
	sections []docSection
}

type docSection struct {
	page, slug, title, heading, text, lower string
}

// NewDirDocs is a docs source over dir, or nil when dir holds no guides.
func NewDirDocs(dir string) *DirDocs {
	if dir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, "MCP.md")); err != nil {
		return nil
	}
	return &DirDocs{Dir: dir}
}

func (d *DirDocs) load() {
	_ = filepath.WalkDir(d.Dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			// Internal working notes are not guides.
			if n := e.Name(); n == "_discard" || n == "plans" || n == "design" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil || len(b) > 2<<20 {
			return nil
		}
		rel, _ := filepath.Rel(d.Dir, path)
		rel = filepath.ToSlash(rel)
		slug := strings.ToLower(strings.ReplaceAll(strings.TrimSuffix(rel, filepath.Ext(rel)), "/", "-"))
		if rel == "README.md" {
			slug = "introduction"
		}
		title, heading := rel, ""
		var text strings.Builder
		flush := func() {
			t := strings.TrimSpace(text.String())
			if t != "" {
				d.sections = append(d.sections, docSection{page: rel, slug: slug, title: title, heading: heading, text: t, lower: strings.ToLower(heading + " " + t)})
			}
			text.Reset()
		}
		fence := false
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "```") {
				fence = !fence
			}
			if !fence && strings.HasPrefix(line, "#") {
				h := strings.TrimSpace(strings.TrimLeft(line, "#"))
				if strings.HasPrefix(line, "# ") && title == rel {
					title = h
				}
				flush()
				heading = h
				continue
			}
			text.WriteString(line)
			text.WriteByte('\n')
		}
		flush()
		return nil
	})
}

// Search returns the passages with the most of the words, best first.
func (d *DirDocs) Search(_ context.Context, q string, limit int) ([]DocHit, error) {
	d.once.Do(d.load)
	words := strings.Fields(strings.ToLower(q))
	type scored struct {
		s     docSection
		score int
	}
	var found []scored
	for _, s := range d.sections {
		score := 0
		for _, w := range words {
			if len(w) < 2 {
				continue
			}
			n := strings.Count(s.lower, w)
			if n == 0 {
				continue
			}
			score += 10 + min(n, 10)
			if strings.Contains(strings.ToLower(s.heading), w) {
				score += 15
			}
		}
		if score > 0 {
			found = append(found, scored{s, score})
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].score > found[j].score })
	out := []DocHit{}
	for _, f := range found {
		if len(out) == limit {
			break
		}
		text := f.s.text
		if len(text) > 1200 {
			text = text[:1200] + "…"
		}
		out = append(out, DocHit{Page: f.s.page, Title: f.s.title, Heading: f.s.heading, Link: "#wiki/" + url.PathEscape(f.s.slug), Text: text})
	}
	return out, nil
}
