package sections_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	. "wemanageit/internal/sections"
)

// webSections reads the web's one list of workspaces and pages
// (web/src/lib/workspaces.ts) and returns every section key it makes, so
// Core's mappings cannot name a page the web does not have.
func webSections(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("../../web/src/lib/workspaces.ts")
	if err != nil {
		t.Skip("web source not present:", err)
	}
	src := string(b)
	block := func(start string) string {
		i := strings.Index(src, start)
		if i < 0 {
			t.Fatalf("%s not found", start)
		}
		return src[i : i+strings.Index(src[i:], "};")]
	}
	entry := regexp.MustCompile(`(?m)^\s*"?([^":\n]+?)"?:\s*"([^"]+)"`)
	ids := map[string]string{}
	keys := map[string]bool{}
	for _, m := range entry.FindAllStringSubmatch(block("export const areaIds"), -1) {
		ids[m[1]] = m[2]
		keys[m[2]] = true
	}
	slug := regexp.MustCompile(`[^a-z0-9]+`)
	for _, m := range entry.FindAllStringSubmatch(block("export const pageAreas"), -1) {
		if id, ok := ids[m[2]]; ok {
			keys[id+"/"+strings.Trim(slug.ReplaceAllString(strings.ToLower(m[1]), "-"), "-")] = true
		}
	}
	if len(keys) < 40 {
		t.Fatalf("read only %d sections from workspaces.ts", len(keys))
	}
	return keys
}

func TestMappingsNameWebSections(t *testing.T) {
	known := webSections(t)
	for name, m := range map[string]map[string]string{"event": EventSections(), "search": SearchSections(), "page": PageSections()} {
		for k, s := range m {
			if !known[s] {
				t.Errorf("%s %s maps to %q, which the web does not list", name, k, s)
			}
		}
	}
}

func TestShows(t *testing.T) {
	e := Effective{Prefs: Prefs{Hidden: []string{"observe"}}}
	if e.Shows("observe/alert-rules", "warning") || !e.Shows("observe/alert-rules", Critical) || !e.Shows("", "info") || !e.Shows("status", "info") {
		t.Fatal("Shows")
	}
	if !e.Hides() || (Effective{}).Hides() {
		t.Fatal("Hides")
	}
	if ForSearchType("plugin:pangolin:site") != "integrations" || ForSearchType("nope") != "" || ForPage("Settings") != "" {
		t.Fatal("ForSearchType/ForPage")
	}
}
