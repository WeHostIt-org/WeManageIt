package search

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/modules/stacks"
)

// A type registered without fields still sends "fields": [], since the
// query bar iterates it (a null blanked the Search page on a fresh Core).
func TestTypesSendEmptyFields(t *testing.T) {
	var g registry
	g.add(&Type{Name: "user", Label: "Users"})
	b, err := json.Marshal(TypesResponse{Types: g.all(), Common: common})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"fields":[]`) || strings.Contains(string(b), `"fields":null`) {
		t.Fatalf("types response = %s, want fields []", b)
	}
}

// Every type Core registers, the inventory's (registered by the server
// wiring) and plugin types have a sidebar section, so a person who hides
// it gets none of the type's results (docs/SECTIONS.md).
func TestEveryTypeHasSection(t *testing.T) {
	m := &Module{sqlTables: map[string]string{}, liveTypes: map[string]bool{},
		Containers: func(context.Context, string) ([]map[string]any, error) { return nil, nil },
		Services:   func(context.Context) ([]stacks.StackServices, error) { return nil, nil }}
	m.coreTypes()
	m.types.add(&Type{Name: "asset"})
	m.types.add(&Type{Name: pluginTypeName("pangolin", "site")})
	all := m.types.all()
	if len(all) < 20 {
		t.Fatalf("only %d types registered", len(all))
	}
	for _, typ := range all {
		if typ.Section == "" {
			t.Errorf("search type %s has no section (add it to sections.searchSections)", typ.Name)
		}
	}
}

// A person who hides a section gets no results of its types, and no live
// plugin groups when Integrations is hidden.
func TestScopeHidesTypes(t *testing.T) {
	m := &Module{sqlTables: map[string]string{}, liveTypes: map[string]bool{},
		Containers: func(context.Context, string) ([]map[string]any, error) { return nil, nil },
		Services:   func(context.Context) ([]stacks.StackServices, error) { return nil, nil }}
	m.coreTypes()
	s := &Scope{m: m}
	if s.hiddenTypes() != nil || !s.typeShown("container") {
		t.Fatal("nothing hidden by default")
	}
	s.view.Hidden = []string{"infrastructure/containers", "integrations"}
	hidden := strings.Join(s.hiddenTypes(), ",")
	for _, want := range []string{"container", "repository", "registry", "plugin"} {
		if !strings.Contains(","+hidden+",", ","+want+",") {
			t.Errorf("hidden = %s, want %s", hidden, want)
		}
	}
	if strings.Contains(hidden, "server") || s.typeShown(pluginTypeName("x", "y")) {
		t.Fatalf("hidden = %s", hidden)
	}
}
