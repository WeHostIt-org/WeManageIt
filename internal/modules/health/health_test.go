package health

import "testing"

func TestLinkedFailures(t *testing.T) {
	m := &Module{DatabaseLink: "#Databases?db=core&tab=activity"}
	if m.linked(nil) != nil {
		t.Fatal("a passing check has no failure")
	}
	if f := m.linked(&failure{key: "health:database-pool"}); f.link != m.DatabaseLink {
		t.Fatalf("link %q", f.link)
	}
	if f := (&Module{}).linked(&failure{}); f.link != "" {
		t.Fatalf("an edition without Databases links nowhere: %q", f.link)
	}
}
