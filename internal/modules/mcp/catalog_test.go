package mcp

import (
	"testing"

	"wemanageit/internal/modules/ai"
)

// Every tool is decided at a page of the AI permission tree, with a
// capability the engine knows, and belongs to a scope domain.
func TestCatalogPlaces(t *testing.T) {
	m := &Module{Docs: NewDirDocs("../../../docs")}
	seen := map[string]bool{}
	for _, s := range m.catalog() {
		if seen[s.Name] {
			t.Errorf("%s twice", s.Name)
		}
		seen[s.Name] = true
		if !ai.KnownNode(s.Node) {
			t.Errorf("%s: unknown node %s", s.Name, s.Node)
		}
		if !ValidDomain(s.Domain) {
			t.Errorf("%s: unknown domain %s", s.Name, s.Domain)
		}
		if ai.TierRank(s.Tier) == 0 || (s.Tier == "read") != (s.read != nil) || (s.Tier != "read") != (s.ask != nil && s.exec != nil) {
			t.Errorf("%s: tier %s does not match its handlers", s.Name, s.Tier)
		}
		if s.Tier == "read" && s.Annotations["readOnlyHint"] != true {
			t.Errorf("%s: a read tool must be marked read-only", s.Name)
		}
		if s.Tier != "read" && s.Annotations["readOnlyHint"] != false {
			t.Errorf("%s: a %s tool must not be marked read-only", s.Name, s.Tier)
		}
		want := map[string]string{"propose": "propose", "act": "act"}[s.Tier]
		if want != "" && s.Cap != want {
			t.Errorf("%s: a %s tool is decided as %s", s.Name, s.Tier, s.Cap)
		}
	}
	if !seen["wmi_docs_search"] {
		t.Error("the docs folder should give wmi_docs_search")
	}
	for name := range legacyPlace {
		_, node, _ := placeOf(name)
		if !ai.KnownNode(node) {
			t.Errorf("%s: unknown node %s", name, node)
		}
	}
	for _, n := range []string{"security-access/detections", "automation/actions", "automation/flows"} {
		if !ai.KnownNode(n) {
			t.Errorf("unknown node %s", n)
		}
	}
}
