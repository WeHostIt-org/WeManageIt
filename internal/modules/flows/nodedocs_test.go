package flows

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNodeDocs checks that every built-in node type links a reference page
// that exists, so Node Details' Node reference link always opens one, and
// that every page in docs/flow-nodes is listed in its README.
func TestNodeDocs(t *testing.T) {
	docs := filepath.Join("..", "..", "..", "docs")
	readme, err := os.ReadFile(filepath.Join(docs, "flow-nodes", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	valid := regexp.MustCompile(`^flow-nodes/[a-z0-9-]+\.md$`)
	for _, s := range NodeTypes() {
		// Plugin nodes (plugin:<id>:…) and converted plugin steps
		// (plugin.step) are documented by their plugins.
		if strings.HasPrefix(s.Type, "plugin") {
			continue
		}
		if s.Docs == "" {
			t.Errorf("%s (%s) has no reference page", s.Type, s.Title)
			continue
		}
		if !valid.MatchString(s.Docs) {
			t.Errorf("%s: docs %q is not a page in docs/flow-nodes", s.Type, s.Docs)
			continue
		}
		if _, err := os.Stat(filepath.Join(docs, filepath.FromSlash(s.Docs))); err != nil {
			t.Errorf("%s: %v", s.Type, err)
		}
	}
	pages, _ := filepath.Glob(filepath.Join(docs, "flow-nodes", "*.md"))
	for _, p := range pages {
		name := filepath.Base(p)
		if name != "README.md" && !strings.Contains(string(readme), "("+name+")") {
			t.Errorf("docs/flow-nodes/README.md does not link %s", name)
		}
	}
}
