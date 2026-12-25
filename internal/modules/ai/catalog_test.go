package ai

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// unusedNodes are second entries for pages that belong to other workspaces
// (infrastructure/infrastructure-overview and so on). Nothing asks for them;
// they stay so that a rule somebody saved for one can still be cleared.
var unusedNodes = map[string]bool{"overview/infrastructure-overview": true, "overview/notifications-overview": true, "overview/ai-overview": true, "overview/iac-overview": true}

// TestCatalogMatchesWeb keeps the permission tree in step with the web's
// one list of workspaces and pages (web/src/lib/workspaces.ts): a page
// added there joins the tree in the same change, off by default.
func TestCatalogMatchesWeb(t *testing.T) {
	b, err := os.ReadFile("../../../web/src/lib/workspaces.ts")
	if err != nil {
		t.Skip("web source not present:", err)
	}
	src := string(b)
	block := func(start string) string {
		i := strings.Index(src, start)
		if i < 0 {
			t.Fatalf("%s not found", start)
		}
		return src[i : i+strings.Index(src[i:], "\n}")]
	}
	entry := regexp.MustCompile(`(?m)^\s*"?([^":\n]+?)"?:\s*"([^"]+)"`)
	slug := regexp.MustCompile(`[^a-z0-9]+`)
	ids := map[string]string{}
	web := map[string]bool{}
	for _, m := range entry.FindAllStringSubmatch(block("export const areaIds"), -1) {
		ids[m[1]] = m[2]
		web[m[2]] = true
	}
	for _, m := range entry.FindAllStringSubmatch(block("export const pageAreas"), -1) {
		if id, ok := ids[m[2]]; ok {
			web[id+"/"+strings.Trim(slug.ReplaceAllString(strings.ToLower(m[1]), "-"), "-")] = true
		}
	}
	if len(web) < 40 {
		t.Fatalf("read only %d nodes from workspaces.ts", len(web))
	}
	for k := range web {
		if !knownNode(k) {
			t.Errorf("%s is a page of the web but not of the AI permission tree (catalog.go)", k)
		}
	}
	for _, list := range [][]Node{categories, pages} {
		for _, n := range list {
			if !web[n.Key] && !unusedNodes[n.Key] {
				t.Errorf("%s is in the AI permission tree but not a page of the web", n.Key)
			}
		}
	}
}
